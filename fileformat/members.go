package fileformat

import (
	"path"
	"strings"
)

// memberKind is what a member says about the archive that holds it.
type memberKind uint8

const (
	memberOther     memberKind = iota // anything else
	memberImage                       // a page of a comic
	memberCompanion                   // what travels beside the pages or the book
	memberFB2                         // a FictionBook, by its content
)

// tally counts an archive's file members by kind.
type tally [4]int

func (t *tally) add(k memberKind) { t[k]++ }

// comic: the members are images, and nothing but companions beside them.
func (t *tally) comic() bool {
	return t[memberImage] > 0 && t[memberOther] == 0 && t[memberFB2] == 0
}

// book: one FictionBook, and nothing but companions beside it.
func (t *tally) book() bool {
	return t[memberFB2] == 1 && t[memberOther] == 0 && t[memberImage] == 0
}

// undecided: what was seen leaves open what the members make of the archive.
func (t *tally) undecided() bool { return t[memberOther] == 0 }

var imageExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".jpe": true, ".jfif": true, ".png": true, ".gif": true, ".webp": true,
	".bmp": true, ".tif": true, ".tiff": true, ".avif": true, ".heic": true, ".heif": true, ".jxl": true, ".jp2": true,
}

// companionExt: ComicInfo.xml, release notes and checksums, folder litter.
var companionExt = map[string]bool{
	".xml": true, ".json": true, ".txt": true, ".nfo": true, ".sfv": true, ".md5": true, ".db": true, ".ini": true,
	".ds_store": true, ".fbd": true,
}

// classify judges a member by its head, or by its name when known is false:
// the head is compressed or encrypted out of reach.
func classify(name string, head []byte, known bool) memberKind {
	name = strings.ToLower(strings.ReplaceAll(name, `\`, "/"))
	ext := path.Ext(name)
	switch {
	case known && isImage(head):
		return memberImage
	case known && isFB2(head):
		return memberFB2
	case known && isProgram(head):
		return memberOther
	case !known && imageExt[ext]:
		return memberImage
	case companionExt[ext], strings.HasPrefix(name, "__macosx/"):
		return memberCompanion
	case known && len(head) == 0:
		return memberCompanion // an empty file holds nothing
	}
	return memberOther
}

func isImage(b []byte) bool {
	switch {
	case hasAt(b, 0, "\xff\xd8\xff"), hasAt(b, 0, "\x89PNG\r\n\x1a\n"),
		hasAt(b, 0, "GIF87a"), hasAt(b, 0, "GIF89a"),
		hasAt(b, 0, "RIFF") && hasAt(b, 8, "WEBP"),
		hasAt(b, 0, "BM") && hasAt(b, 6, "\x00\x00\x00\x00"), // its two reserved fields
		hasAt(b, 0, "II*\x00"), hasAt(b, 0, "MM\x00*"),
		hasAt(b, 0, "\xff\x0a"), hasAt(b, 0, "\x00\x00\x00\x0cJXL \r\n\x87\n"),
		hasAt(b, 0, "\x00\x00\x00\x0cjP  \r\n\x87\n"):
		return true
	case hasAt(b, 4, "ftyp") && len(b) >= 12:
		switch string(b[8:12]) {
		case "avif", "avis", "heic", "heix", "mif1", "msf1":
			return true
		}
	}
	return false
}

// isProgram reports what no companion can be, whatever it is called.
func isProgram(b []byte) bool {
	return hasAt(b, 0, "MZ") || hasAt(b, 0, "\x7fELF") || hasAt(b, 0, "#!")
}

// isPE reports a Windows program: the DOS header and the PE one it points to.
func isPE(head []byte) bool {
	if !hasAt(head, 0, "MZ") || len(head) < 0x40 {
		return false
	}
	at := le.Uint32(head[0x3c:])
	return at < bufSize && hasAt(head, int(at), "PE\x00\x00")
}
