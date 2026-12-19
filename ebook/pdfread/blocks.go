package pdfread

import (
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Reading the blocks.
//
// The lines of every page are read in order and grouped into the units of the
// book. A unit can begin on one page and end on the next: a paragraph runs on
// over the page break when the last line before the break fills the measure
// and the first line after it is not indented.

// lineClass is what a single line looks like on its own.
type lineClass int

const (
	clsBody lineClass = iota
	clsHeading
	clsCentered
	clsRight
	clsInset
	clsBreak
	clsBullet
)

// item is a line or a picture in its place on the page.
type item struct {
	line  *pdfLine
	image *pdfImage
	top   float64
}

// builder accumulates the block being read.
type builder struct {
	kind     Kind
	level    int
	centered bool
	ordered  bool
	marker   string
	page     int
	key      styleKey
	lines    []*pdfLine
	// lastPage is the page the last line came from, so a page break inside
	// the block can be recognised.
	lastPage *pdfPage
	// continued is set on the rest of a paragraph a picture stood in.
	continued bool
}

type reader struct {
	*analysis
	blocks []Block
	cur    *builder
	// interrupted is the paragraph a picture closed, until the text after
	// the picture shows whether it goes on.
	interrupted *builder
	notes       []Note
	// pending note references, by page, in reading order.
	refs []noteRef
	// seenHeading is set once the first heading has been read: display
	// pages are only recognised before it.
	seenHeading bool
	indent      float64
	stemIndex   map[string]int
	chapterTop  float64
	// chaptersOpenPages is set when the book starts each chapter on a new
	// page, which is when a chapter title's depth on the page means
	// anything.
	chaptersOpenPages bool
	// versePage is set while the page being read is verse.
	versePage bool
	// verseLines are the lines of verse quoted in a page of prose.
	verseLines map[*pdfLine]bool
	// captions marks lines already taken as a figure's caption.
	captions map[*pdfLine]bool
	foot     [2]float64
	// lastPage is the page of the last block emitted, so the first block
	// of each page can be told.
	lastPage int
}

type noteRef struct {
	label string
	page  int
	// at points at the run inside the block that carries the reference.
	block, run int
}

func (a *analysis) readBlocks() ([]Block, []Note) {
	r := &reader{analysis: a, captions: map[*pdfLine]bool{}}
	r.indent = r.paragraphIndent()
	r.findChapterTop()
	var pages, keptBefore, keptAfter []*pdfPage
	for _, p := range a.doc.Pages {
		switch {
		case a.kept[p.Number] && (a.rep.TextStart == 0 || p.Number < a.rep.TextStart):
			keptBefore = append(keptBefore, p)
		case a.kept[p.Number]:
			keptAfter = append(keptAfter, p)
		case a.excluded[p.Number] == "":
			pages = append(pages, p)
		}
	}
	if plan := r.parallelPlan(pages); plan != nil {
		r.readPrintPages(keptBefore)
		r.readParallel(pages, plan)
		r.readPrintPages(keptAfter)
	} else {
		// A kept print page is read where it stands.
		for _, p := range a.doc.Pages {
			switch {
			case a.kept[p.Number]:
				r.readPrintPages([]*pdfPage{p})
			case a.excluded[p.Number] == "":
				r.readPage(p)
			}
		}
		r.close()
		markUntitledPieces(r.blocks)
		r.markUntitledChapters()
	}
	r.blocks = r.finish(r.blocks)
	r.tagLanguages(r.blocks)
	r.wireNotes()
	r.coalesceAllRuns(r.blocks)
	return r.blocks, r.notes
}

// versePageGoesOn reports whether a page after a page of verse goes on with
// the poem: no title opens it, and every line stops well short of the
// measure, as verse does. A few lines of a poem, spaced out, are too few to
// tell verse by its line pitch.
func (r *reader) versePageGoesOn(p *pdfPage, lines []*pdfLine, tables map[*pdfLine]*tableRun) bool {
	if len(lines) < 2 || len(tables) > 0 {
		return false
	}
	_, right := r.measure(p)
	for i, l := range lines {
		if r.headingCandidate(p, l) || r.positionalTitle(p, lines, i) || !r.isTextLine(l) || l.inkEnd() > right-r.bodySize*4 {
			return false
		}
	}
	return true
}

// readPage reads one page's text into blocks.
func (r *reader) readPage(p *pdfPage) {
	body, noteLines := r.splitNotes(p)
	r.readNotes(p, noteLines)
	// Display pages stand before the text: before its first title, and in a
	// book with no titles, no later than the page its text begins on. In a
	// book with titles, a standalone dedication or epigraph may still stand
	// after a front table or praise pages before the first heading opens.
	tables := r.findTables(p, body)
	beforeProse := r.rep.TextStart == 0 || p.Number <= r.rep.TextStart ||
		(len(r.headingLevel) > 0 && r.cur == nil && !r.prevPageWasProse(p))
	if !r.seenHeading && beforeProse && len(tables) == 0 && r.displayPage(p, body) {
		return
	}
	if n := r.openingEpigraph(p, body); n > 0 {
		body = body[n:]
		tables = r.findTables(p, body)
	}
	r.versePage = r.isVersePage(p, body, tables) || r.versePage && r.versePageGoesOn(p, body, tables)
	r.verseLines = nil
	if !r.versePage {
		r.verseLines = r.quotedVerse(p, body, tables)
	}
	done := map[*tableRun]bool{}
	for _, it := range r.items(p, body) {
		if it.image != nil {
			r.figure(p, it.image, body)
			continue
		}
		if t := tables[it.line]; t != nil {
			if !done[t] {
				done[t] = true
				r.close()
				r.emit(r.tableBlock(p, t))
			}
			continue
		}
		if r.isCaption(it.line) {
			continue
		}
		r.line(p, it.line, body)
	}
}

// markUntitledChapters divides a book that sets no titles where its chapters
// open: on a new page, the text set well below where a page's text block
// begins, as a chapter opens under its title in a book that has them. A book
// of one text opens so once, where the text begins.
func (r *reader) markUntitledChapters() {
	for _, b := range r.blocks {
		if b.Kind == KindHeading && b.Level <= 1 {
			return
		}
	}
	for i := range r.blocks {
		b := &r.blocks[i]
		if !b.pageTop || b.Kind != KindParagraph || b.Role != RoleText || b.StartsDivision {
			continue
		}
		p := r.doc.Pages[b.Page-1]
		lines := r.contentLines(p)
		if len(lines) == 0 || !r.isTextLine(lines[0]) || lines[0].Top <= r.textTop[p.Number%2]+r.pitch*4 {
			continue
		}
		b.OpensChapter = true
		r.rep.UntitledChapters = append(r.rep.UntitledChapters, b.Page)
	}
	r.titleSunkLines()
}

// titleSunkLines reads a short line set alone where the untitled chapters
// begin their text, the text itself set lower under it, as the title of what
// it opens: a preface the author's chapters go without.
func (r *reader) titleSunkLines() {
	tops := map[float64]int{}
	for _, b := range r.blocks {
		if b.OpensChapter {
			if lines := r.contentLines(r.doc.Pages[b.Page-1]); len(lines) > 0 {
				tops[math.Round(lines[0].Top)]++
			}
		}
	}
	sink := modeOf(tops)
	if tops[sink] < 2 {
		return
	}
	for i := range r.blocks {
		b := &r.blocks[i]
		if !b.pageTop || b.Kind != KindLines || !b.Centered || len(b.Lines) != 1 || i+1 >= len(r.blocks) {
			continue
		}
		next := r.blocks[i+1]
		if next.Page != b.Page || next.Kind != KindParagraph || next.Role != RoleText {
			continue
		}
		lines := r.contentLines(r.doc.Pages[b.Page-1])
		if len(lines) < 2 || math.Abs(lines[0].Top-sink) > r.pitch || lines[1].Top-lines[0].Top < r.pitch*3 {
			continue
		}
		text := strings.TrimSpace(runsText(b.Lines[0]))
		if text == "" || len(strings.Fields(text)) > 8 || strings.ContainsAny(text[len(text)-1:], ".,;:") {
			continue
		}
		b.Kind, b.Level, b.Runs, b.Lines, b.Centered = KindHeading, 1, b.Lines[0], nil, false
		r.rep.UntitledChapters = slices.DeleteFunc(r.rep.UntitledChapters, func(n int) bool { return n == b.Page })
	}
}

// finish runs the passes that read a run of blocks as a whole: signatures,
// subtitles, heading levels and tables broken by the page.
func (r *reader) finish(blocks []Block) []Block {
	saved := r.blocks
	r.blocks = blocks
	r.markSignatures()
	r.foldSubtitles()
	r.compactLevels()
	r.markBareParts()
	r.joinTables()
	r.markPoems()
	out := r.blocks
	r.blocks = saved
	return out
}

// joinTables puts back together a table the page broke: two tables in a row
// with the same columns are one, and the header rows the press repeated at
// the top of the second page go.
func (r *reader) joinTables() {
	var out []Block
	for _, b := range r.blocks {
		n := len(out)
		if b.Kind != KindTable || n == 0 || out[n-1].Kind != KindTable || b.Page != out[n-1].Page+1 ||
			len(b.Cells) == 0 || len(out[n-1].Cells) == 0 || len(b.Cells[0]) != len(out[n-1].Cells[0]) {
			out = append(out, b)
			continue
		}
		prev := &out[n-1]
		head := map[string]bool{}
		for i := 0; i < len(prev.Cells) && i < 3; i++ {
			head[rowKey(prev.Cells[i])] = true
		}
		rows := b.Cells
		for len(rows) > 0 && head[rowKey(rows[0])] {
			rows = rows[1:]
		}
		prev.Cells = append(prev.Cells, rows...)
		r.rep.Tables--
	}
	r.blocks = out
}

func rowKey(row [][]Run) string {
	var parts []string
	for _, c := range row {
		parts = append(parts, strings.TrimSpace(runsText(c)))
	}
	return strings.Join(parts, "\x00")
}

// compactLevels numbers the headings inside each chapter from 2 without
// gaps. Levels were assigned by size across the whole book, and a chapter
// that uses only the smaller of two sizes would otherwise skip a level.
func (r *reader) compactLevels() {
	start := 0
	for i := 0; i <= len(r.blocks); i++ {
		if i < len(r.blocks) && !(r.blocks[i].Kind == KindHeading && r.blocks[i].Level <= 1) {
			continue
		}
		r.compactRange(start, i)
		start = i + 1
	}
}

// markBareParts reads a title set alone on its page, with the next title
// over text on a later page, as a part's: it heads the chapters that follow
// and nothing of its own. A book that sets its parts apart by size has
// already said which titles are parts, and is left as it is.
func (r *reader) markBareParts() {
	for _, b := range r.blocks {
		if b.Kind == KindHeading && b.Level == 0 {
			return
		}
	}
	for i := range r.blocks {
		b := &r.blocks[i]
		if b.Kind != KindHeading || b.Level != 1 || b.Poem {
			continue
		}
		j := i + 1
		for j < len(r.blocks) && (r.blocks[j].Kind == KindSubtitle || r.blocks[j].Kind == KindBreak) && r.blocks[j].Page == b.Page {
			j++
		}
		if j+1 >= len(r.blocks) {
			continue
		}
		next := r.blocks[j]
		if next.Kind != KindHeading || next.Level != 1 || next.Page == b.Page {
			continue
		}
		k := j + 1
		for k < len(r.blocks) && r.blocks[k].Kind == KindSubtitle {
			k++
		}
		if k < len(r.blocks) && r.blocks[k].Kind != KindHeading {
			b.Level = 0
		}
	}
}

func (r *reader) compactRange(from, to int) {
	used := map[int]bool{}
	for _, b := range r.blocks[from:to] {
		if b.Kind == KindHeading && b.Level >= 2 {
			used[b.Level] = true
		}
	}
	var levels []int
	for l := range used {
		levels = append(levels, l)
	}
	sort.Ints(levels)
	m := map[int]int{}
	for i, l := range levels {
		m[l] = 2 + i
	}
	for i := from; i < to; i++ {
		if b := &r.blocks[i]; b.Kind == KindHeading && b.Level >= 2 {
			b.Level = m[b.Level]
		}
	}
}

// paragraphIndent is the commonest first-line indent, measured from the
// margin.
func (r *reader) paragraphIndent() float64 {
	count := map[float64]int{}
	for _, p := range r.doc.Pages {
		lines := r.contentLines(p)
		left, right := r.measure(p)
		for i := 1; i < len(lines); i++ {
			l, prev := lines[i], lines[i-1]
			if !r.isBodyLine(l) || !r.isBodyLine(prev) || prev.X1 >= right-r.bodySize*2 {
				continue
			}
			off := math.Round((l.X0-left)*2) / 2
			if off > r.bodySize*0.4 && off < r.bodySize*4 {
				count[off]++
			}
		}
	}
	return modeOf(count)
}

// items puts a page's lines and pictures in reading order.
func (r *reader) items(p *pdfPage, lines []*pdfLine) []item {
	var out []item
	for _, l := range lines {
		out = append(out, item{line: l, top: l.Top})
	}
	for _, img := range p.Images {
		if len(img.Data) == 0 {
			continue
		}
		w, h := img.X1-img.X0, img.Y1-img.Y0
		if w < 36 && h < 36 {
			r.rep.DecorativeImages++
			continue
		}
		out = append(out, item{image: img, top: img.Y0})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].top < out[j].top })
	return out
}

