package pdfread

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Reading a PDF.
//
// A print PDF holds glyphs at positions and nothing else: no paragraphs, no
// headings, no notes. Everything the book means has to be read back off the
// page the way a typesetter would read a proof: from the type size, the face,
// the indent, the space between lines. This file does the first half of that,
// which is getting every glyph off the page with its face, size and position
// intact. pdf_layout.go does the second half.
//
// MuPDF does the PDF itself. Fonts, encodings, CID maps, ToUnicode tables,
// ligature decomposition and content stream interpretation are a large amount
// of specification, and a reader that gets them subtly wrong produces text
// that looks right and is not. mutool is one binary, holds no state between
// runs, and its structured text output carries every glyph with its font and
// its quad, which is exactly what the layout analysis needs.

// Options configures the reader.
type Options struct {
	// MutoolPath is the binary. Empty means MUTOOL_CMD, then PATH.
	MutoolPath string
	// KeepPrintPages reads the print edition's title pages and copyright
	// page as lines set the way the page sets them, where they stand,
	// instead of leaving them out.
	KeepPrintPages bool
	// SkipImages locates pictures without extracting their pixel bytes.
	// Used when inspecting a manuscript or finding text pages without
	// assembling an EPUB, so large illustrated PDFs never decode hundreds
	// of megabytes of images into memory.
	SkipImages bool
}

// Mutool returns the binary the reader will run.
func (o Options) Mutool() string {
	if p := strings.TrimSpace(o.MutoolPath); p != "" {
		return p
	}
	if p := strings.TrimSpace(os.Getenv("MUTOOL_CMD")); p != "" {
		return p
	}
	return "mutool"
}

// pdfDocument is everything read off the pages.
type pdfDocument struct {
	Pages []*pdfPage
	// Unmapped counts glyphs the PDF gives no Unicode for. A font without a
	// ToUnicode table and with a private encoding produces these, and the
	// text it carries cannot be read at all.
	Unmapped int
	// Glyphs counts every glyph read, so Unmapped can be judged against it.
	Glyphs int
	// sourceImages holds each original PDF page's image placeholders in MuPDF
	// order, so loadPDFImages matches them even when two-up spreads are split
	// into separate pages.
	sourceImages map[int][]*pdfImage
}

// pdfPage is one page.
type pdfPage struct {
	// Number is the page's position in the file, one based. It is not the
	// folio printed on the page.
	Number        int
	Width, Height float64
	Lines         []*pdfLine
	Images        []*pdfImage
}

// pdfLine is one line of type: glyphs sharing a baseline, read left to right.
type pdfLine struct {
	Spans    []*pdfSpan
	X0, X1   float64
	Top      float64
	Bottom   float64
	Baseline float64
	// Gaps are the stretches of white space wider than a word space that
	// were closed when runs on one baseline were joined. A table's columns
	// are separated by them.
	Gaps []gap
	// page is the page the line is set on.
	page *pdfPage
}

// gap is a horizontal stretch of white space within a line.
type gap struct{ X0, X1 float64 }

// pdfSpan is a run of glyphs in one face at one size.
type pdfSpan struct {
	Text string
	// Font is the PostScript name with any subset tag removed.
	Font   string
	Size   float64
	Bold   bool
	Italic bool
	// Super is set for a run set smaller and above the baseline of the line
	// it sits in: a note reference, or an ordinal suffix.
	Super bool
	// SmallCaps is set for a run in a small capitals face, whose lowercase
	// letters print as capitals.
	SmallCaps bool
	// Still are the byte offsets in Text of the spaces that move the pen
	// nothing, which may not be spaces at all: mendStillSpaces decides.
	Still    []int
	X0, X1   float64
	Top      float64
	Bottom   float64
	Baseline float64
	// InkX0 and InkX1 are where the span's first and last glyphs other
	// than spaces begin and end, and WordEnd where its first word ends: a
	// word processor lets the space after a line's last word hang in the
	// margin, so X1 says less about where the words stop.
	InkX0, InkX1, WordEnd float64
}

// pdfImage is a picture placed on a page.
type pdfImage struct {
	X0, Y0, X1, Y1 float64
	MediaType      string
	Data           []byte
	// present marks an image located by structured text when SkipImages
	// avoided extracting its pixel bytes.
	present bool
}

func (img *pdfImage) hasContent() bool {
	return img.present || len(img.Data) > 0
}

func (l *pdfLine) Text() string {
	var b strings.Builder
	for _, s := range l.Spans {
		b.WriteString(s.Text)
	}
	return b.String()
}

// mainSpan is the span carrying most of the line's text, which is the face
// and size the line is said to be set in.
func (l *pdfLine) mainSpan() *pdfSpan {
	var best *pdfSpan
	bestN := -1
	for _, s := range l.Spans {
		if s.Super {
			continue
		}
		n := utf8.RuneCountInString(strings.TrimSpace(s.Text))
		if n > bestN {
			best, bestN = s, n
		}
	}
	if best == nil && len(l.Spans) > 0 {
		best = l.Spans[0]
	}
	return best
}

func (l *pdfLine) size() float64 {
	if s := l.mainSpan(); s != nil {
		return s.Size
	}
	return 0
}

// readPDFText runs MuPDF over the file and reads the structured text.
//
// The text is written with mutool convert, which goes through MuPDF's
// document writer and so honours the structured-text options in every
// release. mutool draw does not: before 1.24 it ignores them for structured
// text and never reports where the pictures are, and later releases changed
// its glyph boxes, so the same book read differently on the server's
// MuPDF and on a newer one. The older releases can only write the
// converted text to a file.
func readPDFText(ctx context.Context, path string, opts Options) (*pdfDocument, error) {
	bin := opts.Mutool()
	out, err := os.CreateTemp("", "pdfread-*.xml")
	if err != nil {
		return nil, err
	}
	out.Close()
	defer os.Remove(out.Name())

	cmd := exec.CommandContext(ctx, bin, "convert", "-F", "stext", "-O", "preserve-images", "-o", out.Name(), path)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("pdf: mutool failed: %s", firstN(msg, 400))
	}
	f, err := os.Open(out.Name())
	if err != nil {
		return nil, err
	}
	doc, perr := parseStext(bufio.NewReaderSize(f, 1<<20))
	f.Close()
	if perr != nil {
		return nil, fmt.Errorf("pdf: structured text could not be read: %w", perr)
	}

	var withImages []int
	for n := range doc.sourceImages {
		withImages = append(withImages, n)
	}
	sort.Ints(withImages)
	if len(withImages) > 0 {
		if opts.SkipImages {
			for _, imgs := range doc.sourceImages {
				for _, img := range imgs {
					img.present = true
				}
			}
		} else if err := loadPDFImages(ctx, bin, path, doc, withImages); err != nil {
			return nil, err
		}
	}
	return doc, nil
}

