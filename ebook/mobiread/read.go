package mobiread

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/text/encoding/charmap"
)

// Formats a book's text can be in.
const (
	// FormatKF7 is the original Mobipocket text: one HTML stream with
	// links given as byte positions.
	FormatKF7 = "kf7"
	// FormatKF8 is the newer Kindle text: the book's own XHTML files, cut
	// into skeletons and fragments, with links given as fragment positions.
	FormatKF8 = "kf8"
)

// Book is what was read out of the file.
type Book struct {
	// Format is FormatKF7 or FormatKF8: which text was read. A combined
	// file carries both, and its KF8 text is read, being the publisher's
	// own files.
	Format string
	// Combined is set for a file that carries both.
	Combined bool
	Meta     Metadata
	// Parts are the HTML documents in reading order: the book's original
	// files for KF8, a single document for KF7.
	//
	// Within them every id is unique across the book, every internal link
	// is a fragment naming one of those ids, and every picture's src names
	// one of the Resources. A link whose target could not be found has had
	// its href removed and is counted in the report. A KF7 page break is an
	// <hr> carrying PageBreakAttr.
	Parts []*Part
	// Resources are the pictures the text refers to, by name.
	Resources map[string]*Resource
	// Cover is the cover picture the file names, nil when it names none.
	Cover *Resource
	// TOC is the table of contents in reading order, nil when the file has
	// none.
	TOC []TOCEntry
	// Guide is the book's guide: where its text starts, where its printed
	// contents page is.
	Guide []GuideRef
	// Styles are the book's style sheets.
	Styles []string
	Report Report
}

// Part is one HTML document.
type Part struct {
	Doc *html.Node
}

// Resource is a picture.
type Resource struct {
	Name      string
	MediaType string
	Data      []byte
}

// TOCEntry is one line of the table of contents.
type TOCEntry struct {
	Title string
	// Depth is zero for a top-level entry, one for an entry under it.
	Depth int
	// Parent is the index of the entry this one is under, -1 at the top.
	Parent int
	// Target is the id the entry points at, without the #, empty when the
	// entry points nowhere that could be found.
	Target string
}

// GuideRef is one entry of the guide.
type GuideRef struct {
	// Type is the guide type: text, toc, cover, title-page and so on.
	Type   string
	Title  string
	Target string
}

// Metadata is what the file says about the book.
type Metadata struct {
	Title        string
	Authors      []string
	Contributors []string
	Publisher    string
	Description  string
	ISBN         string
	Language     string
	Date         string
	Rights       string
	Subjects     []string
}

// Report is what the reading found that a publisher may want to know.
type Report struct {
	TextBytes int
	// UnresolvedLinks counts internal links whose target is not in the
	// book.
	UnresolvedLinks int
	// MissingImages counts pictures the text refers to that the file does
	// not carry.
	MissingImages int
	// UnsupportedImages lists pictures in a format an EPUB cannot carry.
	UnsupportedImages []string
	// TOCUnreadable is set when the file has a table of contents that
	// could not be read.
	TOCUnreadable bool
	// SVGFlows counts drawings kept as separate flows, which are not read.
	SVGFlows int
}

// maxFileBytes bounds the file read into memory.
const maxFileBytes = 512 << 20

// maxTextBytes bounds the book's text once decompressed.
const maxTextBytes = 256 << 20

// Read reads a Kindle book.
func Read(path string) (*Book, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileBytes {
		return nil, fmt.Errorf("mobiread: the file is larger than %d MB", maxFileBytes>>20)
	}
	return ReadBytes(data)
}

// ReadBytes reads a Kindle book held in memory.
func ReadBytes(data []byte) (*Book, error) {
	db, err := parsePalmDB(data)
	if err != nil {
		return nil, err
	}
	first, err := parseHeader(db, 0)
	if err != nil {
		return nil, err
	}
	if first.encryption != 0 {
		return nil, ErrEncrypted
	}
	if len(db.records) > 1 && bytes.HasPrefix(db.records[1], []byte("%MOP")) {
		return nil, ErrPrintReplica
	}

	book := &Book{Resources: map[string]*Resource{}}
	text := first
	boundary := -1
	if !first.kf8() {
		if b := findBoundary(db, first); b >= 0 {
			kf8, err := parseHeader(db, b+1)
			if err != nil {
				return nil, err
			}
			if kf8.encryption != 0 {
				return nil, ErrEncrypted
			}
			text, boundary = kf8, b
			book.Combined = true
		}
	}

	res := &resources{db: db, base: first.firstResource, end: len(db.records), book: book}
	if boundary >= 0 {
		res.end = boundary
	}
	book.Meta = readMetadata(first, text)

	raw, err := rawText(db, text)
	if err != nil {
		return nil, err
	}
	book.Report.TextBytes = len(raw)

	var toc []rawTOCEntry
	if text.ncx >= 0 {
		toc, err = readTOC(db, text)
		if err != nil {
			book.Report.TOCUnreadable = true
			toc = nil
		}
	}

	if text.kf8() {
		book.Format = FormatKF8
		err = readKF8(db, text, raw, toc, res, book)
	} else {
		book.Format = FormatKF7
		err = readKF7(text, raw, toc, res, book)
	}
	if err != nil {
		return nil, err
	}

	if off, ok := first.exthUint(exthCoverOffset); ok && off != noIndex {
		book.Cover = res.picture(int(off) + 1)
	}
	return book, nil
}

