package fileformat

import (
	"bytes"
	"hash/crc32"
	"unicode/utf16"
)

const sevenMagic = "7z\xbc\xaf\x27\x1c"

const (
	max7zHeader  = 8 << 20 // of a directory, packed or not; a member takes some tens of bytes
	sevenBehind  = 1 << 20 // kept in front of the end header, where 7-Zip packs the directory
	max7zStreams = 32      // of a folder, 7-Zip's own bound
)

// The property ids of a 7z header.
const (
	sevenEnd          = 0x00
	sevenHeader       = 0x01
	sevenProperties   = 0x02
	sevenAdditional   = 0x03
	sevenMainStreams  = 0x04
	sevenFiles        = 0x05
	sevenPackInfo     = 0x06
	sevenUnpackInfo   = 0x07
	sevenSubStreams   = 0x08
	sevenSize         = 0x09
	sevenCRC          = 0x0a
	sevenFolder       = 0x0b
	sevenUnpackSize   = 0x0c
	sevenStreamCounts = 0x0d
	sevenEmptyStream  = 0x0e
	sevenEmptyFile    = 0x0f
	sevenNames        = 0x11
	sevenEncoded      = 0x17
)

var errBad7z = corruptf("the 7z directory does not read")

// examine7z reads the directory, which sits at the end, itself packed as a
// rule. Members are judged by the names in it.
func examine7z(s *source, r *Result) error {
	r.partial = true // until the directory is read
	h, err := s.read(32)
	if err != nil {
		return err
	}
	if crc32.ChecksumIEEE(h[12:]) != le.Uint32(h[8:]) {
		return corruptf("the 7z start header fails its checksum")
	}
	at, size := offset(le.Uint64(h[12:])), le.Uint64(h[20:])
	if size == 0 {
		r.partial = false
		return nil // an empty archive
	}
	if s.size >= 0 && offset(size) > s.size-32-at {
		return truncatedf("the 7z ends before its directory")
	}
	if size > max7zHeader {
		return limitf("a 7z directory of %d bytes", size)
	}
	behind := min(at, sevenBehind)
	if err = s.skip(at - behind); err == nil {
		h2, rerr := s.read(int(behind) + int(size))
		if err = rerr; err == nil {
			return list7z(r, h2, at-behind, int(behind), le.Uint32(h[28:]))
		}
	}
	if isEnd(err) {
		return truncatedf("the 7z ends before its directory")
	}
	return err
}

// list7z reads the end header in b[head:]. b starts at offset base behind the
// start header, the origin of every offset in a 7z.
func list7z(r *Result, b []byte, base int64, head int, sum uint32) error {
	if crc32.ChecksumIEEE(b[head:]) != sum {
		return corruptf("the 7z directory fails its checksum")
	}
	p := &sevenParser{cursor{b: b[head:]}}
	id := p.byte()
	for range 4 { // a packed header may hold a packed header
		if id != sevenEncoded {
			break
		}
		st := p.streams()
		if p.bad || len(st.first) == 0 {
			return errBad7z
		}
		if st.aes {
			r.signal(Encrypted, "the archive's directory is encrypted, its member names with it")
			return nil
		}
		from := offset(st.at) - base
		if from < 0 || from > int64(len(b)) || st.packed > uint64(int64(len(b))-from) {
			return limitf("the 7z directory is packed too far from the end to reach")
		}
		plain, err := unpack7zHeader(st, b[from:from+int64(st.packed)])
		if err != nil {
			return err
		}
		p = &sevenParser{cursor{b: plain}}
		id = p.byte()
	}
	if id != sevenHeader {
		return errBad7z
	}
	aes, t, ok := p.header()
	if !ok {
		return errBad7z
	}
	r.partial = false
	if aes {
		r.signal(Encrypted, "members need a password")
	}
	if t.comic() {
		r.Format = CB7
	}
	return nil
}

func unpack7zHeader(st sevenStreams, packed []byte) ([]byte, error) {
	if len(st.first) != 1 {
		return nil, limitf("a 7z directory packed by %d methods", len(st.first))
	}
	if st.unpacked > max7zHeader {
		return nil, limitf("a 7z directory of %d bytes", st.unpacked)
	}
	switch c := st.first[0]; {
	case bytes.Equal(c.id, []byte{0}):
		return packed, nil
	case bytes.Equal(c.id, []byte{3, 1, 1}):
		out, ok := unLZMA(c.props, packed, int(st.unpacked))
		if !ok {
			return nil, corruptf("the 7z directory does not unpack")
		}
		return out, nil
	default:
		return nil, limitf("a 7z directory packed by method %x", c.id)
	}
}

type sevenCoder struct{ id, props []byte }

// sevenStreams is what a StreamsInfo says, as far as it matters here.
type sevenStreams struct {
	at       uint64       // where the packed streams begin
	packed   uint64       // the length of the first
	first    []sevenCoder // of the first folder
	unpacked uint64       // the first folder's
	aes      bool         // any folder is encrypted
}

type sevenParser struct{ cursor }

// expect takes a property id, which must be this one.
func (p *sevenParser) expect(id byte) {
	if p.byte() != id {
		p.b, p.bad = nil, true
	}
}

func (p *sevenParser) header() (aes bool, t tally, ok bool) {
	id := p.byte()
	if id == sevenProperties {
		for p.number() != sevenEnd && !p.bad {
			p.take(p.number())
		}
		id = p.byte()
	}
	if id == sevenAdditional {
		aes = p.streams().aes
		id = p.byte()
	}
	if id == sevenMainStreams {
		aes = p.streams().aes || aes
		id = p.byte()
	}
	if id == sevenFiles {
		t = p.files()
		id = p.byte()
	}
	return aes, t, !p.bad && id == sevenEnd
}

