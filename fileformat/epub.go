package fileformat

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"net/url"
	"path"
	"strings"
)

// epubContainer is what META-INF/container.xml says.
type epubContainer struct {
	pack   string // the path of the package document
	reason string // why there is none
	locked bool   // the member itself needs a password
}

func (c *epubContainer) names() bool { return c.pack != "" }

func newXML(b []byte) *xml.Decoder {
	d := xml.NewDecoder(bytes.NewReader(b))
	// what is looked for is ASCII in every encoding this passes on
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	return d
}

func readContainer(b []byte, whole, known, locked bool) *epubContainer {
	switch {
	case locked:
		return &epubContainer{locked: true}
	case !known:
		return &epubContainer{reason: "is compressed by a method EPUB does not allow"}
	}
	d := newXML(b)
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) && whole {
			return &epubContainer{reason: "names no package document"}
		}
		if err != nil {
			return &epubContainer{reason: "does not read"}
		}
		el, ok := tok.(xml.StartElement)
		if !ok || el.Name.Local != "rootfile" {
			continue
		}
		if attr(el, "media-type") == "application/oebps-package+xml" {
			if p := attr(el, "full-path"); p != "" {
				return &epubContainer{pack: p}
			}
		}
	}
}

func attr(el xml.StartElement, name string) string {
	for _, a := range el.Attr {
		if a.Name.Local == name {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

// epubLocks is what META-INF/encryption.xml says.
type epubLocks struct {
	found        bool   // something encrypted that is no font
	path, method string // the first such thing
	reason       string // why the list did not read to its end
	cut          bool   // it is longer than what was read of it
}

// fontObfuscation holds the methods that only mangle embedded fonts, which
// every reader undoes without a key: the EPUB standard's and Adobe's.
var fontObfuscation = map[string]bool{
	"http://www.idpf.org/2008/embedding": true,
	"http://ns.adobe.com/pdf/enc#RC":     true,
}

var fontExt = map[string]bool{
	".ttf": true, ".otf": true, ".ttc": true, ".woff": true, ".woff2": true, ".eot": true, ".pfb": true, ".dfont": true,
}

func readLocks(b []byte, whole, known, locked bool) *epubLocks {
	if locked || !known {
		return &epubLocks{reason: "cannot be read"}
	}
	d := newXML(b)
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) && whole {
			return &epubLocks{}
		}
		if err != nil {
			return &epubLocks{reason: "does not read", cut: !whole}
		}
		el, ok := tok.(xml.StartElement)
		if !ok || el.Name.Local != "EncryptedData" {
			continue
		}
		var data struct {
			Method struct {
				Algorithm string `xml:"Algorithm,attr"`
			} `xml:"EncryptionMethod"`
			Reference struct {
				URI string `xml:"URI,attr"`
			} `xml:"CipherData>CipherReference"`
		}
		if err := d.DecodeElement(&data, &el); err != nil {
			return &epubLocks{reason: "does not read", cut: !whole}
		}
		uri, method := data.Reference.URI, data.Method.Algorithm
		if !fontObfuscation[method] && !fontExt[strings.ToLower(path.Ext(uri))] {
			return &epubLocks{found: true, path: uri, method: method}
		}
	}
}

// checkEPUB signals what the container's own files say; has looks a path up
// among the members, all of which are known when whole is set.
func checkEPUB(r *Result, c *epubContainer, locks *epubLocks, whole bool, has func(string) bool) error {
	var err error
	switch {
	case locks == nil:
	case locks.found:
		r.signal(Encrypted, "META-INF/encryption.xml encrypts %q with %q", locks.path, locks.method)
	case locks.cut:
		r.signal(Limit, "META-INF/encryption.xml is too long to read whole")
	case locks.reason != "" && !r.Has(Encrypted):
		err = corruptf("META-INF/encryption.xml %s", locks.reason)
	}
	if !whole || c != nil && c.locked {
		return err
	}
	switch {
	case c == nil:
		return errors.Join(corruptf("the EPUB has no META-INF/container.xml"), err)
	case c.reason != "":
		return errors.Join(corruptf("META-INF/container.xml %s", c.reason), err)
	}
	if plain, uerr := url.PathUnescape(c.pack); !has(c.pack) && (uerr != nil || !has(plain)) {
		return errors.Join(corruptf("the EPUB does not hold its package document, %q", c.pack), err)
	}
	return err
}
