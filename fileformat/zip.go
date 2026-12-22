package fileformat

import (
	"bytes"
	"compress/flate"
	"errors"
	"hash/maphash"
	"io"
	"strings"
)

// The records of a ZIP.
const (
	zipLocal      = "PK\x03\x04"
	zipDescriptor = "PK\x07\x08"
	zipCentral    = "PK\x01\x02"
	zipSignature  = "PK\x05\x05"
	zipExtraData  = "PK\x06\x08"
	zip64End      = "PK\x06\x06"
	zip64Locator  = "PK\x06\x07"
	zipEnd        = "PK\x05\x06"
)

const (
	zipFlagEncrypted  = 0x1
	zipFlagDescriptor = 0x8
	zipFlagMasked     = 0x2000 // the directory is encrypted, local names masked
)

const (
	maxMembers    = 100_000 // of one archive
	memberHead    = 4 << 10 // of a member, compressed, to judge it by
	maxMemberText = 4 << 20 // of an XML member that is read as a whole
)

func isZIP(head []byte) bool {
	return hasAt(head, 0, zipLocal) || hasAt(head, 0, zipEnd) || hasAt(head, 0, zipDescriptor+zipLocal)
}

// zipMember is what one local header and the bytes behind it gave.
type zipMember struct {
	name      uint64 // hashed
	dir       bool
	encrypted bool
	kind      memberKind
	epub      bool // the mimetype member, and it names EPUB
	container *epubContainer
	locks     *epubLocks
}

// zipEntry is a member as the directory lists it.
type zipEntry struct {
	at   int64
	name uint64
}

// zipWalk goes through a ZIP front to back, by its local headers, as a stream
// allows no other way; the directory at the end then says which of the
// members count.
type zipWalk struct {
	s       *source
	seed    maphash.Seed
	members map[int64]*zipMember // by the offset of the local header
	order   []int64
	entries []zipEntry
}

func examineZIP(s *source, r *Result) error {
	z := &zipWalk{s: s, seed: maphash.MakeSeed(), members: map[int64]*zipMember{}}
	if head, _ := s.peek(4); string(head) == zipDescriptor { // the mark of a split archive that fitted in one part
		if err := s.skip(4); err != nil {
			return err
		}
	}
	err := z.walk()
	r.partial = err != nil
	return errors.Join(z.conclude(r, err == nil), describeZIPEnd(err))
}

func describeZIPEnd(err error) error {
	if isEnd(err) {
		return truncatedf("the ZIP ends before its end-of-central-directory record")
	}
	return err
}

func (z *zipWalk) hash(name []byte) uint64 { return maphash.Bytes(z.seed, name) }

// walk ends with nil at the end-of-central-directory record.
func (z *zipWalk) walk() error {
	for {
		if len(z.members) > maxMembers || len(z.entries) > maxMembers {
			return limitf("more than %d members", maxMembers)
		}
		sig, err := z.s.peek(12)
		if err != nil && len(sig) < 12 {
			return err
		}
		if len(sig) < 12 {
			return io.ErrUnexpectedEOF
		}
		switch string(sig[:4]) {
		case zipLocal:
			err = z.local()
		case zipCentral:
			err = z.central()
		case zipEnd:
			return z.end()
		case zipDescriptor:
			err = z.s.skip(16)
		case zipSignature:
			err = z.s.skip(6 + int64(le.Uint16(sig[4:])))
		case zipExtraData:
			err = z.s.skip(8 + int64(le.Uint32(sig[4:])))
		case zip64Locator:
			err = z.s.skip(20)
		case zip64End:
			err = z.s.skip(12 + offset(le.Uint64(sig[4:])))
		default:
			// a deleted member, padding, an APK's signing block
			err = z.s.scan("PK", 0, 4, func(win []byte, i int) int {
				if hasAt(win, i, zipLocal) || hasAt(win, i, zipCentral) || hasAt(win, i, zip64End) || hasAt(win, i, zipEnd) {
					return 0
				}
				return -1
			})
		}
		if err != nil {
			return err
		}
	}
}

