package pdfread

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Reading the layout.
//
// The page tells us what the book means through the conventions every
// typesetter follows, and those conventions are what this reads:
//
//   - The running text is set in one face at one size, and that size is by
//     far the commonest on the page. Everything is measured against it.
//   - A new paragraph is indented, or set off by space, and the line before it
//     stops short of the measure.
//   - A heading is larger, or bolder, than the text, and it has air around it.
//     A chapter opens a page.
//   - The furniture of a printed page, the running head and the folio, sits
//     in the margin and repeats from page to page.
//   - A footnote is set smaller, below the text, and starts with the number
//     that a raised figure in the text refers to.
//   - The title page, the copyright page and the contents belong to the print
//     edition. An ebook makes its own.
//
// Nothing here asks the publisher to mark anything up. Everything that was
// inferred is reported, so the publisher can see what was understood and
// where the reading was uncertain.

// Hints is what the publisher already told us about the book. It is how the
// printed title page is recognised: a page that says nothing but the title,
// the author and the publisher is the print edition's title page.
type Hints struct {
	Title     string
	Subtitle  string
	Authors   []string
	Publisher string
	// Languages are the book's languages, its own first. With more than one,
	// each page and block is read as one of them, and facing pages in the
	// book's own language and another are read as parallel text.
	Languages []string
}

// Kind is what a block is.
type Kind int

const (
	// KindParagraph is running text.
	KindParagraph Kind = iota
	// KindHeading is a heading. Level 1 opens a chapter, level 0 a part.
	KindHeading
	// KindSubtitle is the line set under a heading in a lighter style: a
	// subtitle or a summary of what follows.
	KindSubtitle
	// KindQuote is a passage set in from the margin.
	KindQuote
	// KindLines is a passage whose line breaks are the author's: lines
	// centred as a unit, short lines set flush left.
	KindLines
	// KindSignature is a short line set to the right at the end of a piece:
	// a signature, a dateline, an attribution.
	KindSignature
	// KindListItem is one item of a bulleted or numbered list.
	KindListItem
	// KindFigure is a picture.
	KindFigure
	// KindBreak is a scene break: a row of asterisks, an ornament, or a
	// band of space between paragraphs.
	KindBreak
	// KindTable is a table, rebuilt from text set in aligned columns.
	KindTable
	// KindVerse is a stanza: its lines, each with its indent level.
	KindVerse
	// KindTranslation is the same piece in the book's other language, set
	// beside the original in a bilingual edition. Runs hold its title and
	// Children its text.
	KindTranslation
	// KindPrintLine is a line of a print page kept as it is set: its text,
	// in Lines, one for each line the page ends, or its picture, with
	// Align, Scale and Gap.
	KindPrintLine
)

// Role is what a page does in the book, when it is not running text.
type Role int

const (
	RoleText Role = iota
	// RoleDedication is a short text alone on a page before the first
	// heading.
	RoleDedication
	// RoleEpigraph is a quotation and its source alone on a page before the
	// first heading.
	RoleEpigraph
)

// Run is a stretch of text in one style.
type Run struct {
	Text   string
	Italic bool
	Bold   bool
	// Super is a raised run that is not a note reference.
	Super bool
	// SmallCaps is a run in small capitals, its letters as the text has
	// them, mostly lowercase.
	SmallCaps bool
	// Note is the number of the note this run refers to, one based. Zero
	// for ordinary text. A note reference carries no text of its own.
	Note int
	// page is the page the run came from, one based, so a note reference
	// late in a long paragraph matches the note on its own page.
	page int
}

// Block is one unit of the book, in reading order.
type Block struct {
	Kind Kind
	// Level is the heading level: 0 for a part, 1 for a chapter, 2 and 3
	// for headings inside a chapter.
	Level int
	// Role is set on the first block of a display page before the text
	// begins.
	Role Role
	Runs []Run
	// Lines holds the lines of a KindLines block, and the rows of a table
	// as cells.
	Lines [][]Run
	// Cells holds a table's rows, each a list of cells. HeaderRows is how
	// many of the first rows are headers.
	Cells      [][][]Run
	HeaderRows int
	// Centered is set for a block set centred on the measure.
	Centered bool
	// Ordered and Marker describe a list item.
	Ordered bool
	Marker  string
	// Image is the picture of a KindFigure block, and Caption its caption.
	Image   *Image
	Caption []Run
	// Page is the page the block begins on, one based.
	Page int
	// Lang is the block's language when it is not the book's own.
	Lang string
	// Indents are the indent levels of a stanza's lines.
	Indents []int
	// Children are the blocks of a translation.
	Children []Block
	// Poem is set on the title of a piece that is all verse.
	Poem bool
	// StartsDivision is set on the first block of a piece that has no
	// title: an untitled text at the end of a book, after the last poem.
	StartsDivision bool
	// OpensChapter is set on the first block of a chapter in a book whose
	// chapters have no titles: see markUntitledChapters.
	OpensChapter bool
	// Continued is set on a paragraph that goes on with the one a picture
	// stood in.
	Continued bool
	// Align, Scale and Gap say how a line of a kept print page is set: left,
	// center or right; its type size against the page's text; and how many
	// empty lines stand above it.
	Align string
	Scale float64
	Gap   int
	// pageTop is set on the first block emitted from a page.
	pageTop bool

	// style is the type style a heading or subtitle was set in, so the
	// report can say what each style was finally read as.
	style styleKey
}

// Image is a picture taken from the page.
type Image struct {
	MediaType string
	Data      []byte
	// Width and Height are the size it was placed at, in points.
	Width, Height float64
}

// Note is a footnote.
type Note struct {
	Number int
	// Label is the mark printed in the book, which numbering restarts may
	// have made different from Number.
	Label string
	Paras [][]Run
	Page  int
}

// Book is the whole reading.
type Book struct {
	Blocks []Block
	Notes  []Note
	Report Report
}

// Report is what the reading found, for the publisher.
type Report struct {
	Pages int
	// TextPages counts pages with text after the print furniture is gone.
	TextPages int
	Glyphs    int
	Unmapped  int
	// ImageOnlyPages are pages carrying a picture and no text at all: a scan
	// with no text layer, or a full-page plate.
	ImageOnlyPages []int
	// Excluded are the pages left out because they belong to the print
	// edition.
	Excluded []ExcludedPage
	// Kept are the print edition's pages kept at the publisher's request,
	// in page order.
	Kept []ExcludedPage
	// TextStart is the page the text itself begins on, after the title
	// pages, the copyright page and the contents. Zero when no page holds
	// running text.
	TextStart int
	// BlankPages are the pages left with nothing on them once the print
	// furniture is gone: the empty versos a printed book sets before its
	// chapters.
	BlankPages []int
	// PageWidth and PageHeight are the size of the text's pages, in points.
	PageWidth, PageHeight float64
	// RunningHeads are the distinct running heads removed.
	RunningHeads []string
	// Styles maps each type style found onto what it was read as.
	Styles []TypeStyle
	// UncertainHyphens are words broken across lines with a hyphen that the
	// book gives no evidence for either way. The hyphen was dropped.
	UncertainHyphens []string
	// UnmatchedNoteRefs are raised numbers in the text with no note to go
	// to. They are kept as superscripts.
	UnmatchedNoteRefs []string
	// UnreferencedNotes are notes no raised number in the text points at.
	UnreferencedNotes []string
	// DecorativeImages counts pictures too small to be content.
	DecorativeImages int
	Tables           int
	// ParallelPages counts the pages read as parallel text, the book's own
	// language facing another, and FacingLanguage is that other language.
	ParallelPages  int
	FacingLanguage string
	// UnpairedPages are where a piece of a parallel text begins that faces
	// no piece in the other language.
	UnpairedPages []int
	// UntitledChapters are the pages chapters with no title open on, in a
	// book that sets no titles.
	UntitledChapters []int
}

// ExcludedPage is one page left out, and why.
type ExcludedPage struct {
	Page   int
	Reason string // title, copyright, contents, blank
	Text   string
}

// Exclusion reasons.
const (
	ExcludedTitle     = "title"
	ExcludedCopyright = "copyright"
	ExcludedContents  = "contents"
)

// TypeStyle is a face and size found in the book and what it was read as.
type TypeStyle struct {
	Font  string
	Size  float64
	Bold  bool
	Role  string // body, part, chapter, heading-2, heading-3, subtitle, or empty
	Chars int
}

// Read reads a print PDF.
func Read(ctx context.Context, path string, hints Hints, opts Options) (*Book, error) {
	doc, err := readPDFText(ctx, path, opts)
	if err != nil {
		return nil, err
	}
	return analyse(doc, hints, opts), nil
}

// styleKey identifies a type style.
type styleKey struct {
	family string
	size   float64 // to the half point
	bold   bool
	italic bool
}

func keyOf(s *pdfSpan) styleKey {
	return styleKey{family: faceFamily(s.Font), size: math.Round(s.Size*2) / 2, bold: s.Bold, italic: s.Italic}
}

// lineKey is the style most of a line is set in. A line in small capitals is
// set in the size of its capitals: "KREU I PARË" whose K is 18 points and the
// rest 14 is a line of 18-point type, as a heading in capitals of 18 points.
func lineKey(l *pdfLine) styleKey {
	main := l.mainSpan()
	if a := asideOf(l); a != nil && a == main {
		for _, s := range l.Spans {
			if s != a && !s.Super && strings.TrimSpace(s.Text) != "" {
				main = s
				break
			}
		}
	}
	k := keyOf(main)
	if size := smallCapsSize(l); size > 0 {
		k.size = math.Round(size*2) / 2
	}
	return k
}

