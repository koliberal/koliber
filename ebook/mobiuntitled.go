package ebook

import (
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Chapters without titles.
//
// Some books give their chapters none: a monologue told in sections, each
// opening on a new page, is set that way. The file names no divisions in its
// table of contents, marks no headings and sets no line as a title, and there
// is nothing for a publisher to mark, since the book has none. It is divided
// where it begins its text anew on a page:
//
//   - A page is one the book's maker cut: a page break, or the empty lines a
//     layout program leaves above text it sets low on a new page, where the
//     export lost the break before them.
//   - Where a book sets the opening of its sections low on the page, only a
//     page that opens so begins one, and a page break inside a section does
//     not. A page whose text runs on from the page before, mid-sentence,
//     never does.
//   - A page of running text opens a chapter. A page of a few short lines, a
//     sentence set apart, opens the chapter after it on a page of its own,
//     and the text begins on the next. Such pages in a row are one page, their
//     lines one after another; with no chapter after them, they stand as one
//     of their own.
//   - Before the text begins, a page is one of the book's opening pages, with
//     no name.
//   - A page that opens with a line placed as a title (markPageTitles) opens
//     a division under that title, as it would in any book.
//
// The lines of a short page keep how they are set, as a kept print page's do
// (printpages.go). A chapter with no title is listed in the contents by its
// first sentence (divisionNavText).

// sinkLines is the fewest empty lines that set text low on a new page. A
// scene break takes one or two, the space under a title three at most.
const sinkLines = 4

// Bounds for a page of a few short lines.
const (
	shortPageLines = 8
	shortLineChars = 160
)

// untitledPage is a page of a book whose chapters have no titles.
type untitledPage struct {
	// start is where the page begins: its first line, or the first of the
	// empty lines above it.
	start *html.Node
	// lines are the page's lines that show something, and gaps the empty
	// lines above each.
	lines []*html.Node
	gaps  []int
	// sunk is set when the page's text begins low, under sinkLines empty
	// lines or more, and front when the page stands before the text begins.
	sunk, front bool
}

// short reports whether a page is a few short lines and nothing longer.
func (p *untitledPage) short() bool {
	if len(p.lines) == 0 || len(p.lines) > shortPageLines {
		return false
	}
	for _, l := range p.lines {
		if utf8.RuneCountInString(spacedText(l)) > shortLineChars {
			return false
		}
	}
	return true
}

// runsOn reports whether a page's text goes on from the page before: it
// begins mid-sentence, with a small letter.
func (p *untitledPage) runsOn() bool {
	for _, r := range spacedText(p.lines[0]) {
		if unicode.IsLetter(r) {
			return unicode.IsLower(r)
		}
		if unicode.IsDigit(r) {
			return false
		}
	}
	return false
}

// lineBlocks are the blocks read whole as one line of a page.
var lineBlocks = map[atom.Atom]bool{
	atom.Table: true, atom.Ul: true, atom.Ol: true, atom.Dl: true,
	atom.Blockquote: true, atom.Figure: true, atom.Pre: true,
}

// untitledPages cuts the text into the pages its maker cut. The print pages
// already left out or set aside are not among them.
func (t *mobiText) untitledPages() []*untitledPage {
	var pages []*untitledPage
	var cur *untitledPage
	var empties []*html.Node
	front := t.textStart != nil
	line := func(n *html.Node) {
		start := n
		if len(empties) > 0 {
			start = empties[0]
		}
		if cur == nil || len(empties) >= sinkLines {
			cur = &untitledPage{start: start, sunk: len(empties) >= sinkLines, front: front}
			pages = append(pages, cur)
		}
		cur.lines = append(cur.lines, n)
		cur.gaps = append(cur.gaps, len(empties))
		empties = nil
	}
	var visit func(n *html.Node)
	visit = func(n *html.Node) {
		switch {
		case n.Type != html.ElementNode || isPageBreak(n):
		case lineBlocks[n.DataAtom] || !holdsBlocks(n):
			if hasContent(n) {
				line(n)
			} else if isBlock(n) {
				empties = append(empties, n)
			}
		default:
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				visit(c)
			}
		}
	}
	for _, body := range t.bodies {
		cur, empties = nil, nil
		for top := body.FirstChild; top != nil; top = top.NextSibling {
			if top == t.textStart {
				front = false
			}
			if isPageBreak(top) || t.printPages[top] != nil {
				cur, empties = nil, nil
				continue
			}
			visit(top)
		}
	}
	return pages
}

