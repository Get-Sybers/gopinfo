package fileformat

// palmDB is the record table of a PalmDB: where each record starts.
type palmDB []int64

func readPalmDB(s *source) (palmDB, error) {
	h, err := s.read(78)
	if err != nil {
		return nil, err
	}
	n := int(be.Uint16(h[76:]))
	if n == 0 {
		return nil, corruptf("the PalmDB has no records")
	}
	b, err := s.read(8 * n)
	if err != nil {
		return nil, truncatedf("the file ends inside the PalmDB record table")
	}
	db := make(palmDB, n)
	for i := range db {
		db[i] = int64(be.Uint32(b[8*i:]))
		if i > 0 && db[i] < db[i-1] {
			return nil, corruptf("PalmDB record %d starts before the one in front of it", i)
		}
	}
	if db[0] < s.off {
		return nil, corruptf("PalmDB record 0 starts inside the record table")
	}
	return db, nil
}

// checkEnd goes to the last record, the furthest thing the table points at.
func (db palmDB) checkEnd(s *source) error {
	last := db[len(db)-1]
	err := s.skipTo(last)
	if isEnd(err) {
		return truncatedf("the PalmDB record table points to byte %d, past the end of the file", last)
	}
	return err
}

// examinePalmDoc: the field that is a MOBI's encryption type is part of the
// reading position here, so it says nothing.
func examinePalmDoc(s *source, _ *Result) error {
	db, err := readPalmDB(s)
	if err != nil {
		return err
	}
	return db.checkEnd(s)
}

func examineMOBI(s *source, r *Result) error {
	db, err := readPalmDB(s)
	if err != nil {
		return err
	}
	if err := s.skipTo(db[0]); err != nil {
		return errOr(db.checkEnd(s), err)
	}
	length := int64(bufSize)
	if len(db) > 1 {
		length = min(length, db[1]-db[0])
	}
	b, err := s.peek(int(length))
	if err != nil && len(b) < 40 {
		return err
	}
	if len(b) < 40 || !hasAt(b, 16, "MOBI") {
		return errOr(db.checkEnd(s), corruptf("PalmDB record 0 holds no MOBI header"))
	}
	switch kind := be.Uint16(b[12:]); kind {
	case 0:
	case 1, 2:
		r.signal(Encrypted, "Mobipocket DRM, encryption type %d", kind)
	default:
		r.signal(Encrypted, "encryption type %d", kind)
	}
	if be.Uint32(b[36:]) == 8 {
		r.Format = KF8
		return db.checkEnd(s)
	}
	// the record in front of a joined KF8 part holds the word BOUNDARY
	if k := kf8Record(b); k > 0 && k < len(db) {
		if err := s.skipTo(db[k-1]); err != nil {
			return errOr(db.checkEnd(s), err)
		}
		mark, err := s.peek(8)
		if string(mark) == "BOUNDARY" {
			r.Format = MOBIKF8
		} else if err != nil {
			return err
		}
	}
	return db.checkEnd(s)
}

// errOr is the better explanation, err, when there is one.
func errOr(err, other error) error {
	if err != nil {
		return err
	}
	return other
}

// kf8Record is the record a joined KF8 part starts at, by EXTH record 121; 0
// when there is none.
func kf8Record(b []byte) int {
	if len(b) < 132 || be.Uint32(b[128:])&0x40 == 0 {
		return 0
	}
	at := 16 + uint64(be.Uint32(b[20:]))
	if at+12 > uint64(len(b)) || !hasAt(b, int(at), "EXTH") {
		return 0
	}
	x := cursor{b: b[at+8:]}
	for range be.Uint32(x.take(4)) {
		h := x.take(8)
		if h == nil || be.Uint32(h[4:]) < 8 {
			return 0
		}
		v := x.take(uint64(be.Uint32(h[4:])) - 8)
		if be.Uint32(h) == 121 && len(v) == 4 && be.Uint32(v) != 0xffffffff {
			return int(be.Uint32(v))
		}
	}
	return 0
}
