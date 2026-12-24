// Package fileformat names the real format of a file from its bytes, and what
// is wrong with it: ebooks, comics and audiobooks, and the archives and
// compressed streams things travel in. Detected by content, never by name, the
// rule discover.OpenAuto follows; a name is only compared with what was found.
//
// Sniff names a format by the head of a file alone. Identify also reads the
// structure behind it.
//
// Identify makes one forward pass over an io.Reader, so an entry of `gomount
// stream`'s tar (gopinfo/tarstream) reads the same as a file on disk and gets
// the same answer. Of a stream whose length is not given, a file damaged twice
// over may show the other damage.
//
// It holds a few hundred KiB, plus the directory of an archive or an object
// stream of a PDF, which is no more than some MiB, and Options.MaxRead bounds
// the bytes read. A seekable reader is skipped through, where a stream has to
// be read past.
//
// Beside the format, a Result carries signals: encrypted or DRM-protected,
// truncated, corrupt, a name the content contradicts, or a bound that stopped
// the checks. The words are those `gomount stream` uses for archives.
//
// Of a PDF, Result.Document has the title and the author: those of the document
// information dictionary, and of the XMP metadata where that has none. An
// encrypted PDF's are encrypted too, and stay empty beside that signal.
//
// What it does not see:
//   - A comic is an archive whose members are images, so a ZIP of photographs
//     is a CBZ too. ZIP members and stored RAR members are judged by their own
//     first bytes; compressed RAR members and 7z members only by the names in
//     the archive, as the standard library decodes neither.
//   - Truncation shows where a format records its length or its end. An MP3
//     without a Xing header, a RAR with encrypted headers or, before version 3,
//     without an end block, and the last record of a PalmDB record none.
//   - An archive starts at the first byte. One behind something else, as in a
//     self-extracting program, is what that something is.
//   - A PDF may start within the first 1024 bytes, as readers allow, so a file
//     of another kind that embeds a PDF that early is one too.
//   - DRM is looked for in the formats below that say so in the clear: PDF,
//     MOBI, EPUB, LIT, M4B and M4A, and the passwords of ZIP, RAR and 7z.
//   - Compressed streams, tar, CAB, ISO 9660 and UDF are named by their head
//     alone: no signal says they are whole. A caller that unpacks a compressed
//     stream gives the head of that to Sniff, and Format.Tarred has the name.
//   - The contents are not validated: no checksum of a member is checked.
package fileformat

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Format names a file format.
type Format string

// Unknown is the outcome for content that is none of the formats below.
const Unknown Format = "unknown"

// The ebook, comic and audiobook formats.
const (
	EPUB    Format = "epub"
	MOBI    Format = "mobi"     // BOOKMOBI before KF8: .mobi, .prc, .azw
	KF8     Format = "kf8"      // BOOKMOBI holding KF8 alone: .azw3
	MOBIKF8 Format = "mobi+kf8" // both in one file, joined at a KF8 boundary
	PalmDoc Format = "palmdoc"  // TEXtREAd
	PDF     Format = "pdf"
	FB2     Format = "fb2"
	FB2Zip  Format = "fb2.zip"
	DjVu    Format = "djvu"
	LIT     Format = "lit"
	CBZ     Format = "cbz"
	CBR     Format = "cbr"
	CB7     Format = "cb7"
	M4B     Format = "m4b"
	M4A     Format = "m4a"
	MP3     Format = "mp3"
)

// The archives, when they are not one of the formats above.
const (
	ZIP      Format = "zip"
	RAR      Format = "rar" // the 1.5–4.x format
	RAR5     Format = "rar5"
	SevenZip Format = "7z"
	Tar      Format = "tar"
	CAB      Format = "cab"
	ISO9660  Format = "iso9660" // UDF beside it included
	UDF      Format = "udf"     // UDF alone
)

