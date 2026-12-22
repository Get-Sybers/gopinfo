package fileformat

import (
	"hash/crc32"
)

const (
	rar4Magic = "Rar!\x1a\x07\x00" // 1.5–4.x
	rar5Magic = "Rar!\x1a\x07\x01\x00"
)

// rarWalk gathers what the headers of either RAR format say; both are read in
// order, each with its data behind it, so a stream serves.
type rarWalk struct {
	s         *source
	t         tally
	files     int
	encrypted int
	locked    bool // the headers themselves are encrypted
}

func (w *rarWalk) file(name string, readable, encrypted bool) error {
	if w.files++; w.files > maxMembers {
		return limitf("more than %d members", maxMembers)
	}
	var head []byte
	if encrypted {
		w.encrypted++
	} else if readable {
		var err error
		if head, err = w.s.peek(memberHead); err != nil && len(head) == 0 {
			return err
		}
	}
	w.t.add(classify(name, head, readable && !encrypted))
	return nil
}

func (w *rarWalk) conclude(r *Result, err error) error {
	switch {
	case w.locked:
		r.signal(Encrypted, "the archive's headers are encrypted, its member names with them")
	case w.encrypted > 0:
		r.signal(Encrypted, "%d of %d members need a password", w.encrypted, w.files)
	}
	if w.t.comic() {
		r.Format = CBR
	}
	r.partial = (w.locked || err != nil) && w.t.undecided()
	return err
}

func examineRAR4(s *source, r *Result) error {
	w := &rarWalk{s: s}
	return w.conclude(r, w.walk4())
}

// The block types and flags of RAR 1.5–4.x.
const (
	rar4Main    = 0x73
	rar4File    = 0x74
	rar4Service = 0x7a
	rar4End     = 0x7b

	rar4Locked    = 0x0080 // main: the blocks after it are encrypted
	rar4SplitFrom = 0x0001 // file: goes on from the volume before
	rar4Encrypted = 0x0004
	rar4Directory = 0x00e0
	rar4Large     = 0x0100
	rar4HasData   = 0x8000
)

func (w *rarWalk) walk4() error {
	if err := w.s.skip(int64(len(rar4Magic))); err != nil {
		return err
	}
	for first := true; ; first = false {
		h, err := w.s.peek(7)
		if err != nil && len(h) < 7 {
			return err
		}
		if len(h) == 0 && !first {
			return nil // RAR 2 wrote no end block
		}
		if len(h) < 7 {
			return truncatedf("the RAR ends inside a block header")
		}
		kind, flags, size := h[2], le.Uint16(h[3:]), int(le.Uint16(h[5:]))
		if kind < 0x72 || kind > rar4End || size < 7 {
			return corruptf("no RAR block at offset %d", w.s.off)
		}
		b, err := w.s.read(size)
		if err != nil {
			return err
		}
		var data uint64
		switch {
		case kind == rar4File, kind == rar4Service:
			fixed := 32
			if flags&rar4Large != 0 {
				fixed = 40
			}
			if size < fixed {
				return corruptf("a RAR file header of %d bytes", size)
			}
			data = uint64(le.Uint32(b[7:]))
			if flags&rar4Large != 0 {
				data |= uint64(le.Uint32(b[32:])) << 32
			}
			if kind == rar4Service || flags&rar4Directory == rar4Directory {
				break
			}
			name := b[fixed:]
			name = name[:min(len(name), int(le.Uint16(b[26:])))]
			if flags&0x0200 != 0 { // the plain name, a NUL, and what makes it Unicode
				if i := index(name, "\x00", 0); i >= 0 {
					name = name[:i]
				}
			}
			stored := b[25] == 0x30 && flags&rar4SplitFrom == 0
			if err := w.file(string(name), stored, flags&rar4Encrypted != 0); err != nil {
				return err
			}
		case flags&rar4HasData != 0 && size >= 11:
			data = uint64(le.Uint32(b[7:]))
		}
		if err := w.s.skip(offset(data)); err != nil {
			return err
		}
		if kind == rar4Main && flags&rar4Locked != 0 {
			w.locked = true
			return nil
		}
		if kind == rar4End {
			return nil
		}
	}
}

func examineRAR5(s *source, r *Result) error {
	w := &rarWalk{s: s}
	return w.conclude(r, w.walk5())
}

// The header types and flags of RAR 5.
const (
	rar5File   = 2
	rar5Crypt  = 4
	rar5End    = 5
	max5Header = 2 << 20 // the format's own bound

	rar5HasExtra  = 0x01
	rar5HasData   = 0x02
	rar5SplitFrom = 0x08
)

func (w *rarWalk) walk5() error {
	if err := w.s.skip(int64(len(rar5Magic))); err != nil {
		return err
	}
	for {
		h, err := w.s.peek(4 + 3)
		if err != nil && len(h) < 7 {
			return err
		}
		if len(h) < 7 {
			return truncatedf("the RAR ends before its end block")
		}
		sum := le.Uint32(h)
		c := cursor{b: h[4:]}
		size := c.vint()
		if c.bad || size == 0 || size > max5Header {
			return corruptf("no RAR header at offset %d", w.s.off)
		}
		vint := 3 - len(c.b)
		b, err := w.s.read(4 + vint + int(size))
		if err != nil {
			return err
		}
		if crc32.ChecksumIEEE(b[4:]) != sum {
			return corruptf("a RAR header fails its checksum at offset %d", w.s.off-int64(len(b)))
		}
		c = cursor{b: b[4+vint:]}
		kind, flags := c.vint(), c.vint()
		var extra, data uint64
		if flags&rar5HasExtra != 0 {
			extra = c.vint()
		}
		if flags&rar5HasData != 0 {
			data = c.vint()
		}
		switch kind {
		case rar5Crypt:
			w.locked = true
			return nil
		case rar5End:
			return nil
		case rar5File:
			if err := w.file5(&c, flags, extra); err != nil {
				return err
			}
		}
		if err := w.s.skip(offset(data)); err != nil {
			return err
		}
	}
}

func (w *rarWalk) file5(c *cursor, flags, extra uint64) error {
	attrs := c.vint()
	c.vint() // unpacked size
	c.vint() // attributes
	if attrs&0x02 != 0 {
		c.take(4) // mtime
	}
	if attrs&0x04 != 0 {
		c.take(4) // CRC32
	}
	stored := c.vint()>>7&7 == 0
	c.vint() // host OS
	name := c.take(c.vint())
	if c.bad || extra > uint64(len(c.b)) {
		return corruptf("a RAR file header ends early")
	}
	if attrs&0x01 != 0 {
		return nil // a directory
	}
	encrypted := false
	for x := (cursor{b: c.b[uint64(len(c.b))-extra:]}); len(x.b) > 0; {
		rec := cursor{b: x.take(x.vint())}
		encrypted = encrypted || rec.vint() == 1 && !rec.bad
	}
	return w.file(string(name), stored && flags&rar5SplitFrom == 0, encrypted)
}
