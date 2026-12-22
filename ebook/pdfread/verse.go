package pdfread

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Verse.
//
// Prose breaks its lines where the measure runs out; verse breaks them where
// the poet did, usually long before the measure is full. That is the whole
// test. Within a block of type, a line followed, with no paragraph space and
// no paragraph indent, by another line whose first word would have fitted on
// it is a break no typesetter would make in prose. A page whose line breaks
// are mostly of that kind is verse, and its lines are kept as they are.
//
// A space between blocks is a stanza break. A word or two set flush right
// under a long line is the end of that line, turned over because the measure
// ran out, and goes back on it.

// isVersePage reports whether a page sets its running text as verse. Only
// lines at the text's size count, on lines of their own, and each line with
// the next in one face: a table's cells or a document set small are not the
// book's text, and they stop short for reasons of their own. A play in verse
// may be set in a face of its own.
func (r *reader) isVersePage(p *pdfPage, lines []*pdfLine, tables map[*pdfLine]*tableRun) bool {
	left, right := r.measure(p)
	if right <= left {
		return false
	}
	// A page with no line at the left edge is set in as a whole, a poem
	// set at the indent, and its lines at the indent open nothing.
	setIn := r.indent > 0
	for _, l := range lines {
		if r.isTextLine(l) && l.X0 < left+r.indent-1.2 {
			setIn = false
			break
		}
	}
	// A page whose lines are mostly centred with varying left edges is a
	// centred display page (such as an "also by the author" list), not verse.
	textLines, centredLines := 0, 0
	minX0, maxX0 := math.Inf(1), math.Inf(-1)
	for i, l := range lines {
		if r.headingCandidate(p, l) || r.positionalTitle(p, lines, i) || !r.isTextLine(l) || tables[l] != nil {
			continue
		}
		textLines++
		if r.centred(p, l) {
			centredLines++
		}
		if l.X0 < minX0 {
			minX0 = l.X0
		}
		if l.X0 > maxX0 {
			maxX0 = l.X0
		}
	}
	if textLines >= 3 && centredLines*2 >= textLines && maxX0-minX0 > r.bodySize {
		return false
	}
	letterItems := letterListLines(lines)
	maxGap := r.pitch * 1.3
	if r.paraGap > r.pitch+0.5 && r.paraGap-0.5 < maxGap {
		maxGap = r.paraGap - 0.5
	}
	pairs, early := 0, 0
	ends := map[float64]int{}
	for i := 0; i+1 < len(lines); i++ {
		a, b := lines[i], lines[i+1]
		if r.headingCandidate(p, a) || r.positionalTitle(p, lines, i) || !r.isTextLine(a) || !r.isTextLine(b) ||
			lineKey(a).family != lineKey(b).family {
			continue
		}
		if tables[a] != nil || tables[b] != nil {
			continue
		}
		if letterItems[b] {
			continue
		}
		if gap := b.Baseline - a.Baseline; gap < r.lineSize(a)*0.5 || gap > maxGap {
			continue
		}
		// A line at the paragraph indent opens a paragraph. Lines of
		// dialogue stand there one under another, and so do the lines of a
		// letter's address, each a paragraph or a line of its own; a play
		// in verse set in as far breaks its lines inside sentences too, and
		// only a line that goes on with a sentence, in lowercase, tells,
		// or a page set in as a whole that is not dialogue.
		if r.indent > 0 && math.Abs(b.X0-(left+r.indent)) < 1.2 &&
			(a.X0 < b.X0-1.2 || !(startsLowercase(b.Text()) || setIn && !opensSpeech(b.Text()))) {
			continue
		}
		// In a justified prose book with flush-left paragraphs, speech lines
		// opening after a completed sentence are dialogue, not verse.
		if r.indent == 0 && r.justified && !setIn && opensSpeech(b.Text()) && textEndsSentence(a.Text()) {
			continue
		}
		pairs++
		ends[math.Round(a.inkEnd())]++
		if r.wrapEnds(a, right, b) || b.X0 > a.X0+r.bodySize*3 {
			early++
		}
	}
	// Lines that mostly end at one edge are prose justified to a measure
	// of its own, a passage set in from both margins; verse ends its lines
	// wherever they end.
	edge := modeOf(ends)
	aligned := 0
	for x, n := range ends {
		if math.Abs(x-edge) <= 1 {
			aligned += n
		}
	}
	justified := aligned >= 3 && aligned*2 >= pairs
	// A page with no lowercase letter is display type, a list of names.
	capitals := !strings.ContainsFunc(pageText(lines), unicode.IsLower)
	return pairs >= 2 && early*10 >= pairs*6 && !justified && !capitals
}