// The compressed streams, and what each is called when it holds a tar.
const (
	Gzip     Format = "gzip"
	Bzip2    Format = "bzip2"
	XZ       Format = "xz"
	Zstd     Format = "zstd"
	Lzip     Format = "lzip"
	LZMA     Format = "lzma"
	LZ4      Format = "lz4"
	Compress Format = "compress" // .Z

	TarGzip  Format = "tar.gz"
	TarBzip2 Format = "tar.bz2"
	TarXZ    Format = "tar.xz"
	TarZstd  Format = "tar.zst"
	TarLzip  Format = "tar.lz"
	TarLZMA  Format = "tar.lzma"
	TarLZ4   Format = "tar.lz4"
	TarZ     Format = "tar.Z"
)

// What else is recognised, so that a mismatch can say what a file is.
const (
	MP4 Format = "mp4" // an ISO base media file of another brand
	PE  Format = "pe"
)

// Kind is what a Signal says.
type Kind string

// The signals beside a format. They are the vocabulary for whoever reads the
// contents too, as gomount does.
const (
	Encrypted   Kind = "encrypted"     // a password or DRM keeps some of the content unread
	Truncated   Kind = "truncated"     // the file ends before its own structure does
	Corrupt     Kind = "corrupt"       // its structure or a checksum does not hold
	Unsupported Kind = "unsupported"   // a method the reader does not know keeps some of the content unread
	Mismatch    Kind = "name_mismatch" // the content contradicts Options.Name
	Limit       Kind = "limit"         // a bound stopped the checks: no other signal is no proof
)

// Signal is one thing found beside the format.
type Signal struct {
	Kind   Kind   `json:"kind"`
	Detail string `json:"detail"`
}

// Result is what Identify found.
type Result struct {
	Format  Format   `json:"format"`
	Signals []Signal `json:"signals,omitempty"`

	// Document is what the file says about itself, of a PDF alone so far.
	Document Document `json:"document,omitzero"`

	// partial: an archive's members could not all be listed, so what they
	// make of it is open
	partial bool
}

// Document is what a document says about itself: UTF-8 without control
// characters, in one line, and "" for what it does not say. Whether that is
// true, or a title at all, is for the caller to judge.
type Document struct {
	Title  string `json:"title,omitempty"`
	Author string `json:"author,omitempty"` // several are joined by "; " where the format lists them

	// There is a value and it is no valid text, or the place that would hold
	// it could not be read, so an empty Title or Author does not mean none.
	TitleUnreadable  bool `json:"title_unreadable,omitempty"`
	AuthorUnreadable bool `json:"author_unreadable,omitempty"`
}

// Has reports whether the result carries a signal of kind k.
func (r *Result) Has(k Kind) bool {
	for _, s := range r.Signals {
		if s.Kind == k {
			return true
		}
	}
	return false
}

// signal adds a signal, the first of its kind only.
func (r *Result) signal(k Kind, format string, args ...any) {
	if !r.Has(k) {
		r.Signals = append(r.Signals, Signal{Kind: k, Detail: fmt.Sprintf(format, args...)})
	}
}

// DefaultMaxRead is the bytes Identify reads when Options does not say.
const DefaultMaxRead = 4 << 30

// Options tune Identify. The zero value is ready to use.
type Options struct {
	// Name is the file's claimed name. When set, content that contradicts its
	// extension is a Mismatch; an extension of no format here claims nothing.
	Name string
	// Size is the exact length of a stream, 0 when it is not known. With it a
	// length past the end shows without reading there. A seekable reader is
	// measured instead.
	Size int64
	// MaxRead bounds the bytes read, 0 for DefaultMaxRead. The first 64 KiB
	// name the format, except that an archive's members and a KF8 part joined
	// to a MOBI lie further in; most signals need the end of the file. Not
	// getting there is a Limit.
	MaxRead int64
}

// Identify names the format of what r holds, from its current position to its
// end. A seekable reader is left where it was; a stream is consumed as far as
// was needed. The error is a failed read, never a finding, and comes with
// what was found before it.
func Identify(r io.Reader, opts Options) (Result, error) {
	s := newSource(r, opts)
	res := Result{Format: Unknown}
	head, err := s.peek(bufSize)
	for _, d := range detectors {
		if d.match(head) {
			res.Format = d.format
			err = d.examine(s, &res)
			break
		}
	}
	err = res.settle(err)
	if err == nil && opts.Name != "" {
		res.compareName(opts.Name)
	}
	return res, errors.Join(err, s.restore())
}