// apartOnPage reports whether a heading candidate stands apart from the
// line above it, as standsApart does for the whole page.
func (r *reader) apartOnPage(p *pdfPage, l *pdfLine) bool {
	lines := r.contentLines(p)
	for i, o := range lines {
		if o == l {
			return r.standsApart(lines, i)
		}
	}
	return true
}

// titleAt reports whether a line is a title by its place on the page.
func (r *reader) titleAt(p *pdfPage, l *pdfLine) bool {
	lines := r.contentLines(p)
	for i, o := range lines {
		if o == l {
			return r.positionalTitle(p, lines, i)
		}
	}
	return false
}

// classify says what a line looks like.
func (r *reader) classify(p *pdfPage, l *pdfLine) lineClass {
	text := strings.TrimSpace(l.Text())
	left, right := r.measure(p)
	mid := (left + right) / 2
	center := (l.X0 + l.X1) / 2
	// An ornament alone over prose breaks the text; over a poem it is the
	// poem's title, as a collection titles an untitled poem.
	if breakRe.MatchString(text) && !r.versePage {
		return clsBreak
	}
	if r.titleAt(p, l) {
		return clsHeading
	}
	if breakRe.MatchString(text) {
		return clsBreak
	}
	if (r.headingCandidate(p, l) || r.titleShaped(p, l)) && r.apartOnPage(p, l) {
		if _, ok := r.headingLevel[lineKey(l)]; ok {
			return clsHeading
		}
	}
	if bulletRe.MatchString(text) {
		return clsBullet
	}
	startsAtIndent := r.indent > 0 && math.Abs(l.X0-(left+r.indent)) < 1.2
	if !startsAtIndent && l.X0 > left+r.bodySize && l.X1 < right-r.bodySize && math.Abs(center-mid) <= r.bodySize*0.8 {
		return clsCentered
	}
	if math.Abs(l.X1-right) < math.Max(1.5, r.bodySize*0.35) && l.X0 > left+(right-left)*0.4 {
		return clsRight
	}
	if l.X0 > left+r.bodySize*0.8 && !startsAtIndent {
		return clsInset
	}
	if startsAtIndent && l.X1 < right-r.bodySize && r.lineSize(l) < r.bodySize*0.95 {
		return clsInset
	}
	return clsBody
}

func (r *reader) lineSize(l *pdfLine) float64 { return lineKey(l).size }

// listMarkRe matches the mark a list item opens with: a letter, a number or
// a roman numeral and a full stop or a bracket, then space.
var listMarkRe = regexp.MustCompile(`^\s*(?:[\p{L}]|[0-9]{1,3}|[ivxlcdm]{1,6})[.)]\s`)

var (
	breakRe  = regexp.MustCompile(`^(?:[*⁂✱✻✳❋※•·~◊◆❖]\s*){1,5}$|^(?:\*\s*){3,}$`)
	bulletRe = regexp.MustCompile(`^[•▪●◦■□►➢✓∙]\s*\S`)
)

// line places one line.
func (r *reader) line(p *pdfPage, l *pdfLine, lines []*pdfLine) {
	cls := r.classify(p, l)
	left, right := r.measure(p)
	if (r.versePage || r.verseLines[l]) && cls != clsHeading && cls != clsBreak {
		r.verseLine(p, l)
		return
	}

	switch cls {
	case clsBreak:
		r.close()
		r.emit(Block{Kind: KindBreak, Page: p.Number})
		return

	case clsHeading:
		lvl, known := r.headingLevel[lineKey(l)]
		if !known {
			lvl = 1
		}
		kind := KindHeading
		if lvl < 0 {
			kind = KindSubtitle
		}
		if r.cur != nil && (r.cur.kind == KindHeading || r.cur.kind == KindSubtitle) && r.sameHeadingStyle(r.cur.key, lineKey(l)) &&
			r.cur.lastPage == p && l.Baseline-r.cur.lines[len(r.cur.lines)-1].Baseline < r.lineSize(l)*2 &&
			r.headingGoesOn(p, r.cur.lines[len(r.cur.lines)-1], l) {
			r.cur.lines = append(r.cur.lines, l)
			return
		}
		r.close()
		r.cur = &builder{kind: kind, level: lvl, key: lineKey(l), page: p.Number, lastPage: p, lines: []*pdfLine{l}}
		r.seenHeading = true
		return

	case clsCentered:
		if r.cur != nil && r.cur.kind == KindLines && r.cur.centered && r.continuesOnPage(p, l) {
			r.cur.lines = append(r.cur.lines, l)
			return
		}
		r.close()
		r.cur = &builder{kind: KindLines, centered: true, key: lineKey(l), page: p.Number, lastPage: p, lines: []*pdfLine{l}}
		return

	case clsRight:
		r.close()
		r.cur = &builder{kind: KindSignature, key: lineKey(l), page: p.Number, lastPage: p, lines: []*pdfLine{l}}
		return

	case clsBullet:
		r.close()
		r.cur = &builder{kind: KindListItem, key: lineKey(l), page: p.Number, lastPage: p, lines: []*pdfLine{l}}
		return

	case clsInset:
		if r.cur != nil && r.cur.kind == KindQuote && r.continues(p, l) {
			r.cur.lines = append(r.cur.lines, l)
			return
		}
		// A list item's turned lines hang under its text.
		if r.cur != nil && r.cur.kind == KindListItem && r.continuesOnPage(p, l) {
			r.cur.lines = append(r.cur.lines, l)
			return
		}
		if r.insetRun(p, l, lines) {
			r.close()
			r.cur = &builder{kind: KindQuote, key: lineKey(l), page: p.Number, lastPage: p, lines: []*pdfLine{l}}
			return
		}
		// A lone inset line: a paragraph whose first line is indented
		// further than usual, or a one-line paragraph. Read it as text.
	}

	// Running text.
	if r.cur == nil && r.interrupted != nil && r.resumes(p, l) {
		cut := r.interrupted
		r.interrupted = nil
		if rest := r.mendAcrossFigure(cut, l); rest != nil {
			r.cur = &builder{kind: KindParagraph, key: lineKey(rest), page: p.Number, lastPage: p, lines: []*pdfLine{rest}, continued: true}
		}
		return
	}
	if r.cur != nil && (r.cur.kind == KindParagraph || r.cur.kind == KindQuote) && r.continues(p, l) {
		if !r.startsParagraph(p, l, left, right) {
			r.cur.lines = append(r.cur.lines, l)
			r.cur.lastPage = p
			return
		}
	}
	if r.sceneBreakBefore(p, l) {
		r.close()
		r.emit(Block{Kind: KindBreak, Page: p.Number})
	}
	r.close()
	r.cur = &builder{kind: KindParagraph, key: lineKey(l), page: p.Number, lastPage: p, lines: []*pdfLine{l}}
}

