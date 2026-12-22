package fileformat

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"strings"
	"testing"
)

const (
	jpegHead = "\xff\xd8\xff\xe0 a page"
	opfPath  = "OEBPS/content.opf"
	epubMime = "application/epub+zip"
	oneRoot  = `<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles>` +
		`<rootfile full-path="` + opfPath + `" media-type="application/oebps-package+xml"/></rootfiles></container>`
	fb2Text = `<?xml version="1.0" encoding="windows-1251"?>` + "\n<!-- \xca\xed\xe8\xe3\xe0 -->\n" +
		`<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><body/></FictionBook>`
)

type zf struct{ name, body string }

// zipOf writes the members the way a program that streams does: deflated,
// their lengths behind them in data descriptors.
func zipOf(t testing.TB, files ...zf) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.Create(f.name)
		if err == nil {
			_, err = io.WriteString(w, f.body)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// storedZip writes them stored, their lengths in front.
func storedZip(files ...zf) []byte { return zipRecords(0, files...).bytes() }

// rawZip is a ZIP in parts, for a test to spoil.
type rawZip struct {
	locals  [][]byte
	central [][]byte
	count   uint16
}

func (z rawZip) bytes() []byte {
	out := bytes.Join(z.locals, nil)
	dir := bytes.Join(z.central, nil)
	end := []byte(zipEnd + "\x00\x00\x00\x00")
	end = le.AppendUint16(end, z.count)
	end = le.AppendUint16(end, z.count)
	end = le.AppendUint32(end, uint32(len(dir)))
	end = le.AppendUint32(end, uint32(len(out)))
	return append(append(append(out, dir...), end...), 0, 0)
}

func zipRecords(flags uint16, files ...zf) (z rawZip) {
	at := 0
	for _, f := range files {
		h := make([]byte, 26)
		le.PutUint16(h[2:], flags)
		le.PutUint32(h[10:], crc32.ChecksumIEEE([]byte(f.body)))
		le.PutUint32(h[14:], uint32(len(f.body)))
		le.PutUint32(h[18:], uint32(len(f.body)))
		le.PutUint16(h[22:], uint16(len(f.name)))
		local := append(append([]byte(zipLocal), h...), f.name+f.body...)
		c := append([]byte(zipCentral+"\x14\x00"), h...)
		c = append(c, make([]byte, 10)...)
		c = le.AppendUint32(c, uint32(at))
		z.locals = append(z.locals, local)
		z.central = append(z.central, append(c, f.name...))
		z.count++
		at += len(local)
	}
	return z
}

func TestEPUB(t *testing.T) {
	mime, root, pack := zf{"mimetype", epubMime}, zf{"META-INF/container.xml", oneRoot}, zf{opfPath, "<package/>"}
	locks := func(items ...string) zf {
		var b strings.Builder
		b.WriteString(`<encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container" xmlns:enc="http://www.w3.org/2001/04/xmlenc#">` +
			`<enc:EncryptedKey><enc:EncryptionMethod Algorithm="http://www.w3.org/2001/04/xmlenc#rsa-1_5"/></enc:EncryptedKey>`)
		for _, it := range items {
			alg, uri, _ := strings.Cut(it, " ")
			b.WriteString(`<enc:EncryptedData><enc:EncryptionMethod Algorithm="` + alg + `"/><enc:CipherData>` +
				`<enc:CipherReference URI="` + uri + `"/></enc:CipherData></enc:EncryptedData>`)
		}
		return zf{"META-INF/encryption.xml", b.String() + `</encryption>`}
	}
	const (
		aes   = "http://www.w3.org/2001/04/xmlenc#aes128-cbc "
		idpf  = "http://www.idpf.org/2008/embedding "
		adobe = "http://ns.adobe.com/pdf/enc#RC "
	)
	for _, c := range []struct {
		name  string
		files []zf
		want  []string
	}{
		{"in order", []zf{mime, root, pack}, []string{"epub"}},
		{"mimetype last", []zf{root, pack, mime}, []string{"epub"}},
		{"no mimetype", []zf{root, pack}, []string{"epub"}},
		{"mimetype with a newline", []zf{{"mimetype", epubMime + "\r\n"}, root, pack}, []string{"epub"}},
		{"of images", []zf{mime, root, pack, {"1.jpg", jpegHead}}, []string{"epub"}},
		{"no container.xml", []zf{mime, pack}, []string{"epub", "corrupt"}},
		{"container.xml names nothing", []zf{mime, {root.name, "<container/>"}, pack}, []string{"epub", "corrupt"}},
		{"container.xml is not XML", []zf{mime, {root.name, "<<"}, pack}, []string{"epub", "corrupt"}},
		{"no package document", []zf{mime, root}, []string{"epub", "corrupt"}},
		{"another mimetype", []zf{{"mimetype", "application/vnd.oasis.opendocument.text"}, {"content.xml", "<a/>"}, {"x.bin", "\x01"}}, []string{"zip"}},

		{"DRM", []zf{mime, root, pack, locks(aes + "OEBPS/1.xhtml")}, []string{"epub", "encrypted"}},
		{"DRM and fonts", []zf{mime, root, pack, locks(idpf+"a.otf", aes+"OEBPS/1.xhtml")}, []string{"epub", "encrypted"}},
		{"obfuscated fonts", []zf{mime, root, pack, locks(idpf+"a.otf", adobe+"b.ttf")}, []string{"epub"}},
		{"obfuscated, whatever the font is called", []zf{mime, root, pack, locks(idpf + "fonts/a.bin")}, []string{"epub"}},
		{"encrypted fonts", []zf{mime, root, pack, locks(aes + "fonts/a.TTF")}, []string{"epub"}},
		{"encrypted, not said what", []zf{mime, root, pack, {"META-INF/encryption.xml", `<encryption><EncryptedData/></encryption>`}}, []string{"epub", "encrypted"}},
		{"encryption.xml cut", []zf{mime, root, pack, {"META-INF/encryption.xml", `<encryption>`}}, []string{"epub", "corrupt"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			identify(t, zipOf(t, c.files...), "book.epub", append(c.want, mismatchUnless(c.want[0] == "epub")...)...)
			identify(t, storedZip(c.files...), "", c.want...)
		})
	}

	long := locks(slicesOf(idpf+"font.otf", 1000)...)
	identify(t, storedZip(mime, root, pack, long), "", "epub", "limit")
	identify(t, zipOf(t, mime, root, pack, long), "", "epub") // deflated, it is short
}

func mismatchUnless(ok bool) []string {
	if ok {
		return nil
	}
	return []string{"name_mismatch"}
}

func slicesOf(s string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = s
	}
	return out
}

