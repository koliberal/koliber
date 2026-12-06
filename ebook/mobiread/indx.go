package mobiread

// The indexes.
//
// A KF8 book keeps the map of its own text in INDX records: the skeleton of
// each original file, the fragments that fill it, the table of contents and
// the guide. Each index is a main INDX record naming a tag table (TAGX),
// followed by INDX records of entries, followed by CTOC records holding the
// strings the entries refer to by offset.
//
// An entry is a short name and a set of tagged values. Which tags are
// present is said by control bytes at the start of the entry, masked
// according to the tag table; the values themselves are variable-width
// integers, seven bits to a byte, the last byte flagged by its high bit.

type indexEntry struct {
	name string
	tags map[int][]int
}

type index struct {
	entries []indexEntry
	// strings are the CTOC strings by their offset.
	strings map[int]string
}

type tagDef struct {
	tag, perEntry, mask, end int
}

// maxIndexEntries bounds one index, so a crafted count cannot make the
// reader allocate without end.
const maxIndexEntries = 1 << 20

func readIndex(db *palmDB, at int, what string) (*index, error) {
	main, err := db.record(at, what)
	if err != nil {
		return nil, err
	}
	hdr, err := parseINDXHeader(main, what, true)
	if err != nil {
		return nil, err
	}
	tags, controlBytes, err := readTagTable(main, hdr.length, what)
	if err != nil {
		return nil, err
	}

	idx := &index{strings: map[int]string{}}
	// The string records follow the entry records.
	base := 0
	for j := 0; j < hdr.ctocCount; j++ {
		rec, err := db.record(at+hdr.count+1+j, what+" strings")
		if err != nil {
			return nil, err
		}
		for off, s := range readCTOC(rec) {
			idx.strings[base+off] = s
		}
		base += 0x10000
	}

	for i := 1; i <= hdr.count; i++ {
		rec, err := db.record(at+i, what)
		if err != nil {
			return nil, err
		}
		h, err := parseINDXHeader(rec, what, false)
		if err != nil {
			return nil, err
		}
		r := be(rec)
		if magic, ok := r.slice(h.start, 4); !ok || string(magic) != "IDXT" {
			return nil, corrupt("%s has no entry table", what)
		}
		positions := make([]int, 0, h.count+1)
		for j := 0; j < h.count; j++ {
			p, ok := r.u16(h.start + 4 + 2*j)
			if !ok {
				return nil, corrupt("%s entry table is short", what)
			}
			positions = append(positions, int(p))
		}
		positions = append(positions, h.start)
		for j := 0; j < h.count; j++ {
			start, end := positions[j], positions[j+1]
			if start >= end || end > len(rec) {
				return nil, corrupt("%s entry %d lies outside its record", what, j)
			}
			nameLen := int(rec[start])
			name, ok := r.slice(start+1, nameLen)
			if !ok || start+1+nameLen > end {
				return nil, corrupt("%s entry %d has a name past its end", what, j)
			}
			values, err := readTagValues(rec[:end], start+1+nameLen, controlBytes, tags)
			if err != nil {
				return nil, corrupt("%s entry %d: %v", what, j, err)
			}
			idx.entries = append(idx.entries, indexEntry{name: hdr.entryName(name), tags: values})
			if len(idx.entries) > maxIndexEntries {
				return nil, corrupt("%s has too many entries", what)
			}
		}
	}
	return idx, nil
}

type indxHeader struct {
	length    int
	start     int
	count     int
	ctocCount int
	// ordt, when present, maps each byte of an entry name onto the
	// character it stands for.
	ordt []rune
}

// parseINDXHeader reads an index record's header. The ordering table is
// read from the main record only: it applies to the whole index.
func parseINDXHeader(rec []byte, what string, withOrdt bool) (indxHeader, error) {
	r := be(rec)
	if magic, ok := r.slice(0, 4); !ok || string(magic) != "INDX" {
		return indxHeader{}, corrupt("%s is not an index", what)
	}
	length, _ := r.u32(4)
	start, _ := r.u32(20)
	count, _ := r.u32(24)
	ctoc, _ := r.u32(52)
	if count > maxIndexEntries || ctoc > 1024 {
		return indxHeader{}, corrupt("%s declares impossible counts", what)
	}
	h := indxHeader{length: int(length), start: int(start), count: int(count), ctocCount: int(ctoc)}
	// An ordering table spells entry names in a script one byte cannot
	// hold. Names here are numbers and identifiers, but the table is read
	// so a book that carries one is still read right.
	if !withOrdt {
		return h, nil
	}
	code, _ := r.u32(28)
	ocnt, _ := r.u32(0xa4)
	oentries, _ := r.u32(0xa8)
	if code == 0xfdea || ocnt != 0 || oentries > 0 {
		op2, _ := r.u32(0xb0)
		if magic, ok := r.slice(int(op2), 4); !ok || string(magic) != "ORDT" || oentries > 256 {
			return indxHeader{}, corrupt("%s has a damaged ordering table", what)
		}
		for i := 0; i < int(oentries); i++ {
			v, ok := r.u16(int(op2) + 4 + 2*i)
			if !ok {
				return indxHeader{}, corrupt("%s has a damaged ordering table", what)
			}
			h.ordt = append(h.ordt, rune(v))
		}
	}
	return h, nil
}