// asideOf is the span of a line that is an aside set smaller than the rest
// of it, a parenthesis after a name, "PETRO LIKA (Petrit Lika)",
// or nil. However many letters it holds, the line is set in the style of
// the rest.
func asideOf(l *pdfLine) *pdfSpan {
	var aside *pdfSpan
	larger := false
	for _, s := range l.Spans {
		t := strings.TrimSpace(s.Text)
		if s.Super || t == "" {
			continue
		}
		if strings.HasPrefix(t, "(") && strings.HasSuffix(t, ")") || strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			if aside != nil {
				return nil
			}
			aside = s
		}
	}
	if aside == nil {
		return nil
	}
	for _, s := range l.Spans {
		if s != aside && !s.Super && strings.TrimSpace(s.Text) != "" {
			if s.Size <= aside.Size {
				return nil
			}
			larger = true
		}
	}
	if !larger {
		return nil
	}
	return aside
}

// smallCapsSize is the size of a line's capitals when the line is set in
// small capitals, or 0. Every letter is a capital, in two sizes: the small
// capitals, a little smaller, and the capitals that begin words, or make up
// a word typed in capitals, as a roman numeral is.
func smallCapsSize(l *pdfLine) float64 {
	var large, small float64
	for _, s := range l.Spans {
		if s.Super || strings.TrimSpace(s.Text) == "" {
			continue
		}
		switch {
		case large == 0 || math.Abs(s.Size-large) < 0.25:
			large = s.Size
		case small == 0 || math.Abs(s.Size-small) < 0.25:
			small = s.Size
		default:
			return 0
		}
	}
	if large == 0 || small == 0 {
		return 0
	}
	if small > large {
		large, small = small, large
	}
	if r := small / large; r < 0.6 || r > 0.9 {
		return 0
	}
	letters := 0
	wordStart := true
	for _, s := range l.Spans {
		n := 0
		for _, r := range s.Text {
			if unicode.IsLetter(r) {
				if unicode.IsLower(r) {
					return 0
				}
				n++
			}
		}
		if n > 0 && math.Abs(s.Size-large) < 0.25 && !wordStart && !strings.HasPrefix(s.Text, " ") {
			return 0
		}
		if s.Text != "" {
			wordStart = strings.HasSuffix(s.Text, " ")
		}
		letters += n
	}
	if letters < 2 {
		return 0
	}
	return large
}

// analysis carries the state of one reading.
type analysis struct {
	doc   *pdfDocument
	hints Hints
	opts  Options
	rep   Report

	body     styleKey
	bodySize float64
	pitch    float64
	// paraGap is the commonest distance from the last line of a paragraph to
	// the first of the next: the line pitch, or more in a book that sets
	// space between paragraphs.
	paraGap float64
	// spaceBreaks is set for a book that parts its scenes with an empty
	// line: see findSpaceBreaks.
	spaceBreaks bool
	justified   bool
	indented    bool

	// margins per page parity: left edge and right edge of the measure.
	left, right [2]float64

	headingLevel map[styleKey]int
	// companion marks styles that only appear under another heading.
	companion map[styleKey]bool
	// titleFaces are the styles a book sets nothing but its titles in: see
	// findTitleFaces.
	titleFaces map[styleKey]bool

	// furniture marks removed lines.
	furniture map[*pdfLine]bool
	// content caches contentLines per page number, invalidated by markFurniture.
	content map[int][]*pdfLine
	// edges remembers each page's text edge: see textEdge.
	edges map[int]pageEdge
	// excluded are the print pages taken out of the text, and kept those
	// among them read back as they are set.
	excluded map[int]string
	kept     map[int]bool
	// textTop is where the text block begins on a page that is not a
	// chapter opening, per page parity.
	textTop [2]float64

	words map[string]int
	// sorted is words in order, for finding the words a fragment begins.
	sorted []string
}

func analyse(doc *pdfDocument, hints Hints, opts Options) *Book {
	a := &analysis{
		doc:       doc,
		hints:     hints,
		opts:      opts,
		furniture: map[*pdfLine]bool{},
		excluded:  map[int]string{},
		kept:      map[int]bool{},
		words:     map[string]int{},
	}
	a.rep.Pages = len(doc.Pages)
	a.rep.Glyphs = doc.Glyphs
	a.rep.Unmapped = doc.Unmapped

	for _, p := range doc.Pages {
		p.Lines = dropEmptyLines(p.Lines)
		for _, l := range p.Lines {
			l.page = p
		}
	}
	a.findBodyStyle()
	a.findFurniture()
	a.measurePages()
	a.findPictureLabels()
	a.excludePrintPages()
	sort.Slice(a.rep.Kept, func(i, j int) bool { return a.rep.Kept[i].Page < a.rep.Kept[j].Page })
	a.findTitleFaces()
	a.findHeadingStyles()
	a.findSpaceBreaks()
	a.countWords()
	a.mendStillSpaces()

	blocks, notes := a.readBlocks()
	book := &Book{Blocks: blocks, Notes: notes}
	a.rep.Styles = a.styleReport(blocks)
	for _, p := range doc.Pages {
		if a.excluded[p.Number] != "" {
			continue
		}
		if len(a.contentLines(p)) > 0 {
			a.rep.TextPages++
		} else if len(p.Images) > 0 {
			a.rep.ImageOnlyPages = append(a.rep.ImageOnlyPages, p.Number)
		} else {
			a.rep.BlankPages = append(a.rep.BlankPages, p.Number)
		}
		if p.Number == a.rep.TextStart {
			a.rep.PageWidth, a.rep.PageHeight = p.Width, p.Height
		}
	}
	book.Report = a.rep
	return book
}

func dropEmptyLines(lines []*pdfLine) []*pdfLine {
	out := lines[:0]
	for _, l := range lines {
		if strings.TrimSpace(l.Text()) != "" {
			out = append(out, l)
		}
	}
	return out
}

// findBodyStyle finds the face and size of the running text: the commonest
// by far, counted in glyphs. Bold and italic runs are not candidates; the
// text of a book is set in roman.
func (a *analysis) findBodyStyle() {
	count := map[styleKey]int{}
	for _, p := range a.doc.Pages {
		for _, l := range p.Lines {
			for _, s := range l.Spans {
				if s.Super {
					continue
				}
				count[keyOf(s)] += utf8.RuneCountInString(strings.TrimSpace(s.Text))
			}
		}
	}
	best, bestN := styleKey{}, -1
	for k, n := range count {
		if k.bold || k.italic {
			continue
		}
		if n > bestN {
			best, bestN = k, n
		}
	}
	a.body = best
	a.bodySize = best.size

	// The line pitch: the commonest distance between consecutive baselines
	// of running text on one page.
	pitches := map[float64]int{}
	for _, p := range a.doc.Pages {
		var prev *pdfLine
		for _, l := range p.Lines {
			if a.isBodyLine(l) {
				if prev != nil {
					d := math.Round((l.Baseline-prev.Baseline)*2) / 2
					if d > 0 && d < a.bodySize*3 {
						pitches[d]++
					}
				}
				prev = l
			} else {
				prev = nil
			}
		}
	}
	a.pitch = modeOf(pitches)
	if a.pitch == 0 {
		a.pitch = a.bodySize * 1.2
	}
}

// isBodyLine reports whether a line is set in the running text's face and
// size, italic and bold runs allowed.
// isTextLine reports whether a line is set near the size of the running text,
// which is what verse and prose alike are set in.
func (a *analysis) isTextLine(l *pdfLine) bool {
	return math.Abs(lineKey(l).size-a.bodySize) < a.bodySize*0.15
}

func (a *analysis) isBodyLine(l *pdfLine) bool {
	k := lineKey(l)
	return k.family == a.body.family && math.Abs(k.size-a.body.size) < 0.6
}

func modeOf(m map[float64]int) float64 {
	best, bestN := 0.0, 0
	for k, n := range m {
		if n > bestN || (n == bestN && k < best) {
			best, bestN = k, n
		}
	}
	return best
}

// clusterMode is the bucket with the largest count together with its
// immediate neighbours (±step), so a margin straddling a rounding boundary
// is not split in half.
func clusterMode(m map[float64]int, step float64) float64 {
	best, bestSum, bestOwn := 0.0, 0, 0
	for k, n := range m {
		sum := n + m[k-step] + m[k+step]
		if sum > bestSum || (sum == bestSum && (n > bestOwn || (n == bestOwn && k < best))) {
			best, bestSum, bestOwn = k, sum, n
		}
	}
	return best
}

var (
	digitsRe = regexp.MustCompile(`[0-9]+`)
	folioRe  = regexp.MustCompile(`^[\s/|·•–—\-.()\[\]]*(?:[0-9]{1,4}|[ivxlcdmIVXLCDM]{1,7})[\s/|·•–—\-.()\[\]]*$`)
)

// furnitureKey is how a running head is recognised from page to page: its
// text with the folio taken out, and roughly where it sits.
func furnitureKey(l *pdfLine) string {
	t := strings.ToLower(l.Text())
	t = digitsRe.ReplaceAllString(t, "#")
	t = strings.Join(strings.Fields(t), " ")
	return fmt.Sprintf("%s@%d", t, int(math.Round(l.Baseline/4)))
}