// hasChapters reports whether the book names its divisions anywhere: in its
// table of contents, its headings or its layout. A division only its
// semantics give, a dedication, names none.
func (t *mobiText) hasChapters() bool {
	for _, d := range t.divisions {
		if d.kind == "" {
			return true
		}
	}
	return len(t.headings) > 0
}

// divideUntitled divides a book whose chapters have no titles, and reports
// whether it did. It changes nothing unless the book begins its running text
// anew without a title twice at least: a book read as one chapter has not
// been understood, and one line placed as a title is not a book's chapters.
func (t *mobiText) divideUntitled() bool {
	if t.hasChapters() {
		return false
	}
	pages := t.untitledPages()
	sunk := false
	for _, p := range pages {
		if !p.front && !p.short() && p.sunk {
			sunk = true
		}
	}

	type opening struct {
		at  *html.Node
		div *mobiDivision
		// set are the short pages whose lines keep their setting, and text
		// where the chapter's text begins after them.
		set  []*untitledPage
		text *html.Node
	}
	var plan []opening
	var held []*untitledPage
	chapters, began := 0, false
	// Short pages with no chapter after them stand as one of their own:
	// after the text, the author's thanks when they open with them.
	release := func() {
		if len(held) > 0 {
			div := &mobiDivision{untitled: true}
			if began && thanksLine(spacedText(held[0].lines[0])) {
				div.kind, div.topLevel = "acknowledgments", true
			}
			plan = append(plan, opening{at: held[0].start, div: div, set: held})
			held = nil
		}
	}
	for _, p := range pages {
		switch {
		case p.front:
			kind := t.frontPageKind(p)
			if kind == "" {
				kind = "opening"
			}
			o := opening{at: p.start, div: &mobiDivision{kind: kind, topLevel: true, untitled: true}}
			if p.short() {
				o.set = []*untitledPage{p}
			}
			plan = append(plan, o)
		case t.pageTitles[p.lines[0]]:
			release()
			plan = append(plan, opening{at: p.lines[0], div: &mobiDivision{visible: true}})
			began = true
		case p.short():
			held = append(held, p)
		case began && len(held) == 0 && (p.runsOn() || (sunk && !p.sunk)):
			// A page break inside a chapter.
		case len(held) > 0:
			plan = append(plan, opening{at: held[0].start, div: &mobiDivision{untitled: true}, set: held, text: p.start})
			chapters++
			held, began = nil, true
		default:
			plan = append(plan, opening{at: p.start, div: &mobiDivision{untitled: true}})
			chapters++
			began = true
		}
	}
	release()
	if chapters < 2 {
		return false
	}

	for _, o := range plan {
		t.markDivision(o.at, o.div)
		switch {
		case o.div.visible:
			t.report.titlesFromLayout = append(t.report.titlesFromLayout, firstN(spacedText(o.at), 80))
		case o.div.kind == "":
			if first := firstTextBlockFrom(o.at); first != nil {
				t.report.untitled = append(t.report.untitled, firstN(spacedText(first), 80))
			}
		}
		t.keepLineSettings(o.set)
		if o.text != nil {
			t.textAfter[o.text] = true
		}
	}
	return true
}

// keepLineSettings sets the lines of short pages as they are set: their
// alignment, their type size against the text's, and the empty lines above
// them. Pages in a row are one page, the next page's lines following the
// page before's.
func (t *mobiText) keepLineSettings(pages []*untitledPage) {
	if len(pages) == 0 {
		return
	}
	if t.lineTextSize == 0 {
		_, t.lineTextSize = t.paragraphs()
	}
	for i, p := range pages {
		for j, l := range p.lines {
			// A table or a list on the page is placed as it is.
			if lineBlocks[l.DataAtom] {
				continue
			}
			gap := p.gaps[j]
			if i > 0 && j == 0 {
				gap = 0
			}
			s := printSetting{align: t.alignment(l), gap: gap}
			if size, k := t.typeSize(l); k > 0 && t.lineTextSize > 0 {
				s.scale = size / t.lineTextSize
			}
			t.shortLines[l] = s
		}
	}
}