func (h indxHeader) entryName(b []byte) string {
	if h.ordt == nil {
		return string(b)
	}
	out := make([]rune, 0, len(b))
	for _, c := range b {
		if int(c) < len(h.ordt) {
			out = append(out, h.ordt[c])
		} else {
			out = append(out, rune(c))
		}
	}
	return string(out)
}

func readTagTable(rec []byte, at int, what string) ([]tagDef, int, error) {
	r := be(rec)
	if magic, ok := r.slice(at, 4); !ok || string(magic) != "TAGX" {
		return nil, 0, corrupt("%s has no tag table", what)
	}
	first, _ := r.u32(at + 4)
	controlBytes, _ := r.u32(at + 8)
	if controlBytes > 8 {
		return nil, 0, corrupt("%s declares %d control bytes", what, controlBytes)
	}
	var tags []tagDef
	for off := 12; off < int(first); off += 4 {
		b, ok := r.slice(at+off, 4)
		if !ok {
			return nil, 0, corrupt("%s tag table is short", what)
		}
		tags = append(tags, tagDef{tag: int(b[0]), perEntry: int(b[1]), mask: int(b[2]), end: int(b[3])})
	}
	return tags, int(controlBytes), nil
}

// readTagValues decodes one entry's tagged values, which start with the
// control bytes at p.
func readTagValues(rec []byte, p, controlBytes int, tags []tagDef) (map[int][]int, error) {
	type pending struct {
		tag, count, bytes, perEntry int
	}
	var todo []pending
	cb := 0
	for _, t := range tags {
		if t.end == 1 {
			cb++
			continue
		}
		if p+cb >= len(rec) || t.mask == 0 {
			return nil, corrupt("control bytes run past the entry")
		}
		v := int(rec[p+cb]) & t.mask
		if v == 0 {
			continue
		}
		if v == t.mask && bitCount(t.mask) > 1 {
			// The value is a byte count, given as a variable-width number
			// after the control bytes in the order the tags are met.
			todo = append(todo, pending{tag: t.tag, count: -1, perEntry: t.perEntry})
			continue
		}
		mask := t.mask
		for mask&1 == 0 {
			mask >>= 1
			v >>= 1
		}
		todo = append(todo, pending{tag: t.tag, count: v, perEntry: t.perEntry})
	}
	pos := p + controlBytes
	// Byte counts are read in the same pass as the values, in tag order.
	for i := range todo {
		if todo[i].count == -1 {
			n, used, err := varint(rec, pos)
			if err != nil {
				return nil, err
			}
			pos += used
			todo[i].bytes = n
		}
	}
	out := map[int][]int{}
	for _, t := range todo {
		var values []int
		if t.count >= 0 {
			for k := 0; k < t.count*t.perEntry; k++ {
				v, used, err := varint(rec, pos)
				if err != nil {
					return nil, err
				}
				pos += used
				values = append(values, v)
			}
		} else {
			consumed := 0
			for consumed < t.bytes {
				v, used, err := varint(rec, pos)
				if err != nil {
					return nil, err
				}
				pos += used
				consumed += used
				values = append(values, v)
			}
		}
		out[t.tag] = values
	}
	return out, nil
}

// varint reads a forward variable-width number: seven bits a byte, the last
// byte flagged by its high bit.
func varint(b []byte, p int) (value, used int, err error) {
	for {
		if p+used >= len(b) || used >= 5 {
			return 0, 0, corrupt("a number runs past the entry")
		}
		c := b[p+used]
		used++
		value = value<<7 | int(c&0x7f)
		if c&0x80 != 0 {
			return value, used, nil
		}
	}
}

func bitCount(v int) int {
	n := 0
	for ; v != 0; v >>= 1 {
		n += v & 1
	}
	return n
}

// readCTOC reads a record of strings, each a variable-width length and its
// bytes, keyed by where it starts.
func readCTOC(rec []byte) map[int]string {
	out := map[int]string{}
	for p := 0; p < len(rec); {
		if rec[p] == 0 {
			break
		}
		l, used, err := varint(rec, p)
		if err != nil || p+used+l > len(rec) {
			break
		}
		out[p] = string(rec[p+used : p+used+l])
		p += used + l
	}
	return out
}
