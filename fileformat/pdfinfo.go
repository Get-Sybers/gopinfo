package fileformat

import (
	"bytes"
	"compress/zlib"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"strings"
)

const (
	pdfStreamMax  = 1 << 20   // of an object or metadata stream as it is stored
	pdfInflateMax = 8 << 20   // of one unpacked
	pdfInflateAll = 256 << 20 // of all of them
	pdfKeep       = 1 << 20   // of objects held until the trailer is known
	pdfSlack      = 32        // a /Length too long by no more than this ends its stream still
)

// pdfInfo gathers the objects a PDF's title and author can be in, on one pass
// from front to back. Which of them count is in the trailer at the end, so
// each is held by its number. An update appends the objects it replaces, so
// the last of a number is the document's.
//
// What is inside a stream is no object of this file: it may be a whole PDF,
// attached.
type pdfInfo struct {
	objects  map[pdfRef]pdfObject
	kept     int  // of pdfKeep
	inflated int  // of pdfInflateAll
	work     int  // what is left for dictionaries that do not end
	unread   bool // something that may hold any object was not read

	past     int64 // the end of the last object looked into
	inStream bool
	ends     int64 // an endstream before this is content

	// the stream being collected, when data is not nil
	ref  pdfRef
	dict pdfDict
	from int64
	data []byte
}

// pdfObject is what is held of an object: an information dictionary, a
// catalog, a string, or what a metadata stream says.
type pdfObject struct {
	title, author []byte // as written
	text          []byte // a string, as written
	metadata      pdfRef
	xmp           Document
	partial       bool // there may be more than this
}

func (o *pdfObject) size() int {
	return 256 + len(o.title) + len(o.author) + len(o.text) + len(o.xmp.Title) + len(o.xmp.Author)
}

// pdfDict is what a dictionary says of the stream behind it.
type pdfDict struct {
	objects, metadata bool // its /Type
	length            int64
	n, first          int64
	flate, unknown    bool // its filters
}

func newPDFInfo() pdfInfo {
	return pdfInfo{objects: map[pdfRef]pdfObject{}, work: pdfWork}
}

// object looks into the object whose "obj" is at b[i].
func (p *pdfInfo) object(b []byte, i int, start int64) {
	at := start + int64(i)
	body := i + len("obj")
	if p.inStream || at < p.past || body < len(b) && !isPDFDelimiter(b[body]) {
		return
	}
	num := objectStart(b, i)
	ref := pdfRef{}
	var ok bool
	if ref.num, ok = readPDFInt(b, num); !ok {
		return
	}
	for num < i && !isPDFSpace(b[num]) {
		num++
	}
	if ref.gen, ok = readPDFInt(b, num); !ok {
		return
	}
	if p.work <= 0 {
		p.unread = true
		return
	}
	body = skipPDFSpace(b, body)
	dict, n, closed := p.hold(ref, b[body:min(len(b), body+2*pdfDictMax)])
	if !closed { // the next may be inside this one and read the same bytes
		p.work -= n + pdfEach
		return
	}
	end := body + n
	p.past = start + int64(end)
	if dict == nil {
		return
	}
	for end < len(b) && isPDFSpace(b[end]) { // no comment, which could hold objects to come back to
		end++
	}
	if !hasAt(b, end, "stream") {
		return
	}
	end += len("stream")
	if hasAt(b, end, "\r\n") {
		end++
	}
	end = min(end+1, len(b))
	p.inStream, p.ends = true, 0
	if !dict.objects && !dict.metadata {
		p.ends = start + int64(end) + dict.length - pdfSlack
		return
	}
	p.ref, p.dict, p.from = ref, *dict, start+int64(end)
	stop := index(b, "endstream", end)
	if stop >= 0 {
		p.stream(b[end:stop])
		return
	}
	p.data = append(make([]byte, 0, len(b)-end), b[end:]...)
}

// feed takes the bytes read next, for a stream that goes on in them.
func (p *pdfInfo) feed(b []byte) {
	if p.data != nil && len(p.data) <= pdfStreamMax {
		p.data = append(p.data, b...)
	}
}

// endStream is told of an "endstream".
func (p *pdfInfo) endStream(at int64) {
	if !p.inStream || at < p.ends {
		return
	}
	p.inStream = false
	if data := p.data; data != nil {
		p.data = nil
		p.stream(data[:min(max(0, at-p.from), int64(len(data)))])
	}
}

