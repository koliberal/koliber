package pdfread

import (
	"cmp"
	"math"
)

// Kept print pages.
//
// A publisher may keep the print edition's title pages and copyright page.
// They are still taken out of the text while it is read, so their large type
// is never taken for a heading, and are read back afterwards as lines set the
// way the page sets them: each line's alignment, its type size, and the empty
// lines above it. A title page's sizes are measured against the text's, a
// copyright page's against its own text, which an ebook sets small as a
// printed one is. Lines set close together are one line of the page, joined
// as running text, since a screen breaks them again where it needs to.

// readPrintPages reads kept print pages, each a run of print lines.
func (r *reader) readPrintPages(pages []*pdfPage) {
	for _, p := range pages {
		r.close()
		r.printPage(p)
	}
}

func (r *reader) printPage(p *pdfPage) {
	lines := r.contentLines(p)
	text := r.bodySize
	if r.excluded[p.Number] == ExcludedCopyright || text == 0 {
		text = printTextSize(lines)
	}
	// The height of an empty line of the text the lines are measured
	// against.
	empty := text * 1.2
	var group []*pdfLine
	var groupGap int
	var groupAlign string
	items := r.items(p, lines)
	if len(items) == 0 {
		return
	}
	// The first line's empty lines are counted from where the text block
	// begins, when the book shows where that is.
	bottom := r.textTop[p.Number%2]
	if bottom == 0 || bottom > items[0].top {
		bottom = items[0].top
	}
	flush := func() {
		if len(group) == 0 {
			return
		}
		align := groupAlign
		if align == "" {
			align = "left"
		}
		// Lines run on as text where one fills the measure, as wrapped
		// lines do; a short line ends where the page ends it.
		var rows [][]Run
		start := 0
		for i := 1; i <= len(group); i++ {
			if i < len(group) && r.fillsMeasure(p, group[i-1]) {
				continue
			}
			rows = append(rows, r.runsOf(group[start:i]))
			start = i
		}
		r.emit(Block{
			Kind:  KindPrintLine,
			Lines: rows,
			Page:  p.Number,
			Align: align,
			Scale: lineKey(group[0]).size / text,
			Gap:   groupGap,
		})
		group, groupAlign = nil, ""
	}
	gapAbove := func(top float64) int {
		return int(math.Round((top - bottom) / empty))
	}
	for _, it := range items {
		if it.image != nil {
			flush()
			img := it.image
			r.emit(Block{
				Kind: KindPrintLine,
				Page: p.Number,
				Image: &Image{
					MediaType: img.MediaType, Data: img.Data,
					Width: img.X1 - img.X0, Height: img.Y1 - img.Y0,
				},
				Align: cmp.Or(r.printAlign(p, img.X0, img.X1), "center"),
				Gap:   max(gapAbove(img.Y0), 0),
			})
			bottom = img.Y1
			continue
		}
		l := it.line
		align := r.printAlign(p, l.X0, l.X1)
		// A line joins the one above when it is set close under it, in the
		// same size and on the same alignment. A line that fills the measure
		// is set on whichever its block is.
		if n := len(group); n > 0 {
			prev := group[n-1]
			near := l.Top-prev.Bottom < 0.7*math.Max(lineKey(prev).size, lineKey(l).size)
			same := math.Abs(math.Log(lineKey(l).size/lineKey(prev).size)) < 0.1 &&
				(align == "" || groupAlign == "" || align == groupAlign)
			if near && same {
				group = append(group, l)
				groupAlign = cmp.Or(groupAlign, align)
				bottom = l.Bottom
				continue
			}
		}
		flush()
		group, groupGap, groupAlign = []*pdfLine{l}, max(gapAbove(l.Top), 0), align
		bottom = l.Bottom
	}
	flush()
}

// fillsMeasure reports whether a line fills the measure, as a line of
// wrapped text does.
func (r *reader) fillsMeasure(p *pdfPage, l *pdfLine) bool {
	left, right := r.measure(p)
	return l.X1-l.X0 >= (right-left)*0.9
}

// printAlign is how a line or a picture of a kept page is set against the
// measure: left, center or right, or "" when it fills the measure and could
// be set either way.
func (r *reader) printAlign(p *pdfPage, x0, x1 float64) string {
	left, right := r.measure(p)
	switch {
	case x1-x0 >= (right-left)*0.9:
		return ""
	case x0 > left+r.bodySize && x1 < right-r.bodySize && math.Abs((x0+x1)/2-(left+right)/2) < r.bodySize*0.6:
		return "center"
	case math.Abs(x1-right) < math.Max(1.5, r.bodySize*0.35) && x0 > left+(right-left)*0.4:
		return "right"
	}
	return "left"
}

// printTextSize is the size most of a page's text is set in.
func printTextSize(lines []*pdfLine) float64 {
	by := map[float64]int{}
	for _, l := range lines {
		for _, s := range l.Spans {
			by[math.Round(s.Size*2)/2] += len([]rune(s.Text))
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