// stextChar is one glyph as MuPDF reports it.
type stextChar struct {
	r                   rune
	x0, x1, top, bottom float64
	originX, baseline   float64
	font                string
	size                float64
	// still marks a space that moves the pen nothing: see dropPhantomSpaces.
	still bool
	// quad is the glyph's four corners as MuPDF reports them, kept for
	// turnLine.
	quad []float64
}

// rawPage holds one PDF page's glyphs and image boxes before lines are
// assembled, so two-up spreads can be split down the fold before lines on
// facing pages ever meet.
type rawPage struct {
	number int
	width  float64
	height float64
	lines  [][]stextChar
	images []*pdfImage
}

// parseStext reads MuPDF's structured text XML.
//
// The format is page > block > line > font > char, with image blocks beside
// the text blocks. Every glyph carries a quad and an origin, and that is all
// this reads: MuPDF's own grouping into blocks is a guess made without
// knowing what a book page looks like, and the layout analysis makes a better
// one.
func parseStext(r io.Reader) (*pdfDocument, error) {
	dec := xml.NewDecoder(&controlRefs{r: r})
	dec.Strict = false
	doc := &pdfDocument{}
	var cur *rawPage
	var rawPages []rawPage
	var lineChars []stextChar
	var curFont string
	var curSize float64
	var lineDir, lineBox []float64

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "page":
				cur = &rawPage{
					number: len(rawPages) + 1,
					width:  attrFloat(t, "width"),
					height: attrFloat(t, "height"),
				}
			case "line":
				lineChars = lineChars[:0]
				lineDir = attrFloats(attrValue(t, "dir"))
				lineBox = attrFloats(attrValue(t, "bbox"))
			case "font":
				curFont = stripSubsetTag(attrValue(t, "name"))
				curSize = attrFloat(t, "size")
			case "char":
				doc.Glyphs++
				c, ok := readStextChar(t, curFont, curSize)
				if !ok {
					doc.Unmapped++
					continue
				}
				lineChars = append(lineChars, c)
			case "image":
				if cur != nil {
					bb := attrFloats(attrValue(t, "bbox"))
					if len(bb) == 4 {
						cur.images = append(cur.images, &pdfImage{X0: bb[0], Y0: bb[1], X1: bb[2], Y1: bb[3]})
					}
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "line":
				if cur != nil && len(lineChars) > 0 {
					chars := append([]stextChar(nil), lineChars...)
					turnLine(chars, lineDir, lineBox)
					cur.lines = append(cur.lines, chars)
				}
			case "page":
				if cur != nil {
					rawPages = append(rawPages, *cur)
				}
				cur = nil
			}
		}
	}

	for _, rp := range rawPages {
		if len(rp.images) > 0 {
			if doc.sourceImages == nil {
				doc.sourceImages = map[int][]*pdfImage{}
			}
			doc.sourceImages[rp.number] = append([]*pdfImage(nil), rp.images...)
		}
	}
	rawPages = splitSpreads(rawPages)
	for i, rp := range rawPages {
		page := &pdfPage{
			Number: i + 1,
			Width:  rp.width,
			Height: rp.height,
			Images: rp.images,
		}
		page.Lines = assembleLines(dropOverprints(rp.lines))
		for _, l := range page.Lines {
			l.page = page
		}
		doc.Pages = append(doc.Pages, page)
	}
	return doc, nil
}

