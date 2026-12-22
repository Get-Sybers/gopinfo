package fileformat

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestMOBI(t *testing.T) {
	record0 := func(b []byte) int { return int(be.Uint32(b[78:])) }

	b := fixture(t, "old.mobi")
	b[record0(b)+13] = 2
	identify(t, b, "book.azw", "mobi", "encrypted")

	b = fixture(t, "book.azw3")
	b[record0(b)+13] = 1
	identify(t, b, "book.azw3", "kf8", "encrypted")

	// the same place holds a PalmDoc's reading position
	b = fixture(t, "palmdoc.prc")
	b[record0(b)+13] = 2
	identify(t, b, "", "palmdoc")

	b = fixture(t, "both.mobi") // no BOUNDARY where the header puts it
	identify(t, bytes.Replace(b, []byte("BOUNDARY"), []byte("boundary"), 1), "", "mobi")

	b = fixture(t, "old.mobi")
	copy(b[record0(b)+16:], "JUNK")
	identify(t, b, "", "mobi", "corrupt")

	b = fixture(t, "old.mobi")
	last := 78 + 8*(int(be.Uint16(b[76:]))-1)
	be.PutUint32(b[last:], uint32(len(b)+1))
	identify(t, b, "", "mobi", "truncated")
	be.PutUint32(b[last:], 80)
	identify(t, b, "", "mobi", "corrupt")

	b = fixture(t, "old.mobi")
	be.PutUint16(b[76:], 0)
	identify(t, b, "", "mobi", "corrupt")

	// one record alone, as long as the file
	b = append(make([]byte, 86), fixture(t, "old.mobi")[record0(fixture(t, "old.mobi")):][:300]...)
	copy(b[60:], "BOOKMOBI\x00\x00\x00\x00\x00\x00\x00\x00\x00\x01\x00\x00\x00\x56")
	identify(t, b, "", "mobi")
}

// pdfOf wraps objects and the keys of a trailer in a classic PDF.
func pdfOf(objects, trailer string) string {
	body := "%PDF-1.4\n" + objects + "\n"
	return body + fmt.Sprintf("xref\n0 1\n0000000000 65535 f \ntrailer\n<<%s>>\nstartxref\n%d\n%%%%EOF\n", trailer, len(body))
}

func TestPDF(t *testing.T) {
	const object = "1 0 obj\n<</Type/Catalog>>\nendobj"
	far := strings.Repeat("0123456789abcde\n", pdfZone/16)
	encrypted := pdfOf(object, "/Size 1/Encrypt 5 0 R/Root 1 0 R")
	plain := pdfOf(object, "/Size 1/Root 1 0 R")
	for _, c := range []struct {
		name, data string
		want       []string
	}{
		{"plain", plain, []string{"pdf"}},
		{"encrypted", encrypted, []string{"pdf", "encrypted"}},
		{"far in", pdfOf(object+far+far+far, "/Encrypt 5 0 R"), []string{"pdf", "encrypted"}},
		{"with an escape in the name", pdfOf(object, "/Size 1/#45ncrypt 5 0 R"), []string{"pdf", "encrypted"}},
		{"behind nested values", pdfOf(object, "/ID[<3e><3e>]/Info<</A(\\))/B<3e>>>/P (a(b)c) % >>\n/Encrypt<<>>"), []string{"pdf", "encrypted"}},
		{"null", pdfOf(object, "/Size 1/Encrypt null"), []string{"pdf"}},
		{"in a nested dictionary", pdfOf(object, "/Size 1/X<</Encrypt 5 0 R>>"), []string{"pdf"}},
		{"in a string", pdfOf(object, "/Size 1/X(/Encrypt 5 0 R)"), []string{"pdf"}},
		{"as a value", pdfOf(object, "/X/Encrypt/Size 1"), []string{"pdf"}},
		{"EncryptMetadata", pdfOf(object, "/EncryptMetadata false"), []string{"pdf"}},
		{"in the text", pdfOf(object+"\nstream\ntrailer /Encrypt\nendstream", "/Size 1"), []string{"pdf"}},
		{"in a PDF inside it", pdfOf(object+"\nstream\n"+encrypted+"\nendstream", "/Size 1"), []string{"pdf"}},
		{"around a plain PDF", pdfOf(object+"\nstream\n"+plain+"\nendstream", "/Encrypt 5 0 R"), []string{"pdf", "encrypted"}},
		{"behind junk", "junk\n" + encrypted, []string{"pdf", "encrypted"}},
		{"padded", plain + strings.Repeat("\x00", 5000), []string{"pdf"}},
		{"padded where it was cut", plain[:len(plain)-9] + strings.Repeat("\x00", 500_000), []string{"pdf", "truncated"}},
		{"cut behind an update", plain + "2 0 obj\n" + far, []string{"pdf", "truncated"}},
		{"table past the end", "%PDF-1.4\nstartxref\n99999\n%%EOF", []string{"pdf", "truncated"}},
		{"no table", "%PDF-1.4\n%%EOF", []string{"pdf"}},
	} {
		t.Run(c.name, func(t *testing.T) { identify(t, []byte(c.data), "book.pdf", c.want...) })
	}

	// linearised, and cut where the first page ends in an %%EOF of its own
	b := fixture(t, "linearised.pdf")
	first := bytes.Index(b, []byte("%%EOF")) + 5
	identify(t, b[:first], "", "pdf", "truncated")

	// a file made of nothing but trailers: bounded work, and it says so
	for _, unit := range []string{"trailer<<(", " obj<</Type/XRef ", "trailer<<>>"} {
		spam := "%PDF-1.4\n" + strings.Repeat(unit, pdfWork/pdfEach+1000) + "\n%%EOF"
		if got, err := Identify(strings.NewReader(spam), Options{}); err != nil || !got.Has(Limit) {
			t.Errorf("%s: got %+v, %v", unit, got, err)
		}
	}
}

func TestFB2(t *testing.T) {
	identify(t, []byte(fb2Text), "book.fb2", "fb2")
	identify(t, []byte("\ufeff\n"+fb2Text+"\n<!-- end -->\n"), "", "fb2")
	identify(t, []byte(strings.ReplaceAll(strings.ReplaceAll(fb2Text, "FictionBook", "f:FictionBook"), "xmlns=", "xmlns:f=")), "", "fb2")
	identify(t, []byte(strings.TrimSuffix(fb2Text, "FictionBook>")), "", "fb2", "truncated")

	for _, order := range []struct {
		bom string
		put func([]byte, uint16) []byte
	}{{"\xff\xfe", le.AppendUint16}, {"\xfe\xff", be.AppendUint16}} {
		b := []byte(order.bom)
		for _, u := range utf16.Encode([]rune(`<?xml version="1.0" encoding="UTF-16"?><FictionBook><p>Книга</p></FictionBook>`)) {
			b = order.put(b, u)
		}
		identify(t, b, "", "fb2")
		identify(t, b[:len(b)-20], "", "fb2", "truncated")
	}
}

func TestLIT(t *testing.T) {
	b := fixture(t, "book.lit")
	i := bytes.Index(b, []byte("/DRMStorage/ValidationStream"))
	if i < 0 {
		t.Fatal("no directory in the fixture")
	}
	copy(b[i:], "/DRMStorage/Licenses/EUL")
	identify(t, b, "", "lit", "encrypted")

	b = fixture(t, "book.lit")
	le.PutUint32(b[16:], 1000)
	identify(t, b, "", "lit", "corrupt")
}
