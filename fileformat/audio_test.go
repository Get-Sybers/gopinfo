package fileformat

import (
	"bytes"
	"strings"
	"testing"
)

func box(kind string, parts ...string) string {
	body := strings.Join(parts, "")
	return string(be.AppendUint32(nil, uint32(8+len(body)))) + kind + body
}

func track(entry string) string {
	stsd := box("stsd", "\x00\x00\x00\x00\x00\x00\x00\x01", box(entry, strings.Repeat("\x00", 28)))
	return box("trak", box("tkhd", "header"), box("mdia", box("minf", box("stbl", stsd))))
}

func TestMP4(t *testing.T) {
	moov := box("moov", track("mp4a"))
	for _, c := range []struct {
		name, data string
		want       []string
	}{
		{"M4B", box("ftyp", "M4B \x00\x00\x00\x00") + moov, []string{"m4b"}},
		{"M4A", box("ftyp", "M4A \x00\x00\x00\x00M4A mp42") + moov, []string{"m4a"}},
		{"M4B among the compatible", box("ftyp", "mp42\x00\x00\x00\x00isomM4A M4B ") + moov, []string{"m4b"}},
		{"M4A among the compatible", box("ftyp", "mp42\x00\x00\x00\x00isomM4A ") + moov, []string{"m4a"}},
		{"a film", box("ftyp", "M4V \x00\x00\x00\x01M4V M4A mp42") + moov, []string{"mp4"}},
		{"the version is no brand", box("ftyp", "isomM4B isom") + moov, []string{"mp4"}},

		{"FairPlay", box("ftyp", "M4B \x00\x00\x00\x00") + box("moov", track("mp4a"), track("drms")), []string{"m4b", "encrypted"}},
		{"index at the end", box("ftyp", "M4B \x00\x00\x00\x00") + box("mdat", "sound") + moov, []string{"m4b"}},
		{"64-bit length", box("ftyp", "M4B \x00\x00\x00\x00") + moov + "\x00\x00\x00\x01mdat\x00\x00\x00\x00\x00\x00\x00\x15sound", []string{"m4b"}},
		{"to the end", box("ftyp", "M4B \x00\x00\x00\x00") + moov + "\x00\x00\x00\x00mdatsound", []string{"m4b"}},
		{"padded", box("ftyp", "M4B \x00\x00\x00\x00") + moov + strings.Repeat("\x00", 100), []string{"m4b"}},
		{"never finished", box("ftyp", "M4B \x00\x00\x00\x00") + box("mdat", "sound"), []string{"m4b", "truncated"}},
		{"a box too short", box("ftyp", "M4B \x00\x00\x00\x00") + "\x00\x00\x00\x03moov", []string{"m4b", "corrupt"}},
		{"an ftyp too long", "\x7f\x00\x00\x00ftypM4B ", []string{"mp4", "corrupt"}},
	} {
		t.Run(c.name, func(t *testing.T) { identify(t, []byte(c.data), "", c.want...) })
	}
}

func TestMP3(t *testing.T) {
	b := fixture(t, "book.mp3")
	audio := b[id3Size(b):]
	identify(t, audio, "book.mp3", "mp3")                                                               // no tag
	identify(t, append(bytes.Clone(b[:id3Size(b)]), b...), "", "mp3")                                   // two
	identify(t, append(append(bytes.Clone(b[:id3Size(b)]), make([]byte, 700)...), audio...), "", "mp3") // padding outside the tag
	identify(t, b[:20], "", "mp3", "truncated")
	identify(t, b[:id3Size(b)], "", "mp3", "truncated")
	identify(t, append(bytes.Clone(b[:id3Size(b)]), "no audio at all"...), "", "mp3", "corrupt")

	for _, c := range []struct {
		head string
		size int
	}{
		{"\xff\xfb\x90\x00", 417}, // MPEG 1, 128 kbit/s, 44.1 kHz
		{"\xff\xfb\x92\x00", 418}, // padded
		{"\xff\xf3\x80\xc0", 208}, // MPEG 2, 64 kbit/s, 22.05 kHz
		{"\xff\xe3\x80\xc0", 417}, // MPEG 2.5, 11.025 kHz
	} {
		if f, ok := readFrame([]byte(c.head)); !ok || f.size != c.size {
			t.Errorf("% x: %+v, %v; want size %d", c.head, f, ok, c.size)
		}
	}
	for _, head := range []string{"\xff\xfd\x90\x00", "\xff\xeb\x90\x00", "\xff\xfb\xf0\x00", "\xff\xfb\x9c\x00", "\xff\xfb"} {
		if f, ok := readFrame([]byte(head)); ok {
			t.Errorf("% x read as a layer III frame, %+v", head, f)
		}
	}
}