// splitSpreads splits two-up reader spreads — two portrait book pages exported
// side by side on one landscape sheet — down the vertical centerline before
// line assembly. Left unsplit, lines on the verso and recto share baselines
// across the binding gutter and look like a two-column table.
//
// Spreads are a document-level layout: a book either exports its interior
// sheets as landscape spreads (sometimes with single portrait cover or end
// pages) or it does not. A landscape sheet is split only when the document
// holds multiple clean two-sided spreads of the same size with a clear gutter
// around width/2 and virtually no text crossing the fold.
func splitSpreads(pages []rawPage) []rawPage {
	type sizeKey struct{ w, h int }
	// Count non-empty sheets and find the commonest landscape sheet size.
	nonEmpty := 0
	landCounts := map[sizeKey]int{}
	for _, rp := range pages {
		if len(rp.lines) == 0 && len(rp.images) == 0 {
			continue
		}
		nonEmpty++
		if rp.height > 0 && rp.width > rp.height*1.15 && rp.width <= rp.height*2.1 {
			k := sizeKey{int(math.Round(rp.width / 10)), int(math.Round(rp.height / 10))}
			landCounts[k]++
		}
	}
	var modal sizeKey
	modalN := 0
	for k, n := range landCounts {
		if n > modalN {
			modal, modalN = k, n
		}
	}
	if modalN < 2 || modalN*2 < nonEmpty {
		return pages
	}
	// Find exact modal width/height from the first matching sheet.
	var spreadW, spreadH float64
	for _, rp := range pages {
		if rp.height > 0 && rp.width > rp.height*1.15 && rp.width <= rp.height*2.1 {
			k := sizeKey{int(math.Round(rp.width / 10)), int(math.Round(rp.height / 10))}
			if k == modal {
				spreadW, spreadH = rp.width, rp.height
				break
			}
		}
	}
	matchesSpreadSize := func(rp rawPage) bool {
		return math.Abs(rp.width-spreadW) <= spreadW*0.05 && math.Abs(rp.height-spreadH) <= spreadH*0.05
	}

	type sheetCheck struct {
		candidate bool
		clean     bool
		twoSided  bool
	}
	checks := make([]sheetCheck, len(pages))
	textLand, cleanLand, twoSided := 0, 0, 0
	for i, rp := range pages {
		if !matchesSpreadSize(rp) {
			continue
		}
		checks[i].candidate = true
		if len(rp.lines) == 0 {
			checks[i].clean = true
			continue
		}
		textLand++
		mid := rp.width / 2
		cross, leftN, rightN := 0, 0, 0
		leftMax, rightMin := math.Inf(-1), math.Inf(1)
		var sizeSum float64
		sizeN := 0
		for _, line := range rp.lines {
			sz := dominantSize(line)
			if sz <= 0 {
				continue
			}
			c, lMax, rMin, hasL, hasR := inspectSpreadLine(line, mid, sz)
			if c {
				cross++
				continue
			}
			if hasL {
				leftN++
				if lMax > leftMax {
					leftMax = lMax
				}
			}
			if hasR {
				rightN++
				if rMin < rightMin {
					rightMin = rMin
				}
			}
			sizeSum += sz
			sizeN++
		}
		if cross == 0 {
			checks[i].clean = true
			cleanLand++
			if leftN >= 2 && rightN >= 2 && sizeN > 0 {
				bodySz := sizeSum / float64(sizeN)
				if mid-leftMax >= bodySz*0.8 && rightMin-mid >= bodySz*0.8 {
					checks[i].twoSided = true
					twoSided++
				}
			}
		}
	}
	if twoSided < 2 || textLand == 0 || cleanLand*10 < textLand*8 {
		return pages
	}

	out := make([]rawPage, 0, len(pages)*2)
	for i, rp := range pages {
		if !checks[i].candidate || !checks[i].clean {
			out = append(out, rp)
			continue
		}
		left, right := splitRawSpread(rp)
		// Drop a leading blank verso on the very first sheet (so page 1 is
		// recto, keeping facing-page parity) and a trailing blank recto on
		// the last sheet, while keeping interior blank halves intact.
		dropLeft := i == 0 && len(left.lines) == 0 && len(left.images) == 0
		dropRight := i == len(pages)-1 && len(right.lines) == 0 && len(right.images) == 0
		if !dropLeft {
			out = append(out, left)
		}
		if !dropRight {
			out = append(out, right)
		}
	}
	return out
}

// inspectSpreadLine reports whether a raw MuPDF line genuinely crosses mid,
// or instead lies on one half (or on both halves separated by a clear gutter
// wider than two ems, when MuPDF joined lines across the fold).
func inspectSpreadLine(line []stextChar, mid, sz float64) (crosses bool, leftMax, rightMin float64, hasLeft, hasRight bool) {
	leftMax, rightMin = math.Inf(-1), math.Inf(1)
	for _, c := range line {
		if c.r == ' ' {
			continue
		}
		if c.x0 < mid-sz*0.15 && c.x1 > mid+sz*0.15 {
			return true, 0, 0, false, false
		}
		cx := (c.x0 + c.x1) / 2
		if cx < mid {
			hasLeft = true
			if c.x1 > leftMax {
				leftMax = c.x1
			}
		} else {
			hasRight = true
			if c.x0 < rightMin {
				rightMin = c.x0
			}
		}
	}
	if hasLeft && hasRight && rightMin-leftMax < sz*2.0 {
		return true, 0, 0, false, false
	}
	return false, leftMax, rightMin, hasLeft, hasRight
}

// splitRawSpread divides one landscape spread sheet at width/2 into left and
// right portrait pages, shifting the right page's coordinates back to x = 0.
func splitRawSpread(rp rawPage) (left, right rawPage) {
	mid := rp.width / 2
	left = rawPage{number: rp.number, width: mid, height: rp.height}
	right = rawPage{number: rp.number, width: mid, height: rp.height}
	for _, line := range rp.lines {
		var lchars, rchars []stextChar
		for _, c := range line {
			cx := (c.x0 + c.x1) / 2
			if cx < mid {
				lchars = append(lchars, c)
			} else {
				rchars = append(rchars, shiftStextChar(c, -mid))
			}
		}
		if hasNonSpace(lchars) {
			left.lines = append(left.lines, trimTrailingSpaces(lchars))
		}
		if hasNonSpace(rchars) {
			right.lines = append(right.lines, trimLeadingSpaces(rchars))
		}
	}
	for _, img := range rp.images {
		cx := (img.X0 + img.X1) / 2
		if cx < mid {
			left.images = append(left.images, img)
		} else {
			img.X0 -= mid
			img.X1 -= mid
			right.images = append(right.images, img)
		}
	}
	return left, right
}

func shiftStextChar(c stextChar, dx float64) stextChar {
	c.x0 += dx
	c.x1 += dx
	c.originX += dx
	if len(c.quad) > 0 {
		q := append([]float64(nil), c.quad...)
		for i := 0; i+1 < len(q); i += 2 {
			q[i] += dx
		}
		c.quad = q
	}
	return c
}

func hasNonSpace(chars []stextChar) bool {
	for _, c := range chars {
		if c.r != ' ' {
			return true
		}
	}
	return false
}

func trimTrailingSpaces(chars []stextChar) []stextChar {
	for len(chars) > 0 && chars[len(chars)-1].r == ' ' {
		chars = chars[:len(chars)-1]
	}
	return chars
}

func trimLeadingSpaces(chars []stextChar) []stextChar {
	for len(chars) > 0 && chars[0].r == ' ' {
		chars = chars[1:]
	}
	return chars
}

