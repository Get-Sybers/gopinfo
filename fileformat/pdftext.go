package fileformat

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// pdfLangMax is the longest language code looked for between two escape
// characters: BCP 47's own bound for what everyone has to take.
const pdfLangMax = 35

// decodePDFText reads a text string as it is written in a PDF, between its
// parentheses or as hexadecimal digits. Not ok is one that is no string or
// whose bytes are no text in the encoding they claim. Control characters are
// taken out, so what is ok may be empty.
func decodePDFText(raw []byte) (string, bool) {
	b, ok := unquotePDFString(raw)
	if !ok {
		return "", false
	}
	var s string
	switch {
	case hasAt(b, 0, "\xfe\xff"), hasAt(b, 0, "\xff\xfe"): // the second is no PDF, but written and accepted
		s, ok = decodeUTF16(b[2:], b[0] == 0xfe)
		s = dropLanguages(s)
	case hasAt(b, 0, "\xef\xbb\xbf"):
		s, ok = string(b[3:]), utf8.Valid(b)
		s = dropLanguages(s)
	default:
		s, ok = decodePDFDoc(b)
	}
	if !ok {
		return "", false
	}
	return cleanText(s), true
}

// unquotePDFString undoes how a string is written: the escapes of a literal
// one, the digits of a hexadecimal one. A line end inside a literal string
// stays as it is, where the specification makes each a line feed: it may be
// half of a UTF-16 unit, and cleanText does not tell them apart.
func unquotePDFString(raw []byte) ([]byte, bool) {
	if len(raw) < 2 {
		return nil, false
	}
	in, last := raw[1:len(raw)-1], raw[len(raw)-1]
	switch {
	case raw[0] == '<' && last == '>':
		return unhexPDF(in)
	case raw[0] == '(' && skipPDFString(raw, 0) == len(raw) && last == ')':
	default:
		return nil, false
	}
	out := make([]byte, 0, len(in))
	for i := 0; i < len(in); i++ {
		if in[i] != '\\' {
			out = append(out, in[i])
			continue
		}
		if i++; i == len(in) { // it escapes the last parenthesis: not closed
			return nil, false
		}
		switch c := in[i]; c {
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case '\n':
		case '\r':
			if hasAt(in, i+1, "\n") {
				i++
			}
		case '0', '1', '2', '3', '4', '5', '6', '7':
			v := c - '0'
			for n := 1; n < 3 && i+1 < len(in) && in[i+1] >= '0' && in[i+1] <= '7'; n++ {
				i++
				v = v<<3 | (in[i] - '0') // what does not fit is ignored
			}
			out = append(out, v)
		default: // ( ) \ and any other, whose backslash is ignored
			out = append(out, c)
		}
	}
	return out, true
}

func unhexPDF(in []byte) ([]byte, bool) {
	out := make([]byte, 0, len(in)/2+1)
	half := false
	for _, c := range in {
		switch {
		case isPDFSpace(c):
			continue
		case c >= '0' && c <= '9':
			c -= '0'
		case c >= 'a' && c <= 'f':
			c -= 'a' - 10
		case c >= 'A' && c <= 'F':
			c -= 'A' - 10
		default:
			return nil, false
		}
		if half {
			out[len(out)-1] |= c
		} else {
			out = append(out, c<<4)
		}
		half = !half
	}
	return out, true
}

// decodeUTF16 decodes whole units and paired surrogates only.
func decodeUTF16(b []byte, bigEndian bool) (string, bool) {
	if len(b)%2 != 0 {
		return "", false
	}
	var out strings.Builder
	unit := func(i int) rune {
		if bigEndian {
			return rune(be.Uint16(b[i:]))
		}
		return rune(le.Uint16(b[i:]))
	}
	for i := 0; i < len(b); i += 2 {
		r := unit(i)
		if utf16.IsSurrogate(r) {
			if i += 2; i == len(b) {
				return "", false
			}
			if r = utf16.DecodeRune(r, unit(i)); r == unicode.ReplacementChar {
				return "", false
			}
		}
		out.WriteRune(r)
	}
	return out.String(), true
}

// PDFDocEncoding where it is not Latin-1 (ISO 32000-1, D.2).
var (
	pdfDoc18 = []rune("\u02d8\u02c7\u02c6\u02d9\u02dd\u02db\u02da\u02dc")
	pdfDoc80 = []rune("\u2022\u2020\u2021\u2026\u2014\u2013\u0192\u2044\u2039\u203a\u2212\u2030\u201e\u201c\u201d\u2018" +
		"\u2019\u201a\u2122\ufb01\ufb02\u0141\u0152\u0160\u0178\u017d\u0131\u0142\u0153\u0161\u017e")
)

// decodePDFDoc decodes PDFDocEncoding. A byte it does not define makes the
// string something else, but for the NULs some writers end theirs with.
func decodePDFDoc(b []byte) (string, bool) {
	var out strings.Builder
	for _, c := range bytes.TrimRight(b, "\x00") {
		switch {
		case c >= 0x18 && c < 0x20:
			out.WriteRune(pdfDoc18[c-0x18])
		case c >= 0x80 && c < 0x9f:
			out.WriteRune(pdfDoc80[c-0x80])
		case c == 0xa0:
			out.WriteRune('\u20ac')
		case c < 0x18 && c != '\t' && c != '\n' && c != '\r', c == 0x7f, c == 0x9f, c == 0xad:
			return "", false
		default:
			out.WriteRune(rune(c))
		}
	}
	return out.String(), true
}

// dropLanguages takes out the language escapes: a code between two U+001B.
func dropLanguages(s string) string {
	var out strings.Builder
	for {
		before, rest, found := strings.Cut(s, "\x1b")
		out.WriteString(before)
		if !found {
			return out.String()
		}
		s = rest
		if n := strings.IndexByte(rest[:min(len(rest), pdfLangMax+1)], 0x1b); n >= 0 && isLanguage(rest[:n]) {
			s = rest[n+1:]
		}
	}
}

func isLanguage(code string) bool {
	for _, c := range []byte(code) {
		if (c|0x20 < 'a' || c|0x20 > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return code != ""
}

// cleanText makes a space of each run of line ends and tabs, takes out every
// other control character and trims the ends.
func cleanText(s string) string {
	var out strings.Builder
	gap := false
	for _, r := range s {
		switch {
		case r >= '\t' && r <= '\r', r == '\u0085', r == '\u2028', r == '\u2029':
			gap = true
			continue
		case unicode.IsControl(r):
			continue
		case gap:
			out.WriteByte(' ')
			gap = false
		}
		out.WriteRune(r)
	}
	return strings.TrimSpace(out.String())
}