func (z *zipWalk) local() error {
	at := z.s.off
	h, err := z.s.read(30)
	if err != nil {
		return err
	}
	flags, method := le.Uint16(h[6:]), le.Uint16(h[8:])
	packed, unpacked := uint64(le.Uint32(h[18:])), uint64(le.Uint32(h[22:]))
	nameLen := int(le.Uint16(h[26:]))
	b, err := z.s.read(nameLen + int(le.Uint16(h[28:])))
	if err != nil {
		return err
	}
	name, extra := string(b[:nameLen]), b[nameLen:]
	if v := zip64Values(extra, unpacked == 0xffffffff, packed == 0xffffffff); packed == 0xffffffff && len(v) > 0 {
		packed = v[len(v)-1]
	}
	m := &zipMember{name: z.hash(b[:nameLen]), dir: strings.HasSuffix(name, "/"),
		encrypted: flags&(zipFlagEncrypted|zipFlagMasked) != 0}
	z.members[at] = m
	z.order = append(z.order, at)

	open := flags&zipFlagDescriptor != 0 && packed == 0 // the length comes after the bytes
	want := uint64(memberHead)
	if strings.HasPrefix(name, "META-INF/") {
		want = bufSize
	}
	if !open {
		want = min(want, packed)
	}
	head, perr := z.s.peek(int(want))
	z.judge(m, name, method, head, open || packed > uint64(len(head)))
	if perr != nil && len(head) < int(want) {
		return perr
	}
	if open {
		return z.skipOpen()
	}
	return z.s.skip(offset(packed))
}

// zip64Values reads the 64-bit fields that stand in for the masked ones.
func zip64Values(extra []byte, masked ...bool) (v []uint64) {
	for len(extra) >= 4 {
		id, n := le.Uint16(extra), int(le.Uint16(extra[2:]))
		extra = extra[4:]
		if n > len(extra) {
			return nil
		}
		if id == 1 {
			field := extra[:n]
			for _, m := range masked {
				if m && len(field) >= 8 {
					v = append(v, le.Uint64(field))
					field = field[8:]
				}
			}
			return v
		}
		extra = extra[n:]
	}
	return nil
}

// skipOpen passes over a member whose length only follows it, and over the
// data descriptor that says it: the first one that gives the length there is.
func (z *zipWalk) skipOpen() error {
	start, ended := z.s.off, false
	err := z.s.scan("PK", 20, 28, func(win []byte, i int) int {
		n := uint64(z.s.off - start + int64(i))
		at := win[i:]
		switch {
		case hasAt(at, 0, zipDescriptor):
			if len(at) >= 28 && le.Uint64(at[8:]) == n && hasAt(at, 24, "PK") {
				return 24
			}
			if len(at) >= 16 && le.Uint32(at[8:]) == uint32(n) {
				return 16
			}
		case hasAt(at, 0, zipLocal), hasAt(at, 0, zipCentral): // a descriptor without its signature
			if i >= 12 && n >= 12 && le.Uint32(win[i-8:]) == uint32(n-12) {
				return 0
			}
			if i >= 20 && n >= 20 && le.Uint64(win[i-16:]) == n-20 {
				return 0
			}
		case hasAt(at, 0, zipEnd):
			ended = true
		}
		return -1
	})
	if isEnd(err) && ended {
		return corruptf("a ZIP member's data descriptor does not give its length")
	}
	return err
}

// judge says what a member is from the head of its bytes; cut: there are more.
func (z *zipWalk) judge(m *zipMember, name string, method uint16, packed []byte, cut bool) {
	if m.dir {
		return
	}
	known := !m.encrypted && (method == 0 || method == 8)
	text := func(limit int) ([]byte, bool) {
		if !known {
			return nil, false
		}
		return unpack(method, packed, cut, limit)
	}
	switch name {
	case "mimetype":
		b, _ := text(256)
		m.epub = string(bytes.TrimSpace(bytes.TrimPrefix(b, []byte("\ufeff")))) == "application/epub+zip"
	case "META-INF/container.xml":
		b, whole := text(maxMemberText)
		m.container = readContainer(b, whole, known, m.encrypted)
	case "META-INF/encryption.xml":
		b, whole := text(maxMemberText)
		m.locks = readLocks(b, whole, known, m.encrypted)
	}
	head, _ := text(2 * memberHead)
	m.kind = classify(name, head, known)
}

