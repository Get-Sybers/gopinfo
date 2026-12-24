package fileformat

import (
	"bytes"
	"io"
	"strconv"
)

const (
	pdfHeaderIn = 1024      // the header and the %%EOF may be this far in
	pdfDictMax  = 32 << 10  // of a trailer dictionary, on either side of what marks it
	pdfZone     = 192 << 10 // searched at a time
	pdfWork     = 64 << 20  // of dictionaries looked into, all together
	pdfEach     = 1 << 10   // that work for a dictionary, beside its bytes
)

func isPDF(head []byte) bool {
	return pdfOrigin(head) >= 0
}

// pdfOrigin is where the header is, -1 when there is none. Readers allow
// something in front of it; there it needs its version too, to be more than
// the mention of one.
func pdfOrigin(head []byte) int {
	for i := index(head, "%PDF-", 0); i >= 0 && i < pdfHeaderIn; i = index(head, "%PDF-", i+1) {
		if i == 0 || len(head) > i+5 && head[i+5] >= '0' && head[i+5] <= '9' {
			return i
		}
	}
	return -1
}

// pdfScan reads a PDF front to back. Whether it is encrypted is in its last
// trailer, a dictionary behind `trailer` or that of a cross-reference stream.
// startxref at the end says which one that is, and a stream cannot go back to
// it, so every trailer is looked into on the way. The title and the author are
// in objects that trailer names, so those are gathered on the way too.
type pdfScan struct {
	r        *Result
	trailers map[int64]pdfTrailer // by the offset of the cross-reference section
	any      bool                 // one of them is encrypted
	last     pdfTrailer           // the last that names an /Info or a /Root
	xref     int64                // the last classic section begun
	obj      int64                // the last object begun, -1 once it is looked into
	work     int                  // what is left of pdfWork
	info     pdfInfo
}

// pdfTrailer is what a trailer says that is looked for.
type pdfTrailer struct {
	encrypted  bool
	info, root pdfRef
}

