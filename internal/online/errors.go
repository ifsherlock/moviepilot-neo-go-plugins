package online

import (
	"errors"
	"fmt"
	"time"
)

// Sentinel errors can be matched with errors.Is, including wrapped HTTP errors.
var (
	ErrProvider             = errors.New("unsupported subtitle provider")
	ErrConfiguration        = errors.New("subtitle source configuration required or invalid")
	ErrProtocol             = errors.New("unexpected subtitle protocol response")
	ErrAuthentication       = errors.New("subtitle source authentication failed")
	ErrRateLimited          = errors.New("subtitle source rate limited or quota exhausted")
	ErrHTTP                 = errors.New("subtitle HTTP request failed")
	ErrTooLarge             = errors.New("subtitle response exceeds size limit")
	ErrEmptyDownload        = errors.New("subtitle download is empty")
	ErrInvalidDownload      = errors.New("subtitle download returned a web/error document")
	ErrVerificationRequired = errors.New("SubHD requires human verification")
	ErrChallengeNotFound    = errors.New("SubHD challenge not found")
	ErrChallengeExpired     = errors.New("SubHD challenge expired")
	ErrChallengeCancelled   = errors.New("SubHD challenge cancelled")
	ErrChallengeState       = errors.New("SubHD challenge is not waiting")
	ErrChallengeCapacity    = errors.New("too many pending SubHD challenges")
)

// Error retains the original cause for errors.Is/As, while its text deliberately
// omits request URLs, bodies, tokens and passwords (SubDL uses a query API key).
type Error struct {
	Provider   string
	Operation  string
	StatusCode int
	RetryAfter time.Duration
	Reason     error
	cause      error
}

func (e *Error) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("%s %s: %s (HTTP %d)", e.Provider, e.Operation, e.Reason, e.StatusCode)
	}
	return fmt.Sprintf("%s %s: %s", e.Provider, e.Operation, e.Reason)
}

// Unwrap preserves both the stable reason and the original transport cause.
func (e *Error) Unwrap() []error {
	if e.cause == nil {
		return []error{e.Reason}
	}
	return []error{e.Reason, e.cause}
}

func sourceError(p, op string, reason error) *Error {
	return &Error{Provider: p, Operation: op, Reason: reason}
}
