// Package guard rewrites search queries into a bounded set of variants while
// protecting negation semantics. A Guard combines a vocabulary, a directional
// synonym table, and an optional model rewriter; it accepts only variants that
// preserve every protected word, keep the negation count unchanged, stay
// within a token budget, and fit under a variant cap. Variants that fail any
// check are reported with a reason code.
package guard

import (
	"context"
	"fmt"
	"strings"
)

// Source identifies where an accepted variant came from.
type Source string

const (
	// SourceModel marks a variant produced by the model rewriter.
	SourceModel Source = "model"
	// SourceTable marks a variant produced by a single synonym substitution.
	SourceTable Source = "table"
)

// Reason is the code explaining why a variant was rejected.
type Reason string

const (
	// ReasonDuplicate means the text equals the original query or an already
	// accepted variant.
	ReasonDuplicate Reason = "duplicate"
	// ReasonLostProtected means a protected non-negation word is missing.
	ReasonLostProtected Reason = "lost_protected"
	// ReasonNegationChanged means the candidate tokenizes to a different
	// number of negation words than the original query.
	ReasonNegationChanged Reason = "negation_changed"
	// ReasonTooLong means the candidate costs more than twice the original
	// query in token units.
	ReasonTooLong Reason = "too_long"
	// ReasonOverBudget means accepting the variant would exceed MaxVariants or
	// MaxTokens. Skipping it does not consume budget: later, shorter variants
	// may still be accepted.
	ReasonOverBudget Reason = "over_budget"
)

// Fallback explains why the result is less than a fully model-backed rewrite.
type Fallback string

const (
	// FallbackNone means the model succeeded and at least one variant was
	// accepted.
	FallbackNone Fallback = ""
	// FallbackModelError means the model returned an error. Table variants are
	// still reported, and any candidates returned alongside the error are
	// discarded.
	FallbackModelError Fallback = "model_error"
	// FallbackNoVariant means the model succeeded but no variant was accepted.
	FallbackNoVariant Fallback = "no_variant"
)

// Variant is one accepted rewrite of the query.
type Variant struct {
	Text   string
	Source Source
}

// Rejected is one variant that was considered and skipped, with the reason.
type Rejected struct {
	Text   string
	Reason Reason
}

// Result is the outcome of Guard.Rewrite. The original query is never part of
// Variants and never consumes MaxVariants or MaxTokens.
type Result struct {
	Variants []Variant
	Rejected []Rejected
	Fallback Fallback
}

// Model is the model rewriter consulted for candidate rewrites. Implementations
// must honor ctx. An error means the model failed; no candidates are used.
type Model interface {
	Rewrite(ctx context.Context, query string) ([]string, error)
}

// Option customizes a Guard at construction time.
type Option func(*Guard)

// WithNegations replaces the default negation vocabulary (不, 没有, 无, 非).
// Negation words, together with the two words after each of them, are
// protected from synonym substitution.
func WithNegations(words []string) Option {
	return func(g *Guard) {
		g.negations = make(map[string]bool, len(words))
		for _, w := range words {
			if w != "" {
				g.negations[w] = true
			}
		}
	}
}

// defaultNegations are the negation words used when WithNegations is not
// supplied. They match the vocabulary this guard was specified with.
var defaultNegations = []string{"不", "没有", "无", "非"}

// Guard rewrites queries under negation protection and budget constraints.
// It is safe for concurrent use once constructed.
type Guard struct {
	lex       *lexer
	synonyms  map[string][]string
	model     Model
	negations map[string]bool
}

// New builds a Guard from a vocabulary, a directional synonym table, and a
// model rewriter. The vocabulary defines the tokenizer's forward maximum
// matching; synonyms maps a word to replacement candidates in preferred order.
// A nil model is treated as a model that always fails.
func New(vocab []string, synonyms map[string][]string, model Model, opts ...Option) *Guard {
	g := &Guard{
		lex:       newLexer(vocab),
		model:     model,
		negations: make(map[string]bool, len(defaultNegations)),
	}
	if synonyms != nil {
		g.synonyms = make(map[string][]string, len(synonyms))
		for k, v := range synonyms {
			g.synonyms[k] = append([]string(nil), v...)
		}
	}
	for _, w := range defaultNegations {
		g.negations[w] = true
	}
	for _, opt := range opts {
		opt(g)
	}
	return g
}

// TokenCount returns the guard's token-unit cost of s: each Han character
// counts one, each run of ASCII letters and digits counts one per four
// characters with a partial group rounded up, and punctuation or whitespace
// counts zero.
func TokenCount(s string) int {
	return countTokenUnits(s)
}

