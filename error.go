package media

import (
	"fmt"
)

///////////////////////////////////////////////////////////////////////////////
// TYPES

// Err is the kind of an error, which errors.Is finds in those which are
// returned
type Err uint

///////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	ErrBadParameter Err = iota + 1
	ErrNotFound
	ErrInternalError
	ErrNotImplemented
)

///////////////////////////////////////////////////////////////////////////////
// ERROR

func (code Err) Error() string {
	switch code {
	case ErrBadParameter:
		return "bad parameter"
	case ErrInternalError:
		return "internal error"
	case ErrNotFound:
		return "not found"
	case ErrNotImplemented:
		return "not implemented"
	default:
		return fmt.Sprintf("error code %d", uint(code))
	}
}

// With returns an error of this kind, with a message
func (code Err) With(args ...any) error {
	return fmt.Errorf("%w: %s", code, fmt.Sprint(args...))
}

// Withf returns an error of this kind, with a formatted message
func (code Err) Withf(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{code}, args...)...)
}