// findFurniture marks the running heads and folios.
//
// A line in the top or bottom margin band is furniture when it is a folio, or
// when the same text sits at the same height on many pages. A running head
// that names its chapter repeats only within that chapter, so once the style
// of the confirmed running heads is known, any line in that style in the
// margin band is furniture too.
func (a *analysis) findFurniture() {
	n := len(a.doc.Pages)
	threshold := 3
	if t := n / 12; t > threshold {
		threshold = t
	}
	pages := map[string]map[int]bool{}
	inBand := func(p *pdfPage, l *pdfLine) bool {
		return l.Bottom < p.Height*0.16 || l.Top > p.Height*0.84
	}
	for _, p := range a.doc.Pages {
		for _, l := range p.Lines {
			if !inBand(p, l) {
				continue
			}
			k := furnitureKey(l)
			if pages[k] == nil {
				pages[k] = map[int]bool{}
			}
			pages[k][p.Number] = true
		}
	}
	// A folio is set in the folios' style, which nearly every page carries,
	// or two when left and right pages differ: a number in a style far less
	// common, "1." over a letter's title at the top of a page, numbers what
	// follows.
	folioStyles := map[styleKey]int{}
	most := 0
	for _, p := range a.doc.Pages {
		for _, l := range p.Lines {
			if inBand(p, l) && folioRe.MatchString(strings.TrimSpace(l.Text())) {
				k := lineKey(l)
				folioStyles[k]++
				most = max(most, folioStyles[k])
			}
		}
	}
	isFolio := func(l *pdfLine) bool {
		n := folioStyles[lineKey(l)]
		return folioRe.MatchString(strings.TrimSpace(l.Text())) && n >= threshold && n*3 >= most
	}
	headStyles := map[styleKey][]float64{}
	heads := map[string]bool{}
	for _, p := range a.doc.Pages {
		for _, l := range p.Lines {
			if !inBand(p, l) {
				continue
			}
			text := strings.TrimSpace(l.Text())
			if breakRe.MatchString(text) {
				continue
			}
			numeral := folioRe.MatchString(text)
			if isFolio(l) || (!numeral && len(pages[furnitureKey(l)]) >= threshold && (!a.isBodyLine(l) || a.isolatedFromText(p, l))) {
				a.markFurniture(p, l)
				if !isFolio(l) {
					k := lineKey(l)
					headStyles[k] = append(headStyles[k], l.Baseline)
					heads[strings.TrimSpace(digitsRe.ReplaceAllString(text, ""))] = true
				}
			}
		}
	}
	nearHeadBand := func(l *pdfLine) bool {
		ys := headStyles[lineKey(l)]
		if len(ys) == 0 {
			return false
		}
		tol := math.Max(l.size()*1.2, 6)
		for _, y := range ys {
			if math.Abs(l.Baseline-y) <= tol {
				return true
			}
		}
		return false
	}
	// Running heads in a style no running text uses, wherever they repeat
	// fewer times than the threshold, at the vertical position where the
	// book's running heads actually sit.
	for _, p := range a.doc.Pages {
		for _, l := range p.Lines {
			if a.furniture[l] || !inBand(p, l) || a.isBodyLine(l) {
				continue
			}
			if nearHeadBand(l) && a.isolatedFromText(p, l) {
				a.markFurniture(p, l)
				heads[strings.TrimSpace(digitsRe.ReplaceAllString(l.Text(), ""))] = true
			}
		}
	}
	for h := range heads {
		h = strings.Trim(h, " /|·•–—-")
		if h != "" {
			a.rep.RunningHeads = append(a.rep.RunningHeads, h)
		}
	}
	sort.Strings(a.rep.RunningHeads)
}

// findPictureLabels sets aside the lines printed on a picture, the names on
// a plan or a map: they are the picture's, and the picture carries them. A
// picture is one set in the text when the page has running text beside it;
// a page of display type over a picture is a title page, not a figure.
func (a *analysis) findPictureLabels() {
	for _, p := range a.doc.Pages {
		for _, img := range p.Images {
			if len(img.Data) == 0 || (img.X1-img.X0 < 36 && img.Y1-img.Y0 < 36) {
				continue
			}
			var on []*pdfLine
			outside := 0
			for _, l := range a.contentLines(p) {
				switch {
				case l.X0 >= img.X0-1 && l.X1 <= img.X1+1 && l.Top >= img.Y0-1 && l.Bottom <= img.Y1+1:
					on = append(on, l)
				case a.isTextLine(l):
					outside++
				}
			}
			if outside < 3 {
				continue
			}
			for _, l := range on {
				a.markFurniture(p, l)
			}
		}
	}
}

// markFurniture sets a line aside as furniture and drops its page's cached
// content lines.
func (a *analysis) markFurniture(p *pdfPage, l *pdfLine) {
	a.furniture[l] = true
	if a.content != nil {
		delete(a.content, p.Number)
	}
}

// isolatedFromText reports whether a margin line stands apart from the text
// block, as a running head does, rather than being its first or last line.
func (a *analysis) isolatedFromText(p *pdfPage, l *pdfLine) bool {
	for _, o := range p.Lines {
		if o == l || a.furniture[o] {
			continue
		}
		if d := math.Abs(o.Baseline - l.Baseline); d > 1.5 && d < a.pitch*1.3 {
			return false
		}
	}
	return true
}

// contentLines are a page's lines without its furniture.
func (a *analysis) contentLines(p *pdfPage) []*pdfLine {
	if cached, ok := a.content[p.Number]; ok {
		return cached
	}
	var out []*pdfLine
	for _, l := range p.Lines {
		if !a.furniture[l] {
			out = append(out, l)
		}
	}
	if a.content == nil {
		a.content = map[int][]*pdfLine{}
	}
	a.content[p.Number] = out
	return out
}

