package fileformat

import (
	"bytes"
	"encoding/xml"
	"strings"
	"unicode/utf16"
)

const fb2Namespace = "http://www.gribuser.ru/xml/fictionbook/"

// asciiXML makes the markup of an XML head readable whatever its encoding:
// UTF-16 by its byte order mark, and a ? for each byte that is not ASCII,
// which the Cyrillic code pages FictionBooks come in need.
func asciiXML(b []byte) []byte {
	if hasAt(b, 0, "\xff\xfe") || hasAt(b, 0, "\xfe\xff") {
		units := make([]uint16, len(b)/2-1)
		for i := range units {
			units[i] = uint16(b[2*i+2]) | uint16(b[2*i+3])<<8
			if b[0] == 0xfe {
				units[i] = units[i]<<8 | units[i]>>8
			}
		}
		b = []byte(string(utf16.Decode(units)))
	}
	b = bytes.TrimPrefix(b, []byte("\ufeff"))
	return bytes.Map(func(r rune) rune {
		if r >= 0x80 {
			return '?'
		}
		return r
	}, b)
}

// isFB2 reports an XML document whose root is a FictionBook. One without a
// namespace still is one; one of another namespace is not.
func isFB2(head []byte) bool {
	b := bytes.TrimLeft(head[:min(len(head), 3+16)], "\xef\xbb\xbf\xff\xfe\x00\t\r\n ")
	if len(b) == 0 || b[0] != '<' {
		return false
	}
	d := newXML(bytes.TrimLeft(asciiXML(head), "\t\r\n "))
	d.Strict = false
	for {
		tok, err := d.Token()
		if err != nil {
			return false
		}
		if el, ok := tok.(xml.StartElement); ok {
			return el.Name.Local == "FictionBook" &&
				(el.Name.Space == "" || strings.HasPrefix(el.Name.Space, fb2Namespace))
		}
	}
}

// examineFB2 looks for the end of the root element at the end of the file.
func examineFB2(s *source, _ *Result) error {
	b, err := s.tail(4 << 10)
	if err != nil {
		return err
	}
	b = bytes.ReplaceAll(b, []byte{0}, nil) // UTF-16, or padding
	if i := bytes.LastIndex(b, []byte("</")); i >= 0 {
		name, _, closed := bytes.Cut(b[i+2:], []byte(">"))
		if name = bytes.TrimSpace(name); closed && bytes.HasSuffix(name, []byte("FictionBook")) {
			return nil
		}
	}
	return truncatedf("the FictionBook element is not closed at the end of the file")
}

func isDjVu(head []byte) bool {
	return hasAt(head, 0, "AT&TFORM") && (hasAt(head, 12, "DJVU") || hasAt(head, 12, "DJVM"))
}

func examineDjVu(s *source, _ *Result) error {
	h, err := s.read(12)
	if err != nil {
		return err
	}
	return s.skip(int64(be.Uint32(h[8:])))
}

// examineLIT goes through the header pieces: the first gives the length of
// the file, the second is the directory.
func examineLIT(s *source, r *Result) error {
	h, err := s.read(40)
	if err != nil {
		return err
	}
	header, pieces := int64(le.Uint32(h[12:])), le.Uint32(h[16:])
	if header < 40 || pieces < 2 || pieces > 64 {
		return corruptf("a LIT header of %d bytes and %d pieces", header, pieces)
	}
	if err := s.skipTo(header); err != nil {
		return err
	}
	b, err := s.read(16 * int(pieces))
	if err != nil {
		return err
	}
	var end uint64
	for i := range int(pieces) {
		at, size := le.Uint64(b[16*i:]), le.Uint64(b[16*i+8:])
		end = max(end, uint64(offset(at))+uint64(offset(size)))
		if i > 1 {
			continue
		}
		if err := s.skipTo(offset(at)); err != nil {
			return err
		}
		p, err := s.peek(int(min(size, bufSize)))
		if err != nil {
			return err
		}
		if i == 0 && len(p) >= 16 && le.Uint32(p) == 0x1fe {
			end = max(end, le.Uint64(p[8:]))
		}
		if i == 1 && bytes.Contains(p, []byte("/DRMStorage/Licenses/EUL")) {
			r.signal(Encrypted, "owner-exclusive DRM: the LIT holds a use licence")
		}
	}
	if err := s.skipTo(max(offset(end), s.off)); err != nil {
		if isEnd(err) {
			return truncatedf("the LIT says it is %d bytes long, more than are there", end)
		}
		return err
	}
	return nil
}