// sceneBreakBefore reports whether a paragraph of running text that follows
// another opens after a scene break set as space.
//
// Space well beyond the usual between paragraphs is a break in any book. A
// single empty line is one only in a book that parts its scenes with it
// (spaceBreaks), and only after a sentence has ended. A break that falls at
// a page break is seen only when the typesetter kept its empty line at the
// top of the next page, which then begins a line below where its text block
// does.
func (r *reader) sceneBreakBefore(p *pdfPage, l *pdfLine) bool {
	if r.cur == nil || r.cur.kind != KindParagraph || !r.isBodyLine(l) {
		return false
	}
	last := r.cur.lines[len(r.cur.lines)-1]
	if !r.isBodyLine(last) {
		return false
	}
	if r.cur.lastPage == p && l.Baseline-last.Baseline > r.pitch*2.4 {
		return true
	}
	if !r.spaceBreaks || !textEndsSentence(last.Text()) {
		return false
	}
	if r.cur.lastPage == p {
		return r.emptyLineAbove(l.Baseline - last.Baseline)
	}
	lines := r.contentLines(p)
	if len(lines) == 0 || lines[0] != l {
		return false
	}
	drop := l.Top - r.textTop[p.Number%2]
	return drop > r.pitch*0.8 && drop < r.pitch*2.5
}

// continuesOnPage reports whether a line follows the block being read
// closely enough on the same page to belong to it.
func (r *reader) continuesOnPage(p *pdfPage, l *pdfLine) bool {
	if r.cur == nil || r.cur.lastPage != p {
		return false
	}
	last := r.cur.lines[len(r.cur.lines)-1]
	return l.Baseline-last.Baseline < math.Max(r.pitch, r.lineSize(l)*1.2)*1.45
}

// continues reports whether a line can carry on the block being read, on the
// same page or over a page break.
func (r *reader) continues(p *pdfPage, l *pdfLine) bool {
	if r.cur == nil {
		return false
	}
	if r.cur.lastPage == p {
		return r.continuesOnPage(p, l)
	}
	// Over a page break: the block's last line must fill its measure or end
	// in a hyphen, and nothing may come between.
	last := r.cur.lines[len(r.cur.lines)-1]
	if r.raggedFlush(r.cur.lastPage) {
		_, right := r.measure(r.cur.lastPage)
		return !r.wrapEnds(last, right, l)
	}
	edge := r.blockEdge(r.cur)
	full := last.inkEnd() >= edge-r.bodySize*1.2
	return full || hyphenated(last.Text())
}

// blockEdge is the right edge of the measure cur is set to: usually the
// page's text edge, or the narrower edge of an inset justified passage when
// three or more of its lines align there.
func (r *reader) blockEdge(cur *builder) float64 {
	edge, _ := r.textEdge(cur.lastPage)
	if len(cur.lines) < 3 {
		return edge
	}
	var maxEnd float64
	for _, l := range cur.lines {
		if l.page == cur.lastPage {
			if e := l.inkEnd(); e > maxEnd {
				maxEnd = e
			}
		}
	}
	if maxEnd == 0 || maxEnd >= edge-r.bodySize*0.8 {
		return edge
	}
	aligned := 0
	for _, l := range cur.lines {
		if l.page == cur.lastPage && math.Abs(l.inkEnd()-maxEnd) <= 2.0 {
			aligned++
		}
	}
	if aligned >= 3 {
		return maxEnd
	}
	return edge
}

// raggedFlush reports whether a page sets its text ragged right in a book
// whose paragraphs are flush left, as a manuscript printed from a word
// processor does. Neither an indent nor a short line then shows where a
// paragraph begins.
func (r *reader) raggedFlush(p *pdfPage) bool {
	_, justified := r.textEdge(p)
	return !r.justified && !r.indented && !justified
}

// wrapEnds reports whether a line was broken early: the first word of the
// next line would have fitted after it. Prose set ragged breaks a line early
// only where its paragraph ends, and anywhere else runs on until the next
// word no longer fits; verse breaks its lines early throughout.
func (r *reader) wrapEnds(last *pdfLine, right float64, next *pdfLine) bool {
	if hyphenated(last.Text()) {
		return false
	}
	w := next.firstWordWidth()
	if w <= 0 {
		return false
	}
	space := r.lineSize(next) * 0.25
	return last.inkEnd()+space+w < right
}

// isHyphenRune reports whether r is a hyphen that can break a word at the end
// of a line: ASCII hyphen-minus, soft hyphen, or Unicode hyphen.
func isHyphenRune(r rune) bool {
	return r == '-' || r == '\u00ad' || r == '\u2010'
}

// hyphenated reports whether a line ends in a word broken by a hyphen, not in
// a dash set after a space.
func hyphenated(text string) bool {
	t := []rune(strings.TrimRight(text, " "))
	n := len(t)
	return n >= 2 && isHyphenRune(t[n-1]) && unicode.IsLetter(t[n-2])
}

// startsParagraph reports whether a running-text line begins a new paragraph
// rather than continuing the one being read.
//
// What the book does as a whole says most: whether its paragraphs open with
// an indent, whether its text is justified. But a book of verse has a
// preface in prose, and the prose is set the way prose is, whatever the
// verse does. So a line set in after one that stopped short opens a
// paragraph in any book, and on a page set justified, a line that stops
// short ends one.
func (r *reader) startsParagraph(p *pdfPage, l *pdfLine, left, right float64) bool {
	off := l.X0 - left
	indent := off > r.bodySize*0.4 && off < r.bodySize*4 && !r.turnedLine(l, off)
	last := r.cur.lines[len(r.cur.lines)-1]
	// A line at the indent under a line that runs to the edge and stops
	// inside a sentence, going on in lowercase, is the sentence going on:
	// a typesetter's stray indent, not a paragraph.
	if indent && startsLowercase(l.Text()) && !textEndsSentence(last.Text()) {
		if edge, _ := r.textEdge(r.cur.lastPage); last.inkEnd() >= edge-r.bodySize*1.5 {
			indent = false
		}
	}
	if r.indented && indent {
		return true
	}
	// A new list item (e.g. "d. ...") opening at the same margin as the
	// item before it starts a paragraph of its own even when the item above
	// filled the measure.
	if len(r.cur.lines) > 0 && listMarkRe.MatchString(r.cur.lines[0].Text()) && listMarkRe.MatchString(l.Text()) {
		firstLeft, _ := r.measure(r.cur.lines[0].page)
		if math.Abs(off-(r.cur.lines[0].X0-firstLeft)) <= r.bodySize*0.4 {
			return true
		}
	}
	if r.cur.lastPage == p && l.Baseline-last.Baseline > r.pitch*1.45 {
		return true
	}
	if r.raggedFlush(r.cur.lastPage) {
		_, right := r.measure(r.cur.lastPage)
		return r.wrapEnds(last, right, l)
	}
	edge, justified := r.textEdge(r.cur.lastPage)
	short := last.inkEnd() < edge-r.bodySize*1.5 && !hyphenated(last.Text())
	return short && (r.justified || indent || justified)
}

// turnedLine reports whether a line set in from the margin by off stands
// where the paragraph being read sets its turned lines, so the setting in is
// the passage's narrower measure and no indent: an author's note set in from
// both margins turns its lines at its own left edge. Once the paragraph has a
// turned line, a line is an indent only further in than that. Before, a line
// left of the paragraph's first line is its first turned line, and so is a
// line set where the first line is, in a passage set in by the paragraph
// indent: all its lines stand where a paragraph's first line would, and
// most of them run to the edge, as no run of paragraphs of one line does.
// And a line set further in under a first line that begins with a list's
// mark, "d.  Më jep", is the item's turned line, hung under its text.
func (r *reader) turnedLine(l *pdfLine, off float64) bool {
	lineOff := func(o *pdfLine) float64 {
		left, _ := r.measure(o.page)
		return o.X0 - left
	}
	if len(r.cur.lines) >= 2 {
		return off-lineOff(r.cur.lines[1]) <= r.bodySize*0.4
	}
	first := r.cur.lines[0]
	firstOff := lineOff(first)
	if off < firstOff-r.bodySize*0.4 {
		return true
	}
	if off > firstOff+r.bodySize*0.4 && listMarkRe.MatchString(first.Text()) {
		return true
	}
	return math.Abs(off-firstOff) <= r.bodySize*0.4 && r.setInPassage(first)
}

