package fileformat

import (
	"path"
	"slices"
	"strings"
)

// claims is what an extension says a file is: the formats it is used for,
// where habit does not keep them apart. ffmpeg brands an .m4b M4A, and the
// Kindle extensions change hands freely.
var claims = map[string][]Format{
	".epub":    {EPUB},
	".mobi":    {MOBI, KF8, MOBIKF8, PalmDoc},
	".prc":     {MOBI, KF8, MOBIKF8, PalmDoc},
	".azw":     {MOBI, KF8, MOBIKF8},
	".azw3":    {KF8, MOBIKF8, MOBI},
	".pdf":     {PDF},
	".fb2":     {FB2},
	".fb2.zip": {FB2Zip},
	".fbz":     {FB2Zip},
	".djvu":    {DjVu},
	".djv":     {DjVu},
	".lit":     {LIT},
	".cbz":     {CBZ},
	".cbr":     {CBR},
	".cb7":     {CB7},
	".m4b":     {M4B, M4A, MP4},
	".m4a":     {M4A, M4B, MP4},
	".mp4":     {MP4, M4A, M4B},
	".mp3":     {MP3},
	".zip":     {ZIP, EPUB, CBZ, FB2Zip},
	".rar":     {RAR, CBR},
	".7z":      {SevenZip, CB7},
	".exe":     {PE},
}

// container is the archive a format is made of.
func container(f Format) Format {
	switch f {
	case EPUB, CBZ, FB2Zip:
		return ZIP
	case CBR:
		return RAR
	case CB7:
		return SevenZip
	}
	return f
}

// extension is the claiming end of a name: the last extension, or .fb2.zip.
func extension(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if strings.HasSuffix(name, ".fb2.zip") {
		return ".fb2.zip"
	}
	return path.Ext(name)
}

// compareName signals a name the content contradicts. An archive of the right
// kind whose members could not all be listed contradicts nothing.
func (r *Result) compareName(name string) {
	ext := extension(name)
	want, claimed := claims[ext]
	if !claimed || slices.Contains(want, r.Format) {
		return
	}
	if r.partial && container(want[0]) == container(r.Format) {
		return
	}
	if r.Format == Unknown {
		if r.Has(Limit) {
			return
		}
		r.signal(Mismatch, "named %s, but the content is none of the formats known", ext)
		return
	}
	r.signal(Mismatch, "named %s, but the content is %s", ext, r.Format)
}