// hold keeps the object b starts with if it is one to keep. It returns what a
// dictionary says of a stream, nil for any other object, how long the object
// is and whether it ended; only of dictionaries and strings.
func (p *pdfInfo) hold(ref pdfRef, b []byte) (dict *pdfDict, n int, closed bool) {
	var o pdfObject
	keep := false
	switch {
	case hasAt(b, 0, "<<"):
		dict = &pdfDict{}
		var info, catalog, inTree bool
		n, closed = eachPDFEntry(b, func(key string, value []byte) {
			switch key {
			case "Title":
				o.title, info = value, true
			case "Author":
				o.author, info = value, true
			case "Subject", "Creator", "Producer", "CreationDate", "ModDate":
				info = true
			case "Parent": // a bookmark has a title too, and there are many
				inTree = true
			case "Metadata":
				o.metadata, _ = readPDFRef(value)
			case "Type":
				catalog = isPDFName(value, "Catalog")
				dict.objects = isPDFName(value, "ObjStm")
				dict.metadata = isPDFName(value, "Metadata")
			case "Length":
				if _, n := readPDFRef(value); n == 0 {
					dict.length, _ = readPDFInt(value, 0)
				}
			case "N":
				dict.n, _ = readPDFInt(value, 0)
			case "First":
				dict.first, _ = readPDFInt(value, 0)
			case "Filter":
				dict.filter(value)
			case "DecodeParms":
				dict.unknown = dict.unknown || pdfPredictor.Match(value)
			}
		})
		keep = catalog || info && !inTree
		o.partial = !closed
	case hasAt(b, 0, "("), hasAt(b, 0, "<"):
		n = skipPDFValue(b, 0)
		closed = b[n-1] == ')' || b[n-1] == '>'
		o.text, keep = b[:n], true
	default:
		closed = true
	}
	p.put(ref, o, keep)
	return dict, n, closed
}

func (p *pdfInfo) put(ref pdfRef, o pdfObject, keep bool) {
	if old, ok := p.objects[ref]; ok {
		p.kept -= old.size()
		delete(p.objects, ref)
	}
	if !keep || ref.num <= 0 { // object 0 is always free
		return
	}
	if p.kept+o.size() > pdfKeep {
		p.unread = true
		return
	}
	p.kept += o.size()
	o.title, o.author, o.text = bytes.Clone(o.title), bytes.Clone(o.author), bytes.Clone(o.text)
	p.objects[ref] = o
}

// pdfPredictor is a predictor that does something: 1 is none.
var pdfPredictor = regexp.MustCompile(`/Predictor[\x00\t\n\f\r ]+(?:[2-9]|1[0-9])`)

// filter reads a /Filter: none and one /FlateDecode are known.
func (d *pdfDict) filter(value []byte) {
	names := 0
	for i := bytes.IndexByte(value, '/'); i >= 0 && i < len(value); i++ {
		if value[i] == '/' {
			names++
			d.flate = isPDFName(value[i:], "FlateDecode")
		}
	}
	_, ref := readPDFRef(value)
	d.unknown = d.unknown || names > 1 || names == 1 && !d.flate || ref > 0
}

// stream reads the object or metadata stream that p.dict tells of.
func (p *pdfInfo) stream(data []byte) {
	whole := !p.dict.unknown && len(data) <= pdfStreamMax
	if whole && p.dict.flate {
		data, whole = p.inflate(data)
	}
	switch {
	case p.dict.metadata:
		o := pdfObject{partial: !whole}
		if whole {
			o.xmp, whole = readXMP(data)
			o.partial = !whole
		}
		p.put(p.ref, o, true)
	case p.dict.unknown || !p.compressed(data) || !whole:
		p.unread = true
	}
}

func (p *pdfInfo) inflate(data []byte) ([]byte, bool) {
	limit := min(pdfInflateMax, pdfInflateAll-p.inflated)
	z, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil || limit <= 0 {
		return nil, false
	}
	out, err := io.ReadAll(io.LimitReader(z, int64(limit)+1))
	p.inflated += len(out)
	return out, err == nil && len(out) <= limit
}

