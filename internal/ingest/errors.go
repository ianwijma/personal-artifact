package ingest

import "net/http"

// Error codes (spec section 4).
const (
	CodeTooLarge       = "too_large"       // 413
	CodeInvalidArchive = "invalid_archive" // 422
)

// Error is a typed ingest failure. The API maps Code to the JSON error code
// and Status() to the HTTP status.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Status is the HTTP status for the error code.
func (e *Error) Status() int {
	if e.Code == CodeTooLarge {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusUnprocessableEntity
}

func invalid(msg string) *Error  { return &Error{Code: CodeInvalidArchive, Message: msg} }
func tooLarge(msg string) *Error { return &Error{Code: CodeTooLarge, Message: msg} }