func TestZIPMembers(t *testing.T) {
	page, info := zf{"001.jpg", jpegHead}, zf{"ComicInfo.xml", "<ComicInfo/>"}
	for _, c := range []struct {
		name  string
		files []zf
		want  string
	}{
		{"images", []zf{page, {"dir/", ""}, {"dir/2.png", "\x89PNG\r\n\x1a\n"}}, "cbz"},
		{"images and companions", []zf{info, page, {"group.nfo", "hello"}, {"__MACOSX/._001.jpg", "\x00\x05"}}, "cbz"},
		{"images by content, whatever the name", []zf{{"page", jpegHead}}, "cbz"},
		{"an image and a program", []zf{page, {"viewer.exe", string(pe())}}, "zip"},
		{"a program named as an image", []zf{page, {"2.jpg", string(pe())}}, "zip"},
		{"a program named as a companion", []zf{page, {"readme.txt", string(pe())}}, "zip"},
		{"companions alone", []zf{info}, "zip"},
		{"nothing", nil, "zip"},
		{"a FictionBook", []zf{{"book.fb2", fb2Text}}, "fb2.zip"},
		{"a FictionBook under another name", []zf{{"book", fb2Text}, {"note.txt", "hello"}}, "fb2.zip"},
		{"a name alone", []zf{{"book.fb2", "hello"}}, "zip"},
		{"two FictionBooks", []zf{{"1.fb2", fb2Text}, {"2.fb2", fb2Text}}, "zip"},
	} {
		t.Run(c.name, func(t *testing.T) {
			identify(t, zipOf(t, c.files...), "", c.want)
			identify(t, storedZip(c.files...), "", c.want)
		})
	}
}

