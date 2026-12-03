# query-rewrite-guard

A Go library that expands a user query into a bounded set of search variants
while preserving negation semantics.

Given the vocabulary and synonym table below, a rewriter that only swaps words
would turn `没有发票怎么申请退款` into variants mentioning how to *issue a receipt*,
and a model rewrite might flip `不支持退款` into `支持退款`. The guard rejects
both: every protected word must survive a candidate, the negation count must
stay the same, and only one word may be substituted per table variant.

## Usage

```go
g := guard.New(vocab, synonyms, model) // model may be nil to mean "always fails"
res, err := g.Rewrite(ctx, "怎么取消订单", 4, 20)
// res.Variants: 怎么撤销订单(table), 怎么作废订单(table), 怎么取消订购单(table)
// res.Rejected, res.Fallback
```

`Rewrite` returns the accepted variants, the skipped candidates with a reason
code, and a fallback reason (`""`, `model_error`, or `no_variant`). The original
query is never a variant and never consumes the variant or token budget.

Errors are matchable with `errors.Is`: `guard.ErrEmptyQuery` for an empty or
whitespace-only query, `guard.ErrInvalidLimit` for negative limits, and the
context error when the context is already cancelled. In all three cases the
model is not called.

## Tokenization

Forward maximum matching against the vocabulary. Han characters absent from the
vocabulary split one character at a time; runs of letters and digits form one
token; punctuation and whitespace are separate tokens. The guard's token budget
counts each Han character as one unit, each letter/digit run as one unit per four
characters with a partial group rounded up, and punctuation or whitespace as zero.

## Negation protection

Each negation word (不, 没有, 无, 非 by default) protects itself and the two words
that follow it; a punctuation token ends the scope early. Protected words are not
substituted by table variants. Scopes of neighbouring negations are independent:
in `不退款没有发票怎么取消订单` the protected words are 退款, 发票 and 怎么.

Model candidates are checked before table variants, in order:

| Check | Reason |
| --- | --- |
| Same text as the query or an accepted variant | `duplicate` |
| Missing a protected non-negation word (substring test) | `lost_protected` |
| Different negation count after tokenization | `negation_changed` |
| More than twice the query's token units | `too_long` |
| Variant cap reached, or token budget would be exceeded | `over_budget` |

An `over_budget` skip does not consume budget, so a later shorter variant can
still be accepted. Table variants substitute exactly one word each, walking the
query left to right and the synonym list in order; a synonym already present in
the query is skipped.

## Why the synonym table is directional

The table maps a canonical word to its preferred alternatives (`退款 -> 退钱, 返款`).
It is deliberately **not** made bidirectional automatically:

- **Frequency and intent differ.** `退钱` is colloquial; expanding it back to
  `退款` would pull in formal-policy snippets the user did not ask for. The table
  encodes which direction is safe and useful, and that editorial judgment cannot
  be inferred by symmetry.
- **Cycles and duplicate work.** Making each pair bidirectional lets `退款 -> 退钱 ->
  退款` regenerate the original query (correctly rejected as `duplicate`, but only
  after wasting budget and polluting the rejected list), and makes the accepted
  set depend on traversal order rather than intent.
- **Asymmetric coverage.** Not every source word has an inverse that is worth
  expanding. `开具 -> 开出` is a useful one-way relaxation; reaching from `开出`
  to `开具` narrows rather than broadens recall.
- **Negation interaction.** A reverse edge can pull a synonym into a protected
  scope in ways the table author never reviewed, and the guard's protection rule
  would then be doing semantic work the table should have done.

Authors who want both directions can list them explicitly per word; that keeps
each direction reviewable and lets the two directions carry different candidate
orders.
