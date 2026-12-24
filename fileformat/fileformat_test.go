package fileformat

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/Get-Sybers/gopinfo/tarstream"
)

// stream hides everything of a reader but Read.
type stream struct{ io.Reader }

// identify reads data as a file, as a stream of known length and as one of
// unknown length, which must come to the same, and holds it to want: the
// format, then the kinds of the signals.
func identify(t *testing.T, data []byte, name string, want ...string) Result {
	t.Helper()
	file, err := Identify(bytes.NewReader(data), Options{Name: name})
	if err != nil {
		t.Fatalf("Identify: %v", err)
	}
	for _, size := range []int64{0, int64(len(data))} {
		piped, err := Identify(stream{bytes.NewReader(data)}, Options{Name: name, Size: size})
		if err != nil {
			t.Fatalf("Identify stream: %v", err)
		}
		if !reflect.DeepEqual(file, piped) {
			t.Errorf("file gives %+v, stream of size %d gives %+v", file, size, piped)
		}
	}
	if len(want) > 0 && !slices.Equal(outline(file), want) {
		t.Errorf("got %+v, want %v", file, want)
	}
	return file
}

func outline(r Result) []string {
	out := []string{string(r.Format)}
	for _, s := range r.Signals {
		out = append(out, string(s.Kind))
	}
	return out
}

func fixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fixtures holds what the formats' own tools wrote, and for the few whose end
// says nothing, how much of it a cut can take unseen.
var fixtures = map[string]struct {
	want   []string
	unseen int
}{
	"book.epub":                 {want: []string{"epub"}},
	"old.mobi":                  {want: []string{"mobi"}, unseen: 4}, // its last record
	"both.mobi":                 {want: []string{"mobi+kf8"}, unseen: 4},
	"book.azw3":                 {want: []string{"kf8"}, unseen: 4},
	"palmdoc.prc":               {want: []string{"palmdoc"}, unseen: 148},
	"book.fb2":                  {want: []string{"fb2"}, unseen: 1}, // a newline
	"book.lit":                  {want: []string{"lit"}},
	"book.djvu":                 {want: []string{"djvu"}},
	"page.djvu":                 {want: []string{"djvu"}},
	"plain.pdf":                 {want: []string{"pdf"}, unseen: 1},
	"titled.pdf":                {want: []string{"pdf"}, unseen: 1},
	"linearised.pdf":            {want: []string{"pdf"}},
	"xref-stream.pdf":           {want: []string{"pdf"}, unseen: 1},
	"encrypted.pdf":             {want: []string{"pdf", "encrypted"}, unseen: 1},
	"encrypted-xref-stream.pdf": {want: []string{"pdf", "encrypted"}, unseen: 1},
	"encrypted-linearised.pdf":  {want: []string{"pdf", "encrypted"}},
	"comic.cbz":                 {want: []string{"cbz"}},
	"encrypted.cbz":             {want: []string{"cbz", "encrypted"}},
	"comic.cbr":                 {want: []string{"cbr"}},
	"stored.cbr":                {want: []string{"cbr"}},
	"encrypted.cbr":             {want: []string{"cbr", "encrypted"}},
	"encrypted-names.cbr":       {want: []string{"rar5", "encrypted"}, unseen: 1 << 20},
	"comic.cb7":                 {want: []string{"cb7"}},
	"folders.cb7":               {want: []string{"cb7"}}, // and empty ones, and an empty file
	"stored.cb7":                {want: []string{"cb7"}},
	"encrypted.cb7":             {want: []string{"cb7", "encrypted"}},
	"encrypted-names.cb7":       {want: []string{"7z", "encrypted"}},
	"book.m4b":                  {want: []string{"m4b"}},
	"ffmpeg.m4b":                {want: []string{"m4a"}},
	"book.mp3":                  {want: []string{"mp3"}, unseen: 2048},
}

func TestRealFiles(t *testing.T) {
	entries, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		fx, ok := fixtures[e.Name()]
		if !ok {
			if e.Name() != "gen.sh" && e.Name() != "numbers.lzma" {
				t.Errorf("%s is in no table", e.Name())
			}
			continue
		}
		t.Run(e.Name(), func(t *testing.T) {
			t.Parallel()
			identify(t, fixture(t, e.Name()), e.Name(), fx.want...)
			got, err := File(filepath.Join("testdata", e.Name()))
			if err != nil || !slices.Equal(outline(got), fx.want) {
				t.Errorf("File: %+v, %v", got, err)
			}
		})
	}
}

