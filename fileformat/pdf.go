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
// it, so every trailer is looked into on the way.
type pdfScan struct {
	r        *Result
	encrypts map[int64]bool // by the offset of the cross-reference section
	any      bool
	xref     int64 // the last classic section begun
	obj      int64 // the last object begun, -1 once it is looked into
	work     int   // what is left of pdfWork
}

func examinePDF(s *source, r *Result) error {
	p := &pdfScan{r: r, encrypts: map[int64]bool{}, obj: -1, work: pdfWork}
	head, _ := s.peek(4 * pdfHeaderIn)
	origin := int64(pdfOrigin(head))
	length := linearisedLength(head)

	buf := make([]byte, 0, 2*pdfDictMax+pdfZone)
	done, start := 0, int64(0) // buf[:done] is searched; buf[0] is at start
	for {
		n, err := io.ReadFull(s.br, buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		s.off += int64(n)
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
	encrypted := p.any
	for _, off := range []int64{at, at + origin} {
		if v, ok := p.encrypts[off]; hasXref && ok {
			encrypted = v
			break
		}
	}
	p.signal(encrypted)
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

// search looks into the trailers that start in b[from:to].
func (p *pdfScan) search(b []byte, from, to int, start int64) {
	tokens := [...]string{"xref", "trailer", "/XRef", "obj"}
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
			if encrypted, _, ok := p.look(b, end); ok {
				p.found(p.xref, encrypted)
			}
		case 2:
			obj := int(p.obj - start)
			if end < len(b) && !isPDFDelimiter(b[end]) || p.obj < start || i-obj > pdfDictMax {
				continue
			}
			p.obj = -1
			if encrypted, isXref, _ := p.look(b, obj+len("obj")); isXref {
				p.found(start+int64(objectStart(b, obj)), encrypted)
			}
		case 3:
			if i > 0 && isPDFSpace(b[i-1]) {
				p.obj = start + int64(i)
			}
		}
	}
}

func (p *pdfScan) found(at int64, encrypted bool) {
	p.encrypts[at] = encrypted
	p.any = p.any || encrypted
}

// look reads the dictionary behind b[i:]; not ok when there is none, or when
// a file made of them has used up what may be spent on it.
func (p *pdfScan) look(b []byte, i int) (encrypted, isXref, ok bool) {
	for i < len(b) && isPDFSpace(b[i]) {
		i++
	}
	if !hasAt(b, i, "<<") {
		return false, false, false
	}
	if p.work <= 0 {
		p.r.signal(Limit, "the PDF holds more trailers than are looked into")
		return false, false, false
	}
	encrypted, isXref, n := readTrailer(b[i:min(len(b), i+2*pdfDictMax)])
	p.work -= n + pdfEach
	return encrypted, isXref, true
}

func isPDFSpace(c byte) bool {
	return c == ' ' || c == '\n' || c == '\r' || c == '\t' || c == '\f' || c == 0
}

func isPDFDelimiter(c byte) bool {
	return isPDFSpace(c) || bytes.IndexByte([]byte("()<>[]{}/%"), c) >= 0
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

// readTrailer goes through the keys of a dictionary, not those of what is
// nested in it: is there an /Encrypt, is it a cross-reference stream's, and
// how many bytes that took.
func readTrailer(b []byte) (encrypted, isXref bool, n int) {
	depth := 0
	key := "" // the key whose value is next
	value := func(v string) {
		encrypted = encrypted || key == "Encrypt" && v != "null"
		isXref = isXref || key == "Type" && v == "/XRef"
		key = ""
	}
	for i := 0; i < len(b); {
		switch c := b[i]; {
		case isPDFSpace(c):
			i++
		case c == '%':
			for i < len(b) && b[i] != '\n' && b[i] != '\r' {
				i++
			}
		case hasAt(b, i, "<<"), c == '[':
			if depth == 1 {
				value("")
			}
			depth++
			i++
			if c == '<' {
				i++
			}
		case hasAt(b, i, ">>"), c == ']':
			if depth--; depth <= 0 {
				return encrypted, isXref, i
			}
			i++
			if c == '>' {
				i++
			}
		case c == '(':
			if depth == 1 {
				value("")
			}
			i = skipPDFString(b, i)
		case c == '/':
			var name string
			name, i = readPDFName(b, i+1)
			switch {
			case depth != 1:
			case key == "":
				key = name
			default:
				value("/" + name)
			}
		default:
			from := i
			i++
			for i < len(b) && !isPDFDelimiter(b[i]) {
				i++
			}
			if depth == 1 {
				value(string(b[from:i]))
			}
		}
	}
	return encrypted, isXref, len(b)
}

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
	return i
}

// readPDFName reads a name behind its slash, #xx escapes undone.
func readPDFName(b []byte, i int) (string, int) {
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
