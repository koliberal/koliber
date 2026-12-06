package mobiread

import (
	"encoding/binary"
	"errors"
	"testing"
)

func TestPalmDOCDecompress(t *testing.T) {
	cases := []struct {
		name string
		in   []byte
		want string
	}{
		{"literals", []byte("abc"), "abc"},
		{"literal run", []byte{0x03, 0xc5, 0x00, 0x09}, "\xc5\x00\x09"},
		{"space and character", []byte{'a', 0xc1}, "a A"},
		// "abcd", then copy four bytes from four back.
		{"back reference", []byte{'a', 'b', 'c', 'd', 0x80, 0x21}, "abcdabcd"},
		// One byte copied five times from one back: a run.
		{"overlapping copy", []byte{'a', 0x80, 0x0a}, "aaaaaa"},
	}
	for _, c := range cases {
		got, err := palmdocDecompress(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if string(got) != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPalmDOCRejectsReferenceBeforeStart(t *testing.T) {
	if _, err := palmdocDecompress([]byte{'a', 0x80, 0x21}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("got %v, want ErrCorrupt", err)
	}
	if _, err := palmdocDecompress([]byte{0x05, 'a'}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("a literal run past the end: got %v, want ErrCorrupt", err)
	}
}

// huffTable is a HUFF record where every code is eight bits and the byte b
// names phrase 255-b.
func huffTable() []byte {
	b := make([]byte, 16+256*4+64*4)
	copy(b, "HUFF\x00\x00\x00\x18")
	binary.BigEndian.PutUint32(b[8:], 16)
	binary.BigEndian.PutUint32(b[12:], 16+256*4)
	for i := 0; i < 256; i++ {
		binary.BigEndian.PutUint32(b[16+4*i:], 255<<8|0x80|8)
	}
	return b
}

type phrase struct {
	data  []byte
	plain bool
}

func cdicRecord(phrases []phrase, bits int) []byte {
	head := make([]byte, 16+2*len(phrases))
	copy(head, "CDIC\x00\x00\x00\x10")
	binary.BigEndian.PutUint32(head[8:], uint32(len(phrases)))
	binary.BigEndian.PutUint32(head[12:], uint32(bits))
	var body []byte
	for i, p := range phrases {
		binary.BigEndian.PutUint16(head[16+2*i:], uint16(2*len(phrases)+len(body)))
		l := uint16(len(p.data))
		if p.plain {
			l |= 0x8000
		}
		body = binary.BigEndian.AppendUint16(body, l)
		body = append(body, p.data...)
	}
	return append(head, body...)
}

func TestHuffCDIC(t *testing.T) {
	code := func(phrase int) byte { return byte(255 - phrase) }
	cdic := cdicRecord([]phrase{
		{data: []byte("Hello"), plain: true},
		{data: []byte(" "), plain: true},
		{data: []byte("world"), plain: true},
		// A phrase compressed with the same code: "Hello ".
		{data: []byte{code(0), code(1)}},
	}, 2)
	d, err := newHuffDecoder(huffTable(), [][]byte{cdic})
	if err != nil {
		t.Fatal(err)
	}
	got, err := d.decompress([]byte{code(3), code(2)})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "Hello world" {
		t.Fatalf("got %q", got)
	}
}

func TestHuffCDICRejectsSelfReference(t *testing.T) {
	cdic := cdicRecord([]phrase{{data: []byte{255}}}, 1)
	d, err := newHuffDecoder(huffTable(), [][]byte{cdic})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.decompress([]byte{255}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("got %v, want ErrCorrupt", err)
	}
}

func TestHuffCDICRejectsUnknownPhrase(t *testing.T) {
	cdic := cdicRecord([]phrase{{data: []byte("a"), plain: true}}, 1)
	d, err := newHuffDecoder(huffTable(), [][]byte{cdic})
	if err != nil {
		t.Fatal(err)
	}
	// Byte 250 names phrase 5, which does not exist.
	if _, err := d.decompress([]byte{250}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("got %v, want ErrCorrupt", err)
	}
}

func TestStripTrailers(t *testing.T) {
	// The text, a multibyte entry of two bytes, then a trailing entry of
	// three bytes whose last byte gives its size.
	rec := append([]byte("hello"), 0xaa, 0x01, 0x00, 0x00, 0x83)
	got, err := stripTrailers(rec, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello" {
		t.Fatalf("got %q", got)
	}
	if _, err := stripTrailers([]byte{0x00, 0x8f}, 1, false); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("an entry longer than its record: got %v, want ErrCorrupt", err)
	}
}

func TestBase32(t *testing.T) {
	for in, want := range map[string]int64{"0": 0, "0001": 1, "000A": 10, "000V": 31, "0010": 32, "00AB": 10*32 + 11} {
		if got := base32([]byte(in)); got != want {
			t.Errorf("%s: got %d, want %d", in, got, want)
		}
	}
	if got := base32([]byte("00Z1")); got != -1 {
		t.Errorf("a digit outside the alphabet: got %d", got)
	}
}