// TestCuts cuts every fixture short, everywhere in a small one: once the
// format shows, so does the cut.
func TestCuts(t *testing.T) {
	for name, fx := range fixtures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := fixture(t, name)
			for n := 1; n < len(data)-fx.unseen; n += 1 + len(data)/500 {
				if r := identify(t, data[:n], ""); r.Format != Unknown && !r.Has(Truncated) {
					t.Fatalf("cut to %d of %d bytes: %+v", n, len(data), r)
				}
			}
		})
	}
}

func TestUnknown(t *testing.T) {
	for name, data := range map[string]string{
		"empty":             "",
		"text":              "It began.\n",
		"xml":               `<?xml version="1.0"?><html xmlns="http://www.w3.org/1999/xhtml"/>`,
		"other FictionBook": `<FictionBook xmlns="http://example.invalid/"/>`,
		"UTF-16 text":       "\xff\xfeI\x00t\x00",
		"DOS program":       "MZ" + strings.Repeat("\x00", 100),
		"PDF mentioned":     "a file that starts with %PDF- is a PDF",
		"one MPEG sync":     "\xff\xfb\x90\x00" + strings.Repeat("\x00", 1000),
		"FLAC with ID3":     "ID3\x04\x00\x00\x00\x00\x00\x00fLaC\x00\x00\x00\x22",
		"AAC with ID3":      "ID3\x04\x00\x00\x00\x00\x00\x00\xff\xf1\x50\x80\x00\x00",
	} {
		t.Run(name, func(t *testing.T) { identify(t, []byte(data), "", "unknown") })
	}
}

func pe() []byte {
	b := make([]byte, 0x80)
	copy(b, "MZ")
	b[0x3c] = 0x40
	copy(b[0x40:], "PE\x00\x00")
	return b
}

func TestNames(t *testing.T) {
	epub, cbz, pdf := fixture(t, "book.epub"), fixture(t, "comic.cbz"), fixture(t, "plain.pdf")
	for _, c := range []struct {
		name string
		data []byte
		want []string
	}{
		{"A Book EPUB.epub", pe(), []string{"pe", "name_mismatch"}},
		{"book.pdf", zipOf(t, zf{"a.bin", "\x01\x02"}), []string{"zip", "name_mismatch"}},
		{"book.epub", pdf, []string{"pdf", "name_mismatch"}},
		{"book.epub", []byte("not a book"), []string{"unknown", "name_mismatch"}},
		{"book.epub", nil, []string{"unknown", "name_mismatch"}},
		{"comic.cbr", cbz, []string{"cbz", "name_mismatch"}},
		{"comic.cbz", zipOf(t, zf{"setup.exe", string(pe())}), []string{"zip", "name_mismatch"}},
		{"comic.cbz", epub, []string{"epub", "name_mismatch"}},
		{"book.fb2.zip", cbz, []string{"cbz", "name_mismatch"}},

		{"BOOK.EPUB", epub, []string{"epub"}},
		{"book.zip", epub, []string{"epub"}}, // it is a ZIP
		{"book.txt", epub, []string{"epub"}}, // claims nothing known here
		{"book", epub, []string{"epub"}},
		{"book.azw3", fixture(t, "both.mobi"), []string{"mobi+kf8"}},
		// the names in it are out of reach, so nothing contradicts
		{"comic.cbr", fixture(t, "encrypted-names.cbr"), []string{"rar5", "encrypted"}},
		{"comic.cb7", fixture(t, "comic.cb7")[:200], []string{"7z", "truncated"}},
		{"comic.pdf", fixture(t, "comic.cb7")[:200], []string{"7z", "truncated", "name_mismatch"}},
	} {
		t.Run(fmt.Sprintf("%s as %s", c.want[0], c.name), func(t *testing.T) { identify(t, c.data, c.name, c.want...) })
	}
}

// counter counts what is read of a file.
type counter struct {
	*bytes.Reader
	n int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.Reader.Read(p)
	c.n += int64(n)
	return n, err
}