// findBoundary finds the record that separates the KF7 half of a combined
// file from its KF8 half.
func findBoundary(db *palmDB, h *header) int {
	if v, ok := h.exthUint(exthKF8Boundary); ok && v != noIndex {
		b := int(v) - 1
		if b > 0 && b < len(db.records) && string(db.records[b]) == "BOUNDARY" {
			return b
		}
	}
	for i := h.textRecords + 1; i < len(db.records)-1; i++ {
		if string(db.records[i]) == "BOUNDARY" {
			return i
		}
	}
	return -1
}

// decoder turns the file's bytes into text in its declared encoding.
func (h *header) decoder() func([]byte) string {
	if h.codepage == codepageWindows1252 {
		dec := charmap.Windows1252.NewDecoder()
		return func(b []byte) string {
			s, err := dec.Bytes(b)
			if err != nil {
				return strings.ToValidUTF8(string(b), "�")
			}
			return string(s)
		}
	}
	return func(b []byte) string {
		if utf8.Valid(b) {
			return string(b)
		}
		return strings.ToValidUTF8(string(b), "�")
	}
}

func readMetadata(first, text *header) Metadata {
	// The KF8 header of a combined file carries the same metadata; the
	// first header is read, falling back to the text's for what it lacks.
	get := func(typ uint32) []string {
		if v := first.exthStrings(typ, first.decoder()); len(v) > 0 {
			return v
		}
		return text.exthStrings(typ, text.decoder())
	}
	one := func(typ uint32) string {
		if v := get(typ); len(v) > 0 {
			return v[0]
		}
		return ""
	}
	m := Metadata{
		Title:        one(exthTitle),
		Authors:      get(exthAuthor),
		Contributors: get(exthContributor),
		Publisher:    one(exthPublisher),
		Description:  one(exthDescription),
		ISBN:         one(exthISBN),
		Language:     one(exthLanguage),
		Date:         one(exthDate),
		Rights:       one(exthRights),
		Subjects:     get(exthSubject),
	}
	if m.Title == "" {
		m.Title = strings.TrimSpace(first.decoder()([]byte(first.title)))
	}
	if m.Language == "" {
		m.Language = localeLanguage(first.locale)
	}
	return m
}

// rawText decompresses the text records of a header into one stream.
func rawText(db *palmDB, h *header) ([]byte, error) {
	if h.textLength > maxTextBytes {
		return nil, corrupt("the text declares %d bytes", h.textLength)
	}
	var decompress func([]byte) ([]byte, error)
	switch h.compression {
	case compressionNone:
		decompress = func(b []byte) ([]byte, error) { return b, nil }
	case compressionPalmDOC:
		decompress = palmdocDecompress
	case compressionHuffCDIC:
		huff, err := db.record(h.huffRecord, "the Huffman table")
		if err != nil {
			return nil, err
		}
		var cdics [][]byte
		for i := 1; i < h.huffCount; i++ {
			c, err := db.record(h.huffRecord+i, "a phrase dictionary")
			if err != nil {
				return nil, err
			}
			cdics = append(cdics, c)
		}
		d, err := newHuffDecoder(huff, cdics)
		if err != nil {
			return nil, err
		}
		decompress = d.decompress
	default:
		return nil, corrupt("unknown compression %#x", h.compression)
	}

	out := make([]byte, 0, h.textLength)
	for i := 1; i <= h.textRecords; i++ {
		rec, err := db.record(h.start+i, "a text record")
		if err != nil {
			return nil, err
		}
		rec, err = stripTrailers(rec, h.trailers, h.multibyte)
		if err != nil {
			return nil, err
		}
		text, err := decompress(rec)
		if err != nil {
			return nil, err
		}
		out = append(out, text...)
		if len(out) > maxTextBytes {
			return nil, corrupt("the text expands past %d MB", maxTextBytes>>20)
		}
	}
	return out, nil
}

// resources looks up the pictures, numbered from one as the text numbers
// them, counted from the first resource record of the file.
type resources struct {
	db        *palmDB
	base, end int
	book      *Book
}

