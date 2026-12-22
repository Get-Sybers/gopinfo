package fileformat

import "bytes"

// The LZMA decoder below exists for one thing: a 7z directory, which 7-Zip
// packs, and which the standard library has no reader for. The output is
// small and its length known, so it is its own dictionary.

const (
	lzmaTop      = 1 << 24
	lzmaBitModel = 11
	lzmaMoveBits = 5
	lzmaInit     = 1 << (lzmaBitModel - 1)
	lzmaMinMatch = 2
	lzmaStates   = 12
)

type rangeDecoder struct {
	in        []byte
	rng, code uint32
	over      int // bytes asked for past the end
}

func (d *rangeDecoder) normalise() {
	if d.rng < lzmaTop {
		d.rng <<= 8
		d.code <<= 8
		if len(d.in) == 0 {
			d.over++
			return
		}
		d.code |= uint32(d.in[0])
		d.in = d.in[1:]
	}
}

func (d *rangeDecoder) bit(prob *uint16) uint32 {
	bound := (d.rng >> lzmaBitModel) * uint32(*prob)
	var b uint32
	if d.code < bound {
		*prob += (1<<lzmaBitModel - *prob) >> lzmaMoveBits
		d.rng = bound
	} else {
		*prob -= *prob >> lzmaMoveBits
		d.code -= bound
		d.rng -= bound
		b = 1
	}
	d.normalise()
	return b
}

// direct reads n bits of even odds.
func (d *rangeDecoder) direct(n uint32) (v uint32) {
	for range n {
		d.rng >>= 1
		b := uint32(0)
		if d.code >= d.rng {
			d.code -= d.rng
			b = 1
		}
		d.normalise()
		v = v<<1 | b
	}
	return v
}

// tree reads n bits, high first, each under the odds of those before it.
func (d *rangeDecoder) tree(probs []uint16, n uint32) uint32 {
	m := uint32(1)
	for range n {
		m = m<<1 | d.bit(&probs[m])
	}
	return m - 1<<n
}

// reverse is tree with the low bit first; probs is indexed from base.
func (d *rangeDecoder) reverse(probs []uint16, base int, n uint32) (v uint32) {
	m := 1
	for i := range n {
		b := d.bit(&probs[base+m])
		m = m<<1 | int(b)
		v |= b << i
	}
	return v
}

func newProbs(n int) []uint16 {
	p := make([]uint16, n)
	for i := range p {
		p[i] = lzmaInit
	}
	return p
}

type lengthDecoder struct {
	choice, choice2 uint16
	low, mid        [16][]uint16
	high            []uint16
}

func newLengths() *lengthDecoder {
	l := &lengthDecoder{choice: lzmaInit, choice2: lzmaInit, high: newProbs(256)}
	for i := range l.low {
		l.low[i], l.mid[i] = newProbs(8), newProbs(8)
	}
	return l
}

func (l *lengthDecoder) read(d *rangeDecoder, pos uint32) uint32 {
	if d.bit(&l.choice) == 0 {
		return d.tree(l.low[pos], 3)
	}
	if d.bit(&l.choice2) == 0 {
		return 8 + d.tree(l.mid[pos], 3)
	}
	return 16 + d.tree(l.high, 8)
}

// unLZMA unpacks a raw LZMA stream of size bytes, given its five property
// bytes; false when it is damaged.
func unLZMA(props, in []byte, size int) ([]byte, bool) {
	if len(props) != 5 || props[0] >= 9*5*5 || len(in) < 5 || in[0] != 0 {
		return nil, false
	}
	lc, lp, pb := uint32(props[0]%9), uint32(props[0]/9%5), uint32(props[0]/45)
	d := &rangeDecoder{in: in[5:], rng: 0xffffffff, code: be.Uint32(in[1:])}

	literals := newProbs(0x300 << (lc + lp))
	isMatch, isRep0Long := newProbs(lzmaStates<<4), newProbs(lzmaStates<<4)
	isRep, isRepG0 := newProbs(lzmaStates), newProbs(lzmaStates)
	isRepG1, isRepG2 := newProbs(lzmaStates), newProbs(lzmaStates)
	slots := [4][]uint16{newProbs(64), newProbs(64), newProbs(64), newProbs(64)}
	distances, align := newProbs(1+128-14), newProbs(16)
	lengths, repLengths := newLengths(), newLengths()

	var out bytes.Buffer // grows with what is there, not with what is claimed
	var state, rep0, rep1, rep2, rep3 uint32
	for out.Len() < size {
		if d.over > 4 {
			return nil, false
		}
		b := out.Bytes()
		pos := uint32(len(b)) & (1<<pb - 1)
		if d.bit(&isMatch[state<<4+pos]) == 0 {
			prev := uint32(0)
			if len(b) > 0 {
				prev = uint32(b[len(b)-1])
			}
			at := (uint32(len(b))&(1<<lp-1))<<lc + prev>>(8-lc)
			probs := literals[0x300*at:][:0x300]
			sym := uint32(1)
			if state >= 7 {
				if int(rep0) >= len(b) {
					return nil, false
				}
				match := uint32(b[len(b)-int(rep0)-1])
				for sym < 0x100 {
					mb := match >> 7 & 1
					match <<= 1
					bit := d.bit(&probs[(1+mb)<<8+sym])
					sym = sym<<1 | bit
					if mb != bit {
						break
					}
				}
			}
			for sym < 0x100 {
				sym = sym<<1 | d.bit(&probs[sym])
			}
			out.WriteByte(byte(sym))
			switch {
			case state < 4:
				state = 0
			case state < 10:
				state -= 3
			default:
				state -= 6
			}
			continue
		}
		var length uint32
		if d.bit(&isRep[state]) != 0 {
			if len(b) == 0 {
				return nil, false
			}
			if d.bit(&isRepG0[state]) == 0 {
				if d.bit(&isRep0Long[state<<4+pos]) == 0 { // one byte again
					if int(rep0) >= len(b) {
						return nil, false
					}
					out.WriteByte(b[len(b)-int(rep0)-1])
					state = after(state, 9)
					continue
				}
			} else {
				dist := rep1
				if d.bit(&isRepG1[state]) != 0 {
					dist = rep2
					if d.bit(&isRepG2[state]) != 0 {
						dist = rep3
						rep3 = rep2
					}
					rep2 = rep1
				}
				rep1, rep0 = rep0, dist
			}
			length = repLengths.read(d, pos)
			state = after(state, 8)
		} else {
			rep3, rep2, rep1 = rep2, rep1, rep0
			length = lengths.read(d, pos)
			state = after(state, 7)
			slot := d.tree(slots[min(length, 3)], 6)
			rep0 = slot
			if slot >= 4 {
				n := slot>>1 - 1
				rep0 = (2 | slot&1) << n
				if slot < 14 {
					rep0 += d.reverse(distances, int(rep0-slot), n)
				} else {
					rep0 += d.direct(n-4) << 4
					rep0 += d.reverse(align, 0, 4)
				}
			}
			if rep0 == 0xffffffff { // the end mark, before the end
				return nil, false
			}
		}
		if uint64(rep0) >= uint64(len(b)) {
			return nil, false
		}
		from := len(b) - int(rep0) - 1
		for i := range min(int(length)+lzmaMinMatch, size-len(b)) {
			out.WriteByte(out.Bytes()[from+i])
		}
	}
	return out.Bytes(), true
}

// after is the state behind a match, a repeat or a single byte again: next
// when a literal came before, three on when none did.
func after(state, next uint32) uint32 {
	if state < 7 {
		return next
	}
	if next == 9 {
		return 11
	}
	return next + 3
}