// dropOverprints removes every glyph that repeats one already drawn on the
// page in the same place. Layout programs print text twice when it sits in
// two layers or is overprinted for the press, and fake a bold face by striking
// a word again a hair to the side; MuPDF reports each impression, so the page
// would read "ParathënieParathënie" and a book twice over. Two different
// letters never share an origin, so a repeat is the same ink. The tolerance
// is a small part of an em: the double strike moves the pen a fraction of a
// point, while the narrowest letter set beside its twin, as in "ll", is a
// quarter of an em away.
//
// One glyph can share its twin's origin with nothing printed twice: a word
// processor sets the "l" of an "fl" ligature where the next "l" begins, in
// "flluska", and a space where the ligature's phantom space stands. Such a
// twin is a glyph or two back on the same line, and a lone repeat so near
// its twin is kept.
func dropOverprints(raw [][]stextChar) [][]stextChar {
	type key struct {
		r    rune
		base int
	}
	type at struct {
		c          stextChar
		line, char int
	}
	seen := map[key][]at{}
	// twin finds the glyph a glyph repeats, if any, and records it.
	twin := func(c stextChar, line, char int) (at, bool) {
		tol := c.size * 0.12
		if tol <= 0 {
			return at{}, false
		}
		b := int(math.Floor(c.baseline / tol))
		for _, k := range []key{{c.r, b - 1}, {c.r, b}, {c.r, b + 1}} {
			for _, o := range seen[k] {
				if math.Abs(o.c.originX-c.originX) < tol && math.Abs(o.c.baseline-c.baseline) < tol &&
					math.Abs(o.c.size-c.size) < tol {
					return o, true
				}
			}
		}
		k := key{c.r, b}
		seen[k] = append(seen[k], at{c, line, char})
		return at{}, false
	}
	out := raw[:0]
	for li, line := range raw {
		again := make([]bool, len(line))
		near := make([]bool, len(line))
		for i, c := range line {
			if o, ok := twin(c, li, i); ok {
				again[i] = true
				near[i] = o.line == li && i-o.char <= 3
			}
		}
		kept := line[:0]
		for i := 0; i < len(line); {
			j := i
			for j < len(line) && again[j] == again[i] {
				j++
			}
			if !again[i] || (j-i == 1 && near[i]) {
				kept = append(kept, line[i:j]...)
			}
			i = j
		}
		if len(kept) > 0 {
			out = append(out, kept)
		}
	}
	return out
}

// controlRefs reads MuPDF's structured text with every character reference to
// a control character made a reference to U+FFFD. A glyph a PDF maps to a
// control character carries no text, and MuPDF writes it as "&#x8;", which
// XML forbids and the decoder refuses, failing the whole book on one stray
// glyph. As U+FFFD it is counted with the other glyphs that cannot be read.
type controlRefs struct {
	r    io.Reader
	out  []byte
	held []byte
	err  error
}

// controlRefRe matches a reference to a C0 control character other than a
// tab, a line feed or a carriage return.
var controlRefRe = regexp.MustCompile(`&#(?:[xX]0*(?:[0-8bBcCeEfF]|1[0-9a-fA-F])|0*(?:[0-8]|1[124-9]|2[0-9]|3[01]));`)

// maxRefLen is the longest a reference can be and still be one controlRefRe
// matches, given leading zeros: it is how much of a read is held back when it
// ends inside what may be one.
const maxRefLen = 16

func (c *controlRefs) Read(p []byte) (int, error) {
	for len(c.out) == 0 {
		if c.err != nil {
			return 0, c.err
		}
		buf := make([]byte, 64<<10)
		n, err := c.r.Read(buf)
		c.err = err
		chunk := append(c.held, buf[:n]...)
		c.held = nil
		// A reference cut by the end of the read is finished by the next.
		if amp := bytes.LastIndexByte(chunk, '&'); err == nil && amp >= 0 && amp > len(chunk)-maxRefLen && bytes.IndexByte(chunk[amp:], ';') < 0 {
			c.held = append([]byte(nil), chunk[amp:]...)
			chunk = chunk[:amp]
		}
		c.out = controlRefRe.ReplaceAll(chunk, []byte("&#xFFFD;"))
	}
	n := copy(p, c.out)
	c.out = c.out[n:]
	return n, nil
}

func readStextChar(t xml.StartElement, font string, size float64) (stextChar, bool) {
	cs := attrValue(t, "c")
	r, _ := utf8.DecodeRuneInString(cs)
	if cs == "" || r == utf8.RuneError || r == '�' {
		return stextChar{}, false
	}
	q := attrFloats(attrValue(t, "quad"))
	c := stextChar{r: r, font: font, size: size}
	if len(q) == 8 {
		c.quad = q
		c.x0 = math.Min(q[0], q[4])
		c.x1 = math.Max(q[2], q[6])
		c.top = math.Min(q[1], q[3])
		c.bottom = math.Max(q[5], q[7])
	} else if bb := attrFloats(attrValue(t, "bbox")); len(bb) == 4 {
		c.x0, c.top, c.x1, c.bottom = bb[0], bb[1], bb[2], bb[3]
	}
	c.originX = attrFloat(t, "x")
	c.baseline = attrFloat(t, "y")
	if c.baseline == 0 {
		c.baseline = c.bottom
	}
	return c, true
}

// turnLine sets a line printed at an angle, as a title run up the side of its
// page, as the horizontal line it reads as. Everything after this reads lines
// across the page: a line run upwards has every glyph at one x, so its spaces
// would move the pen nothing and its words run together. The line is turned
// about its own box, which keeps every distance between its glyphs, and is
// set from the box's top left corner.
func turnLine(chars []stextChar, dir, box []float64) {
	if len(dir) != 2 || len(box) != 4 {
		return
	}
	dx, dy := dir[0], dir[1]
	if dx > 0.999 && math.Abs(dy) < 0.001 {
		return
	}
	along := func(x, y float64) float64 { return x*dx + y*dy }
	across := func(x, y float64) float64 { return y*dx - x*dy }
	corners := func(c stextChar) [][2]float64 {
		if len(c.quad) == 8 {
			q := c.quad
			return [][2]float64{{q[0], q[1]}, {q[2], q[3]}, {q[4], q[5]}, {q[6], q[7]}}
		}
		return [][2]float64{{c.x0, c.top}, {c.x1, c.top}, {c.x0, c.bottom}, {c.x1, c.bottom}}
	}
	aMin, pMin := math.Inf(1), math.Inf(1)
	for _, c := range chars {
		for _, k := range corners(c) {
			aMin = math.Min(aMin, along(k[0], k[1]))
			pMin = math.Min(pMin, across(k[0], k[1]))
		}
	}
	for i := range chars {
		c := &chars[i]
		a0, a1, p0, p1 := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
		for _, k := range corners(*c) {
			a, p := along(k[0], k[1]), across(k[0], k[1])
			a0, a1 = math.Min(a0, a), math.Max(a1, a)
			p0, p1 = math.Min(p0, p), math.Max(p1, p)
		}
		ox, oy := c.originX, c.baseline
		c.x0, c.x1 = box[0]+a0-aMin, box[0]+a1-aMin
		c.top, c.bottom = box[1]+p0-pMin, box[1]+p1-pMin
		c.originX, c.baseline = box[0]+along(ox, oy)-aMin, box[1]+across(ox, oy)-pMin
		c.quad = nil
	}
}