// setInPassage reports whether a line begins a run of five lines or more set
// one under the other where it stands, three in four of which run to the
// edge. Lines of dialogue stand at the indent too, a few in a row, and now
// and then one runs to the edge.
func (r *reader) setInPassage(first *pdfLine) bool {
	lines := r.contentLines(first.page)
	edge, _ := r.textEdge(first.page)
	run, full := 0, 0
	var prev *pdfLine
	for _, l := range lines {
		if prev == nil && l != first {
			continue
		}
		if prev != nil && (math.Abs(l.X0-first.X0) > r.bodySize*0.4 || l.Baseline-prev.Baseline > r.pitch*1.45) {
			break
		}
		run++
		if l.X1 >= edge-r.bodySize*1.2 {
			full++
		}
		prev = l
	}
	return run >= 5 && full*4 >= run*3
}

// insetRun reports whether an inset line opens a passage set in from the
// margin: the line after it is inset too.
func (r *reader) insetRun(p *pdfPage, l *pdfLine, lines []*pdfLine) bool {
	for i, o := range lines {
		if o != l {
			continue
		}
		if i+1 >= len(lines) {
			return false
		}
		next := lines[i+1]
		if next.Baseline-l.Baseline > math.Max(r.pitch, r.lineSize(l)*1.2)*1.45 {
			return false
		}
		return r.classify(p, next) == clsInset
	}
	return false
}

func (r *reader) close() {
	if r.cur == nil {
		return
	}
	b := r.cur
	r.cur = nil
	switch b.kind {
	case KindLines:
		var rows [][]Run
		for _, l := range b.lines {
			rows = append(rows, r.runsOf([]*pdfLine{l}))
		}
		r.emit(Block{Kind: KindLines, Centered: b.centered, Lines: rows, Page: b.page})
	case KindListItem:
		runs := r.runsOf(b.lines)
		marker := ""
		if len(runs) > 0 {
			t := runs[0].Text
			m := bulletRe.FindString(t)
			if m != "" {
				_, size := utf8.DecodeRuneInString(t)
				marker = t[:size]
				runs[0].Text = strings.TrimLeftFunc(t[size:], unicode.IsSpace)
			}
		}
		r.emit(Block{Kind: KindListItem, Marker: marker, Runs: runs, Page: b.page})
	case KindVerse:
		if items := r.numberedItems(b); items != nil {
			for _, it := range items {
				r.emit(it)
			}
			return
		}
		r.emit(r.verseBlock(b))
	case KindHeading:
		runs := r.runsOf(b.lines)
		level := b.level
		// The designer's sizes are not always consistent. A heading set
		// down its page the way the book's chapters open is a chapter,
		// whatever its size.
		if level >= 2 && r.sunkOpening(b) {
			level = 1
		}
		r.emit(Block{Kind: KindHeading, Level: level, Runs: runs, Page: b.page, style: b.key, Centered: r.centred(b.lines[0].page, b.lines[0])})
	default:
		r.emit(Block{Kind: b.kind, Level: b.level, Runs: r.runsOf(b.lines), Page: b.page, style: b.key, Continued: b.continued})
	}
}

// sunkOpening reports whether a heading opens its page the way the book's
// chapters open theirs: first on the page, at the depth chapter titles are
// set at, or well below where the text block begins.
func (r *reader) sunkOpening(b *builder) bool {
	p := b.lastPage
	lines := r.contentLines(p)
	if len(lines) == 0 || lines[0] != b.lines[0] {
		return false
	}
	top := b.lines[0].Top
	if r.chaptersOpenPages && math.Abs(top-r.chapterTop) < r.pitch*1.5 {
		return true
	}
	return top > r.textTop[p.Number%2]+r.pitch*4
}

// findChapterTop finds the depth at which chapter titles that open a page
// are set.
func (r *reader) findChapterTop() {
	tops := map[float64]int{}
	opening, inside := 0, 0
	for _, p := range r.doc.Pages {
		if r.excluded[p.Number] != "" {
			continue
		}
		lines := r.contentLines(p)
		for i, l := range lines {
			if !r.headingCandidate(p, l) {
				continue
			}
			if lvl, ok := r.headingLevel[lineKey(l)]; !ok || lvl != 1 {
				continue
			}
			if i == 0 {
				opening++
				tops[math.Round(l.Top/2)*2]++
			} else if !r.headingCandidate(p, lines[i-1]) {
				inside++
			}
		}
	}
	r.chapterTop = modeOf(tops)
	r.chaptersOpenPages = r.chapterTop > 0 && opening > inside
}

func (r *reader) emit(b Block) {
	if b.Kind != KindBreak && b.Kind != KindFigure && b.Kind != KindTable && b.Image == nil && len(b.Runs) == 0 && len(b.Lines) == 0 {
		return
	}
	if b.Kind != KindFigure {
		r.interrupted = nil
	}
	if b.Page != r.lastPage {
		b.pageTop = true
		r.lastPage = b.Page
	}
	// Two breaks in a row, or a break at the start of a division, say
	// nothing.
	if b.Kind == KindBreak {
		if n := len(r.blocks); n == 0 || r.blocks[n-1].Kind == KindBreak || r.blocks[n-1].Kind == KindHeading {
			return
		}
	}
	r.blocks = append(r.blocks, b)
}

// runsOf turns lines into styled runs, joining the lines with spaces and
// mending words broken across them.
func (r *reader) runsOf(lines []*pdfLine) []Run {
	var runs []Run
	add := func(run Run) {
		if n := len(runs); n > 0 && runs[n-1].page == run.page && runs[n-1].Italic == run.Italic && runs[n-1].Bold == run.Bold &&
			runs[n-1].SmallCaps == run.SmallCaps && runs[n-1].Super == run.Super && runs[n-1].Note == 0 && run.Note == 0 && !run.Super {
			runs[n-1].Text += run.Text
			return
		}
		runs = append(runs, run)
	}
	for i, l := range lines {
		page := 0
		if l.page != nil {
			page = l.page.Number
		}
		for j, s := range l.Spans {
			text := s.Text
			if j == len(l.Spans)-1 {
				text = strings.TrimRightFunc(text, unicode.IsSpace)
			}
			if j == 0 && i > 0 {
				text = strings.TrimLeftFunc(text, unicode.IsSpace)
			}
			if text == "" {
				continue
			}
			add(Run{Text: text, Italic: s.Italic, Bold: s.Bold, SmallCaps: s.SmallCaps, Super: s.Super, page: page})
		}
		if i+1 < len(lines) {
			r.joinLines(&runs, lines[i+1])
		}
	}
	// Collapse the doubled spaces print text is full of, and drop any soft
	// hyphens left inside words once line breaks have been mended.
	for i := range runs {
		runs[i].Text = strings.ReplaceAll(collapseSpaces(runs[i].Text), "\u00ad", "")
	}
	if len(runs) > 0 {
		runs[0].Text = strings.TrimLeftFunc(runs[0].Text, unicode.IsSpace)
		runs[len(runs)-1].Text = strings.TrimRightFunc(runs[len(runs)-1].Text, unicode.IsSpace)
	}
	return runs
}

// joinLines ends one line before the next is appended: a space, or, when the
// line ends in a hyphen that breaks a word, nothing, and the hyphen goes too
// unless the book spells the word with one.
func (r *reader) joinLines(runs *[]Run, next *pdfLine) {
	if len(*runs) == 0 {
		return
	}
	last := &(*runs)[len(*runs)-1]
	nextText := strings.TrimLeftFunc(next.Text(), unicode.IsSpace)
	first, _ := utf8.DecodeRuneInString(nextText)
	t := last.Text
	lastRune, lastSize := utf8.DecodeLastRuneInString(t)
	if isHyphenRune(lastRune) {
		trimmed := t[:len(t)-lastSize]
		before, _ := utf8.DecodeLastRuneInString(trimmed)
		if unicode.IsLetter(before) && (unicode.IsLower(first) || (unicode.IsUpper(first) && unicode.IsUpper(before))) {
			leftWord := lastWord(trimmed)
			rightWord := firstWord(nextText)
			if lastRune != '\u00ad' && r.keepHyphen(leftWord, rightWord) {
				return
			}
			last.Text = trimmed
			return
		}
	}
	// A line ending in a note's mark: the space is the text's, not the
	// mark's, which becomes a reference and keeps no text.
	if last.Super {
		*runs = append(*runs, Run{Text: " "})
		return
	}
	last.Text += " "
}

