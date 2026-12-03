package guard

import "unicode"

// tokenKind classifies one lexical unit produced by the guard's tokenizer.
type tokenKind uint8

const (
	// tokenHan is a single Han character that the vocabulary does not cover.
	tokenHan tokenKind = iota
	// tokenVocab is a word matched from the vocabulary by forward maximum matching.
	tokenVocab
	// tokenAlnum is a run of consecutive ASCII letters and digits.
	tokenAlnum
	// tokenPunct is a punctuation mark or a space.
	tokenPunct
)

// token is one unit of the query as split by the guard's tokenizer. The
// concatenation of every token's text reproduces the original query exactly,
// which lets table variants be built without touching the untouched parts.
type token struct {
	text string
	kind tokenKind
}

// lexer performs forward maximum matching against a vocabulary. Unsplittable
// Han characters become single-character tokens, runs of ASCII letters and
// digits become one token, and punctuation or whitespace becomes one token.
type lexer struct {
	vocab  map[string]struct{}
	maxLen int // longest vocabulary entry, in runes
}

func newLexer(vocab []string) *lexer {
	l := &lexer{vocab: make(map[string]struct{}, len(vocab))}
	for _, w := range vocab {
		if w == "" {
			continue
		}
		l.vocab[w] = struct{}{}
		if n := len([]rune(w)); n > l.maxLen {
			l.maxLen = n
		}
	}
	return l
}

// tokenize splits s using forward maximum matching. At every position the
// longest vocabulary entry that starts there wins. If nothing matches, the
// rune is classified as a single Han character, part of an alphanumeric run,
// or punctuation.
func (l *lexer) tokenize(s string) []token {
	runes := []rune(s)
	tokens := make([]token, 0, len(runes))
	for i := 0; i < len(runes); {
		if l.maxLen > 0 {
			limit := min(l.maxLen, len(runes)-i)
			matched := 0
			for size := limit; size >= 1; size-- {
				if _, ok := l.vocab[string(runes[i:i+size])]; ok {
					matched = size
					break
				}
			}
			if matched > 0 {
				tokens = append(tokens, token{text: string(runes[i : i+matched]), kind: tokenVocab})
				i += matched
				continue
			}
		}

		r := runes[i]
		switch {
		case unicode.Is(unicode.Han, r):
			tokens = append(tokens, token{text: string(r), kind: tokenHan})
			i++
		case isAlnumRune(r):
			j := i + 1
			for j < len(runes) && isAlnumRune(runes[j]) {
				j++
			}
			tokens = append(tokens, token{text: string(runes[i:j]), kind: tokenAlnum})
			i = j
		default:
			tokens = append(tokens, token{text: string(r), kind: tokenPunct})
			i++
		}
	}
	return tokens
}

// isAlnumRune reports whether r belongs to a letters-and-digits run. Han
// characters are handled separately as single-character tokens; every other
// Unicode letter or digit groups with adjacent letters and digits.
func isAlnumRune(r rune) bool {
	return unicode.IsDigit(r) || unicode.IsLetter(r) && !unicode.Is(unicode.Han, r)
}

// countTokenUnits is the guard's token budget measure. Every Han character
// counts one, an alphanumeric run counts one per four characters plus one for
// a partial group, and punctuation or whitespace counts zero. The measure is
// defined on the raw text so it does not depend on vocabulary contents.
func countTokenUnits(s string) int {
	runes := []rune(s)
	units := 0
	for i := 0; i < len(runes); {
		r := runes[i]
		switch {
		case unicode.Is(unicode.Han, r):
			units++
			i++
		case isAlnumRune(r):
			j := i
			for j < len(runes) && isAlnumRune(runes[j]) {
				j++
			}
			units += (j - i + 3) / 4
			i = j
		default:
			i++
		}
	}
	return units
}