// stripSubsetTag removes the six-letter tag a PDF puts before an embedded
// subset's name: "FEBBOL+PalatinoLinotype-Roman".
func stripSubsetTag(name string) string {
	if i := strings.IndexByte(name, '+'); i == 6 {
		return name[i+1:]
	}
	return name
}

func attrFloat(t xml.StartElement, name string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(attrValue(t, name)), 64)
	return v
}

func attrFloats(s string) []float64 {
	fields := strings.Fields(s)
	out := make([]float64, 0, len(fields))
	for _, f := range fields {
		v, err := strconv.ParseFloat(f, 64)
		if err != nil {
			return nil
		}
		out = append(out, v)
	}
	return out
}

// isBoldFace and isItalicFace read the weight and slant from the face's
// name, which is where a PostScript font says it. The names are often
// truncated ("PalatinoLinotype-BoldIta"), so the tests look for stems.
func isBoldFace(font string) bool {
	f := strings.ToLower(faceStyle(font))
	for _, k := range []string{"bold", "black", "heavy", "semibold", "demi", "extrabold", "ultra"} {
		if strings.Contains(f, k) {
			return true
		}
	}
	return false
}

func isItalicFace(font string) bool {
	style := faceStyle(font)
	f := strings.ToLower(style)
	if strings.Contains(f, "ital") || strings.Contains(f, "oblique") || strings.Contains(f, "slant") || strings.Contains(f, "kursiv") {
		return true
	}
	// Adobe's own abbreviation: "MinionPro-It", "MinionPro-BoldIt".
	if italicAbbrev.MatchString(style) {
		return true
	}
	// MuPDF keeps 31 bytes of a name, subset tag included, so a long name
	// arrives cut short: "PalatinoLinotype-BoldIta". Require a style
	// separator or a capital I so a roman family ending in "-ita"
	// ("Aparajita") is not taken for italic.
	if strings.HasSuffix(style, "Ita") || (strings.ContainsAny(font, "-,") && strings.HasSuffix(f, "ita")) {
		return true
	}
	return false
}

var italicAbbrev = regexp.MustCompile(`It(?:[A-Z0-9]|$)`)

// isSmallCapsFace reports whether a face is a small capitals cut, named so
// after its style: "JansonSSi-SC700", "MinionPro-RegularSC",
// "AGaramond-SmallCaps". Such a face prints its lowercase letters as
// capitals.
func isSmallCapsFace(font string) bool {
	if !strings.ContainsAny(font, "-,") {
		return false
	}
	style := faceStyle(font)
	f := strings.ToLower(style)
	return strings.Contains(f, "smallcap") || strings.Contains(f, "smcp") || smallCapsAbbrev.MatchString(style)
}

var smallCapsAbbrev = regexp.MustCompile(`(?:^|[a-z])SC(?:[0-9]|$)`)

// faceStyle is the part of a PostScript name after the family:
// "TimesNewRomanPS-BoldItalicMT" gives "BoldItalicMT". A name with no style
// part is returned whole, since some faces carry it run together
// ("GaramondItalic").
func faceStyle(font string) string {
	if i := strings.IndexAny(font, "-,"); i >= 0 {
		return font[i+1:]
	}
	return font
}

// faceFamily is the family part of a PostScript name.
func faceFamily(font string) string {
	if i := strings.IndexAny(font, "-,"); i >= 0 {
		return font[:i]
	}
	return font
}

// assembleLines turns MuPDF's lines into lines of type.
//
// Two things happen here that MuPDF does not do.
//
// The phantom spaces after ligatures are removed. A print PDF made by InDesign
// maps its ligature glyphs to the letters they stand for and then places a
// space glyph back inside the ligature's own box, so "rafinuara" reads as
// "rafi nuara" and "fjalë" as "fj alë". A real word space starts where the
// glyph before it ends. A space that starts well inside the glyph before it
// is not a space anyone set, and it is dropped. A space that moves the pen
// nothing, the glyph after it set where it stands, may be a word space the
// typesetter squeezed out, "errët të" printed as "errëttë", or no space at
// all, "mbytëse" read as "mby tëse". The page cannot tell the two apart; the
// book's words can, and mendStillSpaces asks them.
//
// Runs on one baseline that MuPDF reported as separate lines are joined, and
// a superscript run is attached to the line it rises from rather than being
// left as a tiny line of its own.
func assembleLines(raw [][]stextChar) []*pdfLine {
	var lines []*pdfLine
	for _, chars := range raw {
		chars = dropPhantomSpaces(chars)
		if len(chars) == 0 {
			continue
		}
		lines = append(lines, linesFromChars(chars)...)
	}
	return attachDropCaps(mergeBaselines(lines))
}

