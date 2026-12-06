package mobiread

import (
	"strings"
)

// The book header.
//
// Record 0 of a Mobipocket book (and the record after the boundary in a
// combined file) starts with the PalmDOC header, sixteen bytes, followed by
// the MOBI header and, when flagged, the EXTH block of metadata. Offsets
// below are from the start of the record.

const noIndex = 0xffffffff

// Compression schemes.
const (
	compressionNone     = 1
	compressionPalmDOC  = 2
	compressionHuffCDIC = 0x4448 // "DH"
)

// Text encodings.
const (
	codepageWindows1252 = 1252
	codepageUTF8        = 65001
)

type header struct {
	// start is the record holding this header: 0, or the record after the
	// boundary in a combined file. Every record number the header gives is
	// relative to it.
	start int

	compression uint16
	textLength  uint32
	textRecords int
	encryption  uint16

	headerLen uint32 // the MOBI header's own length, from "MOBI"
	codepage  uint32
	version   uint32
	locale    uint32
	title     string

	firstResource int // absolute record number, or -1
	huffRecord    int // absolute, or -1
	huffCount     int

	// trailers is how many trailing entries follow each text record, and
	// multibyte whether the multibyte-character entry is among them.
	trailers  int
	multibyte bool

	fdst      int // absolute, or -1
	fdstCount int
	ncx       int // absolute, or -1
	skel      int
	frag      int
	guide     int

	exth map[uint32][][]byte
}

// kf8 reports whether this header describes KF8 text.
func (h *header) kf8() bool { return h.version >= 8 || h.start != 0 }

func parseHeader(db *palmDB, start int) (*header, error) {
	raw, err := db.record(start, "the book header")
	if err != nil {
		return nil, err
	}
	r := be(raw)
	if magic, ok := r.slice(16, 4); !ok || string(magic) != "MOBI" {
		return nil, ErrNotMOBI
	}
	h := &header{start: start, firstResource: -1, huffRecord: -1, fdst: -1, ncx: -1, skel: -1, frag: -1, guide: -1}

	var ok bool
	if h.compression, ok = r.u16(0); !ok {
		return nil, corrupt("short header")
	}
	if h.textLength, ok = r.u32(4); !ok {
		return nil, corrupt("short header")
	}
	n, _ := r.u16(8)
	h.textRecords = int(n)
	h.encryption, _ = r.u16(12)

	if h.headerLen, ok = r.u32(20); !ok {
		return nil, corrupt("short header")
	}
	if int(h.headerLen)+16 > len(raw) {
		return nil, corrupt("the MOBI header is longer than its record")
	}
	h.codepage, _ = r.u32(28)
	h.version, _ = r.u32(36)

	if off, ok := r.u32(0x54); ok {
		if l, ok := r.u32(0x58); ok {
			if b, ok := r.slice(int(off), int(l)); ok {
				h.title = string(b)
			}
		}
	}
	h.locale, _ = r.u32(0x5c)

	rel := func(off int) int {
		v, ok := r.u32(off)
		if !ok || v == noIndex || off+4 > int(h.headerLen)+16 {
			return -1
		}
		return start + int(v)
	}
	h.firstResource = rel(0x6c)
	if h.compression == compressionHuffCDIC {
		h.huffRecord = rel(0x70)
		c, _ := r.u32(0x74)
		h.huffCount = int(c)
	}

	// The trailing entries are declared only by headers long enough to
	// carry the flags.
	if h.headerLen >= 0xe4 {
		if minVersion, ok := r.u32(0x68); ok && minVersion >= 5 {
			flags, _ := r.u16(0xf2)
			h.multibyte = flags&1 != 0
			for f := flags >> 1; f != 0; f >>= 1 {
				if f&1 != 0 {
					h.trailers++
				}
			}
		}
	}

	if int(h.headerLen)+16 >= 0xf8 {
		h.ncx = rel(0xf4)
	}
	if h.kf8() {
		h.frag = rel(0xf8)
		h.skel = rel(0xfc)
		h.guide = rel(0x104)
		h.fdst = rel(0xc0)
		c, _ := r.u32(0xc4)
		h.fdstCount = int(c)
		if h.fdstCount <= 1 {
			h.fdst = -1
		}
	}

	flags, _ := r.u32(0x80)
	if flags&0x40 != 0 {
		h.exth = parseEXTH(raw[16+h.headerLen:])
	}
	if h.title == "" {
		h.title = db.name
	}
	return h, nil
}

// parseEXTH reads the metadata block. A damaged entry ends the reading
// rather than the book: metadata is an aid, the text is what matters.
func parseEXTH(b be) map[uint32][][]byte {
	out := map[uint32][][]byte{}
	if magic, ok := b.slice(0, 4); !ok || string(magic) != "EXTH" {
		return out
	}
	count, ok := b.u32(8)
	if !ok {
		return out
	}
	p := 12
	for i := uint32(0); i < count; i++ {
		typ, ok1 := b.u32(p)
		l, ok2 := b.u32(p + 4)
		if !ok1 || !ok2 || l < 8 {
			break
		}
		v, ok := b.slice(p+8, int(l)-8)
		if !ok {
			break
		}
		out[typ] = append(out[typ], v)
		p += int(l)
	}
	return out
}

// EXTH record types this package reads.
const (
	exthAuthor      = 100
	exthPublisher   = 101
	exthDescription = 103
	exthISBN        = 104
	exthSubject     = 105
	exthDate        = 106
	exthContributor = 108
	exthRights      = 109
	exthKF8Boundary = 121
	exthCoverOffset = 201
	exthThumbOffset = 202
	exthTitle       = 503
	exthLanguage    = 524
)

func (h *header) exthStrings(typ uint32, decode func([]byte) string) []string {
	var out []string
	for _, v := range h.exth[typ] {
		if s := strings.TrimSpace(decode(v)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (h *header) exthUint(typ uint32) (uint32, bool) {
	vs := h.exth[typ]
	if len(vs) == 0 || len(vs[0]) != 4 {
		return 0, false
	}
	return be(vs[0]).u32(0)
}

// localeLanguage names the language a header's locale code stands for, for
// the files that carry no language in their metadata. The low byte is a
// Windows primary language identifier.
func localeLanguage(locale uint32) string {
	switch locale & 0xff {
	case 0x1c:
		return "sq"
	case 0x09:
		return "en"
	case 0x10:
		return "it"
	case 0x07:
		return "de"
	case 0x0c:
		return "fr"
	case 0x0a:
		return "es"
	case 0x08:
		return "el"
	case 0x2f:
		return "mk"
	case 0x1a:
		return "sr"
	case 0x1f:
		return "tr"
	case 0x16:
		return "pt"
	case 0x13:
		return "nl"
	case 0x19:
		return "ru"
	}
	return ""
}
