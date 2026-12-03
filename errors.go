package guard

import "errors"

// Sentinel errors returned by Guard.Rewrite. Callers can match them with
// errors.Is; the concrete values wrap these with additional context.
var (
	// ErrEmptyQuery is returned when the query is empty or consists only of
	// whitespace. The model is not consulted.
	ErrEmptyQuery = errors.New("guard: empty query")

	// ErrInvalidLimit is returned when MaxVariants or MaxTokens is negative.
	// The model is not consulted.
	ErrInvalidLimit = errors.New("guard: invalid limit")
)
