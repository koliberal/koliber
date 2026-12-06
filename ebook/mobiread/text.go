package mobiread

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// The text.
//
// KF7 text is one HTML stream. A link names the byte it points at
// (filepos="0000012345") and a picture names its record (recindex="00005").
// An anchor is written at every byte something points at, so the links can
// become ordinary fragments.
//
// KF8 text is the book's original files, stored as skeletons with the
// fragments of their body cut out and stored after them. Putting each
// fragment back where its skeleton says gives back the original file. A link
// names a fragment and an offset into the file it belongs to
// (kindle:pos:fid:0004:off:0000000A0), and a picture names its resource
// (kindle:embed:0005).

// PageBreakAttr marks an <hr> that stands for a page break in a KF7 text.
const PageBreakAttr = "data-pagebreak"

var (
	pageBreakTag = regexp.MustCompile(`(?i)<mbp:pagebreak\b[^>]*>`)
	pageBreakEnd = regexp.MustCompile(`(?i)</mbp:pagebreak\s*>`)
	fileposAttr  = regexp.MustCompile(`(?i)\bfilepos\s*=\s*['"]?0*([0-9]+)`)
	posFid       = regexp.MustCompile(`kindle:pos:fid:([0-9A-V]+):off:([0-9A-V]+)`)
	embedRef     = regexp.MustCompile(`kindle:embed:([0-9A-V]+)`)
	flowRef      = regexp.MustCompile(`kindle:flow:([0-9A-V]+)`)
)

func readKF7(h *header, raw []byte, toc []rawTOCEntry, res *resources, book *Book) error {
	ids := map[int]string{}
	for _, m := range fileposAttr.FindAllSubmatch(raw, -1) {
		if pos, err := strconv.Atoi(string(m[1])); err == nil {
			ids[pos] = fileposID(pos)
		}
	}
	for _, e := range toc {
		if e.pos >= 0 {
			ids[e.pos] = fileposID(e.pos)
		}
	}
	text := insertAnchors(raw, ids, h.codepage != codepageWindows1252)
	// A page break is written as an element that never closes in HTML's
	// terms, so read as written it would swallow the rest of the book. It
	// becomes a rule marked as a page break. The positions are anchored
	// already, so changing the bytes moves nothing.
	text = pageBreakTag.ReplaceAll(text, []byte(`<hr `+PageBreakAttr+`="">`))
	text = pageBreakEnd.ReplaceAll(text, nil)
	doc, err := html.Parse(strings.NewReader(h.decoder()(text)))
	if err != nil {
		return corrupt("the text cannot be parsed: %v", err)
	}

	// The guide sits in the text's head, and names positions like a link.
	walk(doc, func(n *html.Node) bool {
		if n.Data != "reference" {
			return true
		}
		ref := GuideRef{Type: strings.ToLower(attr(n, "type")), Title: attr(n, "title")}
		if pos, err := strconv.Atoi(strings.Trim(attr(n, "filepos"), `"' `)); err == nil {
			ref.Target = fileposID(pos)
		}
		book.Guide = append(book.Guide, ref)
		return true
	})
	removeElements(doc, "guide", "reference")

	rewrite(doc, 0, func(n *html.Node) {
		switch n.Data {
		case "a":
			if v, ok := takeAttr(n, "filepos"); ok {
				if pos, err := strconv.Atoi(strings.Trim(v, `"' `)); err == nil {
					setAttr(n, "href", "#"+fileposID(pos))
				}
			} else if href := attr(n, "href"); strings.HasPrefix(href, "#") {
				setAttr(n, "href", "#"+partID(0, href[1:]))
			}
		case "img":
			idx, ok := takeAttr(n, "recindex")
			if !ok {
				idx, ok = takeAttr(n, "hirecindex")
			}
			if !ok {
				idx, ok = takeAttr(n, "lorecindex")
			}
			takeAttr(n, "hirecindex")
			takeAttr(n, "lorecindex")
			if !ok {
				return
			}
			num, err := strconv.Atoi(strings.TrimSpace(idx))
			if err != nil {
				book.Report.MissingImages++
				return
			}
			if r := res.picture(num); r != nil {
				setAttr(n, "src", r.Name)
			} else {
				book.Report.MissingImages++
			}
		}
	})
	book.Parts = []*Part{{Doc: doc}}

	for _, e := range toc {
		t := TOCEntry{Title: e.title, Depth: e.depth, Parent: e.parent}
		if e.pos >= 0 {
			t.Target = fileposID(e.pos)
		}
		book.TOC = append(book.TOC, t)
	}
	finishLinks(book)
	return nil
}

