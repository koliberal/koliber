package mobiread

import (
	"encoding/binary"
)

// The compression.
//
// The text is cut into records of about 4 KB, each compressed on its own,
// either with PalmDOC's byte-oriented LZ77 or with HUFF/CDIC, a Huffman code
// over a dictionary of phrases. Each text record may carry trailing entries
// after its compressed bytes, which are not text and are removed first.

// maxRecordText bounds what one text record may expand to. A record holds
// 4096 bytes of text by the format's own rule; the margin is for files that
// stretch it, and the bound is what stops a crafted record from expanding
// without end.
const maxRecordText = 64 << 10

// palmdocDecompress undoes PalmDOC compression.
//
// Each byte is one of: a literal (0x00, 0x09-0x7f), a run of 1 to 8 literal
// bytes (0x01-0x08, the count), a space followed by a character (0xc0-0xff),
// or the first of two bytes that copy 3 to 10 bytes from up to 2047 bytes
// back (0x80-0xbf).
func palmdocDecompress(in []byte) ([]byte, error) {
	out := make([]byte, 0, 4096)
	for p := 0; p < len(in); {
		c := in[p]
		p++
		switch {
		case c >= 1 && c <= 8:
			n := int(c)
			if p+n > len(in) {
				return nil, corrupt("a literal run passes the end of a record")
			}
			out = append(out, in[p:p+n]...)
			p += n
		case c < 0x80:
			out = append(out, c)
		case c >= 0xc0:
			out = append(out, ' ', c^0x80)
		default:
			if p >= len(in) {
				// A lone first byte at the very end carries no copy.
				return out, nil
			}
			pair := int(c)<<8 | int(in[p])
			p++
			dist := (pair >> 3) & 0x7ff
			n := pair&7 + 3
			if dist == 0 || dist > len(out) {
				return nil, corrupt("a back reference points before the start of a record")
			}
			// The copy may overlap what it is writing, which is how a run
			// of one character is expressed, so it goes byte by byte.
			from := len(out) - dist
			for i := 0; i < n; i++ {
				out = append(out, out[from+i])
			}
		}
		if len(out) > maxRecordText {
			return nil, corrupt("a text record expands past %d bytes", maxRecordText)
		}
	}
	return out, nil
}

// huffDecoder undoes HUFF/CDIC compression.
type huffDecoder struct {
	// codes maps the first eight bits of a code onto its length and, when
	// those bits decide it, its largest value.
	codes [256]huffCode
	// minCode and maxCode bound the codes of each length, left aligned in
	// 32 bits, for codes longer than eight bits.
	minCode [33]uint64
	maxCode [33]uint64
	phrases []huffPhrase
}

type huffCode struct {
	length   uint
	terminal bool
	max      uint64
}

type huffPhrase struct {
	data []byte
	// plain is set once the phrase is literal text. A phrase that is not
	// is itself compressed with the same code and is expanded on first use.
	plain bool
	// expanding marks a phrase being expanded, so a phrase that refers to
	// itself is caught instead of recursing for ever.
	expanding bool
}

// maxPhraseDepth bounds how deeply phrases may refer to phrases.
const maxPhraseDepth = 32

func newHuffDecoder(huff []byte, cdics [][]byte) (*huffDecoder, error) {
	r := be(huff)
	if magic, ok := r.slice(0, 8); !ok || string(magic) != "HUFF\x00\x00\x00\x18" {
		return nil, corrupt("the Huffman table is missing")
	}
	off1, _ := r.u32(8)
	off2, _ := r.u32(12)
	d := &huffDecoder{}
	for i := 0; i < 256; i++ {
		v, ok := r.u32(int(off1) + 4*i)
		if !ok {
			return nil, corrupt("the Huffman table is short")
		}
		length := uint(v & 0x1f)
		terminal := v&0x80 != 0
		if length == 0 || (length <= 8 && !terminal) {
			return nil, corrupt("the Huffman table has an impossible code")
		}
		max := (uint64(v>>8)+1)<<(32-length) - 1
		d.codes[i] = huffCode{length: length, terminal: terminal, max: max}
	}
	for l := uint(1); l <= 32; l++ {
		lo, ok1 := r.u32(int(off2) + 8*int(l-1))
		hi, ok2 := r.u32(int(off2) + 8*int(l-1) + 4)
		if !ok1 || !ok2 {
			return nil, corrupt("the Huffman table is short")
		}
		d.minCode[l] = uint64(lo) << (32 - l)
		d.maxCode[l] = (uint64(hi)+1)<<(32-l) - 1
	}
	for _, cdic := range cdics {
		if err := d.addPhrases(cdic); err != nil {
			return nil, err
		}
	}
	return d, nil
}