// compressed looks into the objects of an object stream: pairs of a number
// and an offset, then the objects from /First on. Not ok when some of them
// are not where that says.
func (p *pdfInfo) compressed(data []byte) bool {
	if p.dict.first < 0 || p.dict.first > int64(len(data)) {
		return false
	}
	head, body := data[:p.dict.first], data[p.dict.first:]
	past := 0
	for range p.dict.n {
		var pair [2]int64
		for k := range pair {
			head = head[skipPDFSpace(head, 0):]
			v, ok := readPDFInt(head, 0)
			if !ok {
				return false
			}
			pair[k] = v
			for len(head) > 0 && !isPDFDelimiter(head[0]) {
				head = head[1:]
			}
		}
		if pair[1] < int64(past) || pair[1] > int64(len(body)) { // they do not overlap
			return false
		}
		at := skipPDFSpace(body, int(pair[1]))
		_, n, closed := p.hold(pdfRef{num: pair[0]}, body[at:])
		if !closed {
			return false
		}
		past = at + n
	}
	return true
}

// document is the title and the author of the document whose trailer is t.
// The information dictionary goes first and the XMP metadata fills in, which
// a PDF 2.0 may have alone.
func (p *pdfInfo) document(t pdfTrailer) Document {
	var d Document
	lost := func() {
		d.TitleUnreadable = d.TitleUnreadable || d.Title == ""
		d.AuthorUnreadable = d.AuthorUnreadable || d.Author == ""
	}
	info, ok := p.objects[t.info]
	d.Title, d.TitleUnreadable = p.text(info.title)
	d.Author, d.AuthorUnreadable = p.text(info.author)
	if info.partial || !ok && p.unread && t.info != (pdfRef{}) {
		lost()
	}
	if d.Title != "" && d.Author != "" {
		return d
	}

	catalog, ok := p.objects[t.root]
	metadata, found := p.objects[catalog.metadata]
	if d.Title == "" && metadata.xmp.Title != "" {
		d.Title, d.TitleUnreadable = metadata.xmp.Title, false
	}
	if d.Author == "" && metadata.xmp.Author != "" {
		d.Author, d.AuthorUnreadable = metadata.xmp.Author, false
	}
	if catalog.partial || metadata.partial ||
		p.unread && (!ok && t.root != (pdfRef{}) || !found && catalog.metadata != (pdfRef{})) {
		lost()
	}
	return d
}

// text reads a value that should be a text string or a reference to one.
func (p *pdfInfo) text(value []byte) (s string, unreadable bool) {
	if ref, n := readPDFRef(value); n > 0 {
		o, ok := p.objects[ref]
		if !ok { // a reference to nothing is null
			return "", p.unread
		}
		value = o.text
	} else if value == nil || string(value) == "null" {
		return "", false
	}
	s, ok := decodePDFText(value)
	return s, !ok
}

const (
	nsRDF = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	nsDC  = "http://purl.org/dc/elements/1.1/"
	nsXML = "http://www.w3.org/XML/1998/namespace"
)

// readXMP reads dc:title, in its default language, and the names of
// dc:creator from an XMP packet. Not ok when it is no sound XML; what was
// found before that comes with it.
func readXMP(b []byte) (d Document, ok bool) {
	var (
		dec      = newXML(bytes.TrimPrefix(b, []byte("\ufeff")))
		path     []xml.Name
		text     strings.Builder
		isMain   bool // the x-default of the alternatives
		creators []string
	)
	// property is the dc: element the path is in: of a description of the
	// document, not of one nested in it, which is about something else
	property := func() string {
		for i, name := range path {
			if name == (xml.Name{Space: nsRDF, Local: "RDF"}) {
				if len(path) > i+2 && path[i+1] == (xml.Name{Space: nsRDF, Local: "Description"}) && path[i+2].Space == nsDC {
					return path[i+2].Local
				}
				break
			}
		}
		return ""
	}
	for {
		tok, err := dec.Token()
		if err != nil {
			d.Author = strings.Join(creators, "; ")
			return d, errors.Is(err, io.EOF) && len(path) == 0
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			path = append(path, tok.Name)
			text.Reset()
			isMain = false
			for _, a := range tok.Attr {
				isMain = isMain || (a.Name.Space == nsXML || a.Name.Space == "xml") && a.Name.Local == "lang" && a.Value == "x-default"
			}
		case xml.CharData:
			text.Write(tok)
		case xml.EndElement:
			if s := cleanText(text.String()); s != "" {
				switch property() {
				case "title":
					if d.Title == "" || isMain {
						d.Title = s
					}
				case "creator":
					creators = append(creators, s)
				}
			}
			text.Reset()
			path = path[:len(path)-1]
		}
	}
}
