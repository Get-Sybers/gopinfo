package fileformat

import (
	"bytes"
	"encoding/binary"
)

var (
	le = binary.LittleEndian
	be = binary.BigEndian
)

// index is bytes.Index from a start, on the whole slice's indexes.
func index(b []byte, token string, from int) int {
	if from > len(b) {
		return -1
	}
	i := bytes.Index(b[from:], []byte(token))
	if i < 0 {
		return -1
	}
	return from + i
}

// cursor takes a header apart. The first read past its end makes it bad: it
// then reads zeros, and every count is zero.
type cursor struct {
	b   []byte
	bad bool
}

func (c *cursor) take(n uint64) []byte {
	if n > uint64(len(c.b)) {
		c.b, c.bad = nil, true
		return nil
	}
	out := c.b[:n]
	c.b = c.b[n:]
	return out
}

func (c *cursor) byte() byte {
	if b := c.take(1); b != nil {
		return b[0]
	}
	return 0
}

// vint reads RAR 5's variable-length integer: seven bits a byte, low first.
func (c *cursor) vint() (v uint64) {
	for i := range 10 {
		b := c.byte()
		v |= uint64(b&0x7f) << (7 * i)
		if b&0x80 == 0 {
			return v
		}
	}
	c.b, c.bad = nil, true
	return 0
}

// number reads 7z's variable-length integer: the leading ones of the first
// byte count the little-endian bytes after it, its other bits go on top.
func (c *cursor) number() (v uint64) {
	first, mask := c.byte(), byte(0x80)
	for i := range 8 {
		if first&mask == 0 {
			return v | uint64(first&(mask-1))<<(8*i)
		}
		v |= uint64(c.byte()) << (8 * i)
		mask >>= 1
	}
	return v
}

// count reads a number of things yet to come, each of a byte at least: one
// beyond the bytes left is false, and must not size an allocation.
func (c *cursor) count() uint64 {
	n := c.number()
	if n > uint64(len(c.b)) {
		c.b, c.bad = nil, true
		return 0
	}
	return n
}