// attachDropCaps gives a drop cap back to the line it begins. A drop cap is
// the first letter of a paragraph set several lines high, and it sits on the
// baseline of the last line it spans, so it reads as the start of that line:
// "homa është e vogël" over "Dmbytëse". The letter is moved to the head of
// the topmost line beside it, and the lines it pushed to the right are given
// the left edge the paragraph's lines have under it, so they read as the
// paragraph going on rather than as lines set in.
func attachDropCaps(lines []*pdfLine) []*pdfLine {
	gone := map[*pdfLine]bool{}
	for j, l := range lines {
		if len(l.Spans) == 0 {
			continue
		}
		letter := l.Spans[0]
		text := strings.TrimSpace(letter.Text)
		if letter.Super || text == "" || utf8.RuneCountInString(text) > 3 {
			continue
		}
		// A drop cap is a letter, optionally preceded by an opening quote or
		// dialogue dash (e.g. "“P" or "— N"), or a standalone opening
		// quotation mark set several lines high before the first word.
		core := strings.TrimLeft(text, "“”\"«»‘’„—–- ")
		isOpenQuote := core == "" && strings.ContainsRune("“\"«„‘", func() rune { r, _ := utf8.DecodeRuneInString(text); return r }()) && utf8.RuneCountInString(text) == 1
		if !isOpenQuote {
			if core == "" || utf8.RuneCountInString(core) > 2 {
				continue
			}
			if r, _ := utf8.DecodeRuneInString(core); !unicode.IsLetter(r) {
				continue
			}
		}
		letterEnd := letter.InkX1
		if letterEnd == 0 {
			letterEnd = letter.X1
		}
		// The lines beside the letter: above its baseline, below its top,
		// and starting to its right. The text they are set in is a half of
		// the letter's size or less.
		var host *pdfLine
		var beside []*pdfLine
		for _, h := range lines[:j] {
			if gone[h] || h.Baseline < letter.Top || h.X0 < letterEnd-h.size()*0.5 || letter.Size < h.size()*2 {
				continue
			}
			if host == nil {
				host = h
			} else {
				beside = append(beside, h)
			}
		}
		if host == nil {
			continue
		}
		size := host.size()
		l.Spans = l.Spans[1:]
		for len(l.Spans) > 0 && strings.TrimSpace(l.Spans[0].Text) == "" {
			l.Spans = l.Spans[1:]
		}
		if len(l.Spans) == 0 {
			gone[l] = true
		} else if letter.Size >= l.size()*2 {
			beside = append(beside, l)
		}
		// Under the letter the paragraph takes its own left edge again.
		left := letter.X0
		for _, n := range lines[j+1:] {
			if gone[n] {
				continue
			}
			if n.Baseline-l.Baseline < size*2.5 && n.X0 < letterEnd {
				left = n.X0
			}
			break
		}
		// Preserve a real space after a single-letter word drop cap (e.g. "I "
		// before "lënë"), while dropping stray padding around quotes or word starts.
		if !isOpenQuote && strings.HasSuffix(letter.Text, " ") && letter.InkX1 > 0 && letter.X1-letter.InkX1 > size*0.2 {
			letter.Text = text + " "
		} else {
			letter.Text = text
		}
		host.Spans = append([]*pdfSpan{letter}, host.Spans...)
		finishLine(host, host.Baseline)
		for _, b := range beside {
			finishLine(b, b.Baseline)
			b.X0 = math.Min(b.X0, left)
		}
	}
	out := lines[:0]
	for _, l := range lines {
		if !gone[l] {
			out = append(out, l)
		}
	}
	return out
}

func dropPhantomSpaces(chars []stextChar) []stextChar {
	chars = dropRepeatedSpaces(chars)
	out := chars[:0:0]
	for i, c := range chars {
		if c.r == ' ' && len(out) > 0 {
			prev := out[len(out)-1]
			width := c.x1 - c.x0
			if width <= 0 {
				width = c.size * 0.25
			}
			if prev.r != ' ' && c.x0 < prev.x1-width*0.5 {
				continue
			}
			if unicode.IsLetter(prev.r) && endsOnHyphenAt(chars[i+1:], c) {
				continue
			}
			// The next glyph set where the space stands, between letters.
			c.still = i+1 < len(chars) && unicode.IsLetter(prev.r) && unicode.IsLetter(chars[i+1].r) &&
				chars[i+1].originX-c.originX < c.size*0.02
		}
		out = append(out, c)
	}
	return out
}

// endsOnHyphenAt reports whether the line ends, after the space sp, in a
// hyphen set where the space stands. MuPDF 1.23 reads a word broken at the
// line's end that way, where 1.28 reads a soft hyphen; the space moves the pen
// nothing and the word is broken, not spaced.
func endsOnHyphenAt(rest []stextChar, sp stextChar) bool {
	for len(rest) > 0 && rest[len(rest)-1].r == ' ' {
		rest = rest[:len(rest)-1]
	}
	if len(rest) != 1 || (rest[0].r != '-' && rest[0].r != '\u00ad' && rest[0].r != '\u2010') {
		return false
	}
	return math.Abs(rest[0].originX-sp.originX) < sp.size*0.02
}

