// Package subtitle implements subtitle formats, encoding, language detection,
// episode matching, naming, conversion, simplification and bounded ZIP reading.
// It has no host dependencies or filesystem side effects.
package subtitle

import "errors"

// Domain errors support errors.Is even when wrapped with member/file context.
var (
	ErrUnsupportedFormat = errors.New("unsupported subtitle format")
	ErrBitmapSubtitle    = errors.New("bitmap subtitle cannot be processed as text")
	ErrInvalidContent    = errors.New("invalid subtitle content")
	ErrUnknownEncoding   = errors.New("unknown subtitle encoding")
	ErrInvalidLanguage   = errors.New("invalid subtitle language")
	ErrInvalidTiming     = errors.New("invalid subtitle timing")
	ErrNoMatch           = errors.New("no matching subtitle target")
	ErrAmbiguousMatch    = errors.New("ambiguous subtitle target")
	ErrUnsafePath        = errors.New("unsafe subtitle path")
	ErrResourceLimit     = errors.New("subtitle resource limit exceeded")
	ErrMissingCompanion  = errors.New("missing or ambiguous VobSub companion")
)
