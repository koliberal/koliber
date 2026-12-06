// Package mobiread reads a Kindle book: a Mobipocket file (.mobi, .prc), a
// KF8 file (.azw3), or the combination of both that KindleGen writes.
//
// It knows nothing about EPUB. It opens the container, undoes the
// compression, puts the text back together the way the author wrote it, and
// hands over HTML documents, the pictures, the table of contents and what the
// file says about the book. Deciding what the book means is the caller's
// business.
//
// Every number in the file is untrusted: a record count, an offset, a length
// or an index entry can point anywhere. Each one is checked before it is
// used, and a file that does not add up is refused rather than read past.
//
// An encrypted book is refused. Its text cannot be read without breaking the
// protection, and nothing here attempts that.
package mobiread

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Errors a caller can tell apart.
var (
	// ErrNotMOBI means the file is not a Mobipocket or KF8 book.
	ErrNotMOBI = errors.New("mobiread: not a Mobipocket or KF8 book")
	// ErrEncrypted means the book carries DRM.
	ErrEncrypted = errors.New("mobiread: the book is encrypted")
	// ErrPrintReplica means the file holds page images of a print book (a
	// Print Replica), not text.
	ErrPrintReplica = errors.New("mobiread: the book is a Print Replica")
	// ErrCorrupt means the file's structure does not add up.
	ErrCorrupt = errors.New("mobiread: the file is damaged")
)

func corrupt(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrCorrupt, fmt.Sprintf(format, args...))
}

// palmDB is the container: a Palm database of numbered records. A Kindle
// book keeps its header in record 0, its text in the records after it, and
// its pictures and indexes after the text.
type palmDB struct {
	name    string
	ident   string // type and creator, "BOOKMOBI" for a Kindle book
	records [][]byte
}

const palmHeaderLen = 78

func parsePalmDB(data []byte) (*palmDB, error) {
	if len(data) < palmHeaderLen {
		return nil, ErrNotMOBI
	}
	db := &palmDB{
		name:  cString(data[:32]),
		ident: string(data[60:68]),
	}
	if db.ident != "BOOKMOBI" {
		return nil, ErrNotMOBI
	}
	n := int(binary.BigEndian.Uint16(data[76:78]))
	if n == 0 {
		return nil, corrupt("no records")
	}
	table := palmHeaderLen + 8*n
	if table > len(data) {
		return nil, corrupt("record table runs past the end of the file")
	}
	offsets := make([]int, n+1)
	for i := 0; i < n; i++ {
		offsets[i] = int(binary.BigEndian.Uint32(data[palmHeaderLen+8*i:]))
	}
	offsets[n] = len(data)
	for i := 0; i < n; i++ {
		if offsets[i] < table || offsets[i] > offsets[i+1] {
			return nil, corrupt("record %d lies outside the file", i)
		}
	}
	db.records = make([][]byte, n)
	for i := 0; i < n; i++ {
		db.records[i] = data[offsets[i]:offsets[i+1]]
	}
	return db, nil
}

// record returns record i, or an error naming what was looked for.
func (db *palmDB) record(i int, what string) ([]byte, error) {
	if i < 0 || i >= len(db.records) {
		return nil, corrupt("%s points at record %d of %d", what, i, len(db.records))
	}
	return db.records[i], nil
}

func cString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// be is a bounds-checked big-endian reader over one record.
type be []byte

func (b be) u16(off int) (uint16, bool) {
	if off < 0 || off+2 > len(b) {
		return 0, false
	}
	return binary.BigEndian.Uint16(b[off:]), true
}

func (b be) u32(off int) (uint32, bool) {
	if off < 0 || off+4 > len(b) {
		return 0, false
	}
	return binary.BigEndian.Uint32(b[off:]), true
}

func (b be) slice(off, n int) ([]byte, bool) {
	if off < 0 || n < 0 || off+n > len(b) || off+n < off {
		return nil, false
	}
	return b[off : off+n], true
}