// measurePages finds the measure: where running text begins and ends on a
// left-hand and on a right-hand page, which a book sets with different
// margins. It also finds whether paragraphs are indented and whether the
// text is justified.
func (a *analysis) measurePages() {
	var lefts, rights [2]map[float64]int
	for i := range lefts {
		lefts[i] = map[float64]int{}
		rights[i] = map[float64]int{}
	}
	for _, p := range a.doc.Pages {
		par := p.Number % 2
		for _, l := range a.contentLines(p) {
			if !a.isBodyLine(l) {
				continue
			}
			lefts[par][math.Round(l.X0*2)/2]++
			rights[par][math.Round(l.inkEnd()*2)/2]++
		}
	}
	var farRight [2]float64
	for par := 0; par < 2; par++ {
		a.left[par] = clusterMode(lefts[par], 0.5)
		a.right[par] = clusterMode(rights[par], 0.5)
		farRight[par] = percentile(rights[par], 0.95)
	}
	// A book printed with one margin for both sides has nothing on one
	// parity only when it has a single page.
	for par := 0; par < 2; par++ {
		if a.left[par] == 0 {
			a.left[par], a.right[par], farRight[par] = a.left[1-par], a.right[1-par], farRight[1-par]
		}
	}
	// A book of short paragraphs — dialogue-heavy fiction above all — can set
	// more lines at its first-line indent than at its left margin, so the
	// commonest X0 is the indent. A line that wraps from a full line above
	// always begins at the left margin, never at the indent.
	var contLefts, wrapRights [2]map[float64]int
	for i := range contLefts {
		contLefts[i] = map[float64]int{}
		wrapRights[i] = map[float64]int{}
	}
	wrapPitches := map[float64]int{}
	wrapPitchPages, totalBodyPages := 0, 0
	for _, p := range a.doc.Pages {
		par := p.Number % 2
		lines := a.contentLines(p)
		pageBody, pageWrap := false, false
		for i, l := range lines {
			if a.isBodyLine(l) {
				pageBody = true
			}
			if i == 0 {
				continue
			}
			prev := lines[i-1]
			if !a.isBodyLine(prev) || !a.isBodyLine(l) {
				continue
			}
			d := l.Baseline - prev.Baseline
			if d <= 0 || d >= a.bodySize*2.5 {
				continue
			}
			w := l.firstWordWidth()
			wraps := hyphenated(prev.Text()) || prev.inkEnd() >= farRight[par]-a.bodySize*2 ||
				(w > 0 && prev.inkEnd()+a.bodySize*0.25+w >= farRight[par]-a.bodySize*0.5)
			if wraps {
				contLefts[par][math.Round(l.X0*2)/2]++
				wrapRights[par][math.Round(prev.inkEnd()*2)/2]++
				if d >= a.bodySize*0.9 {
					wrapPitches[math.Round(d*2)/2]++
					pageWrap = true
				}
			}
		}
		if pageBody {
			totalBodyPages++
		}
		if pageWrap {
			wrapPitchPages++
		}
	}
	for par := 0; par < 2; par++ {
		cand := clusterMode(contLefts[par], 0.5)
		candCount := contLefts[par][cand-0.5] + contLefts[par][cand] + contLefts[par][cand+0.5]
		if cand > 0 && candCount >= 2 {
			if d := a.left[par] - cand; d > a.bodySize*0.4 && d < a.bodySize*4 {
				a.left[par] = cand
			}
		}
		// A repeated short refrain can outvote the right margin in rights[par];
		// wrapped lines always end at the measure's right edge.
		candR := clusterMode(wrapRights[par], 0.5)
		if candR > 0 && wrapRights[par][candR-0.5]+wrapRights[par][candR]+wrapRights[par][candR+0.5] >= 2 {
			a.right[par] = candR
		}
	}
	// When paragraphs carry extra space between them and most are one line
	// long, findBodyStyle's pitch is the paragraph gap rather than the
	// leading; wrapped pairs recover the true leading. Only override when
	// wrapped prose spans at least half the body pages, so a tightly-leaded
	// prose preface does not override the leading of a verse collection.
	if p := modeOf(wrapPitches); p > 0 && p < a.pitch && wrapPitches[p] >= 2 && wrapPitchPages*2 >= totalBodyPages {
		a.pitch = p
	}

	var tops [2]map[float64]int
	tops[0], tops[1] = map[float64]int{}, map[float64]int{}
	for _, p := range a.doc.Pages {
		if lines := a.contentLines(p); len(lines) > 0 && a.isBodyLine(lines[0]) {
			tops[p.Number%2][math.Round(lines[0].Top)]++
		}
	}
	for par := 0; par < 2; par++ {
		a.textTop[par] = modeOf(tops[par])
	}
	if a.textTop[0] == 0 {
		a.textTop[0] = a.textTop[1]
	}
	if a.textTop[1] == 0 {
		a.textTop[1] = a.textTop[0]
	}

	var full, short, wrappedFull, wrappedShort, tightFull, tightShort, indentedStarts, flushStarts int
	var wrappedPages, tightPages, bodyPages int
	gaps := map[float64]int{}
	for _, p := range a.doc.Pages {
		par := p.Number % 2
		lines := a.contentLines(p)
		// A line is full at the measure's edge, or at the narrower edge a
		// page justifies a passage set in from both margins to.
		edge, own := a.ownEdge(p)
		hasBody, hasWrap, hasTight := false, false, false
		for i, l := range lines {
			if !a.isBodyLine(l) {
				continue
			}
			hasBody = true
			end := l.inkEnd()
			atEdge := math.Abs(end-a.right[par]) < 1.5 || (own && math.Abs(end-edge) < 1.5)
			if atEdge {
				full++
			} else {
				short++
			}
			if i+1 < len(lines) {
				next := lines[i+1]
				if d := next.Baseline - l.Baseline; a.isBodyLine(next) && d > 0 && d < a.bodySize*2.5 && math.Abs(next.X0-a.left[par]) < 1.5 {
					hasWrap = true
					if atEdge {
						wrappedFull++
					} else {
						wrappedShort++
					}
					if d <= a.pitch+0.5 {
						hasTight = true
						if atEdge {
							tightFull++
						} else {
							tightShort++
						}
					}
				}
			}
			if i == 0 {
				continue
			}
			prev := lines[i-1]
			if !a.isBodyLine(prev) || prev.inkEnd() >= farRight[par]-a.bodySize*2 {
				continue
			}
			// The line after one that stopped short begins a paragraph.
			gaps[math.Round((l.Baseline-prev.Baseline)*2)/2]++
			off := l.X0 - a.left[par]
			if off > a.bodySize*0.4 && off < a.bodySize*4 {
				indentedStarts++
			} else if math.Abs(off) < 1 {
				flushStarts++
			}
		}
		if hasBody {
			bodyPages++
		}
		if hasWrap {
			wrappedPages++
		}
		if hasTight {
			tightPages++
		}
	}
	a.indented = indentedStarts >= flushStarts
	a.paraGap = math.Max(modeOf(gaps), a.pitch)
	// Justified text never stretches a paragraph's last line, so a book of
	// short paragraphs can have more short lines than full ones. Non-final
	// lines — followed by a continuation at the left margin in an indented
	// book, or at the line pitch in a flush-left book with space between
	// paragraphs — tell whether the running text itself is justified.
	a.justified = full > short ||
		(a.indented && wrappedFull > wrappedShort && wrappedPages*2 >= bodyPages) ||
		(!a.indented && a.paraGap > a.pitch+0.5 && tightFull > tightShort && tightPages*2 >= bodyPages)

	// Unjustified text, verse above all, has no commonest right edge: every
	// line stops somewhere else. The measure is then as wide as the longest
	// lines reach, and as wide on a left-hand page as on a right-hand one:
	// the text block moves with the margins but keeps its width.
	if !a.justified {
		widths := map[float64]int{}
		for _, p := range a.doc.Pages {
			par := p.Number % 2
			for _, l := range a.contentLines(p) {
				if a.isBodyLine(l) {
					widths[math.Round((l.inkEnd()-a.left[par])*2)/2]++
				}
			}
		}
		if w := percentile(widths, 0.99); w > 0 {
			for par := 0; par < 2; par++ {
				a.right[par] = a.left[par] + w
			}
		}
	}
}

// textEdge is the right edge a page sets its text to, and whether the page is
// justified: most of its lines of text end at one edge. That edge is the
// measure's, or a narrower one of a passage set in from both margins, a
// diary or a letter that fills its pages. A page set ragged has no edge of
// its own, and the measure's right is given.
func (a *analysis) textEdge(p *pdfPage) (float64, bool) {
	if e, ok := a.edges[p.Number]; ok {
		return e.x, e.justified
	}
	e := pageEdge{}
	e.x, e.justified = a.ownEdge(p)
	if !e.justified {
		_, e.x = a.measure(p)
	}
	if a.edges == nil {
		a.edges = map[int]pageEdge{}
	}
	a.edges[p.Number] = e
	return e.x, e.justified
}

// ownEdge is the edge most of a page's lines of text end at, when most do.
func (a *analysis) ownEdge(p *pdfPage) (float64, bool) {
	ends := map[float64]int{}
	text := 0
	for _, l := range a.contentLines(p) {
		if a.isTextLine(l) {
			ends[math.Round(l.inkEnd()*2)/2]++
			text++
		}
	}
	edge := clusterMode(ends, 0.5)
	at := 0
	for x, n := range ends {
		if math.Abs(x-edge) <= 1 {
			at += n
		}
	}
	return edge, text >= 3 && at*2 > text
}

type pageEdge struct {
	x         float64
	justified bool
}

// emptyLineAbove reports whether the space between two lines of running text
// holds an empty line beyond the book's usual space between paragraphs, but
// less than the space that is a scene break in any book.
func (a *analysis) emptyLineAbove(gap float64) bool {
	return gap > a.paraGap+a.pitch*0.8 && gap <= a.pitch*2.4
}

// findSpaceBreaks decides whether the book parts its scenes with an empty
// line. Many books do, and as many set an empty line around what they set
// apart: a letter's place and date, its salutation, a quoted poem, a
// document. Which a book does shows in what the empty lines stand between.
// Where they part scenes, a sentence ends above nearly every one and a
// paragraph of prose begins under it, running the full measure.
func (a *analysis) findSpaceBreaks() {
	var empty, between int
	for _, p := range a.doc.Pages {
		if a.excluded[p.Number] != "" {
			continue
		}
		left, right := a.measure(p)
		lines := a.contentLines(p)
		for i := 1; i < len(lines); i++ {
			prev, l := lines[i-1], lines[i]
			if !a.isBodyLine(prev) || !a.isBodyLine(l) || !a.emptyLineAbove(l.Baseline-prev.Baseline) {
				continue
			}
			empty++
			if textEndsSentence(prev.Text()) && l.X1-left > (right-left)*0.6 {
				between++
			}
		}
	}
	a.spaceBreaks = empty > 0 && between*3 >= empty*2
}

// percentile returns the value below which a share of the counted values
// fall.
func percentile(counts map[float64]int, share float64) float64 {
	var keys []float64
	total := 0
	for k, n := range counts {
		keys = append(keys, k)
		total += n
	}
	if total == 0 {
		return 0
	}
	sort.Float64s(keys)
	seen := 0
	for _, k := range keys {
		seen += counts[k]
		if float64(seen) >= float64(total)*share {
			return k
		}
	}
	return keys[len(keys)-1]
}

func (a *analysis) measure(p *pdfPage) (float64, float64) {
	par := p.Number % 2
	return a.left[par], a.right[par]
}

// headingCandidate reports whether a line is set in a heading's style: larger
// than the running text, or bold throughout at the running text's size. A
// bold line that fills the measure is a bold paragraph, an interviewer's
// question say, and not a heading.
func (a *analysis) headingCandidate(p *pdfPage, l *pdfLine) bool {
	k := lineKey(l)
	if k.size >= a.bodySize*1.12 {
		return true
	}
	t := strings.TrimRight(strings.TrimSpace(l.Text()), "”’\"»)")
	caps := allCapsText(t)
	minRatio := 0.95
	if caps {
		minRatio = 0.9
	}
	if k.size >= a.bodySize*minRatio && k.bold && allBold(l) {
		_, right := a.measure(p)
		if !caps && l.X1 >= right-a.bodySize*0.6 {
			return false
		}
		// A bold sentence is emphasis, not a heading.
		return !strings.HasSuffix(t, ".") && !strings.HasSuffix(t, ",") && !strings.HasSuffix(t, ";") && !strings.HasSuffix(t, ":")
	}
	return false
}

// allCapsText reports whether s holds at least two letters and no lowercase
// letter.
func allCapsText(s string) bool {
	letters := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			if unicode.IsLower(r) {
				return false
			}
			letters++
		}
	}
	return letters >= 2
}

func allBold(l *pdfLine) bool {
	for _, s := range l.Spans {
		if strings.TrimSpace(s.Text) == "" || s.Super {
			continue
		}
		if !s.Bold {
			return false
		}
	}
	return true
}