// keepHyphen decides a word broken at a hyphen. The book's own spelling
// decides: if it writes the word whole elsewhere the hyphen was the
// typesetter's, if it writes it with a hyphen elsewhere the hyphen is the
// author's. With no evidence either way the hyphen is taken to be the
// typesetter's, which it almost always is, and the word is reported.
func (r *reader) keepHyphen(left, right string) bool {
	l, rt := strings.ToLower(left), strings.ToLower(right)
	whole := r.words[l+rt]
	hyphenated := r.words[l+"-"+rt]
	if hyphenated != whole {
		return hyphenated > whole
	}
	// The same word in another form: Albanian inflects at the end, so the
	// stem as far as a few letters into the second half is the same word.
	stem := l + prefixRunes(rt, 4)
	wholeStem, hyphenStem := r.stems(stem), r.stems(l+"-"+prefixRunes(rt, 4))
	if hyphenStem != wholeStem {
		return hyphenStem > wholeStem
	}
	if r.keptByOrthography(left, right) {
		return true
	}
	r.rep.UncertainHyphens = append(r.rep.UncertainHyphens, left+"-"+right)
	return false
}

// keptByOrthography covers the hyphens Albanian spelling requires, which a
// book may use only once: an inflection on an abbreviation (BE-ja, SHBA-të),
// on a foreign name (Pašić-it, Hitler-i), and the prefix ish- (ish-ministri).
func (r *reader) keptByOrthography(left, right string) bool {
	rightFirst, _ := utf8.DecodeRuneInString(right)
	if utf8.RuneCountInString(left) >= 2 && left == strings.ToUpper(left) && strings.ToUpper(left) != strings.ToLower(left) && unicode.IsLower(rightFirst) {
		return true
	}
	first, _ := utf8.DecodeRuneInString(left)
	if unicode.IsUpper(first) && unicode.IsLower(rightFirst) && albanianSuffixes[strings.ToLower(right)] {
		// An incomplete stem of an ordinary word that appears in other forms
		// in the book (e.g. "Karrig-ja" at the start of a sentence alongside
		// "karrige") is a broken word, not a foreign proper name.
		low := strings.ToLower(left)
		if utf8.RuneCountInString(low) >= 3 && r.words[low] == 0 && r.stems(low) > 0 {
			return false
		}
		return true
	}
	return strings.EqualFold(left, "ish")
}

// albanianSuffixes are the case and article endings Albanian attaches to a
// foreign name or an abbreviation with a hyphen.
var albanianSuffixes = map[string]bool{
	"a": true, "i": true, "u": true, "s": true, "t": true, "n": true,
	"it": true, "in": true, "ja": true, "je": true, "ut": true, "un": true, "ve": true,
	"së": true, "të": true, "në": true, "ës": true, "ën": true, "ët": true, "jes": true, "jen": true,
}

func prefixRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// stems counts the book's words that begin with a prefix.
func (r *reader) stems(prefix string) int {
	if r.stemIndex == nil {
		r.stemIndex = map[string]int{}
		for w, n := range r.words {
			runes := []rune(w)
			for k := 3; k <= len(runes); k++ {
				r.stemIndex[string(runes[:k])] += n
			}
		}
	}
	return r.stemIndex[prefix]
}

func lastWord(s string) string {
	i := strings.LastIndexFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && r != '-' })
	if i >= 0 {
		_, size := utf8.DecodeRuneInString(s[i:])
		s = s[i+size:]
	}
	return strings.Trim(s, "-")
}

func firstWord(s string) string {
	i := strings.IndexFunc(s, func(r rune) bool { return !unicode.IsLetter(r) })
	if i < 0 {
		return s
	}
	return s[:i]
}

func collapseSpaces(s string) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' {
			if !space {
				b.WriteByte(' ')
			}
			space = true
			continue
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// Footnotes.

// splitNotes separates a page's footnotes from its text: the lines below the
// text set smaller than it, the first of which begins with a note's mark.
func (r *reader) splitNotes(p *pdfPage) ([]*pdfLine, []*pdfLine) {
	lines := r.contentLines(p)
	noteSize := 0.0
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.TrimSpace(lines[i].Text()) == "" {
			continue
		}
		noteSize = r.lineSize(lines[i])
		break
	}
	if noteSize == 0 || noteSize >= r.bodySize {
		return lines, nil
	}
	cut := len(lines)
	for i := len(lines) - 1; i >= 0; i-- {
		l := lines[i]
		if strings.TrimSpace(l.Text()) == "" {
			cut = i
			continue
		}
		// Notes are set smaller than the text, by half a point or more, and
		// smaller too than a quoted letter or extract set above them.
		if r.lineSize(l) >= r.bodySize || r.lineSize(l) > noteSize+0.6 || r.headingCandidate(p, l) {
			break
		}
		cut = i
	}
	// An empty line between, the one a word processor sets its note
	// separator on, belongs to neither.
	for cut < len(lines) && strings.TrimSpace(lines[cut].Text()) == "" {
		cut++
	}
	if cut == len(lines) || cut == 0 {
		return lines, nil
	}
	zone := lines[cut:]
	// The zone must start with a note's mark, or carry on a note from the
	// page before that broke off inside a sentence.
	if !r.validNoteStart(p, lines[:cut], zone[0]) && !r.noteRunsOn(p) {
		return lines, nil
	}
	// And it must stand below the text with some air: further below the
	// last line of text than the lines of text stand apart. The notes are
	// set smaller, so the white between the lines is compared, not their
	// baselines.
	last := len(lines[:cut]) - 1
	for last > 0 && strings.TrimSpace(lines[last].Text()) == "" {
		last--
	}
	text := lines[last]
	usual := r.pitch - (text.Bottom - text.Top)
	if zone[0].Baseline-text.Baseline < r.pitch*1.1 && zone[0].Top-text.Bottom < math.Max(usual, 0)*1.5 {
		return lines, nil
	}
	return lines[:last+1], zone
}

// noteRunsOn reports whether the last note read goes on onto this page: it
// is on the page before and does not end a sentence.
func (r *reader) noteRunsOn(p *pdfPage) bool {
	if len(r.notes) == 0 {
		return false
	}
	last := r.notes[len(r.notes)-1]
	if last.Page != p.Number-1 || len(last.Paras) == 0 {
		return false
	}
	return !endsSentence(last.Paras[len(last.Paras)-1])
}

var noteMarkRe = regexp.MustCompile(`^\s*([0-9]{1,3}|[*†‡§]+)(?:[.)]\s*|\s+|$)`)

// noteLabel returns the mark a note line begins with, if any.
func noteLabel(l *pdfLine) string {
	if len(l.Spans) > 0 && l.Spans[0].Super {
		return strings.TrimSpace(l.Spans[0].Text)
	}
	if m := noteMarkRe.FindStringSubmatch(l.Text()); m != nil {
		return m[1]
	}
	return ""
}

// validNoteStart reports whether the first line of a small-type zone at the
// foot of a page genuinely opens a footnote rather than a date or attribution
// that happens to start with a number (e.g. "12 mars 1990").
func (r *reader) validNoteStart(p *pdfPage, body []*pdfLine, first *pdfLine) bool {
	label := noteLabel(first)
	if label == "" {
		return false
	}
	if len(first.Spans) > 0 && first.Spans[0].Super {
		return true
	}
	n, err := strconv.Atoi(label)
	if err != nil {
		// Symbol mark (*, †, ‡, §).
		return true
	}
	if n == 1 {
		return true
	}
	if len(r.notes) > 0 {
		if prev, err := strconv.Atoi(noteKey(r.notes[len(r.notes)-1].Label)); err == nil && n == prev+1 {
			return true
		}
	}
	if hasSuperRef(body, label) {
		return true
	}
	if p.Number >= 2 {
		return hasSuperRef(r.contentLines(r.doc.Pages[p.Number-2]), label)
	}
	return false
}

func hasSuperRef(lines []*pdfLine, label string) bool {
	want := noteKey(label)
	for _, l := range lines {
		for _, s := range l.Spans {
			if s.Super && noteKey(strings.TrimSpace(s.Text)) == want {
				return true
			}
		}
	}
	return false
}

func (r *reader) readNotes(p *pdfPage, lines []*pdfLine) {
	var cur *Note
	var curLines []*pdfLine
	flush := func() {
		if cur == nil {
			return
		}
		runs := r.runsOf(curLines)
		stripNoteMark(runs, cur.Label)
		if cur.Number == 0 {
			// A continuation of the last note on the page before: join with
			// joinLines so a word broken across the page break is mended.
			last := &r.notes[len(r.notes)-1]
			if n := len(last.Paras); n > 0 && len(curLines) > 0 {
				r.joinLines(&last.Paras[n-1], curLines[0])
				last.Paras[n-1] = mergeRuns(append(last.Paras[n-1], runs...))
			}
		} else {
			cur.Paras = [][]Run{runs}
			r.notes = append(r.notes, *cur)
		}
		cur, curLines = nil, nil
	}
	for i, l := range lines {
		label := noteLabel(l)
		if label != "" {
			flush()
			cur = &Note{Number: len(r.notes) + 1, Label: label, Page: p.Number}
			curLines = []*pdfLine{l}
			continue
		}
		if i == 0 {
			cur = &Note{Page: p.Number}
		}
		if cur != nil {
			curLines = append(curLines, l)
		}
	}
	flush()
}

func stripNoteMark(runs []Run, label string) {
	if len(runs) == 0 || label == "" {
		return
	}
	t := strings.TrimLeftFunc(runs[0].Text, unicode.IsSpace)
	if runs[0].Super && strings.TrimSpace(runs[0].Text) == label {
		runs[0].Text = ""
		runs[0].Super = false
	} else if strings.HasPrefix(t, label) {
		runs[0].Text = strings.TrimPrefix(t, label)
	} else {
		return
	}
	// The stop or bracket after the mark, which may be set in a face of
	// its own: "1)" with the bracket in another font.
	for i := range runs {
		runs[i].Text = strings.TrimLeft(runs[i].Text, ".) ")
		if runs[i].Text != "" {
			break
		}
	}
}

