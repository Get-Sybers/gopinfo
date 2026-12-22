package fileformat

import (
	"bytes"
	"fmt"
	"testing"
)

func at(off int, magic string) []byte { return append(make([]byte, off), magic...) }

func TestSniff(t *testing.T) {
	v7 := make([]byte, 1024)
	copy(v7, "old.txt")
	copy(v7[100:], "0000644\x000000000\x000000000\x0000000000000\x0000000000000\x00")
	var sum int
	for i := range 512 {
		if i >= 148 && i < 156 {
			sum += ' '
		} else {
			sum += int(v7[i])
		}
	}
	copy(v7[148:], fmt.Sprintf("%06o\x00 ", sum))
	pdfInTar := append(bytes.Clone(v7[:512]), "%PDF-1.4\n"...)
	for _, tc := range []struct {
		name string
		head []byte
		want Format
	}{
		{"a tar from before ustar", v7, Tar},
		{"a tar", append(at(257, "ustar"), make([]byte, 250)...), Tar},
		{"a tar of a PDF", pdfInTar, Tar},
		{"an empty zip", append([]byte("PK\x05\x06"), make([]byte, 18)...), ZIP},
		{"a RAR of old", []byte(rar4Magic), RAR},
		{"a RAR 5", []byte(rar5Magic), RAR5},
		{"gzip", []byte("\x1f\x8b\x08\x00"), Gzip},
		{"gzip with a reserved flag", []byte("\x1f\x8b\x08\x80"), Unknown},
		{"bzip2", []byte("BZh91AY&SY"), Bzip2},
		{"xz", []byte("\xfd7zXZ\x00"), XZ},
		{"zstd", []byte("\x28\xb5\x2f\xfd"), Zstd},
		{"lzip", []byte("LZIP\x01"), Lzip},
		{"lz4", []byte("\x04\x22\x4d\x18\x64\x40\xa7"), LZ4},
		{"compress", []byte("\x1f\x9d\x90"), Compress},
		{"a cabinet", append([]byte("MSCF"), append(make([]byte, 21), 1)...), CAB},
		{"ISO 9660", at(isoDescriptors, "\x01CD001"), ISO9660},
		{"UDF", at(isoDescriptors, "\x00BEA01"), UDF},
		{"lzma", fixture(t, "numbers.lzma"), LZMA},
		{"an EPUB", fixture(t, "book.epub"), ZIP},
		{"zeros", make([]byte, SniffLen), Unknown},
		{"text", []byte("BZh is how bzip2 files start"), Unknown},
		{"an MBR", append(make([]byte, 510), 0x55, 0xaa), Unknown},
		{"nothing", nil, Unknown},
	} {
		if got := Sniff(tc.head); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		if got := Detect(bytes.NewReader(tc.head), int64(len(tc.head))); got != tc.want {
			t.Errorf("%s: Detect gives %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestContainerNames(t *testing.T) {
	for _, tc := range []struct{ f, container, compression, tarred Format }{
		{EPUB, ZIP, "", ""},
		{CBR, RAR, "", ""},
		{CB7, SevenZip, "", ""},
		{RAR5, RAR5, "", ""},
		{Tar, Tar, "", ""},
		{Gzip, Gzip, Gzip, TarGzip},
		{TarZ, TarZ, Compress, ""},
		{PDF, "", "", ""},
		{Unknown, "", "", ""},
	} {
		if c, z, w := tc.f.Container(), tc.f.Compression(), tc.f.Tarred(); c != tc.container || z != tc.compression || w != tc.tarred {
			t.Errorf("%s: container %q, compression %q, tarred %q", tc.f, c, z, w)
		}
	}
	identify(t, []byte("\x1f\x8b\x08\x00"), "backup.tgz", "gzip")
	identify(t, []byte("\x1f\x8b\x08\x00"), "backup.tar.bz2", "gzip", "name_mismatch")
	identify(t, fixture(t, "encrypted-names.cbr"), "x.cbr", "rar5", "encrypted")
}

func TestISOSize(t *testing.T) {
	img := append(at(isoDescriptors, "\x01CD001"), make([]byte, isoSector)...)
	le.PutUint32(img[isoDescriptors+80:], 20)
	if got := ISOSize(bytes.NewReader(img)); got != 20*isoSector {
		t.Errorf("ISOSize = %d", got)
	}
	if got := ISOSize(bytes.NewReader(make([]byte, 40<<10))); got != 0 {
		t.Errorf("no image: ISOSize = %d", got)
	}
}