// quotedVerse finds the verse a page of prose quotes: a run of lines set in
// from the left margin, all at one place, with space above and below it,
// whose lines end short where the next line's first word would have fitted,
// never reach the right edge, and go on in lowercase often enough to be
// sentences broken into lines. Lines of prose at the indent are the first
// lines of paragraphs, and they run to the edge, or sit one under another
// without space around them, as dialogue does.
func (r *reader) quotedVerse(p *pdfPage, lines []*pdfLine, tables map[*pdfLine]*tableRun) map[*pdfLine]bool {
	left, right := r.measure(p)
	out := map[*pdfLine]bool{}
	for i := 0; i < len(lines); {
		x := lines[i].X0
		if x < left+1.2 || !r.isTextLine(lines[i]) || tables[lines[i]] != nil || lines[i].inkEnd() >= right-r.bodySize*1.5 {
			i++
			continue
		}
		j := i + 1
		// A line that reaches the edge is prose, a paragraph opening at
		// the indent, and the run ends before it.
		for j < len(lines) && math.Abs(lines[j].X0-x) < 1.2 && r.isTextLine(lines[j]) && tables[lines[j]] == nil &&
			lines[j].Baseline-lines[j-1].Baseline < r.pitch*2.5 && lines[j].inkEnd() < right-r.bodySize*1.5 {
			j++
		}
		run := lines[i:j]
		if r.versePassage(p, lines, i, j, right) {
			for _, l := range run {
				out[l] = true
			}
		}
		i = j
	}
	return out
}

// versePassage decides a run of lines quotedVerse found, lines[i:j].
func (r *reader) versePassage(p *pdfPage, lines []*pdfLine, i, j int, right float64) bool {
	run := lines[i:j]
	if len(run) < 4 {
		return false
	}
	// Verse quoted in the text is set in the text's face; a passage in a
	// face of its own, a message on a phone's screen, is that passage.
	for _, l := range run {
		if !sameFamily(lineKey(l).family, r.body.family) {
			return false
		}
	}
	// Space above, or the verse goes on from the page before; space below,
	// or the page ends.
	above := i == 0 || run[0].Baseline-lines[i-1].Baseline >= r.pitch*1.5
	below := j == len(lines) || lines[j].Baseline-run[len(run)-1].Baseline >= r.pitch*1.5
	if !above || !below {
		return false
	}
	// Verse runs its sentences on from line to line, so some of its lines
	// go on in lowercase; one-sentence paragraphs and an address's lines
	// each open with a capital.
	pairs, early, lower := 0, 0, 0
	for k := 0; k+1 < len(run); k++ {
		a, b := run[k], run[k+1]
		if a.inkEnd() >= right-r.bodySize*1.5 {
			return false
		}
		if b.Baseline-a.Baseline > r.pitch*1.3 {
			continue // between stanzas
		}
		pairs++
		if r.wrapEnds(a, right, b) {
			early++
		}
		if startsLowercase(b.Text()) {
			lower++
		}
	}
	return pairs >= 3 && early*3 >= pairs*2 && lower*3 >= pairs
}

// opensSpeech reports whether a line opens a line of dialogue with a dash.
func opensSpeech(text string) bool {
	t := strings.TrimSpace(text)
	return strings.HasPrefix(t, "—") || strings.HasPrefix(t, "–") || strings.HasPrefix(t, "-")
}

