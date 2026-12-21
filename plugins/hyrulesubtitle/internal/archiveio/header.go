package archiveio

import (
	"bytes"
	"encoding/binary"
	"io"
	"unicode/utf16"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/subtitle"
)

// Only structural metadata is inspected here. Compression stays in sevenzip.
// This rejects encrypted streams before the library can open a decoder, and
// bounds metadata counts before NewReader allocates its file table.
const maxHeaderBytes = 4 << 20

type headerCursor struct {
	data []byte
	at   int
	err  error
}

func (c *headerCursor) take(n uint64) []byte {
	if c.err != nil {
		return nil
	}
	if n > uint64(len(c.data)-c.at) {
		c.err = io.ErrUnexpectedEOF
		return nil
	}
	out := c.data[c.at : c.at+int(n)]
	c.at += int(n)
	return out
}
func (c *headerCursor) skip(n uint64) { c.take(n) }
func (c *headerCursor) byte() byte {
	b := c.take(1)
	if len(b) == 0 {
		return 0
	}
	return b[0]
}
func (c *headerCursor) number() uint64 {
	first := c.byte()
	value := uint64(0)
	for i, mask := uint(0), byte(0x80); i < 8; i, mask = i+1, mask>>1 {
		if first&mask == 0 {
			return value | uint64(first&(mask-1))<<(8*i)
		}
		value |= uint64(c.byte()) << (8 * i)
	}
	return value
}
func (c *headerCursor) uleb() uint64 {
	var value uint64
	for shift := uint(0); shift < 64; shift += 7 {
		b := c.byte()
		if shift == 63 && b > 1 {
			c.err = subtitle.ErrInvalidContent
			return 0
		}
		value |= uint64(b&127) << shift
		if b&128 == 0 {
			return value
		}
	}
	c.err = subtitle.ErrInvalidContent
	return 0
}
func (c *headerCursor) count(limit uint64) int {
	n := c.number()
	if c.err != nil {
		return 0
	}
	if n > limit {
		c.err = subtitle.ErrResourceLimit
		return 0
	}
	return int(n)
}
func (c *headerCursor) expect(value byte) {
	if c.byte() != value && c.err == nil {
		c.err = subtitle.ErrInvalidContent
	}
}

func (c *headerCursor) digests(count int) []bool {
	defined := make([]bool, count)
	all := c.byte() != 0
	var bits byte
	for i := range defined {
		if !all && i%8 == 0 {
			bits = c.byte()
		}
		defined[i] = all || bits&(0x80>>uint(i%8)) != 0
	}
	for _, present := range defined {
		if present {
			c.skip(4)
		}
	}
	return defined
}

type streamLayout struct {
	outputs []int
	digest  []bool
	sizes   []uint64
}

func (c *headerCursor) streams() streamLayout {
	var layout streamLayout
	for id := c.byte(); id != 0 && c.err == nil; id = c.byte() {
		switch id {
		case 6:
			c.number()
			count := c.count(MaxMembers)
			c.expect(9)
			for i := 0; i < count; i++ {
				c.number()
			}
			id = c.byte()
			if id == 10 {
				c.digests(count)
				id = c.byte()
			}
			if id != 0 {
				c.err = subtitle.ErrInvalidContent
			}
		case 7:
			layout = c.unpack()
		case 8:
			c.substreams(layout)
		default:
			c.err = subtitle.ErrUnsupportedFormat
		}
	}
	return layout
}