func (d *huffDecoder) addPhrases(cdic []byte) error {
	r := be(cdic)
	if magic, ok := r.slice(0, 8); !ok || string(magic) != "CDIC\x00\x00\x00\x10" {
		return corrupt("a phrase dictionary is missing")
	}
	total, _ := r.u32(8)
	bits, _ := r.u32(12)
	if bits > 16 {
		return corrupt("a phrase dictionary declares %d bits", bits)
	}
	n := 1 << bits
	if left := int(total) - len(d.phrases); left < n {
		n = left
	}
	for i := 0; i < n; i++ {
		off, ok := r.u16(16 + 2*i)
		if !ok {
			return corrupt("a phrase dictionary is short")
		}
		l, ok := r.u16(16 + int(off))
		if !ok {
			return corrupt("a phrase lies outside its dictionary")
		}
		data, ok := r.slice(18+int(off), int(l&0x7fff))
		if !ok {
			return corrupt("a phrase lies outside its dictionary")
		}
		d.phrases = append(d.phrases, huffPhrase{data: data, plain: l&0x8000 != 0})
	}
	return nil
}

func (d *huffDecoder) decompress(in []byte) ([]byte, error) {
	return d.unpack(in, 0)
}

func (d *huffDecoder) unpack(in []byte, depth int) ([]byte, error) {
	if depth > maxPhraseDepth {
		return nil, corrupt("phrases nest deeper than %d", maxPhraseDepth)
	}
	bitsLeft := len(in) * 8
	buf := make([]byte, len(in)+8)
	copy(buf, in)
	pos := 0
	x := binary.BigEndian.Uint64(buf[pos:])
	n := 32
	var out []byte
	for {
		if n <= 0 {
			pos += 4
			if pos+8 > len(buf) {
				break
			}
			x = binary.BigEndian.Uint64(buf[pos:])
			n += 32
		}
		code := (x >> uint(n)) & 0xffffffff
		c := d.codes[code>>24]
		length, max := c.length, c.max
		if !c.terminal {
			for length <= 32 && code < d.minCode[length] {
				length++
			}
			if length > 32 {
				return nil, corrupt("a Huffman code has no length")
			}
			max = d.maxCode[length]
		}
		n -= int(length)
		bitsLeft -= int(length)
		if bitsLeft < 0 {
			break
		}
		if max < code {
			return nil, corrupt("a Huffman code is out of range")
		}
		idx := (max - code) >> (32 - length)
		if idx >= uint64(len(d.phrases)) {
			return nil, corrupt("a Huffman code names phrase %d of %d", idx, len(d.phrases))
		}
		ph := &d.phrases[idx]
		if !ph.plain {
			if ph.expanding {
				return nil, corrupt("a phrase refers to itself")
			}
			ph.expanding = true
			data, err := d.unpack(ph.data, depth+1)
			ph.expanding = false
			if err != nil {
				return nil, err
			}
			ph.data, ph.plain = data, true
		}
		out = append(out, ph.data...)
		if len(out) > maxRecordText {
			return nil, corrupt("a text record expands past %d bytes", maxRecordText)
		}
	}
	return out, nil
}

// stripTrailers removes the trailing entries from a text record.
//
// Each declared entry ends with its own size, written backwards in up to
// four bytes of seven bits each. The multibyte entry, when declared, comes
// first after the text and is removed last: its low two bits plus one is
// its size.
func stripTrailers(rec []byte, trailers int, multibyte bool) ([]byte, error) {
	for i := 0; i < trailers; i++ {
		size := 0
		tail := rec
		if len(tail) > 4 {
			tail = tail[len(tail)-4:]
		}
		for _, b := range tail {
			if b&0x80 != 0 {
				size = 0
			}
			size = size<<7 | int(b&0x7f)
		}
		if size > len(rec) {
			return nil, corrupt("a trailing entry is longer than its record")
		}
		rec = rec[:len(rec)-size]
	}
	if multibyte && len(rec) > 0 {
		size := int(rec[len(rec)-1]&3) + 1
		if size > len(rec) {
			return nil, corrupt("a trailing entry is longer than its record")
		}
		rec = rec[:len(rec)-size]
	}
	return rec, nil
}