// verseLine places one line of verse.
func (r *reader) verseLine(p *pdfPage, l *pdfLine) {
	if r.cur != nil && r.cur.kind == KindVerse {
		last := r.cur.lines[len(r.cur.lines)-1]
		if r.cur.lastPage == p && l.Baseline-last.Baseline < math.Max(r.pitch, r.lineSize(l)*1.15)*1.45 {
			r.cur.lines = append(r.cur.lines, l)
			return
		}
		if r.cur.lastPage != p && r.stanzaRunsOn(last) {
			r.cur.lines = append(r.cur.lines, l)
			r.cur.lastPage = p
			return
		}
	}
	r.close()
	r.cur = &builder{kind: KindVerse, key: lineKey(l), page: p.Number, lastPage: p, lines: []*pdfLine{l}}
}

// stanzaRunsOn reports whether a stanza goes on over the page: its last line
// sits at the foot of a full page and does not end a sentence. A page that
// ends early, or a line that closes a sentence, closes the stanza.
func (r *reader) stanzaRunsOn(last *pdfLine) bool {
	page := r.cur.lastPage
	if last.Baseline < r.textFoot(page.Number%2)-r.pitch*1.5 {
		return false
	}
	t := strings.TrimRight(strings.TrimSpace(last.Text()), "”’\"»)")
	return !strings.HasSuffix(t, ".") && !strings.HasSuffix(t, "!") && !strings.HasSuffix(t, "?") && !strings.HasSuffix(t, "…")
}

// textFoot is the lowest baseline running text reaches on a page of a
// parity: where a full page ends.
func (r *reader) textFoot(par int) float64 {
	if r.foot[par] == 0 {
		for _, p := range r.doc.Pages {
			if p.Number%2 != par || r.excluded[p.Number] != "" {
				continue
			}
			for _, l := range r.contentLines(p) {
				if r.isTextLine(l) && l.Baseline > r.foot[par] {
					r.foot[par] = l.Baseline
				}
			}
		}
	}
	return r.foot[par]
}

// verseBlock turns a stanza's lines into a block: turned-over line ends go
// back on their lines, a word broken at the measure is mended, and a line set
// in from the margin keeps its indent as a level.
func (r *reader) verseBlock(b *builder) Block {
	block := Block{Kind: KindVerse, Page: b.page}
	var lines [][]*pdfLine
	for i, l := range b.lines {
		if i > 0 && r.turnedOver(b.lines[i-1], l) && len(lines) > 0 {
			lines[len(lines)-1] = append(lines[len(lines)-1], l)
			continue
		}
		lines = append(lines, []*pdfLine{l})
	}
	for _, group := range lines {
		first := group[0]
		left, _ := r.measureOf(first)
		indent := 0
		if off := first.X0 - left; off > r.bodySize*0.4 {
			indent = int(math.Round(off / (r.bodySize * 1.5)))
			if indent < 1 {
				indent = 1
			}
			if indent > 4 {
				indent = 4
			}
		}
		block.Lines = append(block.Lines, r.runsOf(group))
		block.Indents = append(block.Indents, indent)
	}
	return block
}

// turnedOver reports whether a line is the end of the line above it, set on a
// line of its own because the measure ran out: either a few words pushed to
// the right edge, or the rest of a word broken with a hyphen at the measure.
func (r *reader) turnedOver(prev, l *pdfLine) bool {
	left, right := r.measureOf(prev)
	width := right - left
	if prev.X1 < left+width*0.85 {
		return false
	}
	if l.X0 > left+width*0.3 && l.X1 >= right-r.bodySize {
		return true
	}
	t := strings.TrimSpace(prev.Text())
	next := strings.TrimLeftFunc(l.Text(), unicode.IsSpace)
	first, _ := utf8.DecodeRuneInString(next)
	return hyphenated(t) && unicode.IsLower(first)
}

