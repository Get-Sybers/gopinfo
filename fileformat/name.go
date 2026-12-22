package fileformat

import (
	"path"
	"slices"
	"strings"
)

// claims is what an extension says a file is: the formats it is used for,
// where habit does not keep them apart. ffmpeg brands an .m4b M4A, and the
// Kindle extensions change hands freely. Identify names a compressed tar by its
// compression, so that is no mismatch.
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
	".rar":     {RAR, RAR5, CBR},
	".7z":      {SevenZip, CB7},
	".tar":     {Tar},
	".gz":      {Gzip, TarGzip},
	".tgz":     {Gzip, TarGzip},
	".bz2":     {Bzip2, TarBzip2},
	".tbz":     {Bzip2, TarBzip2},
	".tbz2":    {Bzip2, TarBzip2},
	".xz":      {XZ, TarXZ},
	".txz":     {XZ, TarXZ},
	".zst":     {Zstd, TarZstd},
	".tzst":    {Zstd, TarZstd},
	".lz":      {Lzip, TarLzip},
	".tlz":     {Lzip, TarLzip, LZMA, TarLZMA},
	".lzma":    {LZMA, TarLZMA},
	".lz4":     {LZ4, TarLZ4},
	".z":       {Compress, TarZ, Gzip, TarGzip}, // gzip's own suffix once
	".cab":     {CAB},
	".iso":     {ISO9660, UDF},
	".exe":     {PE},
}

// tarOf is what a compressed stream is called when it holds a tar.
var tarOf = map[Format]Format{Gzip: TarGzip, Bzip2: TarBzip2, XZ: TarXZ, Zstd: TarZstd, Lzip: TarLzip,
	LZMA: TarLZMA, LZ4: TarLZ4, Compress: TarZ}

// Tarred is what the compressed stream f is called when it holds a tar, ""
// when f is no compressed stream.
func (f Format) Tarred() Format { return tarOf[f] }

// Compression is the compressed stream that f is, or that a compressed tar f
// is made of; "" for anything else.
func (f Format) Compression() Format {
	for c, t := range tarOf {
		if f == c || f == t {
			return c
		}
	}
	return ""
}

// Container is the archive or compressed stream f is opened as: f itself, or
// the archive an ebook or comic is made of. It is "" for what holds no files.
// A CBR may be of either RAR format, and is RAR here; Sniff tells which.
func (f Format) Container() Format {
	switch f {
	case EPUB, CBZ, FB2Zip:
		return ZIP
	case CBR:
		return RAR
	case CB7:
		return SevenZip
	case ZIP, RAR, RAR5, SevenZip, Tar, CAB, ISO9660, UDF:
		return f
	}
	if f.Compression() != "" {
		return f
	}
	return ""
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
	if r.partial && slices.ContainsFunc(want, func(f Format) bool {
		c := f.Container()
		return c == r.Format.Container() || c == RAR && r.Format == RAR5
	}) {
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