// picture returns the picture with the given one-based number, adding it to
// the book, or nil when the file carries no picture by that number.
func (r *resources) picture(n int) *Resource {
	if r.base < 0 || n < 1 {
		return nil
	}
	i := r.base + n - 1
	if i >= r.end || i >= len(r.db.records) {
		return nil
	}
	data := r.db.records[i]
	mt, ext := sniffImage(data)
	if mt == "" {
		return nil
	}
	name := fmt.Sprintf("image%05d%s", n, ext)
	if have, ok := r.book.Resources[name]; ok {
		return have
	}
	res := &Resource{Name: name, MediaType: mt, Data: data}
	r.book.Resources[name] = res
	if mt == "image/bmp" {
		r.book.Report.UnsupportedImages = append(r.book.Report.UnsupportedImages, name)
	}
	return res
}

func sniffImage(b []byte) (mediaType, ext string) {
	switch {
	case bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}):
		return "image/jpeg", ".jpg"
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", ".png"
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "image/gif", ".gif"
	case bytes.HasPrefix(b, []byte("BM")) && len(b) > 14:
		return "image/bmp", ".bmp"
	}
	return "", ""
}

// rawTOCEntry is a table of contents entry before its target is resolved.
type rawTOCEntry struct {
	title  string
	depth  int
	parent int
	// pos is a KF7 byte position, -1 when absent.
	pos int
	// fid and off are a KF8 fragment position, fid -1 when absent.
	fid, off int
}

// NCX index tags.
const (
	ncxPos    = 1
	ncxTitle  = 3
	ncxLevel  = 4
	ncxPosFid = 6
	ncxParent = 21
)

func readTOC(db *palmDB, h *header) ([]rawTOCEntry, error) {
	idx, err := readIndex(db, h.ncx, "the table of contents")
	if err != nil {
		return nil, err
	}
	decode := h.decoder()
	var out []rawTOCEntry
	for _, e := range idx.entries {
		entry := rawTOCEntry{pos: -1, fid: -1, parent: -1}
		if v := e.tags[ncxTitle]; len(v) > 0 {
			if s, ok := idx.strings[v[0]]; ok {
				entry.title = strings.TrimSpace(decode([]byte(s)))
			}
		}
		if v := e.tags[ncxLevel]; len(v) > 0 {
			entry.depth = v[0]
		}
		if v := e.tags[ncxParent]; len(v) > 0 {
			entry.parent = v[0]
		}
		if v := e.tags[ncxPos]; len(v) > 0 {
			entry.pos = v[0]
		}
		if v := e.tags[ncxPosFid]; len(v) >= 2 {
			entry.fid, entry.off = v[0], v[1]
		}
		out = append(out, entry)
	}
	return out, nil
}

// insertAnchors writes an empty anchor at each position of a raw text,
// moving a position that falls inside a tag to the start of that tag, so the
// anchor never splits markup. ids maps each position to the anchor's id.
// utf8Text says the text is UTF-8, in which case a position is also kept off
// the middle of a character.
func insertAnchors(raw []byte, ids map[int]string, utf8Text bool) []byte {
	if len(ids) == 0 {
		return raw
	}
	type mark struct {
		pos int
		id  string
	}
	marks := make([]mark, 0, len(ids))
	for pos, id := range ids {
		if pos >= 0 && pos <= len(raw) {
			marks = append(marks, mark{pos: pos, id: id})
		}
	}
	sort.Slice(marks, func(i, j int) bool {
		if marks[i].pos != marks[j].pos {
			return marks[i].pos < marks[j].pos
		}
		return marks[i].id < marks[j].id
	})

	// One pass over the text, knowing at each position whether it is
	// inside a tag and where that tag began.
	var b bytes.Buffer
	b.Grow(len(raw) + 48*len(marks))
	last, scan, tagStart := 0, 0, -1
	for _, m := range marks {
		for ; scan < m.pos; scan++ {
			switch raw[scan] {
			case '<':
				tagStart = scan
			case '>':
				tagStart = -1
			}
		}
		at := m.pos
		if tagStart >= 0 {
			at = tagStart
		}
		if utf8Text {
			for at > 0 && at < len(raw) && !utf8.RuneStart(raw[at]) {
				at--
			}
		}
		if at < last {
			// An earlier position was moved past this one's tag start;
			// both anchors stand together.
			at = last
		}
		b.Write(raw[last:at])
		fmt.Fprintf(&b, `<span %s="%s"></span>`, anchorAttr, m.id)
		last = at
	}
	b.Write(raw[last:])
	return b.Bytes()
}

// anchorAttr marks an anchor this package inserted, until the document is
// parsed and it becomes an id.
const anchorAttr = "data-mobiread-anchor"