// measureOf is the measure of the page a line sits on.
func (r *reader) measureOf(l *pdfLine) (float64, float64) {
	if l.page != nil {
		return r.measure(l.page)
	}
	return r.left[0], r.right[0]
}

// startsLowercase reports whether a line's first letter is a small letter.
func startsLowercase(text string) bool {
	for _, r := range text {
		if unicode.IsLetter(r) {
			return unicode.IsLower(r)
		}
		if !unicode.IsSpace(r) && !unicode.IsPunct(r) {
			return false
		}
	}
	return false
}

// numberRe matches the number a numbered line opens with.
var numberRe = regexp.MustCompile(`^\s*([0-9]{1,3})[.)]\s+`)

// letterItemRe matches a single-letter (or Albanian digraph) list marker such
// as "a. " or "b) ".
var letterItemRe = regexp.MustCompile(`^\s*(dh|gj|ll|nj|rr|sh|th|xh|zh|[\p{Ll}])[.)]\s+\S`)

// letterListLines finds lines opening items of a lettered list on a page (at
// least three distinct markers, including a, b, or c).
func letterListLines(lines []*pdfLine) map[*pdfLine]bool {
	seen := map[string]bool{}
	var matched []*pdfLine
	for _, l := range lines {
		m := letterItemRe.FindStringSubmatch(l.Text())
		if m == nil || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		matched = append(matched, l)
	}
	if len(matched) < 3 || (!seen["a"] && !seen["b"] && !seen["c"]) {
		return nil
	}
	out := make(map[*pdfLine]bool, len(matched))
	for _, l := range matched {
		out[l] = true
	}
	return out
}

// numberedItems reads a block of short lines as a numbered list when lines
// open with ascending item numbers, three at least, and any unnumbered line
// is the continuation of the item above it (either because the line above ran
// to the measure, ended in a dash, or the continuation hangs indented beneath
// it). Occasional skipped numbers (as in a publisher's backlist) are allowed
// when most transitions step by one. Nil otherwise.
func (r *reader) numberedItems(b *builder) []Block {
	var groups [][]*pdfLine
	var marks []string
	prevN := 0
	consecutive := 0
	for i, l := range b.lines {
		m := numberRe.FindStringSubmatch(l.Text())
		if m == nil {
			if i == 0 {
				return nil
			}
			prev := b.lines[i-1]
			left, right := r.measureOf(prev)
			filled := prev.X1 >= left+(right-left)*0.85
			hanging := l.X0 > prev.X0+r.bodySize
			t := strings.TrimSpace(prev.Text())
			afterDash := (strings.HasSuffix(t, "–") || strings.HasSuffix(t, "—") || strings.HasSuffix(t, "-")) && l.X0 >= prev.X0-1
			if !filled && !hanging && !afterDash {
				return nil
			}
			groups[len(groups)-1] = append(groups[len(groups)-1], l)
			continue
		}
		n, _ := strconv.Atoi(m[1])
		if len(groups) > 0 {
			if n <= prevN || n > prevN+5 {
				return nil
			}
			if n == prevN+1 {
				consecutive++
			}
		}
		prevN = n
		groups = append(groups, []*pdfLine{l})
		marks = append(marks, m[1])
	}
	if len(groups) < 3 || consecutive*2 < len(groups)-1 {
		return nil
	}
	items := make([]Block, 0, len(groups))
	for i, g := range groups {
		runs := r.runsOf(g)
		mark := marks[i]
		for len(runs) > 0 {
			t := strings.TrimLeftFunc(runs[0].Text, unicode.IsSpace)
			if mark != "" {
				t = strings.TrimPrefix(t, mark)
				mark = ""
				t = strings.TrimLeftFunc(strings.TrimLeft(t, ".)"), unicode.IsSpace)
			}
			if t != "" {
				runs[0].Text = t
				break
			}
			runs = runs[1:]
		}
		items = append(items, Block{Kind: KindListItem, Ordered: true, Marker: marks[i], Runs: runs, Page: b.page})
	}
	return items
}