// findHeadingStyles ranks the heading styles and assigns levels.
//
// The style that opens pages is the chapter's. A larger style that recurs is
// a part's. Smaller ones are headings inside a chapter, by size. When no
// style opens pages, as in a collection of articles run on one after
// another, the largest style that recurs is the chapter's.
//
// A style that only ever appears directly under another heading is not a
// level of its own: it is that heading's companion, a subtitle or the title
// that follows a part's label.
func (a *analysis) findHeadingStyles() {
	type stat struct {
		count, opens, follows int
		// placed counts the lines that are titles by their place on the
		// page.
		placed int
	}
	stats := map[styleKey]*stat{}
	for _, p := range a.doc.Pages {
		if a.excluded[p.Number] != "" {
			continue
		}
		lines := a.contentLines(p)
		first := true
		var prevKey *styleKey
		for i, l := range lines {
			if !(a.headingCandidate(p, l) && a.standsApart(lines, i)) && !a.positionalTitle(p, lines, i) {
				first = false
				prevKey = nil
				continue
			}
			k := lineKey(l)
			if prevKey != nil && a.sameHeadingStyle(*prevKey, k) && a.headingGoesOn(p, lines[i-1], l) {
				// The second line of a heading set on two lines.
				continue
			}
			s := stats[k]
			if s == nil {
				s = &stat{}
				stats[k] = s
			}
			s.count++
			if first {
				s.opens++
			}
			if a.positionalTitle(p, lines, i) {
				s.placed++
			}
			if prevKey != nil {
				s.follows++
			}
			first = false
			kk := k
			prevKey = &kk
		}
	}
	a.companion = map[styleKey]bool{}
	var keys []styleKey
	for k, s := range stats {
		if s.count >= 2 && s.follows*10 >= s.count*8 {
			a.companion[k] = true
			continue
		}
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].size != keys[j].size {
			return keys[i].size > keys[j].size
		}
		if keys[i].bold != keys[j].bold {
			return keys[i].bold
		}
		return stats[keys[i]].count > stats[keys[j]].count
	})

	a.headingLevel = map[styleKey]int{}
	// The chapter style: the most frequent style that mostly opens a page.
	chapter := -1
	bestCount := 0
	for i, k := range keys {
		s := stats[k]
		if s.count >= 2 && s.opens*2 >= s.count && s.count > bestCount {
			chapter, bestCount = i, s.count
		}
	}
	if chapter < 0 {
		for i, k := range keys {
			if stats[k].count >= 2 {
				chapter = i
				break
			}
		}
	}
	if chapter < 0 && len(keys) > 0 {
		chapter = 0
	}
	for i, k := range keys {
		switch {
		case i < chapter && k.size < a.bodySize*1.12 && stats[k].placed == 0:
			// A heading at the text's size, set in the text rather than as a
			// title on its page, is no grander than a chapter title set
			// small: a heading inside a chapter.
			a.headingLevel[k] = 2
		case i < chapter:
			// Larger than the chapter title. A part when it recurs; a
			// single larger heading is a chapter set more grandly.
			if stats[k].count >= 2 && stats[k].count < stats[keys[chapter]].count {
				a.headingLevel[k] = 0
			} else {
				a.headingLevel[k] = 1
			}
		case i == chapter:
			a.headingLevel[k] = 1
		case chapter >= 0 && sameFamily(k.family, keys[chapter].family) && k.bold == keys[chapter].bold &&
			k.size >= keys[chapter].size*0.9 && stats[k].opens*2 >= stats[k].count:
			// A long chapter or poem title set a point smaller in the same
			// style so it fits on one line still opens a chapter of its own.
			a.headingLevel[k] = 1
		default:
			lvl := 2 + (i - chapter - 1)
			if lvl > 3 {
				lvl = 3
			}
			a.headingLevel[k] = lvl
		}
	}
	for k := range a.companion {
		a.headingLevel[k] = -1
	}
}

// positionalTitle reports whether a line is a title by where it stands: at
// the top of its page, centred on the measure, in capitals or nothing but an
// ornament, with space under it before the text begins. A collection of poems
// often titles them this way, in small capitals set smaller than the verse,
// and no test of size or weight would find them. A title over two lines, or
// a title and its translation, is two such lines one under the other. A
// page of such lines, a list of names, is no title: a title takes four
// lines at most. A line in a style that sets nothing but titles is a title
// wherever it stands apart.
func (a *analysis) positionalTitle(p *pdfPage, lines []*pdfLine, i int) bool {
	if a.titleInFace(lines, i) {
		return true
	}
	for j := 0; j <= i; j++ {
		if !a.titleShaped(p, lines[j]) {
			return false
		}
	}
	for j := i + 1; j < len(lines); j++ {
		next := lines[j]
		if a.titleShaped(p, next) {
			if j >= 4 {
				return false
			}
			continue
		}
		if next.Baseline-lines[j-1].Baseline >= a.pitch*1.8 {
			return true
		}
		// A subtitle set close under the title, centred as it is, with the
		// space under it.
		return a.centred(p, next) && (j+1 == len(lines) || lines[j+1].Baseline-next.Baseline >= a.pitch*1.8)
	}
	return len(lines) <= 4
}

// centred reports whether a line is set on the middle of the measure, in
// from both its edges.
func (a *analysis) centred(p *pdfPage, l *pdfLine) bool {
	left, right := a.measure(p)
	return math.Abs((l.X0+l.X1)/2-(left+right)/2) <= a.bodySize*0.8 && l.X0 >= left+a.bodySize
}

// findTitleFaces finds the styles a book sets only its titles in, however
// near the text's size and weight: a collection of poems heads each poem
// with its title in a sans face over serif verse. Such a style sets a line
// or a few with space above them, most at the top of a page, on three pages
// or more, and never a line run on from the text.
func (a *analysis) findTitleFaces() {
	type stat struct{ opens, apart, within int }
	stats := map[styleKey]*stat{}
	for _, p := range a.doc.Pages {
		if a.excluded[p.Number] != "" {
			continue
		}
		lines := a.contentLines(p)
		for i := 0; i < len(lines); {
			k := lineKey(lines[i])
			j := i + 1
			for j < len(lines) && lineKey(lines[j]) == k && !a.apartAbove(lines, j) {
				j++
			}
			if !sameFamily(k.family, a.body.family) {
				s := stats[k]
				if s == nil {
					s = &stat{}
					stats[k] = s
				}
				switch {
				case j-i > 3 || !a.apartAbove(lines, i):
					s.within++
				case i == 0:
					s.opens++
				default:
					s.apart++
				}
			}
			i = j
		}
	}
	a.titleFaces = map[styleKey]bool{}
	for k, s := range stats {
		if s.opens >= 3 && s.within == 0 && s.opens*2 >= s.opens+s.apart {
			a.titleFaces[k] = true
		}
	}
}

// apartAbove reports whether a line opens its page or has space above it.
func (a *analysis) apartAbove(lines []*pdfLine, i int) bool {
	return i == 0 || lines[i].Baseline-lines[i-1].Baseline >= a.pitch*1.8
}

// titleInFace reports whether a line is a title set in a style that sets
// nothing but titles: one of the lines of such a style that stand together
// with space above them.
func (a *analysis) titleInFace(lines []*pdfLine, i int) bool {
	k := lineKey(lines[i])
	if !a.titleFaces[k] {
		return false
	}
	for i > 0 && lineKey(lines[i-1]) == k && !a.apartAbove(lines, i) {
		i--
	}
	return a.apartAbove(lines, i)
}

// titleShaped reports whether a line looks like a display title: centred,
// short, in capitals or an ornament alone.
func (a *analysis) titleShaped(p *pdfPage, l *pdfLine) bool {
	text := strings.TrimSpace(l.Text())
	if text == "" || utf8.RuneCountInString(text) > 80 {
		return false
	}
	if !a.centred(p, l) {
		return false
	}
	hasLetter := false
	for _, s := range l.Spans {
		for _, r := range s.Text {
			if unicode.IsLetter(r) {
				hasLetter = true
				if unicode.IsLower(r) && !s.SmallCaps {
					return false
				}
			}
		}
	}
	return hasLetter || breakRe.MatchString(text)
}

// headingGoesOn reports whether a heading's line goes on in the line of its
// style under it. A title centred on its page is broken where the setting
// chose, and so is one that runs across most of the measure. A short
// heading set from the edge goes on unless the line under it opens a title
// of its own: a capital beginning a line in mixed case, a section's title
// over the first of its subsections'.
func (a *analysis) headingGoesOn(p *pdfPage, l, next *pdfLine) bool {
	left, right := a.measure(p)
	if a.centred(p, l) || l.X1-l.X0 >= (right-left)*0.6 {
		return true
	}
	text := strings.TrimSpace(next.Text())
	first, _ := utf8.DecodeRuneInString(text)
	return !unicode.IsUpper(first) || strings.ToUpper(text) == text
}

// sameHeadingStyle reports whether two lines belong to one heading set over
// two lines: one face at one size, whatever the weight or slant of each.
func (a *analysis) sameHeadingStyle(x, y styleKey) bool {
	return x.family == y.family && math.Abs(x.size-y.size) < 0.6
}

