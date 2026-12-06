package pdfread

import (
	"math"
	"sort"
	"strings"
)

// Tables.
//
// A table on a printed page is text set in columns, and the columns are the
// white space between them: a vertical band that no row puts ink in. That is
// what is looked for. A run of at least three consecutive lines, each holding
// a gap wider than any word space, whose ink leaves at least one band clear
// from top to bottom, is a table, and the clear bands are its column
// boundaries.
//
// Justified prose can hold a wide gap too, in a line of few long words, but
// its gaps fall in different places from line to line and never leave a
// band clear down three lines.

// tableRun is a table found on a page.
type tableRun struct {
	lines []*pdfLine
	// bounds are the column boundaries: the x positions where one column
	// ends and the next begins.
	bounds []float64
}

// findTables finds the tables on a page.
func (r *reader) findTables(p *pdfPage, lines []*pdfLine) map[*pdfLine]*tableRun {
	out := map[*pdfLine]*tableRun{}
	// A row's cells may come as lines of their own on one baseline, when
	// the gap between them is too wide to join them: a row all the same.
	row := map[*pdfLine]bool{}
	for i := 1; i < len(lines); i++ {
		if math.Abs(lines[i].Baseline-lines[i-1].Baseline) < 0.5 {
			row[lines[i]], row[lines[i-1]] = true, true
		}
	}
	wide := func(l *pdfLine) bool { return len(l.Gaps) > 0 || row[l] }
	for i := 0; i < len(lines); {
		if !wide(lines[i]) {
			i++
			continue
		}
		j := i + 1
		for j < len(lines) && lines[j].Baseline-lines[j-1].Baseline < r.pitch*2.2 &&
			(wide(lines[j]) || r.insideColumns(lines[i:j], lines[j])) {
			j++
		}
		run := lines[i:j]
		if len(run) >= 3 {
			if bounds := columnBounds(run, r.bodySize); len(bounds) > 0 {
				t := &tableRun{lines: run, bounds: bounds}
				for _, l := range run {
					out[l] = t
				}
			}
		}
		i = j
	}
	return out
}

// insideColumns reports whether a line without a wide gap of its own still
// belongs to the table above it: a row with one cell filled, or the second
// line of a cell. It must not run across the columns the rows above leave
// clear.
func (r *reader) insideColumns(rows []*pdfLine, l *pdfLine) bool {
	bounds := columnBounds(rows, r.bodySize)
	if len(bounds) == 0 {
		return false
	}
	for _, s := range l.Spans {
		for _, b := range bounds {
			if s.X0 < b-1 && s.X1 > b+1 && strings.TrimSpace(s.Text) != "" {
				return false
			}
		}
	}
	return true
}

// columnBounds finds the bands no line puts ink in, between the leftmost
// and rightmost ink, and returns the middle of each.
func columnBounds(lines []*pdfLine, size float64) []float64 {
	type iv struct{ a, b float64 }
	var ink []iv
	left, right := math.Inf(1), math.Inf(-1)
	for _, l := range lines {
		for _, w := range wordBoxes(l) {
			ink = append(ink, iv{w.a, w.b})
			left = math.Min(left, w.a)
			right = math.Max(right, w.b)
		}
	}
	sort.Slice(ink, func(i, j int) bool { return ink[i].a < ink[j].a })
	var bounds []float64
	end := left
	for _, s := range ink {
		if s.a-end >= size*0.8 && end > left {
			bounds = append(bounds, (end+s.a)/2)
		}
		if s.b > end {
			end = s.b
		}
	}
	return bounds
}

type box struct{ a, b float64 }

// wordBoxes approximates where a line's words sit. A span is cut at its
// spaces in proportion to the characters on either side, which is close
// enough to keep a word on the right side of a column gap.
func wordBoxes(l *pdfLine) []box {
	var out []box
	for _, s := range l.Spans {
		text := []rune(s.Text)
		if len(text) == 0 {
			continue
		}
		per := (s.X1 - s.X0) / float64(len(text))
		start := -1
		for i := 0; i <= len(text); i++ {
			space := i == len(text) || text[i] == ' '
			if !space && start < 0 {
				start = i
			}
			if space && start >= 0 {
				out = append(out, box{s.X0 + float64(start)*per, s.X0 + float64(i)*per})
				start = -1
			}
		}
	}
	return out
}

// tableBlock builds the table: one row per line, each word in the column
// whose band it falls in. A line whose first column is empty and that sits
// close under the line before is the second line of that row's cells.
func (r *reader) tableBlock(p *pdfPage, t *tableRun) Block {
	ncol := len(t.bounds) + 1
	colOf := func(x float64) int {
		c := 0
		for c < len(t.bounds) && x > t.bounds[c] {
			c++
		}
		return c
	}
	var rows [][][]Run
	var rowBold []bool
	var prev *pdfLine
	for _, l := range t.lines {
		cells := make([][]Run, ncol)
		bold := true
		for _, s := range l.Spans {
			if strings.TrimSpace(s.Text) == "" {
				continue
			}
			if !s.Bold {
				bold = false
			}
			// A span can hold words from more than one column when the
			// runs were joined; split it at its spaces.
			for _, w := range splitSpanWords(s) {
				c := colOf((w.a + w.b) / 2)
				cells[c] = appendWord(cells[c], Run{Text: w.text, Italic: s.Italic, Bold: s.Bold, Super: s.Super})
			}
		}
		continuation := prev != nil && len(cells[0]) == 0 && len(rows) > 0 &&
			l.Baseline-prev.Baseline < r.pitch*1.3
		if continuation {
			last := rows[len(rows)-1]
			for c := range cells {
				for _, w := range cells[c] {
					last[c] = appendWord(last[c], w)
				}
			}
		} else {
			rows = append(rows, cells)
			rowBold = append(rowBold, bold)
		}
		prev = l
	}
	r.rep.Tables++
	b := Block{Kind: KindTable, Cells: rows, Page: p.Number}
	if len(rowBold) > 1 && rowBold[0] && !rowBold[1] {
		b.HeaderRows = 1
	}
	return b
}

type word struct {
	text string
	a, b float64
}

func splitSpanWords(s *pdfSpan) []word {
	text := []rune(s.Text)
	if len(text) == 0 {
		return nil
	}
	per := (s.X1 - s.X0) / float64(len(text))
	var out []word
	start := -1
	for i := 0; i <= len(text); i++ {
		space := i == len(text) || text[i] == ' '
		if !space && start < 0 {
			start = i
		}
		if space && start >= 0 {
			out = append(out, word{text: string(text[start:i]), a: s.X0 + float64(start)*per, b: s.X0 + float64(i)*per})
			start = -1
		}
	}
	return out
}

func appendWord(runs []Run, w Run) []Run {
	if n := len(runs); n > 0 {
		last := &runs[n-1]
		if last.Italic == w.Italic && last.Bold == w.Bold && last.Super == w.Super {
			last.Text += " " + w.Text
			return runs
		}
		w.Text = " " + w.Text
	}
	return append(runs, w)
}