func (p *sevenParser) files() (t tally) {
	n := p.count()
	var noStream, emptyFile []bool
	var names []byte
	for !p.bad {
		id := p.number()
		if id == sevenEnd {
			break
		}
		prop := &sevenParser{cursor{b: p.take(p.number())}}
		switch id {
		case sevenEmptyStream:
			noStream = prop.bits(n)
		case sevenEmptyFile:
			emptyFile = prop.bits(uint64(8 * len(prop.b)))
		case sevenNames:
			prop.expect(0) // kept here, not in a stream elsewhere
			names = prop.b
		}
		p.bad = p.bad || prop.bad
	}
	list, empties := cursor{b: names}, 0
	for i := range int(n) {
		name := list.name()
		if list.bad {
			break
		}
		if noStream != nil && noStream[i] {
			empties++
			if empties > len(emptyFile) || !emptyFile[empties-1] {
				continue // a directory
			}
		}
		t.add(classify(name, nil, false))
	}
	p.bad = p.bad || list.bad
	return t
}

func (p *sevenParser) bits(n uint64) []bool {
	raw := p.take((n + 7) / 8)
	out := make([]bool, n)
	for i := range out {
		out[i] = raw != nil && raw[i/8]&(0x80>>(i%8)) != 0
	}
	return out
}

// name reads a UTF-16 name to the NUL that ends it.
func (c *cursor) name() string {
	var name []uint16
	for {
		b := c.take(2)
		if b == nil {
			return ""
		}
		u := le.Uint16(b)
		if u == 0 {
			return string(utf16.Decode(name))
		}
		name = append(name, u)
	}
}

// digests passes over n optional CRC32s and says which are there.
func (p *sevenParser) digests(n uint64) []bool {
	defined := make([]bool, n)
	if p.byte() == 0 {
		defined = p.bits(n)
	} else {
		for i := range defined {
			defined[i] = true
		}
	}
	for _, d := range defined {
		if d {
			p.take(4)
		}
	}
	return defined
}

func (p *sevenParser) streams() (st sevenStreams) {
	id := p.byte()
	if id == sevenPackInfo {
		st.at = p.number()
		n := p.count()
		if id = p.byte(); id == sevenSize {
			for i := range n {
				if v := p.number(); i == 0 {
					st.packed = v
				}
			}
			id = p.byte()
		}
		if id == sevenCRC {
			p.digests(n)
			id = p.byte()
		}
		if id != sevenEnd {
			p.bad = true
		}
		id = p.byte()
	}
	var hasCRC []bool
	var folders uint64
	if id == sevenUnpackInfo {
		p.expect(sevenFolder)
		folders = p.count()
		p.expect(0) // kept here, not in a stream elsewhere
		outs := make([]uint64, folders)
		for i := range outs {
			var coders []sevenCoder
			coders, outs[i] = p.folder()
			if i == 0 {
				st.first = coders
			}
			for _, c := range coders {
				st.aes = st.aes || bytes.Equal(c.id, []byte{0x06, 0xf1, 0x07, 0x01})
			}
		}
		p.expect(sevenUnpackSize)
		for i, n := range outs {
			for j := range n {
				if v := p.number(); i == 0 && j == 0 {
					st.unpacked = v
				}
			}
		}
		if id = p.byte(); id == sevenCRC {
			hasCRC = p.digests(folders)
			id = p.byte()
		}
		if id != sevenEnd {
			p.bad = true
		}
		id = p.byte()
	}
	if id == sevenSubStreams {
		p.subStreams(folders, hasCRC)
		id = p.byte()
	}
	if id != sevenEnd {
		p.bad = true
	}
	return st
}

func (p *sevenParser) subStreams(folders uint64, hasCRC []bool) {
	counts := make([]uint64, folders)
	for i := range counts {
		counts[i] = 1
	}
	id := p.byte()
	if id == sevenStreamCounts {
		for i := range counts {
			counts[i] = p.count()
		}
		id = p.byte()
	}
	var sizes, sums uint64 // the last size of a folder is what is left of it
	for i, n := range counts {
		sizes += max(n, 1) - 1
		if n != 1 || hasCRC == nil || !hasCRC[i] {
			sums += n
		}
	}
	if max(sizes, sums/8) > uint64(len(p.b)) {
		p.b, p.bad = nil, true
		return
	}
	if id == sevenSize {
		for range sizes {
			p.number()
		}
		id = p.byte()
	}
	if id == sevenCRC {
		p.digests(sums)
		id = p.byte()
	}
	if id != sevenEnd {
		p.bad = true
	}
}

// folder passes over one folder and returns its coders and the number of
// streams they put out.
func (p *sevenParser) folder() (coders []sevenCoder, outs uint64) {
	n := p.count()
	if n == 0 || n > max7zStreams {
		p.b, p.bad = nil, true
		return nil, 0
	}
	var ins uint64
	for range n {
		flags := p.byte()
		c := sevenCoder{id: p.take(uint64(flags & 0x0f))}
		in, out := uint64(1), uint64(1)
		if flags&0x10 != 0 {
			in, out = p.number(), p.number()
		}
		if flags&0x20 != 0 {
			c.props = p.take(p.number())
		}
		if in > max7zStreams || out > max7zStreams {
			p.b, p.bad = nil, true
			return nil, 0
		}
		ins, outs = ins+in, outs+out
		coders = append(coders, c)
	}
	if p.bad || outs == 0 || ins < outs-1 {
		p.b, p.bad = nil, true
		return nil, 0
	}
	for range 2 * (outs - 1) { // the pairs that join them
		p.number()
	}
	if packed := ins - (outs - 1); packed > 1 {
		for range packed {
			p.number()
		}
	}
	return coders, outs
}