func examinePDF(s *source, r *Result) error {
	p := &pdfScan{r: r, trailers: map[int64]pdfTrailer{}, obj: -1, work: pdfWork, info: newPDFInfo()}
	head, _ := s.peek(4 * pdfHeaderIn)
	origin := int64(pdfOrigin(head))
	length := linearisedLength(head)

	buf := make([]byte, 0, 2*pdfDictMax+pdfZone)
	done, start := 0, int64(0) // buf[:done] is searched; buf[0] is at start
	for {
		n, err := io.ReadFull(s.br, buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		s.off += int64(n)
		p.info.feed(buf[len(buf)-n:])
		if err != nil && !isEnd(err) {
			p.search(buf, done, len(buf), start)
			p.signal(p.any)
			return err
		}
		if err != nil {
			break
		}
		to := len(buf) - pdfDictMax
		p.search(buf, done, to, start)
		cut := to - pdfDictMax
		buf = buf[:copy(buf, buf[cut:])]
		done, start = pdfDictMax, start+int64(cut)
	}
	p.search(buf, done, len(buf), start)

	last := bytes.TrimRight(buf, "\x00\t\n\f\r ")
	last = last[max(0, len(last)-pdfHeaderIn):]
	at, hasXref := lastStartxref(buf)
	trailer := p.last
	trailer.encrypted = p.any
	for _, off := range []int64{at, at + origin} {
		if t, ok := p.trailers[off]; hasXref && ok {
			trailer = t
			break
		}
	}
	p.signal(trailer.encrypted)
	if !trailer.encrypted { // or its strings are too
		r.Document = p.info.document(trailer)
	}
	switch {
	case length > s.off:
		return truncatedf("the PDF says it is %d bytes long, and %d are there", length, s.off)
	case !bytes.Contains(last, []byte("%%EOF")):
		return truncatedf("the PDF does not end in %%%%EOF")
	case hasXref && at > s.off:
		return truncatedf("the PDF's cross-reference table is at byte %d, past the end of the file", at)
	}
	return nil
}

func (p *pdfScan) signal(encrypted bool) {
	if encrypted {
		p.r.signal(Encrypted, "the PDF's trailer references /Encrypt")
	}
}

// search looks into the trailers and objects that start in b[from:to].
func (p *pdfScan) search(b []byte, from, to int, start int64) {
	tokens := [...]string{"xref", "trailer", "/XRef", "obj", "endstream"}
	var next [len(tokens)]int
	for k, tok := range tokens {
		next[k] = index(b, tok, from)
	}
	for {
		k := -1
		for j, i := range next {
			if i >= 0 && i < to && (k < 0 || i < next[k]) {
				k = j
			}
		}
		if k < 0 {
			return
		}
		i := next[k]
		end := i + len(tokens[k])
		next[k] = index(b, tokens[k], end)
		switch k {
		case 0:
			if i == 0 || isPDFDelimiter(b[i-1]) {
				p.xref = start + int64(i)
			}
		case 1:
			if t, _, ok := p.look(b, end); ok {
				p.found(p.xref, t)
			}
		case 2:
			obj := int(p.obj - start)
			if end < len(b) && !isPDFDelimiter(b[end]) || p.obj < start || i-obj > pdfDictMax {
				continue
			}
			p.obj = -1
			if t, isXref, _ := p.look(b, obj+len("obj")); isXref {
				p.found(start+int64(objectStart(b, obj)), t)
			}
		case 3:
			if i > 0 && isPDFSpace(b[i-1]) {
				p.obj = start + int64(i)
				p.info.object(b, i, start)
			}
		case 4:
			p.info.endStream(start + int64(i))
		}
	}
}

func (p *pdfScan) found(at int64, t pdfTrailer) {
	p.trailers[at] = t
	p.any = p.any || t.encrypted
	if t.info != (pdfRef{}) || t.root != (pdfRef{}) {
		p.last = t
	}
}

// look reads the dictionary behind b[i:]; not ok when there is none, or when
// a file made of them has used up what may be spent on it.
func (p *pdfScan) look(b []byte, i int) (t pdfTrailer, isXref, ok bool) {
	for i < len(b) && isPDFSpace(b[i]) {
		i++
	}
	if !hasAt(b, i, "<<") {
		return t, false, false
	}
	if p.work <= 0 {
		p.r.signal(Limit, "the PDF holds more trailers than are looked into")
		return t, false, false
	}
	t, isXref, n := readTrailer(b[i:min(len(b), i+2*pdfDictMax)])
	p.work -= n + pdfEach
	return t, isXref, true
}

func isPDFSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

func isPDFDelimiter(c byte) bool {
	switch c {
	case '(', ')', '<', '>', '[', ']', '{', '}', '/', '%':
		return true
	}
	return isPDFSpace(c)
}

// objectStart goes back over the "12 0 " in front of an obj.
func objectStart(b []byte, i int) int {
	for range 2 {
		for i > 0 && isPDFSpace(b[i-1]) {
			i--
		}
		for i > 0 && b[i-1] >= '0' && b[i-1] <= '9' {
			i--
		}
	}
	return i
}

// readTrailer reads what is looked for in a trailer from the dictionary b
// starts with, and how many bytes that took.
func readTrailer(b []byte) (t pdfTrailer, isXref bool, n int) {
	n, _ = eachPDFEntry(b, func(key string, value []byte) {
		switch key {
		case "Encrypt":
			t.encrypted = t.encrypted || string(value) != "null"
		case "Type":
			isXref = isXref || isPDFName(value, "XRef")
		case "Info":
			t.info, _ = readPDFRef(value)
		case "Root":
			t.root, _ = readPDFRef(value)
		}
	})
	return t, isXref, n
}

// eachPDFEntry goes through the keys of the dictionary b starts with, not
// those of what is nested in it, and gives each with its value as written.
// It returns how many bytes that took and whether the dictionary ended; when
// not, the last value may be cut short.
func eachPDFEntry(b []byte, entry func(key string, value []byte)) (n int, closed bool) {
	for i := len("<<"); ; {
		i = skipPDFSpace(b, i)
		switch {
		case i >= len(b):
			return len(b), false
		case hasAt(b, i, ">>"):
			return i + len(">>"), true
		case b[i] != '/': // no key
			i = skipPDFValue(b, i)
			continue
		}
		var key string
		key, i = readPDFName(b, i+1)
		i = skipPDFSpace(b, i)
		if i < len(b) && !hasAt(b, i, ">>") {
			from := i
			i = skipPDFValue(b, i)
			entry(key, b[from:i])
		}
	}
}

// skipPDFSpace passes over white space and comments.
func skipPDFSpace(b []byte, i int) int {
	for ; i < len(b); i++ {
		if b[i] == '%' {
			for i < len(b) && b[i] != '\n' && b[i] != '\r' {
				i++
			}
		} else if !isPDFSpace(b[i]) {
			break
		}
	}
	return min(i, len(b))
}

// skipPDFValue passes over the value at b[i], all of a reference, an array or
// a dictionary. It always moves on.
func skipPDFValue(b []byte, i int) int {
	if _, n := readPDFRef(b[i:]); n > 0 {
		return i + n
	}
	for depth := 0; i < len(b); {
		switch c := b[i]; {
		case hasAt(b, i, "<<"):
			depth++
			i += 2
		case hasAt(b, i, ">>"):
			depth--
			i += 2
		case c == '[':
			depth++
			i++
		case c == ']':
			depth--
			i++
		case c == '(':
			i = skipPDFString(b, i)
		case c == '<':
			end := bytes.IndexByte(b[i:], '>')
			if end < 0 {
				return len(b)
			}
			i += end + 1
		default:
			i++
			for c != '>' && c != ')' && c != '{' && c != '}' && i < len(b) && !isPDFDelimiter(b[i]) {
				i++
			}
		}
		if depth <= 0 {
			return i
		}
		i = skipPDFSpace(b, i)
	}
	return len(b)
}

func isPDFName(value []byte, name string) bool {
	if len(value) == 0 || value[0] != '/' {
		return false
	}
	got, _ := readPDFName(value, 1)
	return got == name
}

// pdfRef names an indirect object. The zero value names none: object 0 is
// always free.
type pdfRef struct{ num, gen int64 }

// readPDFRef reads the "12 0 R" b starts with, and how many bytes it is long,
// 0 when there is none.
func readPDFRef(b []byte) (pdfRef, int) {
	var v [2]int64
	i := 0
	for k := range v {
		from := i
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
		n, err := strconv.ParseInt(string(b[from:min(i, from+20)]), 10, 64)
		if err != nil || i == len(b) || !isPDFSpace(b[i]) {
			return pdfRef{}, 0
		}
		v[k] = n
		i = skipPDFSpace(b, i)
	}
	if !hasAt(b, i, "R") || i+1 < len(b) && !isPDFDelimiter(b[i+1]) {
		return pdfRef{}, 0
	}
	return pdfRef{v[0], v[1]}, i + 1
}

// skipPDFString passes over the literal string at b[i].
func skipPDFString(b []byte, i int) int {
	for depth := 0; i < len(b); i++ {
		switch b[i] {
		case '\\':
			i++
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(b) // not closed
}

// readPDFName reads a name behind its slash, #xx escapes undone.
func readPDFName(b []byte, i int) (string, int) {
	end := i
	for end < len(b) && b[end] != '#' && !isPDFDelimiter(b[end]) {
		end++
	}
	if end == len(b) || b[end] != '#' {
		return string(b[i:end]), end
	}
	var name []byte
	for i < len(b) && !isPDFDelimiter(b[i]) {
		if b[i] == '#' && i+2 < len(b) {
			if v, err := strconv.ParseUint(string(b[i+1:i+3]), 16, 8); err == nil {
				name = append(name, byte(v))
				i += 3
				continue
			}
		}
		name = append(name, b[i])
		i++
	}
	return string(name), i
}

func lastStartxref(b []byte) (int64, bool) {
	i := bytes.LastIndex(b, []byte("startxref"))
	if i < 0 {
		return 0, false
	}
	return readPDFInt(b, i+len("startxref"))
}

func readPDFInt(b []byte, i int) (int64, bool) {
	for i < len(b) && isPDFSpace(b[i]) {
		i++
	}
	from := i
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		i++
	}
	v, err := strconv.ParseInt(string(b[from:i]), 10, 64)
	return v, err == nil
}

// linearisedLength is the length a PDF made for the web gives itself, in its
// first object; 0 when it does not. An update makes the file longer.
func linearisedLength(head []byte) int64 {
	i := index(head, "/Linearized", 0)
	if i < 0 {
		return 0
	}
	open := bytes.LastIndex(head[:i], []byte("<<"))
	end := index(head, ">>", i)
	if open < 0 || end < 0 {
		return 0
	}
	dict := head[open:end]
	for j := index(dict, "/L", 0); j >= 0; j = index(dict, "/L", j+2) {
		if j+2 < len(dict) && isPDFSpace(dict[j+2]) {
			v, _ := readPDFInt(dict, j+2)
			return v
		}
	}
	return 0
}