func fileposID(pos int) string { return fmt.Sprintf("filepos-%d", pos) }

// fragment is one entry of the fragment table: a piece of a file's body
// stored after its skeleton.
type fragment struct {
	// insert is where the piece goes, counted in the file's own bytes and
	// offset by where its skeleton starts in the text.
	insert int
	file   int
	length int
}

// partSpan is where a rebuilt file lies in the text: from the start of its
// skeleton to the end of its last fragment. The rebuilt file has exactly
// that many bytes, only in a different order.
type partSpan struct {
	start, end int
}

func readKF8(db *palmDB, h *header, raw []byte, toc []rawTOCEntry, res *resources, book *Book) error {
	flows, err := splitFlows(db, h, raw)
	if err != nil {
		return err
	}
	text := flows[0]
	for _, f := range flows[1:] {
		switch {
		case bytes.Contains(f, []byte("<svg")):
			book.Report.SVGFlows++
		default:
			book.Styles = append(book.Styles, h.decoder()(f))
		}
	}

	var frags []fragment
	if h.frag >= 0 {
		idx, err := readIndex(db, h.frag, "the fragment table")
		if err != nil {
			return err
		}
		for _, e := range idx.entries {
			insert, err := strconv.Atoi(e.name)
			if err != nil {
				return corrupt("a fragment has no position")
			}
			loc := e.tags[6]
			file := e.tags[3]
			if len(loc) < 2 || len(file) < 1 {
				return corrupt("a fragment has no place")
			}
			frags = append(frags, fragment{insert: insert, file: file[0], length: loc[1]})
		}
	}

	var parts [][]byte
	var spans []partSpan
	if h.skel >= 0 {
		idx, err := readIndex(db, h.skel, "the skeleton table")
		if err != nil {
			return err
		}
		next := 0
		for _, e := range idx.entries {
			count, loc := e.tags[1], e.tags[6]
			if len(count) < 1 || len(loc) < 2 {
				return corrupt("a skeleton has no place")
			}
			start, length := loc[0], loc[1]
			if start < 0 || length < 0 || start+length > len(text) {
				return corrupt("a skeleton lies outside the text")
			}
			file := append([]byte(nil), text[start:start+length]...)
			pos := start + length
			for k := 0; k < count[0]; k++ {
				if next >= len(frags) {
					return corrupt("a skeleton names more fragments than there are")
				}
				f := frags[next]
				next++
				if pos+f.length > len(text) || f.length < 0 {
					return corrupt("a fragment lies outside the text")
				}
				at := f.insert - start
				if at < 0 || at > len(file) {
					return corrupt("a fragment goes outside its file")
				}
				at = afterTag(file, at)
				piece := text[pos : pos+f.length]
				file = append(file[:at], append(append([]byte(nil), piece...), file[at:]...)...)
				pos += f.length
			}
			parts = append(parts, file)
			spans = append(spans, partSpan{start: start, end: pos})
		}
	} else {
		parts = [][]byte{text}
		spans = []partSpan{{start: 0, end: len(text)}}
	}

	// Where a fragment position lands: which file, and how far into it.
	locate := func(fid, off int) (int, int, bool) {
		if fid < 0 || fid >= len(frags) {
			return 0, 0, false
		}
		pos := frags[fid].insert + off
		for k, s := range spans {
			if pos >= s.start && pos < s.end {
				return k, pos - s.start, true
			}
		}
		// A position past its file's end points at the file.
		if f := frags[fid].file; f >= 0 && f < len(parts) {
			return f, 0, true
		}
		return 0, 0, false
	}
	partAnchors := make([]map[int]string, len(parts))
	for k := range partAnchors {
		partAnchors[k] = map[int]string{}
	}
	target := func(fid, off int) (string, bool) {
		k, at, ok := locate(fid, off)
		if !ok {
			return "", false
		}
		id := fmt.Sprintf("pos-%d-%d", k, at)
		partAnchors[k][at] = id
		return id, true
	}

	for _, p := range parts {
		for _, m := range posFid.FindAllSubmatch(p, -1) {
			target(int(base32(m[1])), int(base32(m[2])))
		}
	}
	for _, e := range toc {
		if e.fid >= 0 {
			target(e.fid, e.off)
		}
	}
	var guide []GuideRef
	if h.guide >= 0 {
		if idx, err := readIndex(db, h.guide, "the guide"); err == nil {
			for _, e := range idx.entries {
				ref := GuideRef{Type: strings.ToLower(e.name)}
				if v := e.tags[1]; len(v) > 0 {
					ref.Title = idx.strings[v[0]]
				}
				fid := -1
				if v := e.tags[3]; len(v) > 0 {
					fid = v[0]
				}
				if v := e.tags[6]; len(v) > 0 {
					fid = v[0]
				}
				if id, ok := target(fid, 0); ok {
					ref.Target = id
				}
				guide = append(guide, ref)
			}
		}
	}

	utf8Text := h.codepage != codepageWindows1252
	decode := h.decoder()
	for k, p := range parts {
		p = insertAnchors(p, partAnchors[k], utf8Text)
		doc, err := html.Parse(strings.NewReader(decode(p)))
		if err != nil {
			return corrupt("file %d cannot be parsed: %v", k, err)
		}
		rewrite(doc, k, func(n *html.Node) {
			if v := attr(n, "href"); v != "" {
				switch {
				case strings.HasPrefix(v, "kindle:pos:"):
					m := posFid.FindStringSubmatch(v)
					if m == nil {
						removeAttr(n, "href")
						break
					}
					if id, ok := target(int(base32([]byte(m[1]))), int(base32([]byte(m[2])))); ok {
						setAttr(n, "href", "#"+id)
					} else {
						removeAttr(n, "href")
					}
				case strings.HasPrefix(v, "#"):
					setAttr(n, "href", "#"+partID(k, v[1:]))
				}
			}
			if n.Data == "img" {
				src := attr(n, "src")
				if m := embedRef.FindStringSubmatch(src); m != nil {
					if r := res.picture(int(base32([]byte(m[1])))); r != nil {
						setAttr(n, "src", r.Name)
						return
					}
				}
				book.Report.MissingImages++
				removeAttr(n, "src")
			}
		})
		removeElements(doc, "link")
		book.Parts = append(book.Parts, &Part{Doc: doc})
	}

	for _, e := range toc {
		t := TOCEntry{Title: e.title, Depth: e.depth, Parent: e.parent}
		if e.fid >= 0 {
			if id, ok := target(e.fid, e.off); ok {
				t.Target = id
			}
		}
		book.TOC = append(book.TOC, t)
	}
	book.Guide = guide
	finishLinks(book)
	return nil
}