// File identifies the file at path, compared with its own name.
func File(path string) (Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return Result{Format: Unknown}, err
	}
	defer f.Close()
	return Identify(f, Options{Name: filepath.Base(path)})
}

// damageError is a structure that does not hold, or a bound of this package.
type damageError struct {
	kind   Kind
	detail string
}

func (e *damageError) Error() string { return e.detail }

func corruptf(format string, args ...any) error {
	return &damageError{Corrupt, fmt.Sprintf(format, args...)}
}

func limitf(format string, args ...any) error {
	return &damageError{Limit, fmt.Sprintf(format, args...)}
}

func truncatedf(format string, args ...any) error {
	return &damageError{Truncated, fmt.Sprintf(format, args...)}
}

// settle turns what an examination ended with into signals, and returns only
// a read that failed.
func (r *Result) settle(err error) error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var failed error
		for _, e := range joined.Unwrap() {
			failed = errors.Join(failed, r.settle(e))
		}
		return failed
	}
	var damage *damageError
	switch {
	case err == nil:
	case errors.As(err, &damage):
		r.signal(damage.kind, "%s", damage.detail)
	case isEnd(err):
		r.signal(Truncated, "the file ends inside its %s structure", r.Format)
	default:
		return err
	}
	return nil
}

// detector recognises a format by the head of a file and examines the rest.
type detector struct {
	format  Format
	match   func(head []byte) bool
	examine func(*source, *Result) error
}

// SniffLen is the head that Sniff needs to tell every archive and compressed
// stream: an ISO 9660 descriptor sits at 32 KiB, every other magic in the first
// 512 bytes.
const SniffLen = isoDescriptors + 6

// Sniff names the format of a file by its first bytes, Unknown when they are
// none here. It sees the container, not what it holds: an EPUB is a ZIP, a
// tar.gz a gzip, a KF8 a MOBI. Format.Container keeps to what can be opened.
func Sniff(head []byte) Format {
	for _, d := range detectors {
		if d.match(head) {
			return d.format
		}
	}
	return Unknown
}

// detectors, in order: magics at a fixed offset first, then the formats that
// allow something in front of theirs, and the one without a magic last.
var detectors = []detector{
	{ZIP, isZIP, examineZIP},
	{RAR, magic(0, rar4Magic), examineRAR4},
	{RAR5, magic(0, rar5Magic), examineRAR5},
	{SevenZip, magic(0, sevenMagic), examine7z},
	{Gzip, isGzip, examineNothing},
	{Bzip2, isBzip2, examineNothing},
	{XZ, magic(0, "\xfd7zXZ\x00"), examineNothing},
	{Zstd, magic(0, "\x28\xb5\x2f\xfd"), examineNothing},
	{Lzip, magic(0, "LZIP\x01"), examineNothing},
	{LZ4, isLZ4, examineNothing},
	{Compress, isCompress, examineNothing},
	{CAB, isCAB, examineNothing},
	{Tar, isTar, examineNothing},
	{ISO9660, magic(isoDescriptors+1, "CD001"), examineNothing},
	{UDF, magic(isoDescriptors+1, "BEA01"), examineNothing}, // what UDF opens with
	{MOBI, magic(60, "BOOKMOBI"), examineMOBI},
	{PalmDoc, magic(60, "TEXtREAd"), examinePalmDoc},
	{DjVu, isDjVu, examineDjVu},
	{LIT, magic(0, "ITOLITLS"), examineLIT},
	{MP4, magic(4, "ftyp"), examineMP4},
	{PE, isPE, examineNothing},
	{MP3, isMP3, examineMP3},
	{FB2, isFB2, examineFB2},
	{PDF, isPDF, examinePDF},
	{LZMA, isLZMA, examineNothing},
}

func examineNothing(*source, *Result) error { return nil }

func hasAt(b []byte, off int, magic string) bool {
	return len(b) >= off+len(magic) && string(b[off:off+len(magic)]) == magic
}

func magic(off int, want string) func([]byte) bool {
	return func(head []byte) bool { return hasAt(head, off, want) }
}
