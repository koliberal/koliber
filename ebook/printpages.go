package ebook

import (
	"math"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// The print edition's own pages.
//
// A print PDF and a Kindle book carry their edition's title pages and its
// copyright page. They are left out by default, and the book makes its own
// from the details. A publisher who keeps them gets each as a page of its
// kind: the half title, the title page, the copyright page, or the colophon
// when it closes the book. A page made from the details is then not made for
// a kind the file already has.
//
// A kept page is a composition, so the lines keep how they are set: their
// alignment, their type size, and the empty lines above them. A title page's
// sizes are measured against the book's text. A copyright page's are
// measured against its own text, since the stylesheet already sets that page
// small, as a printed one is. The sizes are rounded to the steps of the CSS
// size keywords, xx-small to xxx-large, so the stylesheet says them once.

// The print pages kept on request, by the reason they are otherwise left
// out. The Kindle and the PDF reader name them alike.
const (
	printTitlePage     = "title"
	printCopyrightPage = "copyright"
)

// Kinds of a kept page.
const (
	keptHalfTitle = "halftitlepage"
	keptTitle     = "titlepage"
	keptImprint   = "imprint"
	keptColophon  = "colophon"
)

// printSetting is how a line of a kept page is set.
type printSetting struct {
	// align is left, center or right.
	align string
	// scale is its type size against the text it is measured against: 1
	// for the same.
	scale float64
	// gap counts the empty lines above it.
	gap int
}

// printSizes are the CSS size keywords and their scale.
var printSizes = []struct {
	name  string
	scale float64
}{
	{"xx-small", 3.0 / 5}, {"x-small", 3.0 / 4}, {"small", 8.0 / 9}, {"", 1},
	{"large", 6.0 / 5}, {"x-large", 3.0 / 2}, {"xx-large", 2}, {"xxx-large", 3},
}

// maxPrintGap is the most empty lines carried above a line.
const maxPrintGap = 4

// class is the line's setting as the stylesheet names it.
func (s printSetting) class() string {
	var out []string
	switch s.align {
	case "center", "right":
		out = append(out, "align-"+s.align)
	default:
		out = append(out, "align-left")
	}
	if s.scale > 0 {
		// The nearest step, measured as a ratio: 1.3 is nearer 1.2 than 1.5.
		best, dist := "", math.Inf(1)
		for _, sz := range printSizes {
			if d := math.Abs(math.Log(s.scale / sz.scale)); d < dist {
				best, dist = sz.name, d
			}
		}
		if best != "" {
			out = append(out, "size-"+best)
		}
	}
	if g := min(s.gap, maxPrintGap); g > 0 {
		out = append(out, "gap-"+strconv.Itoa(g))
	}
	return strings.Join(out, " ")
}

// printTextScale is the size most of a page's text is set in, from the size
// and length of each line.
func printTextScale(sizes []float64, chars []int) float64 {
	by := map[float64]int{}
	for i, s := range sizes {
		if s > 0 {
			by[math.Round(s*100)/100] += chars[i]
		}
	}
	best, most := 0.0, 0
	for s, n := range by {
		if n > most || (n == most && s < best) {
			best, most = s, n
		}
	}
	return best
}

// keptPage is what deciding a kept page's kind needs to know of it.
type keptPage struct {
	reason string
	// afterText is set when the page stands after the text has begun, and
	// titleOnly when it says nothing but the book's title.
	afterText, titleOnly bool
}

// keptKinds names the print pages kept, in reading order. A page that says
// nothing but the title is a half title. Of the other title pages, the last
// before the text is the title page and any before it, a series page say,
// are half titles too. A copyright page after the text has begun is the
// book's colophon.
func keptKinds(pages []keptPage) []string {
	lastTitle := -1
	for i, p := range pages {
		if p.reason == printTitlePage && !p.afterText && !p.titleOnly {
			lastTitle = i
		}
	}
	out := make([]string, len(pages))
	for i, p := range pages {
		switch {
		case p.reason == printTitlePage && (p.titleOnly || i < lastTitle):
			out[i] = keptHalfTitle
		case p.reason == printTitlePage:
			out[i] = keptTitle
		case p.afterText:
			out[i] = keptColophon
		default:
			out[i] = keptImprint
		}
	}
	return out
}

// titleOnly reports whether a page's text is the book's title and nothing
// else, by any of the names the book goes by.
func titleOnly(text string, titles []string) bool {
	key := matchKey(text)
	for _, t := range titles {
		if k := matchKey(t); k != "" && k == key {
			return true
		}
	}
	return false
}

// keepsPrintPage reports whether a page left out for this reason is kept
// when the publisher asks: the title pages and the copyright page. The cover
// and the contents never are.
func keepsPrintPage(reason string) bool {
	return reason == printTitlePage || reason == printCopyrightPage
}

// mobiPrintLine is a line of a kept Kindle page: a block that holds text or a
// picture and no other block.
type mobiPrintLine struct {
	n       *html.Node
	setting printSetting
}

// printLines reads a kept Kindle page as lines. An empty paragraph is the
// space a layout program leaves between lines, or above the first, counted
// above the next one.
func (t *mobiText) printLines(pg *mobiPrintPage) []mobiPrintLine {
	var lines []mobiPrintLine
	var sizes []float64
	var chars []int
	gap := 0
	var visit func(n *html.Node)
	visit = func(n *html.Node) {
		if n.Type != html.ElementNode || isPageBreak(n) {
			return
		}
		if holdsBlocks(n) {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				visit(c)
			}
			return
		}
		if !hasContent(n) {
			gap++
			return
		}
		size, k := t.typeSize(n)
		lines = append(lines, mobiPrintLine{n: n, setting: printSetting{align: t.alignment(n), gap: gap}})
		if k == 0 {
			size = 0
		}
		sizes, chars = append(sizes, size), append(chars, k)
		gap = 0
	}
	for _, n := range pg.nodes {
		visit(n)
	}
	text := t.textSize
	if pg.reason == printCopyrightPage || text == 0 {
		text = printTextScale(sizes, chars)
	}
	if text > 0 {
		for i := range lines {
			if sizes[i] > 0 {
				lines[i].setting.scale = sizes[i] / text
			}
		}
	}
	return lines
}

// holdsBlocks reports whether an element has a block among its children.
func holdsBlocks(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if isBlock(c) {
			return true
		}
	}
	return false
}