// splitFlows cuts the text into its flows: the book's files first, then its
// style sheets and drawings.
func splitFlows(db *palmDB, h *header, raw []byte) ([][]byte, error) {
	if h.fdst < 0 {
		return [][]byte{raw}, nil
	}
	rec, err := db.record(h.fdst, "the flow table")
	if err != nil {
		return nil, err
	}
	r := be(rec)
	if magic, ok := r.slice(0, 4); !ok || string(magic) != "FDST" {
		return nil, corrupt("the flow table is missing")
	}
	n, _ := r.u32(8)
	if n == 0 || n > 4096 {
		return nil, corrupt("the flow table declares %d flows", n)
	}
	var flows [][]byte
	for i := 0; i < int(n); i++ {
		start, ok1 := r.u32(12 + 8*i)
		end, ok2 := r.u32(16 + 8*i)
		if !ok1 || !ok2 || start > end || int(end) > len(raw) {
			return nil, corrupt("flow %d lies outside the text", i)
		}
		flows = append(flows, raw[start:end])
	}
	return flows, nil
}

// afterTag moves an insertion point that falls inside a tag to just after
// it. Some files give a fragment's position a few bytes off; a fragment put
// inside a tag would break the file.
func afterTag(file []byte, at int) int {
	lt := bytes.LastIndexByte(file[:at], '<')
	gt := bytes.LastIndexByte(file[:at], '>')
	if lt <= gt {
		return at
	}
	if end := bytes.IndexByte(file[at:], '>'); end >= 0 {
		return at + end + 1
	}
	return at
}

// base32 reads Amazon's base-32 numbers, digits 0-9 then A-V.
func base32(b []byte) int64 {
	var v int64
	for _, c := range b {
		var d int64
		switch {
		case c >= '0' && c <= '9':
			d = int64(c - '0')
		case c >= 'A' && c <= 'V':
			d = int64(c-'A') + 10
		default:
			return -1
		}
		v = v*32 + d
		if v > 1<<40 {
			return -1
		}
	}
	return v
}