// standsApart reports whether a heading candidate is set off from the lines
// around it, as a heading is, rather than being a bold phrase that happens to
// fill a line of running text.
func (a *analysis) standsApart(lines []*pdfLine, i int) bool {
	l := lines[i]
	k := lineKey(l)
	if k.size >= a.bodySize*1.12 {
		return true
	}
	// A bold line at text size is a heading only with space above it, or
	// at the top of the page, and when it does not run on into text. A
	// heading stacked under another, a section's title over its first
	// subsection's, has the space above the one it is set under.
	j := i
	for j > 0 && lines[j].Baseline-lines[j-1].Baseline <= a.pitch*1.4 && lines[j-1].page != nil &&
		a.headingCandidate(lines[j-1].page, lines[j-1]) {
		j--
	}
	above := j == 0 || lines[j].Baseline-lines[j-1].Baseline > a.pitch*1.4
	return above && !a.labelsPassage(lines, i)
}

// labelsPassage reports whether a bold line at text size is the label of a
// passage set in a face of its own, a message under its sender's name: the
// line under it follows at the line pitch in the label's face, not bold, and
// that face is not the face of the text. A heading over two lines is bold
// on both.
func (a *analysis) labelsPassage(lines []*pdfLine, i int) bool {
	if i+1 >= len(lines) {
		return false
	}
	l, next := lines[i], lines[i+1]
	if next.Baseline-l.Baseline > a.pitch*1.4 {
		return false
	}
	k, nk := lineKey(l), lineKey(next)
	return k.bold && !nk.bold && sameFamily(k.family, nk.family) && !sameFamily(k.family, a.body.family)
}

// sameFamily reports whether two faces' names are one family's, "Arial" and
// "ArialMT" say.
func sameFamily(x, y string) bool {
	return x != "" && y != "" && (strings.HasPrefix(x, y) || strings.HasPrefix(y, x))
}

// excludePrintPages finds the pages that belong to the print edition: the
// title pages, the copyright page and the contents.
func (a *analysis) excludePrintPages() {
	// The copyright page and the contents sit at either end of the book.
	front := func(p *pdfPage) bool {
		n := len(a.doc.Pages)
		return p.Number <= 12 || p.Number <= n*15/100 || p.Number > n-n*15/100-6
	}
	for _, p := range a.doc.Pages {
		lines := a.contentLines(p)
		if len(lines) == 0 || !front(p) {
			continue
		}
		text := pageText(lines)
		switch {
		case a.isCopyrightPage(p, lines, text):
			if k := a.textAfterNotice(p, lines); k > 0 {
				a.removeNotice(p, lines[:k])
				continue
			}
			a.exclude(p, ExcludedCopyright, text)
		case a.isContentsPage(lines):
			a.exclude(p, ExcludedContents, text)
		}
	}

	// A page before the copyright page that sets the book's title and its
	// author's name, each on a line of its own, is a title page whatever
	// else it carries: a manuscript puts the back cover's text on it.
	if notice := a.frontNotice(); notice > 0 {
		for _, p := range a.doc.Pages[:notice-1] {
			if lines := a.contentLines(p); a.excluded[p.Number] == "" && a.namesTitleAndAuthor(lines) {
				a.exclude(p, ExcludedTitle, pageText(lines))
			}
		}
	}

	// The text begins on the first page left that holds running text: three
	// lines or more near the text's size set from the left edge of the
	// measure, or four or more aligned mixed-case body lines (a poem set in
	// from the margin). Title pages come before it, and no page after it is
	// ever taken for one, however little it holds: a short poem is a page of
	// a few short lines too.
	textStart := 0
	for _, p := range a.doc.Pages {
		if a.excluded[p.Number] != "" {
			continue
		}
		left, _ := a.measure(p)
		lines := a.contentLines(p)
		running := 0
		aligned := map[float64]int{}
		for _, l := range lines {
			if a.isTextLine(l) && l.X0-left < a.bodySize*2 {
				running++
			}
			if a.isBodyLine(l) && !allBold(l) && strings.ContainsFunc(l.Text(), unicode.IsLower) {
				aligned[math.Round(l.X0*2)/2]++
			}
		}
		setInVerse := false
		for x, n := range aligned {
			if n+aligned[x-0.5]+aligned[x+0.5] >= 4 {
				setInVerse = true
				break
			}
		}
		if running >= 3 || setInVerse {
			textStart = p.Number
			break
		}
	}
	a.rep.TextStart = textStart
	for _, p := range a.doc.Pages {
		if textStart > 0 && p.Number >= textStart {
			break
		}
		lines := a.contentLines(p)
		if a.excluded[p.Number] != "" {
			continue
		}
		if len(lines) == 0 {
			if a.onlyMarks(p) {
				a.exclude(p, ExcludedTitle, "")
			}
			continue
		}
		if a.isTitlePage(p, lines) {
			a.exclude(p, ExcludedTitle, pageText(lines))
		}
	}
}

// textAfterNotice finds where the text begins on a copyright page that the
// text runs on to, as in a manuscript that sets the first chapter under the
// notice: the first line after the block of publishing details, when three
// lines or more of running text follow. It is 0 when nothing follows.
func (a *analysis) textAfterNotice(p *pdfPage, lines []*pdfLine) int {
	last := -1
	for i, l := range lines {
		if t := l.Text(); copyrightRe.MatchString(t) || catalogueRe.MatchString(t) {
			last = i
		}
	}
	if last < 0 {
		return 0
	}
	start := 0
	prev := lines[last]
	for j := last + 1; j < len(lines); j++ {
		if strings.TrimSpace(lines[j].Text()) == "" {
			continue
		}
		if lines[j].Baseline-prev.Baseline > a.pitch*1.8 {
			start = j
			break
		}
		prev = lines[j]
	}
	if start == 0 {
		return 0
	}
	// Running text fills the measure; the publisher's address under its
	// ISBN never does.
	left, right := a.measure(p)
	running := 0
	for _, l := range lines[start:] {
		if a.isTextLine(l) && l.X0-left < a.bodySize*2 && l.inkEnd() >= right-a.bodySize*1.5 && !a.headingCandidate(p, l) {
			running++
		}
	}
	if running < 3 {
		return 0
	}
	return start
}

// removeNotice takes a copyright notice off the page the text begins on. With
// the print pages kept, the notice stays where it stands.
func (a *analysis) removeNotice(p *pdfPage, notice []*pdfLine) {
	page := ExcludedPage{Page: p.Number, Reason: ExcludedCopyright, Text: firstN(pageText(notice), 160)}
	if a.opts.KeepPrintPages {
		a.rep.Kept = append(a.rep.Kept, page)
		return
	}
	for _, l := range notice {
		a.markFurniture(p, l)
	}
	a.rep.Excluded = append(a.rep.Excluded, page)
}

// frontNotice is the page number of the copyright page at the front of the
// book, or 0.
func (a *analysis) frontNotice() int {
	for _, e := range a.rep.Excluded {
		if e.Reason == ExcludedCopyright && e.Page <= 12 {
			return e.Page
		}
	}
	for _, e := range a.rep.Kept {
		if e.Reason == ExcludedCopyright && e.Page <= 12 {
			return e.Page
		}
	}
	return 0
}

// namesTitleAndAuthor reports whether lines set the book's title and one of
// its authors' names, each apart from the rest. A long title may run over
// lines of its own, "DEKALOGU I NJË" over "LAGJEJE TIRANASE". Accents are not
// compared, so "Kenzaburô Ôé" on the page is the "Kenzaburō Ōe" typed into
// the form.
func (a *analysis) namesTitleAndAuthor(lines []*pdfLine) bool {
	title := bare(a.hints.Title)
	if title == "" || len(a.hints.Authors) == 0 {
		return false
	}
	hasTitle, hasAuthor := false, false
	for i, l := range lines {
		t := bare(l.Text())
		if t == "" {
			continue
		}
		run := ""
		for _, m := range lines[i:] {
			if run += bare(m.Text()); len(run) >= len(title) {
				break
			}
		}
		if run == title {
			hasTitle = true
		}
		for _, au := range a.hints.Authors {
			if n := bare(au); n != "" && t == n {
				hasAuthor = true
			}
		}
	}
	return hasTitle && hasAuthor
}

// setsTitle reports whether a few lines set the book's title and little
// else, the kind of work at most: a title page drawn over with pictures,
// which are its art and not the book's.
func (a *analysis) setsTitle(lines []*pdfLine) bool {
	title := bare(a.hints.Title)
	if title == "" || len(lines) > 4 {
		return false
	}
	text := bare(pageText(lines))
	return strings.HasPrefix(text, title) && len(text)-len(title) <= 12
}

// bare is a name normalised, without its accents and spaces.
func bare(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ReplaceAll(normalise(s), " ", "")) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (a *analysis) exclude(p *pdfPage, reason, text string) {
	a.excluded[p.Number] = reason
	page := ExcludedPage{Page: p.Number, Reason: reason, Text: firstN(text, 160)}
	if a.opts.KeepPrintPages && (reason == ExcludedTitle || reason == ExcludedCopyright) {
		a.kept[p.Number] = true
		a.rep.Kept = append(a.rep.Kept, page)
		return
	}
	a.rep.Excluded = append(a.rep.Excluded, page)
}

func pageText(lines []*pdfLine) string {
	var parts []string
	for _, l := range lines {
		parts = append(parts, strings.TrimSpace(l.Text()))
	}
	return strings.Join(parts, " ")
}

