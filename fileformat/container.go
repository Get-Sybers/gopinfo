package fileformat

import (
	"io"
	"strconv"
	"strings"
)

// isoDescriptors is where the volume descriptors of ISO 9660 and UDF begin.
const (
	isoSector      = 2048
	isoDescriptors = 16 * isoSector
)

func isGzip(head []byte) bool { // deflate, and no reserved flag
	return hasAt(head, 0, "\x1f\x8b\x08") && len(head) > 3 && head[3]&0xe0 == 0
}

func isBzip2(head []byte) bool {
	return hasAt(head, 0, "BZh") && len(head) > 3 && head[3] >= '1' && head[3] <= '9' &&
		(hasAt(head, 4, "\x31\x41\x59\x26\x53\x59") || hasAt(head, 4, "\x17\x72\x45\x38\x50\x90")) // a block, or an empty stream
}

func isLZ4(head []byte) bool {
	if len(head) <= 6 {
		return false
	}
	m := le.Uint32(head)
	return m == 0x184d2204 || m == 0x184c2102 || m&^0xf == 0x184d2a50 // a frame, a legacy one, one to skip
}

func isCompress(head []byte) bool { // no reserved flag, 9 to 16 bits
	return hasAt(head, 0, "\x1f\x9d") && len(head) > 2 && head[2]&0x60 == 0 && head[2]&0x1f >= 9 && head[2]&0x1f <= 16
}

func isCAB(head []byte) bool { // a reserved field, and the major version
	return hasAt(head, 0, "MSCF\x00\x00\x00\x00") && len(head) > 25 && head[25] == 1
}

// isLZMA recognises the header of a .lzma file. It has no magic: the
// properties, a dictionary size of a form the encoders write, a plausible
// unpacked size or none, and the zero byte every range coder starts with have
// to come together.
func isLZMA(head []byte) bool {
	if len(head) < 18 || head[0] >= 9*5*5 || head[13] != 0 {
		return false
	}
	if lc, lp := head[0]%9, head[0]/9%5; lc+lp > 4 {
		return false
	}
	dict, size := le.Uint32(head[1:]), le.Uint64(head[5:])
	top := dict
	for top&(top-1) != 0 {
		top &= top - 1
	}
	if dict < 4<<10 || dict != top && dict != top|top>>1 && dict != 1<<32-1 {
		return false
	}
	return size == 1<<64-1 || size > 0 && size < 1<<38
}

// isTar reports a tar header block: the ustar magic, or — a pre-POSIX tar has
// none — a name and a header checksum that adds up.
func isTar(b []byte) bool {
	if len(b) < 512 {
		return false
	}
	if string(b[257:262]) == "ustar" {
		return true
	}
	if b[0] == 0 {
		return false
	}
	want, err := strconv.ParseInt(strings.Trim(string(b[148:156]), " \x00"), 8, 32)
	if err != nil {
		return false
	}
	var sum int64
	for i, c := range b[:512] {
		if i >= 148 && i < 156 {
			c = ' '
		}
		sum += int64(c)
	}
	return sum == want
}

// Detect is Sniff over the head of a file.
func Detect(ra io.ReaderAt, size int64) Format {
	head := make([]byte, max(0, min(size, SniffLen)))
	n, _ := ra.ReadAt(head, 0)
	return Sniff(head[:n])
}

// ISOSize is the length an ISO 9660 image declares in its volume descriptor,
// 0 when there is none. A file much longer than it is a device the image was
// once written to, not the image.
func ISOSize(ra io.ReaderAt) int64 {
	var b [isoSector]byte
	if _, err := ra.ReadAt(b[:], isoDescriptors); err != nil || !hasAt(b[:], 1, "CD001") {
		return 0
	}
	return int64(le.Uint32(b[80:])) * isoSector
}