// unpack returns up to limit bytes of a member, and whether they are all.
func unpack(method uint16, packed []byte, cut bool, limit int) ([]byte, bool) {
	if method == 0 {
		return packed[:min(len(packed), limit)], !cut && len(packed) <= limit
	}
	b, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(packed)), int64(limit)+1))
	return b[:min(len(b), limit)], err == nil && len(b) <= limit
}

func (z *zipWalk) central() error {
	h, err := z.s.read(46)
	if err != nil {
		return err
	}
	nameLen, extraLen := int(le.Uint16(h[28:])), int(le.Uint16(h[30:]))
	b, err := z.s.read(nameLen + extraLen + int(le.Uint16(h[32:])))
	if err != nil {
		return err
	}
	at := uint64(le.Uint32(h[42:]))
	if at == 0xffffffff {
		v := zip64Values(b[nameLen:nameLen+extraLen],
			le.Uint32(h[24:]) == 0xffffffff, le.Uint32(h[20:]) == 0xffffffff, true)
		if len(v) > 0 {
			at = v[len(v)-1]
		}
	}
	z.entries = append(z.entries, zipEntry{at: offset(at), name: z.hash(b[:nameLen])})
	return nil
}

func (z *zipWalk) end() error {
	h, err := z.s.read(22)
	if err != nil {
		return err
	}
	if err := z.s.skip(int64(le.Uint16(h[20:]))); err != nil {
		return err
	}
	if said := le.Uint16(h[10:]); said != uint16(len(z.entries)) && said != 0xffff {
		return corruptf("the ZIP's directory lists %d members, its end record %d", len(z.entries), said)
	}
	if next, _ := z.s.peek(4); string(next) == zipLocal {
		return corruptf("a second ZIP follows the end of the first")
	}
	return nil
}

// conclude names the format and the signals. whole: the directory was read to
// its end, and only what it lists counts; else every member that was seen.
func (z *zipWalk) conclude(r *Result, whole bool) error {
	var used []*zipMember
	var damage error
	if whole {
		for _, e := range z.entries {
			m := z.members[e.at]
			switch {
			case m == nil:
				damage = corruptf("the ZIP's directory lists a member that is not at its offset, %d", e.at)
			case m.name != e.name && !m.encrypted:
				damage = corruptf("the ZIP's directory and the header at %d name a member differently", e.at)
			}
			if m != nil {
				used = append(used, m)
			}
		}
	} else {
		for _, at := range z.order {
			used = append(used, z.members[at])
		}
	}

	var t tally
	var epub bool
	var pack *epubContainer
	var locks *epubLocks
	files, encrypted := 0, 0
	names := map[uint64]bool{}
	for _, m := range used {
		if m.dir {
			continue
		}
		files++
		names[m.name] = true
		t.add(m.kind)
		epub = epub || m.epub
		if m.container != nil {
			pack = m.container
		}
		if m.locks != nil {
			locks = m.locks
		}
		if m.encrypted {
			encrypted++
		}
	}
	if encrypted > 0 {
		r.signal(Encrypted, "%d of %d members need a password", encrypted, files)
	}
	switch {
	case epub || pack != nil && pack.names():
		r.Format, r.partial = EPUB, false
		return errors.Join(checkEPUB(r, pack, locks, whole, func(path string) bool { return names[z.hash([]byte(path))] }), damage)
	case t.book():
		r.Format = FB2Zip
	case t.comic():
		r.Format = CBZ
	}
	r.partial = r.partial && (t.undecided() || len(used) == 0)
	return damage
}