var (
	// RE2's \b knows only ASCII letters, so "cipë" would hold "CIP": the
	// words are bounded by anything that is not a letter or a digit. A
	// catalogue record is headed CIP in capitals.
	catalogueRe  = regexp.MustCompile(`(?:^|[^\p{L}\p{N}])(?:(?i:ISBN)|CIP)(?:[^\p{L}\p{N}]|$)`)
	isbnDigitsRe = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])ISBN(?:-1[03])?[:\s]*[0-9][0-9\-\s]{7,}`)
	copyrightRe  = regexp.MustCompile(`(?i)©|\(c\)\s*\d{4}|(?:^|[^\p{L}\p{N}])copyright(?:[^\p{L}\p{N}]|$)`)
)

// isCopyrightPage reports whether a page is the print edition's copyright or
// catalogue page: it carries an ISBN or a catalogue record, or a copyright
// notice among a block of publishing details. A copyright line alone under a
// photograph is the photograph's credit, not a copyright page, and a lone
// mention of "ISBN" or "CIP" inside a full-measure line of running prose is
// not one either.
func (a *analysis) isCopyrightPage(p *pdfPage, lines []*pdfLine, text string) bool {
	if len(strings.Fields(text)) >= 220 {
		return false
	}
	_, right := a.measure(p)
	for _, l := range lines {
		lt := l.Text()
		if !catalogueRe.MatchString(lt) {
			continue
		}
		if isbnDigitsRe.MatchString(lt) || !a.isBodyLine(l) || l.inkEnd() < right-a.bodySize*1.5 {
			return true
		}
	}
	return copyrightRe.MatchString(text) && len(lines) >= 4 && !a.hasPicture(p)
}

// onlyMarks reports whether a page's pictures, one at least, are all small:
// the publisher's or the series' mark, as a title page carries it, or a
// half-title page whose title went with the running heads. A picture that is
// content, a frontispiece or a plate, takes a good part of the page.
func (a *analysis) onlyMarks(p *pdfPage) bool {
	if !a.hasPicture(p) {
		return false
	}
	for _, img := range p.Images {
		w, h := img.X1-img.X0, img.Y1-img.Y0
		if h > p.Height/3 || w > p.Width*0.6 || w*h > p.Width*p.Height*0.12 {
			return false
		}
	}
	return true
}

// hasPicture reports whether a page carries a picture large enough to be
// content.
func (a *analysis) hasPicture(p *pdfPage) bool {
	for _, img := range p.Images {
		if img.X1-img.X0 >= 36 || img.Y1-img.Y0 >= 36 {
			return true
		}
	}
	return false
}

var (
	trailingPageRe = regexp.MustCompile(`(?:\.{2,}|…+|\s)\s*([0-9]{1,4}|[ivxlcdm]{1,6})\s*$`)
	leadingPageRe  = regexp.MustCompile(`^\s*([0-9]{1,4}|[ivxlcdm]{1,6})\s+\S`)
)

// isContentsPage reports whether a page is a table of contents: rows that
// end in page numbers (set flush right in one column) or begin with page
// numbers (set in a column on the left), the numbers never going backwards.
// An entry may run over two lines, and only one of its lines carries the
// number.
func (a *analysis) isContentsPage(lines []*pdfLine) bool {
	rows := groupRows(lines, a.bodySize)
	if len(rows) < 3 {
		return false
	}
	return a.isTrailingContents(rows) || a.isLeadingContents(rows)
}

func (a *analysis) isTrailingContents(rows [][]*pdfLine) bool {
	// The page number's left and right edges: numbers are set flush right,
	// or flush left at a tab stop.
	var starts, ends []float64
	last, backwards := -1, 0
	for _, r := range rows {
		t := strings.TrimSpace(rowText(r))
		m := trailingPageRe.FindStringSubmatch(t)
		if m == nil || strings.TrimSpace(strings.TrimSuffix(t, m[0])) == "" {
			continue
		}
		boxes := wordBoxes(r[len(r)-1])
		if len(boxes) == 0 {
			continue
		}
		num := boxes[len(boxes)-1]
		starts = append(starts, num.a)
		ends = append(ends, num.b)
		var n int
		if _, err := fmt.Sscanf(m[1], "%d", &n); err == nil {
			if n < last {
				backwards++
			}
			last = n
		}
	}
	if len(ends) < 3 || len(ends)*20 < len(rows)*7 || backwards*5 > len(ends) {
		return false
	}
	if alignedShare(starts)*5 >= len(starts)*4 || alignedShare(ends)*5 >= len(ends)*4 {
		return true
	}
	// A contents page set without a column of numbers, each number right
	// after its title: then nearly every row must end in one.
	return len(ends)*10 >= len(rows)*7
}

// isLeadingContents recognises a table of contents with page numbers in a
// column on the left ("5   Parathënie", "13   Kulari..."). A plain numbered
// list ("1 ...", "2 ...", "3 ...") is rejected: its numbers start at 1 and
// step by one without gaps, whereas page numbers either begin past 1 or skip
// across multi-page pieces.
func (a *analysis) isLeadingContents(rows [][]*pdfLine) bool {
	var starts, ends []float64
	first, last, backwards, nums := -1, -1, 0, 0
	sequential := true
	for _, r := range rows {
		t := strings.TrimSpace(rowText(r))
		m := leadingPageRe.FindStringSubmatch(t)
		if m == nil {
			continue
		}
		boxes := wordBoxes(r[0])
		if len(boxes) == 0 {
			continue
		}
		num := boxes[0]
		starts = append(starts, num.a)
		ends = append(ends, num.b)
		var n int
		if _, err := fmt.Sscanf(m[1], "%d", &n); err == nil {
			nums++
			if first < 0 {
				first = n
				if n != 1 {
					sequential = false
				}
			} else {
				if n < last {
					backwards++
				}
				if n != last+1 {
					sequential = false
				}
			}
			last = n
		} else {
			sequential = false
		}
	}
	if len(ends) < 3 || len(ends)*20 < len(rows)*7 || backwards*5 > len(ends) {
		return false
	}
	if nums > 0 && sequential {
		return false
	}
	return alignedShare(starts)*5 >= len(starts)*4 || alignedShare(ends)*5 >= len(ends)*4
}

// alignedShare counts the largest group of positions within a few points of
// one another.
func alignedShare(xs []float64) int {
	best := 0
	for _, x := range xs {
		n := 0
		for _, y := range xs {
			if math.Abs(x-y) < 3 {
				n++
			}
		}
		if n > best {
			best = n
		}
	}
	return best
}

// groupRows groups lines sharing a baseline into rows.
func groupRows(lines []*pdfLine, size float64) [][]*pdfLine {
	var rows [][]*pdfLine
	for _, l := range lines {
		if n := len(rows); n > 0 && math.Abs(rows[n-1][0].Baseline-l.Baseline) < size*0.3 {
			rows[n-1] = append(rows[n-1], l)
			continue
		}
		rows = append(rows, []*pdfLine{l})
	}
	for _, r := range rows {
		sort.Slice(r, func(i, j int) bool { return r[i].X0 < r[j].X0 })
	}
	return rows
}

func rowText(r []*pdfLine) string {
	var parts []string
	for _, l := range r {
		parts = append(parts, strings.TrimSpace(l.Text()))
	}
	return strings.Join(parts, " ")
}

// isTitlePage reports whether a page before the first heading is one of the
// print edition's title pages: a few lines of display type and no running
// text, meaning no line in the text's style that fills most of the measure.
// A dedication or an epigraph is running text or a quotation alone on a page,
// and neither is a title page; nor is an epigraph that ends in its source
// after a dash. A title page names the book: when what the book is called and
// who wrote it are known, a page set as text that names neither is the
// book's own, a line the author set apart before the text begins. Display
// type, large, bold or in capitals, is the print edition's. A title page may
// carry the publisher's mark.
func (a *analysis) isTitlePage(p *pdfPage, lines []*pdfLine) bool {
	if len(lines) > 15 || a.looksLikeQuotation(lines) || (a.hasPicture(p) && !a.onlyMarks(p) && !a.setsTitle(lines)) {
		return false
	}
	if last := strings.TrimSpace(lines[len(lines)-1].Text()); len(lines) > 1 && (strings.HasPrefix(last, "—") || strings.HasPrefix(last, "–")) {
		return false
	}
	if names := a.bookNames(); len(names) > 0 && !namesAny(pageText(lines), names) {
		if a.setAsText(p, lines) || a.headsLaterPages(p, lines[0]) || (a.frontNotice() > 0 && p.Number > a.frontNotice()) {
			return false
		}
	}
	left, right := a.measure(p)
	flush := 0
	for _, l := range lines {
		if a.isBodyLine(l) && !allBold(l) && l.X1-l.X0 >= (right-left)*0.75 {
			return false
		}
		if math.Abs(l.X0-left) < a.bodySize*0.5 {
			flush++
		}
	}
	// A title page centres its lines. Lines all set from the left edge are
	// a passage of text, however large the type: a dedication.
	return len(lines) < 2 || flush < len(lines)
}

// headsLaterPages reports whether a page's first line is set in the style of
// the headings that open the text's pages: the page is a division of the
// text, the title of its first part, and not the print edition's.
func (a *analysis) headsLaterPages(p *pdfPage, first *pdfLine) bool {
	if !a.headingCandidate(p, first) {
		return false
	}
	k := lineKey(first)
	n := 0
	for _, q := range a.doc.Pages[p.Number:] {
		if a.excluded[q.Number] != "" {
			continue
		}
		if lines := a.contentLines(q); len(lines) > 0 && lineKey(lines[0]) == k && a.headingCandidate(q, lines[0]) {
			n++
		}
	}
	return n >= 2
}

// setAsText reports whether lines are set as text rather than display: in no
// heading's style, and not in capitals.
func (a *analysis) setAsText(p *pdfPage, lines []*pdfLine) bool {
	for _, l := range lines {
		if a.headingCandidate(p, l) {
			return false
		}
		if t := l.Text(); strings.ToUpper(t) == t {
			return false
		}
	}
	return true
}

// bookNames are the names a title page gives: the book's title, its
// authors' and its publisher's, as the publisher typed them, and the running
// heads, which name the book or its author on every page.
func (a *analysis) bookNames() []string {
	var names []string
	for _, s := range append(append([]string{a.hints.Title, a.hints.Publisher}, a.hints.Authors...), a.rep.RunningHeads...) {
		if n := strings.ReplaceAll(normalise(s), " ", ""); n != "" {
			names = append(names, n)
		}
	}
	return names
}

// namesAny reports whether a text holds one of the names, however it is
// spaced: a title page letterspaces a name as "A T I Q  R A H I M I".
func namesAny(text string, names []string) bool {
	t := strings.ReplaceAll(normalise(text), " ", "")
	for _, n := range names {
		if strings.Contains(t, n) {
			return true
		}
	}
	return false
}

func (a *analysis) looksLikeQuotation(lines []*pdfLine) bool {
	t := strings.TrimSpace(pageText(lines))
	return strings.HasPrefix(t, "“") || strings.HasPrefix(t, "\"") || strings.HasPrefix(t, "«") || strings.HasPrefix(t, "„")
}

// normalise reduces text to lowercase letters and digits separated by single
// spaces, so a title set in capitals over two lines matches the title typed
// into a form.
func normalise(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
			continue
		}
		space = true
	}
	return b.String()
}

// countWords builds the book's own vocabulary from words that are whole on
// the page, so a word broken across lines can be mended the way the book
// itself spells it.
func (a *analysis) countWords() {
	for _, p := range a.doc.Pages {
		if a.excluded[p.Number] != "" {
			continue
		}
		lines := a.contentLines(p)
		prevHyphen := false
		for _, l := range lines {
			fields := strings.Fields(l.markedText())
			for i, f := range fields {
				// The last word of a line may be broken; the first may be
				// the end of one. Nor is a word on either side of a still
				// space known to be whole.
				lastR, _ := utf8.DecodeLastRuneInString(f)
				if (i == 0 && prevHyphen) || (i == len(fields)-1 && isHyphenRune(lastR)) || strings.ContainsRune(f, stillMark) {
					continue
				}
				w := strings.ReplaceAll(f, "\u00ad", "")
				w = strings.ToLower(strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) && r != '-' }))
				w = strings.Trim(w, "-")
				if w != "" {
					a.words[w]++
				}
			}
			if len(fields) > 0 {
				lastR, _ := utf8.DecodeLastRuneInString(fields[len(fields)-1])
				prevHyphen = isHyphenRune(lastR)
			} else {
				prevHyphen = false
			}
		}
	}
}

// stillMark stands for a still space in markedText.
const stillMark = '\x00'

// markedText is the line's text with its still spaces marked.
func (l *pdfLine) markedText() string {
	var b strings.Builder
	for _, s := range l.Spans {
		t := []byte(s.Text)
		for _, at := range s.Still {
			t[at] = byte(stillMark)
		}
		b.Write(t)
	}
	return b.String()
}

// mendStillSpaces decides each space that moves the pen nothing. It joins
// two halves of one word: where the book has the word whole elsewhere, or
// where at least one half is not a word the book uses on its own, as in
// "mby tëse" or "pa rathënëse". Contiguous still spaces inside one run of
// letters (such as discretionary hyphenation points in "tej duk shmërisë" or
// "ku p ti-") are judged together as one cluster. Where both halves are words
// the book knows, and the two are never written as one, the space stays, as
// does a space with a run of another type beside it, whose halves cannot be
// read whole. On a page where such spaces are not rare, they are how the page
// sets its word spaces, and all of them stay.
func (a *analysis) mendStillSpaces() {
	for _, p := range a.doc.Pages {
		var spaces, still int
		for _, l := range p.Lines {
			for _, s := range l.Spans {
				spaces += strings.Count(s.Text, " ")
				still += len(s.Still)
			}
		}
		keep := still*20 > spaces
		prevHyphen := false
		for _, l := range p.Lines {
			for si, s := range l.Spans {
				if len(s.Still) == 0 {
					continue
				}
				// Group contiguous still spaces that sit inside the same
				// letter run (no non-letter between consecutive still spaces).
				var b strings.Builder
				from := 0
				for idx := 0; idx < len(s.Still); {
					end := idx + 1
					for end < len(s.Still) && allLetters(s.Text[s.Still[end-1]+1:s.Still[end]]) {
						end++
					}
					group := s.Still[idx:end]
					idx = end

					firstAt := group[0]
					lastAt := group[len(group)-1]
					firstPart := strings.ToLower(lastLetters(s.Text[:firstAt]))
					parts := make([]string, 0, len(group)+1)
					parts = append(parts, firstPart)
					for k := 0; k < len(group)-1; k++ {
						parts = append(parts, strings.ToLower(s.Text[group[k]+1:group[k+1]]))
					}
					lastPart := strings.ToLower(firstLetters(s.Text[lastAt+1:]))
					parts = append(parts, lastPart)

					// Does this cluster open the line as the tail of a word
					// broken across the previous line?
					startsCont := prevHyphen && si == 0 && allLetters(strings.TrimLeft(s.Text[:firstAt], " "))
					// Does this cluster run into a hyphen ending the line?
					tail := s.Text[lastAt+1:]
					endsHyphen := si == len(l.Spans)-1 && hyphenated(tail) &&
						!strings.ContainsRune(strings.TrimRight(tail, " -\u00ad\u2010"), ' ')

					joined := strings.Join(parts, "")
					keepGroup := keep || firstPart == "" || lastPart == ""
					if !keepGroup {
						switch {
						case endsHyphen:
							keepGroup = len(parts) == 2 && !startsCont && !a.wordBegins(joined) && a.words[firstPart] > 0
						case a.words[joined] > 0:
							keepGroup = false
						case len(parts) >= 3:
							// Multiple zero-advance spaces inside one run of
							// letters on a page where they are rare are
							// discretionary hyphenation points in one word.
							keepGroup = false
						default:
							keepGroup = !startsCont && a.words[firstPart] > 0 && a.words[lastPart] > 0
						}
					}

					for _, at := range group {
						b.WriteString(s.Text[from:at])
						if keepGroup {
							b.WriteByte(' ')
						}
						from = at + 1
					}
				}
				b.WriteString(s.Text[from:])
				s.Text, s.Still = b.String(), nil
			}
			prevHyphen = hyphenated(l.Text())
		}
	}
}

func allLetters(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

// wordBegins reports whether the book writes a word that begins with prefix.
func (a *analysis) wordBegins(prefix string) bool {
	if a.sorted == nil {
		a.sorted = make([]string, 0, len(a.words))
		for w := range a.words {
			a.sorted = append(a.sorted, w)
		}
		sort.Strings(a.sorted)
	}
	i := sort.SearchStrings(a.sorted, prefix)
	return i < len(a.sorted) && strings.HasPrefix(a.sorted[i], prefix)
}

// lastLetters is the run of letters a text ends with, and firstLetters the
// run it begins with.
func lastLetters(s string) string {
	i := strings.LastIndexFunc(s, func(r rune) bool { return !unicode.IsLetter(r) })
	if i < 0 {
		return s
	}
	_, size := utf8.DecodeRuneInString(s[i:])
	return s[i+size:]
}

func firstLetters(s string) string {
	if i := strings.IndexFunc(s, func(r rune) bool { return !unicode.IsLetter(r) }); i >= 0 {
		return s[:i]
	}
	return s
}

// styleReport says what each type style was read as, from the headings as
// they finally stand: a style's level can change after it is first assigned,
// when a chapter's headings are renumbered or a heading is read as a chapter.
func (a *analysis) styleReport(blocks []Block) []TypeStyle {
	levels := map[styleKey]map[int]int{}
	subtitle := map[styleKey]bool{}
	for _, b := range blocks {
		switch b.Kind {
		case KindHeading:
			if levels[b.style] == nil {
				levels[b.style] = map[int]int{}
			}
			levels[b.style][b.Level]++
		case KindSubtitle:
			subtitle[b.style] = true
		}
	}
	count := map[styleKey]int{}
	for _, p := range a.doc.Pages {
		if a.excluded[p.Number] != "" {
			continue
		}
		for _, l := range a.contentLines(p) {
			count[lineKey(l)] += utf8.RuneCountInString(l.Text())
		}
	}
	var out []TypeStyle
	for k, n := range count {
		role := ""
		switch {
		case k == a.body:
			role = "body"
		case levels[k] != nil:
			level, most := 0, -1
			for l, c := range levels[k] {
				if c > most || (c == most && l < level) {
					level, most = l, c
				}
			}
			switch level {
			case 0:
				role = "part"
			case 1:
				role = "chapter"
			default:
				role = fmt.Sprintf("heading-%d", level)
			}
		case subtitle[k]:
			role = "subtitle"
		}
		if role == "" && n < 200 {
			continue
		}
		out = append(out, TypeStyle{Font: k.family, Size: k.size, Bold: k.bold, Role: role, Chars: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Chars > out[j].Chars })
	return out
}
