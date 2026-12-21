package subtitle

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"path"
	"strings"
)

// Format identifies a subtitle syntax, independently of its filename alias.
type Format string

// Supported formats include preservable formats without a built-in text parser.
const (
	SRT         Format = "srt"
	ASS         Format = "ass"
	SSA         Format = "ssa"
	VTT         Format = "vtt"
	SBV         Format = "sbv"
	MicroDVD    Format = "microdvd"
	SAMI        Format = "sami"
	TTML        Format = "ttml"
	PlainText   Format = "text"
	SUP         Format = "sup"
	VobSubIndex Format = "idx"
	VobSub      Format = "vobsub"
)

// FormatInfo describes syntax, filename extension and bitmap classification.
type FormatInfo struct {
	Format    Format
	Extension string
	Bitmap    bool
}

var extensionFormats = map[string]Format{
	".srt": SRT, ".ass": ASS, ".ssa": SSA, ".vtt": VTT, ".webvtt": VTT,
	".sbv": SBV, ".sub": MicroDVD, ".smi": SAMI, ".sami": SAMI,
	".ttml": TTML, ".dfxp": TTML, ".txt": PlainText, ".sup": SUP, ".idx": VobSubIndex,
}

// Extension returns the canonical output extension. Unknown formats return empty.
func (f Format) Extension() string {
	switch f {
	case SRT, ASS, SSA, VTT, SBV, SUP:
		return "." + string(f)
	case MicroDVD, VobSub:
		return ".sub"
	case VobSubIndex:
		return ".idx"
	case SAMI:
		return ".smi"
	case TTML:
		return ".ttml"
	case PlainText:
		return ".txt"
	default:
		return ""
	}
}

// SupportedExtension reports whether a filename suffix can be ingested.
func SupportedExtension(name string) bool {
	_, ok := extensionFormats[strings.ToLower(path.Ext(portableBase(name)))]
	return ok
}

// Classify uses content signatures before suffixes, without decoding bitmap bytes.
func Classify(name string, data []byte) (FormatInfo, error) {
	ext := strings.ToLower(path.Ext(portableBase(name)))
	if isSUP(data) {
		return FormatInfo{SUP, ".sup", true}, nil
	}
	if isVobSub(data) {
		return FormatInfo{VobSub, ".sub", true}, nil
	}
	f, ok := extensionFormats[ext]
	if !ok {
		return FormatInfo{}, fmt.Errorf("%w: %s", ErrUnsupportedFormat, ext)
	}
	return FormatInfo{f, ext, f == SUP || f == VobSubIndex}, nil
}

func isSUP(data []byte) bool {
	if len(data) < 13 || !bytes.Equal(data[:2], []byte("PG")) {
		return false
	}
	switch data[10] {
	case 0x14, 0x15, 0x16, 0x17, 0x80:
	default:
		return false
	}
	return int(binary.BigEndian.Uint16(data[11:13])) <= len(data)-13
}

func isVobSub(data []byte) bool {
	return len(data) >= 4 && data[0] == 0 && data[1] == 0 && data[2] == 1 && (data[3] == 0xba || data[3] == 0xbd)
}

func portableBase(name string) string { return path.Base(strings.ReplaceAll(name, "\\", "/")) }