func TestZIPStructure(t *testing.T) {
	page1, page2, program := zf{"1.jpg", jpegHead}, zf{"2.jpg", jpegHead + " two"}, zf{"a.exe", string(pe())}

	t.Run("a deleted member does not count", func(t *testing.T) {
		z := zipRecords(0, page1, program)
		z.central, z.count = z.central[:1], 1
		identify(t, z.bytes(), "", "cbz")
	})
	t.Run("nor do bytes between members", func(t *testing.T) {
		z := zipRecords(0, page1)
		z.locals = append(z.locals, []byte("APK Sig Block PK 42"))
		identify(t, z.bytes(), "", "cbz")
	})
	t.Run("the directory points elsewhere", func(t *testing.T) {
		z := zipRecords(0, page1, page2)
		le.PutUint32(z.central[1][42:], 7)
		identify(t, z.bytes(), "", "cbz", "corrupt")
	})
	t.Run("the directory gives another name", func(t *testing.T) {
		z := zipRecords(0, page1)
		copy(z.central[0][46:], "a.exe")
		identify(t, z.bytes(), "", "cbz", "corrupt")
	})
	t.Run("the end record counts more", func(t *testing.T) {
		z := zipRecords(0, page1)
		z.count = 2
		identify(t, z.bytes(), "", "cbz", "corrupt")
	})
	t.Run("a second ZIP behind the first", func(t *testing.T) {
		identify(t, append(storedZip(page1), storedZip(program)...), "", "cbz", "corrupt")
	})
	t.Run("a comment, and junk behind it", func(t *testing.T) {
		b := storedZip(page1)
		b[len(b)-2] = 5
		identify(t, append(b, "hello, junk"...), "", "cbz")
		identify(t, append(b, "hell"...), "", "cbz", "truncated")
	})
	t.Run("a split archive in one part", func(t *testing.T) {
		z := zipRecords(0, page1)
		z.locals = append([][]byte{[]byte(zipDescriptor)}, z.locals...)
		le.PutUint32(z.central[0][42:], 4)
		identify(t, z.bytes(), "", "cbz")
	})
	t.Run("password", func(t *testing.T) {
		identify(t, zipRecords(zipFlagEncrypted, page1, page2).bytes(), "", "cbz", "encrypted")
		identify(t, zipRecords(zipFlagEncrypted, page1, program).bytes(), "", "zip", "encrypted")
	})
	t.Run("a wrong data descriptor", func(t *testing.T) {
		b := zipOf(t, page1)
		i := bytes.Index(b, []byte(zipDescriptor))
		b[i+8]++
		identify(t, b, "", "cbz", "corrupt")
	})
	t.Run("data descriptors of every shape", func(t *testing.T) {
		body := jpegHead + " with a PK in it, PK\x03\x04 even"
		n := uint32(len(body))
		sizes32 := le.AppendUint32(le.AppendUint32([]byte("crc!"), n), n)
		sizes64 := le.AppendUint64(le.AppendUint64([]byte("crc!"), uint64(n)), uint64(n))
		for _, d := range []string{zipDescriptor + string(sizes32), string(sizes32), zipDescriptor + string(sizes64), string(sizes64)} {
			z := zipRecords(zipFlagDescriptor, zf{"1.jpg", body}, page2)
			clear(z.locals[0][14:26])
			z.locals[0] = append(z.locals[0], d...)
			le.PutUint32(z.central[1][42:], uint32(len(z.locals[0])))
			identify(t, z.bytes(), "", "cbz")
		}
	})
	t.Run("a data descriptor across the scan window", func(t *testing.T) {
		for n := bufSize - 60; n < bufSize+20; n++ {
			z := zipRecords(zipFlagDescriptor, zf{"1.jpg", jpegHead + strings.Repeat("x", n)}, page2)
			sizes := bytes.Clone(z.locals[0][14:26])
			clear(z.locals[0][14:26])
			z.locals[0] = append(append(z.locals[0], zipDescriptor...), sizes...)
			le.PutUint32(z.central[1][42:], uint32(len(z.locals[0])))
			identify(t, z.bytes(), "", "cbz")
		}
	})
	t.Run("ZIP64", func(t *testing.T) {
		z := zipRecords(0, page1, page2)
		n := uint64(len(page1.body))
		extra := le.AppendUint64(le.AppendUint64([]byte{1, 0, 16, 0}, n), n)
		local := z.locals[0]
		le.PutUint64(local[18:], 0xffffffffffffffff)
		le.PutUint16(local[28:], uint16(len(extra)))
		z.locals[0] = append(append(bytes.Clone(local[:35]), extra...), local[35:]...)

		le.PutUint32(z.central[1][42:], 0xffffffff)
		le.PutUint16(z.central[1][30:], 12)
		z.central[1] = le.AppendUint64(append(z.central[1], 1, 0, 8, 0), uint64(len(z.locals[0])))
		end := make([]byte, 56)
		copy(end, zip64End)
		le.PutUint64(end[4:], 44)
		z.central = append(z.central, end, append([]byte(zip64Locator), make([]byte, 16)...))
		identify(t, z.bytes(), "", "cbz")
	})
	t.Run("a length past the end", func(t *testing.T) {
		b := storedZip(page1)
		le.PutUint32(b[18:], 1<<30)
		identify(t, b, "", "cbz", "truncated")
	})
	t.Run("too many members", func(t *testing.T) {
		b := bytes.Repeat(zipRecords(0, page1).locals[0], maxMembers+2)
		if got, err := Identify(bytes.NewReader(b), Options{}); err != nil || !got.Has(Limit) {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}

type rar4Member struct {
	name, body string
	flags      uint16
	packed     bool // as if compressed
}

// rar4Of writes a RAR of the 1.5–4.x format, as RAR 2 does: no end block.
func rar4Of(members ...rar4Member) []byte {
	block := func(kind byte, flags uint16, fields []byte) []byte {
		b := append([]byte{0, 0, kind}, byte(flags), byte(flags>>8))
		b = append(le.AppendUint16(b, uint16(7+len(fields))), fields...)
		le.PutUint16(b, uint16(crc32.ChecksumIEEE(b[2:])))
		return b
	}
	out := append([]byte(rar4Magic), block(rar4Main, 0, make([]byte, 6))...)
	for _, m := range members {
		f := le.AppendUint32(nil, uint32(len(m.body)))
		f = le.AppendUint32(f, uint32(len(m.body)))
		f = append(f, 2)                                                // host OS
		f = le.AppendUint32(f, crc32.ChecksumIEEE([]byte(m.body)))      //
		f = append(le.AppendUint32(f, 0), 20, 0x30)                     // time, version, stored
		f = le.AppendUint32(le.AppendUint16(f, uint16(len(m.name))), 0) // attributes
		if m.packed {
			f[18] = 0x33
		}
		if m.flags&rar4Large != 0 {
			f = append(f, make([]byte, 8)...)
		}
		out = append(append(out, block(rar4File, rar4HasData|m.flags, append(f, m.name...))...), m.body...)
	}
	return out
}

func TestRAR4(t *testing.T) {
	page := rar4Member{name: "001.jpg", body: jpegHead}
	program := rar4Member{name: "002.jpg", body: string(pe())}
	packed := program
	packed.packed = true
	locked := page
	locked.flags = rar4Encrypted
	large := page
	large.flags = rar4Large
	names := page
	names.name, names.flags = "001.jpg\x00\x04\x55\x12", 0x0200
	dir := rar4Member{name: "pages", flags: rar4Directory}
	for _, c := range []struct {
		name    string
		members []rar4Member
		want    []string
	}{
		{"images", []rar4Member{dir, page, large, names}, []string{"cbr"}},
		{"a stored program named as an image", []rar4Member{page, program}, []string{"rar"}},
		{"compressed, the name is all there is", []rar4Member{page, packed}, []string{"cbr"}},
		{"a shortcut", []rar4Member{page, {name: "visit.url", body: "[InternetShortcut]"}}, []string{"rar"}},
		{"password", []rar4Member{locked, page}, []string{"cbr", "encrypted"}},
	} {
		t.Run(c.name, func(t *testing.T) { identify(t, rar4Of(c.members...), "", c.want...) })
	}
	b := rar4Of(page)
	identify(t, append(b, 0x3d, 0x7b, 0x7b, 0x00, 0x40, 0x07, 0x00), "", "cbr")
	identify(t, append(b, make([]byte, 20)...), "", "cbr", "corrupt")
	identify(t, b[:len(b)-1], "", "cbr", "truncated")
}

func TestRAR5Damage(t *testing.T) {
	b := fixture(t, "stored.cbr")
	i := bytes.Index(b, []byte("p2.jpg"))
	b[i]++
	identify(t, b, "comic.cbr", "cbr", "corrupt")
}

func Test7zDamage(t *testing.T) {
	for _, name := range []string{"comic.cb7", "stored.cb7"} {
		b := fixture(t, name)
		last := bytes.Clone(b)
		last[len(b)-1]++
		identify(t, last, "comic.cb7", "7z", "corrupt")
		start := bytes.Clone(b)
		start[20]++
		identify(t, start, "comic.cb7", "7z", "corrupt")
	}
}

// sevenOf wraps an end header in a 7z whose checksums hold.
func sevenOf(header []byte) []byte {
	h := make([]byte, 20)
	le.PutUint64(h[8:], uint64(len(header)))
	le.PutUint32(h[16:], crc32.ChecksumIEEE(header))
	out := le.AppendUint32([]byte(sevenMagic+"\x00\x04"), crc32.ChecksumIEEE(h))
	return append(append(out, h...), header...)
}

// Test7zFalseCounts: a header may count anything, and must not be believed.
func Test7zFalseCounts(t *testing.T) {
	huge := binary.LittleEndian.AppendUint64([]byte{0xff}, 1<<40)
	for name, header := range map[string][]byte{
		"files":   append([]byte{sevenHeader, sevenFiles}, huge...),
		"packs":   append([]byte{sevenHeader, sevenMainStreams, sevenPackInfo, 0}, huge...),
		"folders": append([]byte{sevenHeader, sevenMainStreams, sevenUnpackInfo, sevenFolder}, huge...),
		"nothing": {},
		"no end":  {sevenHeader},
	} {
		want := []string{"7z", "corrupt"}
		if len(header) == 0 {
			want = want[:1]
		}
		t.Run(name, func(t *testing.T) { identify(t, sevenOf(header), "", want...) })
	}
}

func TestLZMA(t *testing.T) {
	var want strings.Builder
	for i := range 4000 {
		fmt.Fprintln(&want, i+1)
	}
	b := fixture(t, "numbers.lzma") // five bytes of properties, the length, the stream
	props, packed := b[:5], b[13:]
	if got, ok := unLZMA(props, packed, want.Len()); !ok || string(got) != want.String() {
		t.Errorf("unpacked %d bytes, %v; want %d", len(got), ok, want.Len())
	}
	if _, ok := unLZMA(props, packed[:len(packed)/2], want.Len()); ok {
		t.Error("half a stream unpacked")
	}
	if _, ok := unLZMA([]byte{0xff, 0, 0, 1, 0}, packed, 10); ok {
		t.Error("properties out of range were taken")
	}
	if _, ok := unLZMA(props, make([]byte, 10), 1<<20); ok {
		t.Error("ten bytes unpacked to a mebibyte")
	}
}