func TestMaxRead(t *testing.T) {
	page := string(fixture(t, "page.djvu")) // no image known here: a member of any other kind
	jpeg := "\xff\xd8\xff" + strings.Repeat("a page", 50_000)
	comic := storedZip(zf{"1.jpg", jpeg}, zf{"2.jpg", jpeg})
	for _, c := range []struct {
		name string
		data []byte
		max  int64
		want []string
	}{
		{"a comic's directory", comic, 100_000, []string{"cbz", "limit"}},
		{"all of it, to the byte", comic, int64(len(comic)), []string{"cbz"}},
		{"a book named, its members not seen", storedZip(zf{"1.bin", page}, zf{"2.jpg", jpeg}), 50_000, []string{"zip", "limit"}},
		{"a PDF's end", append(fixture(t, "plain.pdf"), make([]byte, 100_000)...), 80_000, []string{"pdf", "limit"}},
		{"nothing known yet", []byte("no book at all"), 5, []string{"unknown", "limit"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := &counter{Reader: bytes.NewReader(c.data)}
			got, err := Identify(stream{src}, Options{MaxRead: c.max})
			if err != nil || !slices.Equal(outline(got), c.want) {
				t.Errorf("got %+v, %v; want %v", got, err, c.want)
			}
			if src.n > c.max+4 { // a probe for the end at each layer
				t.Errorf("read %d bytes of %d allowed", src.n, c.max)
			}
		})
	}

	// a file is skipped through, not read
	src := &counter{Reader: bytes.NewReader(comic)}
	if got, err := Identify(src, Options{}); err != nil || got.Format != CBZ {
		t.Errorf("got %+v, %v", got, err)
	}
	if src.n > 4*bufSize {
		t.Errorf("read %d bytes of a %d byte file", src.n, len(comic))
	}
}

func TestSeekableIsLeftInPlace(t *testing.T) {
	r := bytes.NewReader(append([]byte("ten bytes!"), fixture(t, "both.mobi")...))
	if _, err := r.Seek(10, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	got, err := Identify(r, Options{})
	if err != nil || got.Format != MOBIKF8 || len(got.Signals) != 0 {
		t.Errorf("got %+v, %v", got, err)
	}
	if at, _ := r.Seek(0, io.SeekCurrent); at != 10 {
		t.Errorf("left at %d, want 10", at)
	}
}

func TestReadErrorIsReturned(t *testing.T) {
	bad := errors.New("bad sector")
	for name := range fixtures {
		data := fixture(t, name)
		got, err := Identify(io.MultiReader(bytes.NewReader(data[:len(data)/2]), iotest.ErrReader(bad)), Options{})
		// what the first half settles is settled: names out of reach
		if !errors.Is(err, bad) && name != "encrypted-names.cbr" {
			t.Errorf("%s: %+v, error %v, want %v", name, got, err, bad)
		}
		if got.Has(Truncated) {
			t.Errorf("%s: a failed read is taken for a short file: %+v", name, got)
		}
	}
	if _, err := File(filepath.Join(t.TempDir(), "none")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("File of nothing: %v", err)
	}
}

// TestTarstream identifies entries of `gomount stream`'s tar as they come.
func TestTarstream(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	names := []string{"book.epub", "both.mobi", "comic.cb7", "encrypted.pdf"}
	for _, name := range names {
		b := fixture(t, name)
		if err := tw.WriteHeader(&tar.Header{Name: "Downloads/" + name, Typeflag: tar.TypeReg, Size: int64(len(b)), Mode: 0o400}); err != nil {
			t.Fatal(err)
		}
		tw.Write(b)
	}
	tw.Close()
	seen := 0
	err := tarstream.Each(stream{&buf}, func(e tarstream.Entry) error {
		got, err := Identify(e.R, Options{Name: e.Name, Size: e.Size})
		if want := fixtures[names[seen]].want; !slices.Equal(outline(got), want) {
			t.Errorf("%s: %+v, want %v", e.Name, got, want)
		}
		seen++
		return err
	})
	if err != nil || seen != len(names) {
		t.Errorf("%d entries, error %v", seen, err)
	}
}

func FuzzIdentify(f *testing.F) {
	for name := range fixtures {
		f.Add(fixture(f, name))
	}
	f.Add(rar4Of(rar4Member{name: "1.jpg", body: "\xff\xd8\xff"}))
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := Identify(bytes.NewReader(data), Options{Name: "a.cbz"})
		if err != nil {
			t.Fatal(err)
		}
		sized, _ := Identify(stream{bytes.NewReader(data)}, Options{Name: "a.cbz", Size: int64(len(data))})
		if !reflect.DeepEqual(file, sized) {
			t.Errorf("file gives %+v, stream %+v", file, sized)
		}
		// of no known length: which of two damages shows may differ
		blind, _ := Identify(stream{bytes.NewReader(data)}, Options{})
		if file.Format != blind.Format {
			t.Errorf("file gives %+v, stream of no known length %+v", file, blind)
		}
	})
}
