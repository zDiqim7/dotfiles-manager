package exiterr

import "fmt"

const (
	CodeOK       = 0
	CodeRuntime  = 1
	CodeUsage    = 2
	CodeConflict = 3
)

// Error represents a structured CLI error with an exit code and user-facing hint.
type Error struct {
	Code    int
	Message string
	Hint    string
	Cause   error
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Cause != nil && e.Message == "" {
		return e.Cause.Error()
	}
	return e.Message
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

func New(code int, msg string, hint string) *Error {
	return &Error{Code: code, Message: msg, Hint: hint}
}

func Wrap(code int, msg string, hint string, cause error) *Error {
	return &Error{Code: code, Message: msg, Hint: hint, Cause: cause}
}

func Runtime(msg string, hint string, cause error) *Error {
	return Wrap(CodeRuntime, msg, hint, cause)
}

func Usage(msg string, hint string, cause error) *Error {
	return Wrap(CodeUsage, msg, hint, cause)
}

func Conflict(msg string, hint string, cause error) *Error {
	return Wrap(CodeConflict, msg, hint, cause)
}

// ExitCode extracts the exiterr code from err, defaulting to CodeRuntime for non-nil errors.
func ExitCode(err error) int {
	if err == nil {
		return CodeOK
	}
	if e, ok := As(err); ok && e.Code != 0 {
		return e.Code
	}
	return CodeRuntime
}

// As unwraps err to *Error if possible.
func As(err error) (*Error, bool) {
	if err == nil {
		return nil, false
	}
	type unwrapper interface{ Unwrap() error }
	cur := err
	for cur != nil {
		if e, ok := cur.(*Error); ok {
			return e, true
		}
		u, ok := cur.(unwrapper)
		if !ok {
			return nil, false
		}
		cur = u.Unwrap()
	}
	return nil, false
}

// Format returns a human-readable error message with optional Hint and debug cause.
func Format(err error, debug bool) string {
	if err == nil {
		return ""
	}
	e, ok := As(err)
	if !ok {
		return fmt.Sprintf("error: %s\n", err.Error())
	}
	out := fmt.Sprintf("error: %s\n", e.Message)
	if e.Hint != "" {
		out += fmt.Sprintf("Hint: %s\n", e.Hint)
	}
	if debug && e.Cause != nil {
		out += fmt.Sprintf("debug cause: %v\n", e.Cause)
	}
	return out
}