func (c *headerCursor) unpack() streamLayout {
	c.expect(11)
	folders := c.count(MaxMembers)
	c.expect(0) // External folder metadata is not self-contained.
	layout := streamLayout{outputs: make([]int, folders), digest: make([]bool, folders)}
	for i := 0; i < folders && c.err == nil; i++ {
		coders := c.count(32)
		inputs, outputs := 0, 0
		for j := 0; j < coders && c.err == nil; j++ {
			flags := c.byte()
			method := c.take(uint64(flags & 15))
			if bytes.Equal(method, []byte{6, 0xf1, 7, 1}) {
				c.err = ErrEncrypted
				break
			}
			in, out := 1, 1
			if flags&0x10 != 0 {
				in, out = c.count(32), c.count(32)
			}
			inputs += in
			outputs += out
			var properties []byte
			if flags&0x20 != 0 {
				properties = c.take(c.number())
			}
			if flags&0x80 != 0 {
				c.err = subtitle.ErrUnsupportedFormat
			}
			c.dictionary(method, properties)
		}
		if c.err != nil {
			return layout
		}
		if outputs < 1 || inputs < outputs {
			c.err = subtitle.ErrInvalidContent
			break
		}
		for j := 0; j < outputs-1; j++ {
			c.number()
			c.number()
		}
		packed := inputs - (outputs - 1)
		if packed > 1 {
			for j := 0; j < packed; j++ {
				c.number()
			}
		}
		layout.outputs[i] = outputs
	}
	c.expect(12)
	for _, outputs := range layout.outputs {
		for i := 0; i < outputs; i++ {
			size := c.number()
			if size > MaxTotalBytes {
				c.err = subtitle.ErrResourceLimit
			}
			layout.sizes = append(layout.sizes, size)
		}
	}
	id := c.byte()
	if id == 10 {
		layout.digest = c.digests(folders)
		id = c.byte()
	}
	if id != 0 && c.err == nil {
		c.err = subtitle.ErrInvalidContent
	}
	return layout
}

func (c *headerCursor) dictionary(method, properties []byte) {
	if c.err != nil {
		return
	}
	if bytes.Equal(method, []byte{3, 1, 1}) && len(properties) == 5 && binary.LittleEndian.Uint32(properties[1:]) > MaxTotalBytes {
		c.err = subtitle.ErrResourceLimit
	}
	if bytes.Equal(method, []byte{0x21}) && len(properties) == 1 {
		p := properties[0]
		if p >= 40 || uint64(2+(p&1))<<(uint(p)/2+11) > MaxTotalBytes {
			c.err = subtitle.ErrResourceLimit
		}
	}
}

func (c *headerCursor) substreams(layout streamLayout) {
	counts := make([]int, len(layout.outputs))
	for i := range counts {
		counts[i] = 1
	}
	for id := c.byte(); id != 0 && c.err == nil; id = c.byte() {
		switch id {
		case 13:
			total := 0
			for i := range counts {
				counts[i] = c.count(MaxMembers)
				total += counts[i]
			}
			if total > MaxMembers {
				c.err = subtitle.ErrResourceLimit
			}
		case 9:
			for _, n := range counts {
				for i := 1; i < n; i++ {
					if c.number() > MaxTotalBytes {
						c.err = subtitle.ErrResourceLimit
					}
				}
			}
		case 10:
			digests := 0
			for i, n := range counts {
				if n != 1 || !layout.digest[i] {
					digests += n
				}
			}
			c.digests(digests)
		default:
			c.err = subtitle.ErrUnsupportedFormat
		}
	}
}

func inspectHeader(data []byte) error {
	c := headerCursor{data: data}
	c.expect(1)
	for id := c.byte(); id != 0 && c.err == nil; id = c.byte() {
		switch id {
		case 2:
			for property := c.byte(); property != 0 && c.err == nil; property = c.byte() {
				c.skip(c.number())
			}
		case 3, 4:
			c.streams()
		case 5:
			c.files()
		default:
			c.err = subtitle.ErrUnsupportedFormat
		}
	}
	return c.err
}

func (c *headerCursor) files() {
	count := c.count(MaxMembers)
	for property := c.byte(); property != 0 && c.err == nil; property = c.byte() {
		value := c.take(c.number())
		if property != 17 || c.err != nil {
			continue
		}
		if len(value) < 1 || value[0] != 0 || len(value)%2 != 1 {
			c.err = subtitle.ErrInvalidContent
			return
		}
		words := make([]uint16, (len(value)-1)/2)
		for i := range words {
			words[i] = binary.LittleEndian.Uint16(value[1+2*i:])
		}
		names, start := 0, 0
		for i, word := range words {
			if word != 0 {
				continue
			}
			name := string(utf16.Decode(words[start:i]))
			if _, err := safePath(name); err != nil {
				c.err = err
				return
			}
			names++
			start = i + 1
		}
		if names != count || start != len(words) {
			c.err = subtitle.ErrUnsafePath
			return
		}
	}
}
