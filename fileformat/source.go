package fileformat

import (
	"bufio"
	"errors"
	"io"
	"math"
)

// bufSize is the buffer of a source, and so the most peek can show.
const bufSize = 64 << 10

var errMaxRead = &damageError{Limit, "Options.MaxRead was reached before the end of the file"}

func isEnd(err error) bool { return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) }

// source reads a file forwards. A read past the end is io.ErrUnexpectedEOF.
type source struct {
	br   *bufio.Reader
	lim  *limiter
	seek io.Seeker // nil for a stream
	base int64     // where in seek the file starts
	off  int64
	size int64 // -1 when not known
}

// limiter ends r with errMaxRead once left bytes are read. One byte more
// tells whether that was the end anyway.
type limiter struct {
	r    io.Reader
	left int64
}

func (l *limiter) Read(p []byte) (int, error) {
	if l.left > 0 {
		n, err := l.r.Read(p[:min(int64(len(p)), l.left)])
		l.left -= int64(n)
		return n, err
	}
	if n, err := io.ReadFull(l.r, make([]byte, 1)); n == 0 {
		return 0, err
	}
	return 0, errMaxRead
}

func newSource(r io.Reader, opts Options) *source {
	s := &source{size: -1, lim: &limiter{r: r, left: opts.MaxRead}}
	if opts.MaxRead <= 0 {
		s.lim.left = DefaultMaxRead
	}
	if opts.Size > 0 {
		s.size = opts.Size
	}
	// a pipe is an *os.File too: only a seek that works makes a file, and one
	// that finds no length (as under /proc) does not
	if sk, ok := r.(io.Seeker); ok {
		if at, err := sk.Seek(0, io.SeekCurrent); err == nil {
			end, err := sk.Seek(0, io.SeekEnd)
			if _, back := sk.Seek(at, io.SeekStart); err == nil && back == nil && end > at {
				s.seek, s.base, s.size = sk, at, end-at
			}
		}
	}
	s.br = bufio.NewReaderSize(s.lim, bufSize)
	return s
}

func (s *source) restore() error {
	if s.seek == nil {
		return nil
	}
	_, err := s.seek.Seek(s.base, io.SeekStart)
	return err
}

// peek shows up to n bytes ahead, fewer only at the end of the file or with
// the error that kept it from more.
func (s *source) peek(n int) ([]byte, error) {
	b, err := s.br.Peek(min(n, bufSize))
	if isEnd(err) {
		err = nil
	}
	return b, err
}

// read returns the next n bytes, a number the caller has bounded.
func (s *source) read(n int) ([]byte, error) {
	if s.size >= 0 && int64(n) > s.size-s.off {
		return nil, io.ErrUnexpectedEOF
	}
	b := make([]byte, n)
	got, err := io.ReadFull(s.br, b)
	s.off += int64(got)
	if isEnd(err) {
		err = io.ErrUnexpectedEOF
	}
	return b, err
}

// skip passes over n bytes; not all of them there is io.ErrUnexpectedEOF.
func (s *source) skip(n int64) error {
	if s.size >= 0 && n > s.size-s.off {
		return io.ErrUnexpectedEOF
	}
	if s.seek != nil && n > int64(s.br.Buffered()) {
		if _, err := s.seek.Seek(s.base+s.off+n, io.SeekStart); err != nil {
			return err
		}
		s.br.Reset(s.lim)
		s.off += n
		return nil
	}
	for n > 0 {
		got, err := s.br.Discard(int(min(n, 1<<30)))
		s.off += int64(got)
		n -= int64(got)
		if isEnd(err) {
			return io.ErrUnexpectedEOF
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// skipTo passes to the absolute offset at, which must not lie behind.
func (s *source) skipTo(at int64) error {
	if at < s.off {
		return corruptf("an offset points backwards, to byte %d", at)
	}
	return s.skip(at - s.off)
}

// tail reads to the end and returns up to the last n bytes.
func (s *source) tail(n int) ([]byte, error) {
	if s.size >= 0 && s.size-s.off > int64(n) {
		if err := s.skip(s.size - s.off - int64(n)); err != nil {
			return nil, err
		}
	}
	var buf []byte
	chunk := make([]byte, bufSize)
	for {
		got, err := io.ReadFull(s.br, chunk)
		s.off += int64(got)
		buf = append(buf, chunk[:got]...)
		if len(buf) > n {
			buf = append(buf[:0], buf[len(buf)-n:]...)
		}
		if isEnd(err) {
			return buf, nil
		}
		if err != nil {
			return buf, err
		}
	}
}

// scan searches forward for a place that match accepts. match gets a window
// and an index of token in it, with behind bytes in front of the index and
// ahead bytes from it on as far as the file has them, and returns how many
// bytes to pass over from the index, or -1 to go on.
func (s *source) scan(token string, behind, ahead int, match func(win []byte, i int) int) error {
	for {
		win, err := s.peek(bufSize)
		if err != nil && len(win) < bufSize {
			return errors.Join(s.skip(int64(len(win))), err)
		}
		last := len(win) < bufSize
		for i := index(win, token, 0); i >= 0 && (last || i <= len(win)-ahead); i = index(win, token, i+1) {
			if n := match(win, i); n >= 0 {
				return s.skip(int64(i + n))
			}
		}
		if last {
			_ = s.skip(int64(len(win)))
			return io.ErrUnexpectedEOF
		}
		if err := s.skip(int64(len(win) - ahead - behind)); err != nil {
			return err
		}
	}
}

// offset makes a length or offset of the file's own usable: one past int64 is
// past the end of any file.
func offset(u uint64) int64 { return int64(min(u, math.MaxInt64/4)) }
