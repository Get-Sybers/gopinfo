package fileformat

// examineMP4 names an ISO base media file by its brand, and goes through its
// boxes to the end.
func examineMP4(s *source, r *Result) error {
	h, err := s.peek(8)
	if err != nil {
		return err
	}
	size := be.Uint32(h)
	if size < 16 || size > 4096 {
		return corruptf("an ftyp box of %d bytes", size)
	}
	b, err := s.read(int(size))
	if err != nil {
		return err
	}
	r.Format = brandFormat(b[8:])
	indexed := false // by a moov box: without it nothing in the file is found
	var end int64    // of the boxes gone into so far
	short := truncatedf("the file ends inside one of its boxes")
	for {
		at := s.off
		h, err := s.peek(16)
		if err != nil && len(h) < 16 {
			return err
		}
		if len(h) == 0 || at == s.size {
			break
		}
		if len(h) < 8 {
			return short
		}
		size, kind, head := uint64(be.Uint32(h)), string(h[4:8]), int64(8)
		if size == 0 && kind == "\x00\x00\x00\x00" {
			break // padding
		}
		if size == 1 && len(h) == 16 {
			size, head = be.Uint64(h[8:]), 16
		}
		if size == 0 { // to the end of the file
			break
		}
		if size < uint64(head) {
			return corruptf("a box of %d bytes at offset %d", size, at)
		}
		if s.size >= 0 && offset(size) > s.size-at {
			return short
		}
		switch kind {
		case "moov":
			indexed = true
			fallthrough
		case "trak", "mdia", "minf", "stbl": // on to what is in it
			end = max(end, at+offset(size))
			err = s.skip(head)
		case "stsd":
			b, perr := s.peek(24)
			if len(b) == 24 {
				switch entry := string(b[20:]); entry {
				case "drms", "enca", "encv", "aavd":
					r.signal(Encrypted, "a track is DRM-protected (sample entry %q)", entry)
				}
			} else if perr != nil {
				return perr
			}
			err = s.skip(offset(size))
		default:
			err = s.skip(offset(size))
		}
		if isEnd(err) {
			return short
		}
		if err != nil {
			return err
		}
	}
	if s.off < end {
		return short
	}
	if !indexed {
		return truncatedf("the file ends without its moov box")
	}
	return nil
}

// brandFormat reads an ftyp box: the major brand, a version, the compatible
// brands. A file of a general brand that lists an audio one is audio, but not
// beside a video or QuickTime brand: iTunes lists M4A in its films too.
func brandFormat(b []byte) Format {
	switch string(b[:4]) {
	case "M4B ":
		return M4B
	case "M4A ":
		return M4A
	}
	f := MP4
	for i := 0; i+4 <= len(b); i += 4 {
		if i == 4 {
			continue
		}
		switch string(b[i : i+4]) {
		case "M4V ", "M4VH", "M4VP", "qt  ":
			return MP4
		case "M4B ":
			f = M4B
		case "M4A ":
			if f == MP4 {
				f = M4A
			}
		}
	}
	return f
}

// mpegFrame is the header of an MPEG audio layer III frame.
type mpegFrame struct {
	size    int // of the frame
	side    int // of the side information, where a Xing header follows
	version byte
	rate    byte // sampling rate index
}

var layer3Rates = [2][15]int{ // kbit/s, MPEG 1 and MPEG 2/2.5; index 0 is free format
	{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320},
	{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
}

func readFrame(b []byte) (f mpegFrame, ok bool) {
	if len(b) < 4 || b[0] != 0xff || b[1]&0xe0 != 0xe0 {
		return f, false
	}
	f.version, f.rate = b[1]>>3&3, b[2]>>2&3 // version 3 is MPEG 1, 2 MPEG 2, 0 MPEG 2.5
	layer, bitrate, mono := b[1]>>1&3, b[2]>>4, b[3]>>6 == 3
	if f.version == 1 || layer != 1 || bitrate == 0 || bitrate == 15 || f.rate == 3 {
		return f, false
	}
	hz := [3]int{44100, 48000, 32000}[f.rate]
	low, samples := 0, 144
	f.side = 32
	if mono {
		f.side = 17
	}
	if f.version != 3 {
		low, samples = 1, 72
		hz /= 2
		f.side = 17
		if mono {
			f.side = 9
		}
		if f.version == 0 {
			hz /= 2
		}
	}
	f.size = samples*1000*layer3Rates[low][bitrate]/hz + int(b[2]>>1&1)
	return f, true
}

// frameAt reads a frame that another of its kind follows: eleven set bits
// alone are too common to go by.
func frameAt(b []byte) (mpegFrame, bool) {
	f, ok := readFrame(b)
	if !ok || f.size > len(b) {
		return f, false
	}
	next, ok := readFrame(b[f.size:])
	return f, ok && next.version == f.version && next.rate == f.rate
}

// id3Size is the length of an ID3v2 tag with its header, 0 when there is none.
func id3Size(b []byte) int64 {
	if !hasAt(b, 0, "ID3") || len(b) < 10 || b[3] < 2 || b[3] > 4 {
		return 0
	}
	size := int64(10)
	if b[3] == 4 && b[5]&0x10 != 0 {
		size += 10 // a footer
	}
	for i, c := range b[6:10] {
		if c >= 0x80 {
			return 0
		}
		size += int64(c) << (7 * (3 - i))
	}
	return size
}

func isMP3(head []byte) bool {
	if id3Size(head) > 0 {
		return true
	}
	_, ok := frameAt(head)
	return ok
}

// examineMP3 finds the first frame behind the tag. A Xing or Info header in
// it gives the length of the audio, the one length an MP3 can have.
func examineMP3(s *source, r *Result) error {
	for {
		h, err := s.peek(10)
		if err != nil {
			return err
		}
		tag := id3Size(h)
		if tag == 0 {
			break
		}
		if err := s.skip(tag); err != nil {
			if isEnd(err) {
				return truncatedf("the ID3 tag runs past the end of the file")
			}
			return err
		}
	}
	b, err := s.peek(bufSize)
	if err != nil && len(b) < bufSize {
		return err
	}
	if hasAt(b, 0, "fLaC") || len(b) > 1 && b[0] == 0xff && b[1]&0xf6 == 0xf0 {
		r.Format = Unknown // FLAC and AAC streams carry ID3 tags too
		return nil
	}
	at, f, ok := 0, mpegFrame{}, false
	for ; at < len(b) && !ok; at++ {
		if b[at] == 0xff {
			f, ok = frameAt(b[at:])
		}
	}
	at--
	if first, began := readFrame(b); len(b) == 0 || began && first.size != len(b) && first.size+4 > len(b) {
		return truncatedf("the file ends inside its first frame")
	}
	if !ok {
		return corruptf("no MPEG audio follows the ID3 tag")
	}
	x := b[at+4+f.side:]
	if !(hasAt(x, 0, "Xing") || hasAt(x, 0, "Info")) || len(x) < 16 || be.Uint32(x[4:])&2 == 0 {
		return nil
	}
	n := x[8:]
	if be.Uint32(x[4:])&1 != 0 {
		n = x[12:] // behind the number of frames
	}
	// encoders differ by a tag or a frame in what they count
	const slack = 2048
	audio := int64(be.Uint32(n))
	if err := s.skip(int64(at) + max(audio-slack, 0)); err != nil {
		if isEnd(err) {
			return truncatedf("the MP3's header gives %d bytes of audio, more than are there", audio)
		}
		return err
	}
	return nil
}