// wireNotes turns raised numbers in the text into note references, matching
// each to the note with the same mark on its page or the page after.
func (r *reader) wireNotes() {
	if len(r.notes) == 0 {
		return
	}
	used := make([]bool, len(r.notes))
	// Match same-page notes first so an unmatched superscript earlier in the
	// book cannot steal a note from a later page; then allow next-page
	// overflow for notes pushed to the following page.
	for _, maxDelta := range []int{0, 1} {
		r.eachRun(func(b *Block, run *Run) {
			if !run.Super || run.Note > 0 {
				return
			}
			label := strings.TrimSpace(run.Text)
			page := b.Page
			if run.page > 0 {
				page = run.page
			}
			n := r.findNote(label, page, maxDelta, used)
			if n < 0 {
				return
			}
			used[n] = true
			run.Note = n + 1
			run.Text = ""
			run.Super = false
		})
	}
	// Symbol notes (*, **, †, ‡, §) are often set on the baseline at body
	// size rather than raised as superscripts. Wire any still-unmatched
	// symbol notes by finding their marks at the end of a word or sentence.
	r.wireSymbolNotes(used)
	for i, u := range used {
		if !u {
			r.rep.UnreferencedNotes = append(r.rep.UnreferencedNotes, r.notes[i].Label)
		}
	}
	r.eachRun(func(_ *Block, run *Run) {
		if run.Super && isNumeric(strings.TrimSpace(run.Text)) {
			r.rep.UnmatchedNoteRefs = append(r.rep.UnmatchedNoteRefs, strings.TrimSpace(run.Text))
		}
	})
	// Number the notes in the order the text refers to them.
	order := map[int]int{}
	next := 1
	r.eachRun(func(_ *Block, run *Run) {
		if n := run.Note; n > 0 {
			if _, ok := order[n]; !ok {
				order[n] = next
				next++
			}
			run.Note = order[n]
		}
	})
	for i := range r.notes {
		if n, ok := order[i+1]; ok {
			r.notes[i].Number = n
		} else {
			r.notes[i].Number = next
			next++
		}
	}
	sort.SliceStable(r.notes, func(i, j int) bool { return r.notes[i].Number < r.notes[j].Number })
}

func (r *reader) wireSymbolNotes(used []bool) {
	hasSymbol := false
	for i, n := range r.notes {
		if !used[i] && isSymbolLabel(noteKey(n.Label)) {
			hasSymbol = true
			break
		}
	}
	if !hasSymbol {
		return
	}
	for _, maxDelta := range []int{0, 1} {
		r.wireSymbolBlocks(r.blocks, maxDelta, used)
	}
}

func (r *reader) wireSymbolBlocks(blocks []Block, maxDelta int, used []bool) {
	for bi := range blocks {
		b := &blocks[bi]
		if len(b.Runs) > 0 {
			b.Runs = r.wireSymbolRuns(b.Runs, b.Page, maxDelta, used)
		}
		for li := range b.Lines {
			b.Lines[li] = r.wireSymbolRuns(b.Lines[li], b.Page, maxDelta, used)
		}
		for ri := range b.Cells {
			for ci := range b.Cells[ri] {
				b.Cells[ri][ci] = r.wireSymbolRuns(b.Cells[ri][ci], b.Page, maxDelta, used)
			}
		}
		if len(b.Caption) > 0 {
			b.Caption = r.wireSymbolRuns(b.Caption, b.Page, maxDelta, used)
		}
		if len(b.Children) > 0 {
			r.wireSymbolBlocks(b.Children, maxDelta, used)
		}
	}
}

func (r *reader) wireSymbolRuns(runs []Run, blockPage, maxDelta int, used []bool) []Run {
	var out []Run
	changed := false
	prevAnchor := false
	for _, run := range runs {
		if run.Note > 0 || run.Super || run.Text == "" {
			out = append(out, run)
			prevAnchor = false
			continue
		}
		text := run.Text
		page := blockPage
		if run.page > 0 {
			page = run.page
		}
		cursor := 0
		for i := 0; i < len(text); {
			ch, sz := utf8.DecodeRuneInString(text[i:])
			if !isNoteSymbol(ch) {
				i += sz
				continue
			}
			end := i + sz
			for end < len(text) {
				nextCh, nextSz := utf8.DecodeRuneInString(text[end:])
				if !isNoteSymbol(nextCh) {
					break
				}
				end += nextSz
			}
			anchored := false
			if i > cursor {
				before, _ := utf8.DecodeLastRuneInString(text[:i])
				anchored = isSymbolAnchor(before)
			} else if i == 0 {
				anchored = prevAnchor
			}
			cleanAfter := true
			if end < len(text) {
				after, _ := utf8.DecodeRuneInString(text[end:])
				if unicode.IsLetter(after) || unicode.IsDigit(after) {
					cleanAfter = false
				}
			}
			if anchored && cleanAfter {
				sym := text[i:end]
				if n := r.findNote(sym, page, maxDelta, used); n >= 0 {
					used[n] = true
					if i > cursor {
						part := run
						part.Text = text[cursor:i]
						out = append(out, part)
					}
					out = append(out, Run{Note: n + 1, page: run.page})
					cursor = end
					changed = true
				}
			}
			i = end
		}
		if cursor < len(text) {
			part := run
			part.Text = text[cursor:]
			out = append(out, part)
			lastCh, _ := utf8.DecodeLastRuneInString(part.Text)
			prevAnchor = isSymbolAnchor(lastCh)
		} else {
			prevAnchor = false
		}
	}
	if !changed {
		return runs
	}
	return out
}

func isNoteSymbol(r rune) bool {
	return r == '*' || r == '†' || r == '‡' || r == '§'
}

func isSymbolLabel(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !isNoteSymbol(r) {
			return false
		}
	}
	return true
}

func isSymbolAnchor(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(".,;:!?…\"'”’»)]", r)
}

// eachRun visits every run of text in the book, in reading order: the runs of
// a block, its lines, its table cells and its caption.
func (r *reader) eachRun(fn func(*Block, *Run)) {
	for bi := range r.blocks {
		b := &r.blocks[bi]
		for i := range b.Runs {
			fn(b, &b.Runs[i])
		}
		for _, line := range b.Lines {
			for i := range line {
				fn(b, &line[i])
			}
		}
		for _, row := range b.Cells {
			for _, cell := range row {
				for i := range cell {
					fn(b, &cell[i])
				}
			}
		}
		for i := range b.Caption {
			fn(b, &b.Caption[i])
		}
		if len(b.Children) > 0 {
			saved := r.blocks
			r.blocks = b.Children
			r.eachRun(fn)
			r.blocks = saved
		}
	}
}

func (r *reader) findNote(label string, page, maxDelta int, used []bool) int {
	for p := page; p <= page+maxDelta; p++ {
		for i, n := range r.notes {
			if !used[i] && n.Page == p && noteKey(n.Label) == noteKey(label) {
				return i
			}
		}
	}
	return -1
}

// coalesceAllRuns merges adjacent identically-styled runs that runsOf kept
// separate across page boundaries so wireNotes could know each run's page.
func (r *reader) coalesceAllRuns(blocks []Block) {
	for i := range blocks {
		b := &blocks[i]
		if len(b.Runs) > 1 {
			b.Runs = mergeRuns(b.Runs)
		}
		for li := range b.Lines {
			if len(b.Lines[li]) > 1 {
				b.Lines[li] = mergeRuns(b.Lines[li])
			}
		}
		if len(b.Caption) > 1 {
			b.Caption = mergeRuns(b.Caption)
		}
		if len(b.Children) > 0 {
			r.coalesceAllRuns(b.Children)
		}
	}
}

// prevPageWasProse reports whether the immediately preceding page emitted
// running prose, so a short closing page of an untitled preface is not taken
// for a standalone dedication or epigraph.
func (r *reader) prevPageWasProse(p *pdfPage) bool {
	for i := len(r.blocks) - 1; i >= 0; i-- {
		b := r.blocks[i]
		if b.Page < p.Number-1 {
			return false
		}
		if b.Page == p.Number-1 && b.Kind == KindParagraph && b.Role == RoleText {
			return true
		}
	}
	return false
}