// dropRepeatedSpaces keeps one of two spaces set one after the other at the
// same point. MuPDF 1.23 reports some spaces twice where 1.28 reports them
// once; a second space where the first stands moves the pen nothing more.
func dropRepeatedSpaces(chars []stextChar) []stextChar {
	out := chars[:0:0]
	for _, c := range chars {
		if c.r == ' ' && len(out) > 0 {
			prev := out[len(out)-1]
			if prev.r == ' ' && math.Abs(prev.originX-c.originX) < c.size*0.02 && math.Abs(prev.baseline-c.baseline) < c.size*0.02 {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// linesFromChars splits one MuPDF line into spans, and into separate lines
// where the glyphs do not share a baseline.
func linesFromChars(chars []stextChar) []*pdfLine {
	line := &pdfLine{}
	var span *pdfSpan
	var b strings.Builder
	flush := func() {
		if span == nil {
			return
		}
		span.Text = b.String()
		b.Reset()
		if span.Text != "" {
			line.Spans = append(line.Spans, span)
		}
		span = nil
	}
	// The line's baseline is the one most of its glyphs sit on.
	base := dominantBaseline(chars)
	mainSize := dominantSize(chars)
	for _, c := range chars {
		super := c.size < mainSize*0.85 && c.baseline < base-c.size*0.2 && c.r != ' '
		wideGap := c.r != ' ' && span != nil && span.InkX1 > 0 && c.x0-span.InkX1 > mainSize*1.2
		if wideGap {
			prevEnd := span.InkX1
			if s := b.String(); s != "" && !strings.HasSuffix(s, " ") {
				b.WriteByte(' ')
			}
			flush()
			line.Gaps = append(line.Gaps, gap{X0: prevEnd, X1: c.x0})
		}
		if span == nil || span.Font != c.font || math.Abs(span.Size-c.size) > 0.05 || span.Super != super {
			flush()
			span = &pdfSpan{
				Font: c.font, Size: c.size,
				Bold: isBoldFace(c.font), Italic: isItalicFace(c.font),
				SmallCaps: isSmallCapsFace(c.font),
				Super:     super,
				X0:        c.x0, X1: c.x1, Top: c.top, Bottom: c.bottom,
				Baseline: c.baseline,
			}
		}
		if c.still {
			span.Still = append(span.Still, b.Len())
		}
		if c.r == ' ' {
			if span.InkX1 > 0 && span.WordEnd == 0 {
				span.WordEnd = span.InkX1
			}
		} else {
			if span.InkX1 == 0 {
				span.InkX0 = c.x0
			}
			span.InkX1 = c.x1
		}
		b.WriteRune(c.r)
		if c.x1 > span.X1 {
			span.X1 = c.x1
		}
		if c.x0 < span.X0 {
			span.X0 = c.x0
		}
		span.Top = math.Min(span.Top, c.top)
		span.Bottom = math.Max(span.Bottom, c.bottom)
	}
	flush()
	if len(line.Spans) == 0 {
		return nil
	}
	finishLine(line, base)
	return []*pdfLine{line}
}

func dominantBaseline(chars []stextChar) float64 {
	weight := map[float64]int{}
	for _, c := range chars {
		if c.r == ' ' {
			continue
		}
		weight[math.Round(c.baseline*4)/4]++
	}
	best, bestN := 0.0, -1
	for k, n := range weight {
		if n > bestN || (n == bestN && k > best) {
			best, bestN = k, n
		}
	}
	if bestN < 0 && len(chars) > 0 {
		return chars[0].baseline
	}
	return best
}

func dominantSize(chars []stextChar) float64 {
	weight := map[float64]int{}
	for _, c := range chars {
		if c.r == ' ' {
			continue
		}
		weight[math.Round(c.size*10)/10]++
	}
	best, bestN := 0.0, -1
	for k, n := range weight {
		if n > bestN || (n == bestN && k > best) {
			best, bestN = k, n
		}
	}
	if bestN < 0 && len(chars) > 0 {
		return chars[0].size
	}
	return best
}

// inkEnd is where the line's last word ends.
func (l *pdfLine) inkEnd() float64 {
	end := math.Inf(-1)
	for _, s := range l.Spans {
		switch {
		case s.InkX1 > 0:
			end = math.Max(end, s.InkX1)
		case strings.TrimSpace(s.Text) != "":
			end = math.Max(end, s.X1)
		}
	}
	if math.IsInf(end, -1) {
		return l.X1
	}
	return end
}

// firstWordWidth is how wide the line's first word is set.
func (l *pdfLine) firstWordWidth() float64 {
	for i, s := range l.Spans {
		if strings.TrimSpace(s.Text) == "" {
			continue
		}
		if s.InkX1 == 0 {
			return wordWidthEstimate(s)
		}
		end := s.WordEnd
		if end == 0 {
			// The span is all one word, which may run on into the next
			// span when its face changes inside the word.
			end = s.InkX1
			for _, n := range l.Spans[i+1:] {
				if n.InkX1 == 0 || strings.HasPrefix(n.Text, " ") || n.X0-end > n.Size*0.15 {
					break
				}
				if n.WordEnd > 0 {
					end = n.WordEnd
					break
				}
				end = n.InkX1
			}
		}
		return end - s.InkX0
	}
	return 0
}

// wordWidthEstimate is a span's first word's width, the span's width shared
// out evenly among its characters, for a span read without its glyphs.
func wordWidthEstimate(s *pdfSpan) float64 {
	text := []rune(strings.TrimLeft(s.Text, " "))
	if len(text) == 0 {
		return 0
	}
	per := (s.X1 - s.X0) / float64(len([]rune(s.Text)))
	n := 0
	for n < len(text) && text[n] != ' ' {
		n++
	}
	return per * float64(n)
}

func finishLine(l *pdfLine, base float64) {
	l.Baseline = base
	l.X0, l.X1 = math.Inf(1), math.Inf(-1)
	l.Top, l.Bottom = math.Inf(1), math.Inf(-1)
	for _, s := range l.Spans {
		if strings.TrimSpace(s.Text) == "" && len(l.Spans) > 1 {
			continue
		}
		l.X0 = math.Min(l.X0, s.X0)
		l.X1 = math.Max(l.X1, s.X1)
		l.Top = math.Min(l.Top, s.Top)
		l.Bottom = math.Max(l.Bottom, s.Bottom)
	}
	if math.IsInf(l.X0, 0) {
		l.X0, l.X1, l.Top, l.Bottom = l.Spans[0].X0, l.Spans[0].X1, l.Spans[0].Top, l.Spans[0].Bottom
	}
}

// mergeBaselines joins lines that sit on one baseline and touch, and attaches
// superscript fragments to the line they belong to.
func mergeBaselines(lines []*pdfLine) []*pdfLine {
	sort.SliceStable(lines, func(i, j int) bool {
		if math.Abs(lines[i].Baseline-lines[j].Baseline) > 0.5 {
			return lines[i].Baseline < lines[j].Baseline
		}
		return lines[i].X0 < lines[j].X0
	})
	var joined []*pdfLine
	for _, l := range lines {
		if len(joined) > 0 {
			prev := joined[len(joined)-1]
			size := math.Max(prev.size(), l.size())
			// A justified line with few, long words stretches its spaces
			// well past an em, and MuPDF then reports the words as separate
			// lines. Runs of one size on one baseline are one line up to a
			// gap no word space reaches. A dialogue dash tabbed before its
			// line in a slightly smaller size belongs to that line too.
			limit := size * 0.9
			if math.Abs(prev.size()-l.size()) < 0.1 {
				limit = size * 3
			} else if isDialogueDash(prev.Text()) {
				limit = size * 2.5
			}
			if math.Abs(prev.Baseline-l.Baseline) < size*0.25 && l.X0-prev.X1 < limit && l.X0 >= prev.X0 {
				joinLine(prev, l)
				continue
			}
		}
		joined = append(joined, l)
	}
	// A superscript is often its own line in MuPDF's output, and it can come
	// before or after the line it rises from, so every line is a candidate
	// host.
	attached := map[*pdfLine]bool{}
	for _, l := range joined {
		if host := superscriptHost(joined, l, attached); host != nil {
			for _, s := range l.Spans {
				s.Super = true
			}
			insertSpans(host, l.Spans)
			attached[l] = true
		}
	}
	out := joined[:0]
	for _, l := range joined {
		if !attached[l] {
			out = append(out, l)
		}
	}
	return out
}

// superscriptHost finds the line a small raised fragment belongs to: one set
// in a larger size whose vertical extent contains the fragment's baseline,
// and which ends or begins right beside it.
func superscriptHost(lines []*pdfLine, l *pdfLine, attached map[*pdfLine]bool) *pdfLine {
	text := strings.TrimSpace(l.Text())
	if text == "" || utf8.RuneCountInString(text) > 4 || isDialogueDash(text) {
		return nil
	}
	small := l.size()
	// A fragment that already sits on a larger line's baseline is part of
	// that row, not a superscript rising from the line below it.
	for _, o := range lines {
		if o != l && !attached[o] && small < o.size()*0.85 && math.Abs(o.Baseline-l.Baseline) < 1.0 {
			return nil
		}
	}
	for _, h := range lines {
		if h == l || attached[h] {
			continue
		}
		hs := h.size()
		if small >= hs*0.85 {
			continue
		}
		if l.Baseline >= h.Baseline-0.1 || l.Baseline < h.Top-small*0.5 {
			continue
		}
		if l.X0 > h.X1+hs*0.6 || l.X1 < h.X0-hs*0.6 {
			continue
		}
		return h
	}
	return nil
}

func insertSpans(host *pdfLine, spans []*pdfSpan) {
	all := append(append([]*pdfSpan{}, host.Spans...), spans...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].X0 < all[j].X0 })
	host.Spans = all
	finishLine(host, host.Baseline)
}

func isDialogueDash(s string) bool {
	t := strings.TrimSpace(s)
	return t == "-" || t == "–" || t == "—"
}

func joinLine(prev, l *pdfLine) {
	g := l.X0 - prev.X1
	if g > math.Max(prev.size(), l.size())*0.8 && !isDialogueDash(prev.Text()) {
		prev.Gaps = append(prev.Gaps, gap{X0: prev.X1, X1: l.X0})
	}
	prev.Gaps = append(prev.Gaps, l.Gaps...)
	gap := g
	last := prev.Spans[len(prev.Spans)-1]
	first := l.Spans[0]
	needSpace := gap > math.Max(prev.size(), l.size())*0.15 &&
		!strings.HasSuffix(last.Text, " ") && !strings.HasPrefix(first.Text, " ")
	if needSpace {
		last.Text += " "
	}
	prev.Spans = append(prev.Spans, l.Spans...)
	finishLine(prev, prev.Baseline)
}

// loadPDFImages fetches the pictures the structured text only located.
//
// The structured text gives each image's box and nothing else. MuPDF's HTML
// output carries the same images, in the same order, as data URLs, so the
// two are matched page by page in order. Both come from the same device run
// over the same page, which is what makes the order reliable.
const pdfImageBatchSize = 16

func loadPDFImages(ctx context.Context, bin, path string, doc *pdfDocument, pages []int) error {
	for start := 0; start < len(pages); start += pdfImageBatchSize {
		end := start + pdfImageBatchSize
		if end > len(pages) {
			end = len(pages)
		}
		if err := loadPDFImagesBatch(ctx, bin, path, doc, pages[start:end]); err != nil {
			return err
		}
	}
	return nil
}

func loadPDFImagesBatch(ctx context.Context, bin, path string, doc *pdfDocument, pages []int) error {
	list := make([]string, len(pages))
	for i, n := range pages {
		list[i] = strconv.Itoa(n)
	}
	cmd := exec.CommandContext(ctx, bin, "draw", "-q", "-F", "html", "-O", "preserve-images", "-o", "-", path, strings.Join(list, ","))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("pdf: mutool stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("pdf: mutool could not start: %w", err)
	}
	root, parseErr := html.Parse(bufio.NewReaderSize(stdout, 1<<20))
	_, _ = io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()
	if waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = waitErr.Error()
		}
		return fmt.Errorf("pdf: mutool could not extract images: %s", firstN(msg, 400))
	}
	if parseErr != nil {
		return fmt.Errorf("pdf: image output could not be read: %w", parseErr)
	}
	// Each page is a div whose id is "page" plus its number.
	byPage := map[int][]string{}
	var walk func(n *html.Node, page int)
	walk = func(n *html.Node, page int) {
		if n.Type == html.ElementNode {
			if n.DataAtom == atom.Div {
				if id := attrOf(n, "id"); strings.HasPrefix(id, "page") {
					if v, err := strconv.Atoi(strings.TrimPrefix(id, "page")); err == nil {
						page = v
					}
				}
			}
			if n.DataAtom == atom.Img && page > 0 {
				byPage[page] = append(byPage[page], attrOf(n, "src"))
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch, page)
		}
	}
	walk(root, 0)

	for _, pageNum := range pages {
		imgs := doc.sourceImages[pageNum]
		srcs := byPage[pageNum]
		for i, img := range imgs {
			if i >= len(srcs) {
				break
			}
			mt, data, ok := decodeDataURL(srcs[i])
			if !ok {
				continue
			}
			img.MediaType, img.Data = mt, data
		}
	}
	return nil
}

func decodeDataURL(s string) (string, []byte, bool) {
	if !strings.HasPrefix(s, "data:") {
		return "", nil, false
	}
	comma := strings.IndexByte(s, ',')
	if comma < 0 {
		return "", nil, false
	}
	head := s[len("data:"):comma]
	if !strings.HasSuffix(head, ";base64") {
		return "", nil, false
	}
	data, err := base64.StdEncoding.DecodeString(s[comma+1:])
	if err != nil {
		return "", nil, false
	}
	return strings.TrimSuffix(head, ";base64"), data, true
}

func attrValue(se xml.StartElement, local string) string {
	for _, a := range se.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func attrOf(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func firstN(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
