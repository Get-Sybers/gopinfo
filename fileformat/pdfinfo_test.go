package fileformat

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"
)

func utf16Text(s string) string {
	b := []byte("\xfe\xff")
	for _, u := range utf16.Encode([]rune(s)) {
		b = be.AppendUint16(b, u)
	}
	return string(b)
}

func TestDecodePDFText(t *testing.T) {
	const unreadable = "\x00"
	for _, c := range []struct{ name, raw, want string }{
		{"UTF-16", "(" + utf16Text("William Shakespeare") + ")", "William Shakespeare"},
		{"UTF-16 in hex", fmt.Sprintf("<%x>", utf16Text("dc91228e-8c26-4fcb-819a-12b899602dfa")), "dc91228e-8c26-4fcb-819a-12b899602dfa"},
		{"UTF-16 with escaped bytes", "(\xfe\xff\\050\x00\x01\\)\x01\\\\\\000A)", "\u2800\u0129\u015cA"},
		{"UTF-16 with a bare CR in a unit", "(\xfe\xff\x01\x0d)", "\u010d"},
		{"UTF-16 with surrogates", "(\xfe\xff\xd8\x3d\xdc\xd6)", "\U0001f4d6"},
		{"UTF-16LE", "(\xff\xfeW\x00i\x00)", "Wi"},
		{"UTF-16 with languages", "(" + utf16Text("\x1ben\x1bA \x1bfr-FR\x1bb") + ")", "A b"},
		{"UTF-16 with a lone escape", "(" + utf16Text("A\x1b title\x1b") + ")", "A title"},
		{"UTF-16 with control characters", "(" + utf16Text("\x00A\r\n\tti\x07tle\x00") + ")", "A title"},
		{"UTF-16 of nothing", "(\xfe\xff)", ""},
		{"UTF-16 cut in a unit", "(\xfe\xff\x00A\x00)", unreadable},
		{"UTF-16 with half a pair", "(\xfe\xff\xd8\x3d\x00A)", unreadable},
		{"UTF-16 ending in half a pair", "(\xfe\xff\xd8\x3d)", unreadable},
		{"UTF-16 with a pair reversed", "(\xfe\xff\xdc\xd6\xd8\x3d)", unreadable},
		{"UTF-8", "(\xef\xbb\xbfZo\xc3\xab \x1ben\x1bB)", "Zoë B"},
		{"UTF-8, not valid", "(\xef\xbb\xbfZo\xeb)", unreadable},
		{"PDFDocEncoding", "(\x18\x1f \x80\x84\x8d\x9e \xa0\xa1\xeb\xff)", "\u02d8\u02dc \u2022\u2014\u201c\u017e \u20ac\u00a1\u00eb\u00ff"},
		{"PDFDocEncoding, ended by NULs", "(Title\\000\x00)", "Title"},
		{"PDFDocEncoding, a byte it lacks", "(a\x9fb)", unreadable},
		{"PDFDocEncoding, a control character", "(a\x01b)", unreadable},
		{"escapes", `(a\(b\)c\\d\101\1012\53\x (e (f)))`, `a(b)c\dAA2+x (e (f))`},
		{"escaped white space", `( a\n\r\tb )`, "a b"},
		{"joined lines", "(a\\\nb\\\r\nc\\\rd)", "abcd"},
		{"hex, an odd digit and white space", "<41 4\n2 5>", "ABP"},
		{"hex, not", "<4x>", unreadable},
		{"empty", "()", ""},
		{"not closed", "(abc", unreadable},
		{"its end escaped", `(abc\)`, unreadable},
		{"a name", "/Title", unreadable},
		{"nothing", "", unreadable},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := decodePDFText([]byte(c.raw))
			if !ok {
				got += unreadable
			}
			if got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func deflate(s string) string {
	var b bytes.Buffer
	z := zlib.NewWriter(&b)
	z.Write([]byte(s))
	z.Close()
	return b.String()
}

func pdfStream(num int, keys, data string) string {
	return fmt.Sprintf("%d 0 obj\n<<%s/Length %d>>\nstream\n%s\nendstream\nendobj\n", num, keys, len(data), data)
}

// objStm packs an object by its number.
func objStm(num, object int, body, filter string, pack func(string) string) string {
	head := fmt.Sprintf("99 0 %d 3 ", object)
	return pdfStream(num, fmt.Sprintf("/Type/ObjStm/N 2/First %d%s", len(head), filter), pack(head+"42 "+body))
}

func xmp(description string) string {
	return "<?xpacket begin=\"\ufeff\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n" +
		`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description xmlns:dc="` + nsDC + `">` +
		description + "</rdf:Description></rdf:RDF></x:xmpmeta>\n<?xpacket end=\"w\"?>"
}

func TestPDFDocument(t *testing.T) {
	const (
		info    = "1 0 obj\n<</Title(A title)/Author(An author)>>\nendobj\n"
		catalog = "2 0 obj\n<</Type/Catalog/Metadata 3 0 R>>\nendobj\n"
		keys    = "/Info 1 0 R/Root 2 0 R"
		xml     = "/Type/Metadata/Subtype/XML"
		title   = `<dc:title><rdf:Alt><rdf:li xml:lang="de">Ein Titel</rdf:li><rdf:li xml:lang="x-default">XMP &amp; title</rdf:li></rdf:Alt></dc:title>`
		creator = "<dc:creator><rdf:Seq><rdf:li>One</rdf:li><rdf:li>Two</rdf:li></rdf:Seq></dc:creator>"
		flate   = "/Filter/FlateDecode"
	)
	var (
		both   = Document{Title: "A title", Author: "An author"}
		fromX  = Document{Title: "XMP & title", Author: "One; Two"}
		lost   = Document{TitleUnreadable: true, AuthorUnreadable: true}
		as     = func(s string) string { return s }
		packed = "<</Title(A title)/Author(An author)>>"
		other  = "1 0 obj\n<</Title(Another)/Author(Else)>>\nendobj\n"
		noise  = strings.Repeat("0123456789abcde\n", pdfZone/16)
	)
	for _, c := range []struct {
		name, data string
		want       Document
	}{
		{"information", pdfOf(info, keys), both},
		{"none named", pdfOf(info, "/Root 2 0 R"), Document{}},
		{"named and not there", pdfOf(catalog, keys), Document{}},
		{"neither in it", pdfOf("1 0 obj<</Producer(x)>>endobj", keys), Document{}},
		{"empty and null", pdfOf("1 0 obj<</Title()/Author null>>endobj", keys), Document{}},
		{"references", pdfOf("5 0 obj(An author)endobj\n1 0 obj<</Title 4 0 R/Author 5 0 R>>endobj\n4 0 obj\n<412074 69746c65>\nendobj", keys), both},
		{"a reference to nothing", pdfOf("1 0 obj<</Title 4 0 R/Author(An author)>>endobj", keys), Document{Author: "An author"}},
		{"unreadable", pdfOf("1 0 obj<</Title(\xfe\xff\x00)/Author(An author)>>endobj", keys), Document{Author: "An author", TitleUnreadable: true}},
		{"no string", pdfOf("1 0 obj<</Title/A/Author[(x)]>>endobj", keys), lost},
		{"nested keys", pdfOf("1 0 obj<</X<</Title(no)>>/Y[<</Author(no)>>]/Title(A title)/Author(An author)>>endobj", keys), both},
		{"another generation", pdfOf("1 1 obj<</Title(no)>>endobj\n"+info, keys), both},
		{"far apart", pdfOf(info+noise+noise+noise, keys), both},
		{"a bookmark beside it", pdfOf(info+"7 0 obj<</Title(Chapter 1)/Parent 6 0 R>>endobj", keys), both},
		{"encrypted", pdfOf(info, keys+"/Encrypt 9 0 R"), Document{}},

		{"updated", pdfOf(other+info, keys), both},
		{"updated by another object", pdfOf(info+"7 0 obj<</Title(New)>>endobj", keys) +
			"trailer\n<</Info 7 0 R>>\nstartxref\n0\n%%EOF\n", Document{Title: "New"}},
		{"updated to nothing", pdfOf(info+"1 0 obj<<>>endobj", keys), Document{}},

		{"compressed", pdfOf(objStm(5, 1, packed, flate, deflate), keys), both},
		{"compressed, filters listed", pdfOf(objStm(5, 1, packed, "/Filter[/FlateDecode]/DecodeParms[<</Predictor 1>>]", deflate), keys), both},
		{"in an object stream not compressed", pdfOf(objStm(5, 1, packed, "", as), keys), both},
		{"compressed, updated", pdfOf(other+objStm(5, 1, packed, flate, deflate), keys), both},
		{"compressed, updated in the clear", pdfOf(objStm(5, 1, "<</Title(no)>>", flate, deflate)+info, keys), both},
		{"across a window", pdfOf((noise + noise)[:pdfZone+pdfDictMax-1000]+"\n"+objStm(5, 1, packed+strings.Repeat(" ", 500_000), "", as), keys), both},
		{"in a filter not known", pdfOf(objStm(5, 1, packed, "/Filter/LZWDecode", as), keys), lost},
		{"in a damaged stream", pdfOf(objStm(5, 1, packed, flate, as), keys), lost},
		{"in a stream too long", pdfOf(objStm(5, 1, strings.Repeat(" ", pdfInflateMax)+packed, flate, deflate), keys), lost},
		{"beside a stream not known", pdfOf(info+catalog+objStm(5, 6, "null", "/Filter/LZWDecode", as), "/Info 1 0 R"), both},

		{"in a PDF attached", pdfOf(info+pdfStream(6, "", pdfOf(other+pdfStream(4, "", "x")+other, keys)), keys), both},
		{"in a PDF attached, its length elsewhere", pdfOf(info+"6 0 obj<</Length 7 0 R>>stream\n"+other+"endstream endobj", keys), both},
		{"behind a stream a little shorter than it says", pdfOf("6 0 obj<</Length 12>>stream\n0123456789\nendstream endobj\n"+info, keys), both},

		{"XMP", pdfOf(catalog+pdfStream(3, xml, xmp(title+creator)), "/Root 2 0 R"), fromX},
		{"XMP, compressed", pdfOf(pdfStream(3, xml+flate, deflate(xmp(title+creator)))+catalog, keys), fromX},
		{"XMP beside the information", pdfOf(info+catalog+pdfStream(3, xml, xmp(title+creator)), keys), both},
		{"XMP for what is missing", pdfOf("1 0 obj<</Title(A title)>>endobj\n"+catalog+pdfStream(3, xml, xmp(title+creator)), keys), Document{Title: "A title", Author: "One; Two"}},
		{"XMP for what is unreadable", pdfOf("1 0 obj<</Title(\xfe\xff\x00)/Author(An author)>>endobj\n"+catalog+pdfStream(3, xml, xmp(title)), keys), Document{Title: "XMP & title", Author: "An author"}},
		{"XMP of an image", pdfOf(catalog+pdfStream(4, xml, xmp(title+creator)), "/Root 2 0 R"), Document{}},
		{"XMP about an ingredient", pdfOf(catalog+pdfStream(3, xml, xmp(`<a:p xmlns:a="a"><rdf:Bag><rdf:li><rdf:Description>`+title+`</rdf:Description></rdf:li></rdf:Bag></a:p>`)), "/Root 2 0 R"), Document{}},
		{"XMP, damaged", pdfOf(catalog+pdfStream(3, xml, xmp(title+"<dc:creator>")), "/Root 2 0 R"), Document{Title: "XMP & title", AuthorUnreadable: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := identify(t, []byte(c.data), "book.pdf"); got.Document != c.want {
				t.Errorf("got %+v, want %+v", got.Document, c.want)
			}
		})
	}
}

// TestPDFDocumentOfTools reads what other software wrote.
func TestPDFDocumentOfTools(t *testing.T) {
	untitled := Document{Title: "untitled", Author: "anonymous"}
	for name, want := range map[string]Document{
		"plain.pdf":                 untitled,
		"linearised.pdf":            untitled,
		"xref-stream.pdf":           untitled, // in an object stream
		"titled.pdf":                {Title: "Повість (in two sentences) \U0001f4d6", Author: "Zoë Šašek–Łuk"},
		"encrypted.pdf":             {},
		"encrypted-xref-stream.pdf": {},
		"encrypted-linearised.pdf":  {},
		"book.epub":                 {},
	} {
		if got := identify(t, fixture(t, name), name).Document; got != want {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
}

// TestPDFDocumentBounds feeds what would take memory or time without end.
func TestPDFDocumentBounds(t *testing.T) {
	const keys = "/Info 1 0 R"
	info := "1 0 obj<</Title(A title)>>endobj\n"
	lost := Document{TitleUnreadable: true, AuthorUnreadable: true}
	var many strings.Builder
	for i := range 2 * pdfKeep / 256 {
		fmt.Fprintf(&many, "%d 0 obj(x)endobj\n", i+2)
	}
	for _, c := range []struct {
		name, data string
		want       Document
	}{
		{"more objects than are held", many.String() + info, lost},
		{"objects in a comment", strings.Repeat("7 0 obj<<>>%", 1<<20) + "\n" + info, Document{Title: "A title"}},
		{"dictionaries that do not end", strings.Repeat("7 0 obj<<(", 10*pdfWork/pdfDictMax) + info, lost},
	} {
		if got := identify(t, []byte(pdfOf(c.data, keys)), "").Document; got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