// noteKey is what identifies a note's mark: its number when it has one,
// since a book can print the same note "1*" in the text and "1)" under it.
func noteKey(label string) string {
	if d := digitsRe.FindString(label); d != "" {
		return d
	}
	return label
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// openingEpigraph reads an epigraph set at the head of the page a text opens
// on, above the text rather than on a page of its own: a quotation, a line
// naming its source, and space before the text. It returns how many lines it
// took. The text opens on the page the book's text begins on, or under a
// title with nothing read since.
func (r *reader) openingEpigraph(p *pdfPage, lines []*pdfLine) int {
	opens := p.Number == r.rep.TextStart && !r.seenHeading
	if opens {
		// Nothing before the text's first page goes on into it.
		r.close()
	}
	if n := len(r.blocks); n > 0 && r.cur == nil {
		k := r.blocks[n-1].Kind
		opens = opens || k == KindHeading || k == KindSubtitle
	}
	if !opens || r.cur != nil {
		return 0
	}
	for n := 2; n <= 7 && n+3 <= len(lines); n++ {
		quote, source, next := lines[:n-1], lines[n-1], lines[n]
		if next.Baseline-source.Baseline < r.pitch*1.8 {
			continue
		}
		for i := 1; i < n; i++ {
			if lines[i].Baseline-lines[i-1].Baseline > r.pitch*2.2 {
				return 0
			}
		}
		italic := true
		for _, l := range quote {
			italic = italic && l.mainSpan().Italic
		}
		if !italic && !r.looksLikeQuotation(quote) {
			return 0
		}
		t := strings.TrimSpace(source.Text())
		named := r.classify(p, source) == clsRight ||
			strings.HasPrefix(t, "(") && strings.HasSuffix(t, ")") ||
			strings.HasPrefix(t, "—") || strings.HasPrefix(t, "–") || strings.HasPrefix(t, "-")
		if !named || source.mainSpan().Italic == italic && !strings.HasPrefix(t, "(") {
			// The line goes on with the quotation; its source is lower.
			continue
		}
		if r.authorsBreaks(p, quote) {
			var rows [][]Run
			for _, l := range quote {
				rows = append(rows, r.runsOf([]*pdfLine{l}))
			}
			r.emit(Block{Kind: KindLines, Role: RoleEpigraph, Lines: rows, Page: p.Number})
		} else {
			r.emit(Block{Kind: KindQuote, Role: RoleEpigraph, Runs: r.runsOf(quote), Page: p.Number})
		}
		r.emit(Block{Kind: KindSignature, Role: RoleEpigraph, Runs: r.runsOf([]*pdfLine{source}), Page: p.Number})
		return n
	}
	return 0
}

// Display pages.

// displayPage recognises a page before the first heading that holds only a
// dedication or only an epigraph. Such a page is short and stands alone.
//
// An epigraph is a quotation and its source: the last line is set to the
// right, or in italic under roman, or opens with a dash, and the text above
// it is a quotation, is set apart from the measure, or is verse, broken
// where its author broke it. It may be set larger than the text. A
// dedication is running text with no heading.
func (r *reader) displayPage(p *pdfPage, lines []*pdfLine) bool {
	// A display page is mostly empty: a few lines, never a page of text. A
	// picture with a line under it is a figure and its caption.
	if len(lines) == 0 || len(lines) > 10 || r.hasPicture(p) {
		return false
	}
	words := len(strings.Fields(pageText(lines)))
	if words == 0 || words > 120 {
		return false
	}
	last := lines[len(lines)-1]
	lastText := strings.TrimSpace(last.Text())
	cls := r.classify(p, last)
	attributed := len(lines) > 1 && ((cls == clsRight && r.classify(p, lines[0]) != clsRight) ||
		(last.mainSpan().Italic != lines[0].mainSpan().Italic) ||
		strings.HasPrefix(lastText, "—") || strings.HasPrefix(lastText, "–") || strings.HasPrefix(lastText, "-"))
	if attributed {
		quote := lines[:len(lines)-1]
		set := r.looksLikeQuotation(quote) || cls == clsRight || r.authorsBreaks(p, quote)
		for _, l := range quote {
			if c := r.classify(p, l); c == clsCentered || c == clsInset || l.mainSpan().Italic {
				set = true
			}
		}
		if set {
			r.close()
			if r.authorsBreaks(p, quote) {
				var rows [][]Run
				for _, l := range quote {
					rows = append(rows, r.runsOf([]*pdfLine{l}))
				}
				r.emit(Block{Kind: KindLines, Role: RoleEpigraph, Lines: rows, Page: p.Number})
			} else {
				r.emit(Block{Kind: KindQuote, Role: RoleEpigraph, Runs: r.runsOf(quote), Page: p.Number})
			}
			r.emit(Block{Kind: KindSignature, Role: RoleEpigraph, Runs: r.runsOf([]*pdfLine{last}), Page: p.Number})
			return true
		}
	}
	// A title over text opens a chapter, whether its style or its place
	// makes it one. Lines all in a display style are a title too, unless
	// they end a sentence, which no title does, or are set flush right in
	// mixed case in a one-off style: then they are a dedication set large.
	titles := 0
	for i, l := range lines {
		if r.headingCandidate(p, l) || r.positionalTitle(p, lines, i) {
			titles++
		}
	}
	if titles > 0 && (titles < len(lines) || (!endsSentence(r.runsOf(lines)) && !r.rightSetDedication(p, lines))) {
		return false
	}
	r.close()
	// A dedication in two languages, or in two parts, is set as separate
	// paragraphs with space between them.
	start := 0
	for i := 1; i <= len(lines); i++ {
		if i < len(lines) && lines[i].Baseline-lines[i-1].Baseline < r.pitch*1.45 {
			continue
		}
		r.emit(Block{Kind: KindParagraph, Role: RoleDedication, Runs: r.runsOf(lines[start:i]), Page: p.Number})
		start = i
	}
	return true
}

// rightSetDedication reports whether lines set in a display style on a page
// before the text are a flush-right dedication rather than a part or chapter
// title: every line ends at the right edge (or at a shared right-aligned
// edge in the right half of the page), stands well right of the left margin,
// holds lowercase letters, and uses a style that does not recur on later pages.
func (r *reader) rightSetDedication(p *pdfPage, lines []*pdfLine) bool {
	if len(lines) == 0 || !strings.ContainsFunc(pageText(lines), unicode.IsLower) {
		return false
	}
	left, right := r.measure(p)
	mid := (left + right) / 2
	tol := math.Max(1.5, r.bodySize*0.35)
	minX1, maxX1 := math.Inf(1), math.Inf(-1)
	allAtRight := true
	allRightHalf := len(lines) >= 2
	for _, l := range lines {
		if l.X0 <= left+r.bodySize*2 {
			return false
		}
		if math.Abs(l.X1-right) > tol {
			allAtRight = false
		}
		if l.X0 <= mid || l.X1 < mid+(right-left)*0.25 {
			allRightHalf = false
		}
		if l.X1 < minX1 {
			minX1 = l.X1
		}
		if l.X1 > maxX1 {
			maxX1 = l.X1
		}
	}
	if !allAtRight && !(allRightHalf && maxX1-minX1 <= tol) {
		return false
	}
	k := lineKey(lines[0])
	for _, q := range r.doc.Pages[p.Number:] {
		if r.excluded[q.Number] != "" {
			continue
		}
		for _, ql := range r.contentLines(q) {
			if lineKey(ql) == k {
				return false
			}
		}
	}
	return true
}

// authorsBreaks reports whether the lines of a quotation break where its
// author broke them, as verse does: every line but the last stops well short
// of the measure without a hyphen, and the line after it opens with a
// capital. Prose runs on to the measure, or to its own narrower one, and
// goes on in lower case.
func (r *reader) authorsBreaks(p *pdfPage, lines []*pdfLine) bool {
	if len(lines) < 2 {
		return false
	}
	_, right := r.measure(p)
	for i, l := range lines[:len(lines)-1] {
		text := strings.TrimSpace(l.Text())
		if l.inkEnd() > right-r.bodySize*2 || hyphenated(text) {
			return false
		}
		next, _ := utf8.DecodeRuneInString(strings.TrimLeftFunc(lines[i+1].Text(), func(c rune) bool { return !unicode.IsLetter(c) }))
		if !unicode.IsUpper(next) {
			return false
		}
	}
	return true
}

// Figures.

func (r *reader) figure(p *pdfPage, img *pdfImage, lines []*pdfLine) {
	cut := r.interrupted
	if r.cur != nil && r.cur.kind == KindParagraph {
		cut = r.cur
	}
	r.close()
	b := Block{Kind: KindFigure, Page: p.Number, Image: &Image{
		MediaType: img.MediaType, Data: img.Data,
		Width: img.X1 - img.X0, Height: img.Y1 - img.Y0,
	}}
	if cap := r.captionLines(p, img, lines); len(cap) > 0 {
		for _, l := range cap {
			r.captions[l] = true
		}
		b.Caption = r.runsOf(cap)
	}
	r.emit(b)
	r.interrupted = cut
}

// mendAcrossFigure repairs a word broken by a hyphen right before an inline
// figure: the remainder of the word is pulled off the first line after the
// figure and joined onto the paragraph that stood before it. It returns the
// trimmed continuation line, or nil if the whole line was consumed.
func (r *reader) mendAcrossFigure(cut *builder, l *pdfLine) *pdfLine {
	if len(cut.lines) == 0 {
		return l
	}
	lastText := strings.TrimRight(cut.lines[len(cut.lines)-1].Text(), " ")
	if !hyphenated(lastText) {
		return l
	}
	idx := len(r.blocks) - 1
	for idx >= 0 && r.blocks[idx].Kind == KindFigure {
		idx--
	}
	if idx < 0 || r.blocks[idx].Kind != KindParagraph || len(r.blocks[idx].Runs) == 0 {
		return l
	}
	lastRune, lastSize := utf8.DecodeLastRuneInString(lastText)
	trimmedLast := lastText[:len(lastText)-lastSize]
	before, _ := utf8.DecodeLastRuneInString(trimmedLast)
	nextText := strings.TrimLeftFunc(l.Text(), unicode.IsSpace)
	first, _ := utf8.DecodeRuneInString(nextText)
	if !unicode.IsLetter(before) || !(unicode.IsLower(first) || (unicode.IsUpper(first) && unicode.IsUpper(before))) {
		return l
	}
	var frag []Run
	var fragText strings.Builder
	var restSpans []*pdfSpan
	inToken := false
	doneToken := false
	page := 0
	if l.page != nil {
		page = l.page.Number
	}
	for _, s := range l.Spans {
		if doneToken {
			restSpans = append(restSpans, s)
			continue
		}
		t := s.Text
		if !inToken {
			t = strings.TrimLeftFunc(t, unicode.IsSpace)
			if t == "" {
				continue
			}
			inToken = true
		}
		if sp := strings.IndexFunc(t, unicode.IsSpace); sp >= 0 {
			head := strings.ReplaceAll(t[:sp], "\u00ad", "")
			if head != "" {
				frag = append(frag, Run{Text: head, Italic: s.Italic, Bold: s.Bold, SmallCaps: s.SmallCaps, Super: s.Super, page: page})
				fragText.WriteString(head)
			}
			tail := strings.TrimLeftFunc(t[sp:], unicode.IsSpace)
			if tail != "" {
				clone := *s
				clone.Text = tail
				restSpans = append(restSpans, &clone)
			}
			doneToken = true
		} else {
			head := strings.ReplaceAll(t, "\u00ad", "")
			if head != "" {
				frag = append(frag, Run{Text: head, Italic: s.Italic, Bold: s.Bold, SmallCaps: s.SmallCaps, Super: s.Super, page: page})
				fragText.WriteString(head)
			}
		}
	}
	if len(frag) == 0 {
		return l
	}
	prev := &r.blocks[idx]
	prevLast := &prev.Runs[len(prev.Runs)-1]
	if lastRune != '\u00ad' {
		leftWord := lastWord(trimmedLast)
		rightWord := firstWord(fragText.String())
		if !r.keepHyphen(leftWord, rightWord) {
			if pr, ps := utf8.DecodeLastRuneInString(prevLast.Text); isHyphenRune(pr) {
				prevLast.Text = prevLast.Text[:len(prevLast.Text)-ps]
			}
		}
	}
	prev.Runs = mergeRuns(append(prev.Runs, frag...))
	if len(restSpans) == 0 {
		return nil
	}
	clone := *l
	clone.Spans = restSpans
	return &clone
}

// resumes reports whether a line of running text after a picture goes on
// with the paragraph the picture stood in: the paragraph's last line did not
// end it, and the line opens no paragraph of its own.
func (r *reader) resumes(p *pdfPage, l *pdfLine) bool {
	cut := r.interrupted
	last := cut.lines[len(cut.lines)-1]
	if r.raggedFlush(cut.lastPage) {
		_, right := r.measure(cut.lastPage)
		return !r.wrapEnds(last, right, l)
	}
	left, _ := r.measure(p)
	if off := l.X0 - left; r.indented && off > r.bodySize*0.4 && off < r.bodySize*4 {
		return false
	}
	edge, _ := r.textEdge(cut.lastPage)
	return hyphenated(last.Text()) || last.inkEnd() >= edge-r.bodySize*1.2
}

// captionLines are the lines set directly under a picture, in a style other
// than the running text's or centred under it. A line of running text that
// fills the measure is centred under a centred picture too, and is the text
// going on.
func (r *reader) captionLines(p *pdfPage, img *pdfImage, lines []*pdfLine) []*pdfLine {
	left, right := r.measure(p)
	var out []*pdfLine
	y := img.Y1
	for _, l := range lines {
		if l.Top < img.Y1-1 {
			continue
		}
		if l.Top-y > r.pitch*1.6 || len(out) >= 4 {
			break
		}
		imgMid := (img.X0 + img.X1) / 2
		centred := math.Abs((l.X0+l.X1)/2-imgMid) < r.bodySize
		full := l.X1-l.X0 >= (right-left)*0.9
		if (!centred || full) && r.isBodyLine(l) && !l.mainSpan().Italic {
			break
		}
		out = append(out, l)
		y = l.Bottom
	}
	return out
}

// isCaption reports whether a line was already taken as a picture's caption.
func (r *reader) isCaption(l *pdfLine) bool {
	return r.captions[l]
}

// Finishing.

// markSignatures reads a short line set to the right at the end of a piece as
// its signature, and one under a quotation as its source. A line set to the
// right in the middle of running text stays a paragraph.
func (r *reader) markSignatures() {
	for i := range r.blocks {
		b := &r.blocks[i]
		if b.Kind != KindSignature || b.Role == RoleEpigraph {
			continue
		}
		atEnd := i+1 == len(r.blocks) || r.blocks[i+1].Kind == KindHeading || r.blocks[i+1].Kind == KindTranslation
		afterQuote := i > 0 && (r.blocks[i-1].Kind == KindQuote || r.blocks[i-1].Kind == KindLines)
		if !atEnd && !afterQuote {
			b.Kind = KindParagraph
		}
	}
}

// foldSubtitles reads centred lines set directly under a heading, before
// any running text, as the heading's subtitle. When a source line set to the
// right follows them, they are the chapter's epigraph instead.
func (r *reader) foldSubtitles() {
	for i := 0; i+1 < len(r.blocks); i++ {
		if r.blocks[i].Kind != KindHeading && r.blocks[i].Kind != KindSubtitle {
			continue
		}
		next := &r.blocks[i+1]
		// Two titles in one style set together and centred on one page,
		// with nothing between them, are one title and the line under it: a
		// part's name and its translation, or a title and a subtitle set
		// alike. Headings stacked at the edge are a section's and its first
		// subsection's.
		if r.blocks[i].Kind == KindHeading && next.Kind == KindHeading && next.Level == r.blocks[i].Level &&
			next.Page == r.blocks[i].Page && r.blocks[i].Centered && next.Centered {
			if next.style == r.blocks[i].style {
				next.Kind = KindSubtitle
				continue
			}
			if r.blocks[i].Level == 1 && next.style.size < r.blocks[i].style.size {
				next.Level = 2
				continue
			}
		}
		if next.Kind != KindLines || !next.Centered {
			continue
		}
		if i+2 < len(r.blocks) && r.blocks[i+2].Kind == KindSignature {
			next.Kind, next.Role = KindQuote, RoleEpigraph
			next.Runs, next.Lines = joinLinesRuns(next.Lines), nil
			r.blocks[i+2].Role = RoleEpigraph
			continue
		}
		next.Kind, next.Runs, next.Lines, next.Centered = KindSubtitle, joinLinesRuns(next.Lines), nil, false
	}
	// A subtitle that breaks off inside its sentence goes on in the one
	// under it: a title over three lines.
	out := r.blocks[:0]
	for _, b := range r.blocks {
		if n := len(out); n > 0 && b.Kind == KindSubtitle && out[n-1].Kind == KindSubtitle &&
			out[n-1].Page == b.Page && !endsSentence(out[n-1].Runs) {
			out[n-1].Runs = joinLinesRuns([][]Run{out[n-1].Runs, b.Runs})
			continue
		}
		out = append(out, b)
	}
	r.blocks = out
}

func joinLinesRuns(lines [][]Run) []Run {
	var runs []Run
	for j, line := range lines {
		if j > 0 {
			runs = append(runs, Run{Text: " "})
		}
		runs = append(runs, line...)
	}
	return mergeRuns(runs)
}

func endsSentence(runs []Run) bool {
	return textEndsSentence(runsText(runs))
}

func textEndsSentence(t string) bool {
	t = strings.TrimSpace(t)
	t = strings.TrimRight(t, "”’\"»)")
	return strings.HasSuffix(t, ".") || strings.HasSuffix(t, "!") || strings.HasSuffix(t, "?") || strings.HasSuffix(t, "…")
}

func runsText(runs []Run) string {
	var b strings.Builder
	for _, r := range runs {
		b.WriteString(r.Text)
	}
	return b.String()
}

func mergeRuns(runs []Run) []Run {
	var out []Run
	for _, r := range runs {
		if n := len(out); n > 0 && out[n-1].Italic == r.Italic && out[n-1].Bold == r.Bold && out[n-1].SmallCaps == r.SmallCaps && !out[n-1].Super && !r.Super && out[n-1].Note == 0 && r.Note == 0 {
			out[n-1].Text += r.Text
			continue
		}
		out = append(out, r)
	}
	for i := range out {
		out[i].Text = collapseSpaces(out[i].Text)
	}
	return out
}

// Text returns a block's plain text, for reports and tests.
func (b Block) Text() string {
	if len(b.Children) > 0 {
		parts := []string{runsText(b.Runs)}
		for _, c := range b.Children {
			parts = append(parts, c.Text())
		}
		return strings.Join(parts, " / ")
	}
	if len(b.Lines) > 0 {
		var parts []string
		for _, l := range b.Lines {
			parts = append(parts, runsText(l))
		}
		return strings.Join(parts, " / ")
	}
	return runsText(b.Runs)
}

// String names a kind, for reports and tests.
func (k Kind) String() string {
	switch k {
	case KindParagraph:
		return "p"
	case KindHeading:
		return "h"
	case KindSubtitle:
		return "subtitle"
	case KindQuote:
		return "quote"
	case KindLines:
		return "lines"
	case KindSignature:
		return "signature"
	case KindListItem:
		return "li"
	case KindFigure:
		return "figure"
	case KindBreak:
		return "break"
	case KindTable:
		return "table"
	case KindVerse:
		return "verse"
	case KindTranslation:
		return "translation"
	case KindPrintLine:
		return "print"
	}
	return "kind" + strconv.Itoa(int(k))
}