// Rewrite expands query into at most maxVariants variants within maxTokens
// cumulative token units. Model candidates are considered before table
// variants. The original query is not counted against either limit.
//
// An empty or whitespace-only query returns an error matching ErrEmptyQuery.
// Negative limits return an error matching ErrInvalidLimit. A cancelled context
// returns the context error. In all three cases the model is not called.
func (g *Guard) Rewrite(ctx context.Context, query string, maxVariants, maxTokens int) (Result, error) {
	if strings.TrimSpace(query) == "" {
		return Result{}, fmt.Errorf("%w: %q", ErrEmptyQuery, query)
	}
	if maxVariants < 0 || maxTokens < 0 {
		return Result{}, fmt.Errorf("%w: MaxVariants=%d MaxTokens=%d", ErrInvalidLimit, maxVariants, maxTokens)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	tokens := g.lex.tokenize(query)
	protected := g.protectedIndexes(tokens)
	originalUnits := countTokenUnits(query)
	originalNegations := countNegations(tokens, g.negations)

	var (
		variants   []Variant
		rejected   []Rejected
		cumulative int
	)
	acceptedTexts := map[string]bool{query: true}

	// accept records a variant if both limits allow it. Rejected variants do
	// not consume budget, so a later shorter variant can still fit.
	accept := func(text string, source Source) bool {
		units := countTokenUnits(text)
		if len(variants) >= maxVariants || cumulative+units > maxTokens {
			return false
		}
		variants = append(variants, Variant{Text: text, Source: source})
		acceptedTexts[text] = true
		cumulative += units
		return true
	}

	modelErrored := false
	var cands []string
	if g.model == nil {
		modelErrored = true
	} else {
		var err error
		cands, err = g.model.Rewrite(ctx, query)
		if err != nil {
			// Candidates returned with an error are discarded entirely and are
			// not reported as rejected.
			modelErrored = true
			cands = nil
		}
	}

	for _, text := range cands {
		if acceptedTexts[text] {
			rejected = append(rejected, Rejected{Text: text, Reason: ReasonDuplicate})
			continue
		}
		if g.lostProtected(text, tokens, protected) {
			rejected = append(rejected, Rejected{Text: text, Reason: ReasonLostProtected})
			continue
		}
		if countNegations(g.lex.tokenize(text), g.negations) != originalNegations {
			rejected = append(rejected, Rejected{Text: text, Reason: ReasonNegationChanged})
			continue
		}
		if countTokenUnits(text) > 2*originalUnits {
			rejected = append(rejected, Rejected{Text: text, Reason: ReasonTooLong})
			continue
		}
		if !accept(text, SourceModel) {
			rejected = append(rejected, Rejected{Text: text, Reason: ReasonOverBudget})
		}
	}

	// Table variants: one substitution per variant, walking the query left to
	// right and the synonym list in order. Protected words never participate,
	// and a synonym already present in the query is skipped silently.
	for i, tok := range tokens {
		if tok.kind != tokenVocab || protected[i] {
			continue
		}
		synonyms := g.synonyms[tok.text]
		if len(synonyms) == 0 {
			continue
		}
		for _, syn := range synonyms {
			if syn == tok.text || containsToken(tokens, syn) {
				continue
			}
			text := replaceToken(tokens, i, syn)
			if acceptedTexts[text] {
				rejected = append(rejected, Rejected{Text: text, Reason: ReasonDuplicate})
				continue
			}
			if !accept(text, SourceTable) {
				rejected = append(rejected, Rejected{Text: text, Reason: ReasonOverBudget})
			}
		}
	}

	fallback := FallbackNone
	switch {
	case modelErrored:
		fallback = FallbackModelError
	case len(variants) == 0:
		fallback = FallbackNoVariant
	}
	return Result{Variants: variants, Rejected: rejected, Fallback: fallback}, nil
}

// protectedIndexes marks every negation word and the two words that follow it.
// A punctuation token ends the scope early, and a shorter tail protects only
// the words that exist. Scopes of adjacent negation words are independent;
// their marked index sets simply union.
func (g *Guard) protectedIndexes(tokens []token) map[int]bool {
	protected := make(map[int]bool)
	for i, tok := range tokens {
		if !g.negations[tok.text] {
			continue
		}
		protected[i] = true
		marked := 0
		for j := i + 1; j < len(tokens) && marked < 2; j++ {
			if tokens[j].kind == tokenPunct {
				break
			}
			protected[j] = true
			marked++
		}
	}
	return protected
}

// lostProtected reports whether candidate, judged as a substring, is missing
// any protected word other than the negation words themselves.
func (g *Guard) lostProtected(candidate string, tokens []token, protected map[int]bool) bool {
	for i := range tokens {
		if !protected[i] || g.negations[tokens[i].text] {
			continue
		}
		if !strings.Contains(candidate, tokens[i].text) {
			return true
		}
	}
	return false
}

func countNegations(tokens []token, negations map[string]bool) int {
	n := 0
	for _, tok := range tokens {
		if negations[tok.text] {
			n++
		}
	}
	return n
}

func containsToken(tokens []token, text string) bool {
	for _, tok := range tokens {
		if tok.text == text {
			return true
		}
	}
	return false
}

// replaceToken rebuilds the query text with token i replaced, preserving every
// other token byte for byte.
func replaceToken(tokens []token, i int, text string) string {
	var b strings.Builder
	for j, tok := range tokens {
		if j == i {
			b.WriteString(text)
		} else {
			b.WriteString(tok.text)
		}
	}
	return b.String()
}
