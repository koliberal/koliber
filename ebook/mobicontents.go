package ebook

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/koliberal/koliber/ebook/mobiread"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// A contents page that leads nowhere.
//
// A book exported from a layout program can carry its printed contents page
// and no table of contents: the page is lines of text, and the links the
// program wrote on them point at nothing. The lines still say what the
// publisher wanted a reader to find, in the order and at the depth they set
// it: each one is the title of a division, word for word, and the lines set
// larger than the rest name the parts.
//
// So a book whose file gives no table of contents has its printed one read
// as one. The page is found by its heading ("Përmbajtja") and by what
// follows it: short lines, most of which stand again further on as a line of
// their own. Those lines further on are the titles, and the entries point at
// them. The page itself goes, as a contents page with working links does:
// the book makes its own from the same titles.

// contentsHeadings are the words a contents page is headed with, as
// titleWords writes them.
var contentsHeadings = map[string]bool{
	"permbajtja": true, "permbajtje": true, "pasqyra e lendes": true, "lenda": true,
	"tryeza e lendes": true, "tabela e permbajtjes": true, "tabela e lendes": true,
	"treguesi i lendes": true, "contents": true, "table of contents": true,
}

const (
	// contentsLineChars is the longest a line of a contents page runs.
	contentsLineChars = 160
	// contentsMinLines is the fewest titles a contents page must name
	// before its lines are believed.
	contentsMinLines = 3
	// contentsLevelStep is how much larger a line is set to stand a level
	// above another.
	contentsLevelStep = 1.1
)

// contentsLeaders is what a contents line carries after its title: the dots
// that lead the eye to the page number, and the number.
var contentsLeaders = regexp.MustCompile(`\s*[.·…_]{2,}[\s.·…_]*[0-9ivxlcdmIVXLCDM]*\s*$`)

// contentsLineText is the title a line of a contents page names: the line
// without the row of dots that leads to its page number, and the number
// after them. By now the tabs a layout program sets a page number off with
// are spaces like any other, so a number that stands bare beside the title
// is told from the title only when the title is found (namesTitle).
func contentsLineText(n *html.Node) string {
	text := strings.TrimSpace(collapseSpaces(strings.ReplaceAll(textOf(n), "\u00a0", " ")))
	return strings.TrimSpace(contentsLeaders.ReplaceAllString(text, ""))
}

// namesTitle reports whether a contents line names a title, both as
// matchKey writes them: the same words, or the same words with the page
// number after or before them.
func namesTitle(line, title string) bool {
	if line == title {
		return true
	}
	if title == "" {
		return false
	}
	number := func(s string) bool {
		_, err := strconv.Atoi(s)
		return err == nil
	}
	if rest, ok := strings.CutPrefix(line, title+" "); ok && number(rest) {
		return true
	}
	if rest, ok := strings.CutSuffix(line, " "+title); ok && number(rest) {
		return true
	}
	return false
}

// contentsEntry is a line of a printed contents page.
type contentsEntry struct {
	line   *html.Node
	text   string
	key    string
	title  *html.Node
	size   float64
	depth  int
	parent int
}

// readPrintedContents reads a printed contents page as the table of contents
// of a book whose file gives none, and takes the page out of the text.
func (t *mobiText) readPrintedContents() {
	if len(t.src.TOC) > 0 {
		return
	}
	// The lines of the book: its blocks that hold text and no other block.
	var lines []*html.Node
	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			if !isBlock(n) || hasBlockChild(n) {
				return true
			}
			if strings.TrimSpace(strings.ReplaceAll(textOf(n), " ", " ")) != "" {
				lines = append(lines, n)
			}
			return false
		})
	}
	keys := make([]string, len(lines))
	for i, n := range lines {
		keys[i] = matchKey(spacedText(n))
	}
	_, textSize := t.paragraphs()

	for at, heading := range lines {
		if !contentsHeadings[titleWords(spacedText(heading))] {
			continue
		}
		// The page's lines run to the first that is too long to be one, or
		// that says again what a line before it said: there the contents
		// are over, and the title they name first opens the text.
		var entries []*contentsEntry
		end := at + 1
		for ; end < len(lines); end++ {
			text := contentsLineText(lines[end])
			key := matchKey(text)
			if key == "" || strings.Trim(key, "0123456789 ") == "" {
				// A page number in a cell of its own.
				continue
			}
			if utf8.RuneCountInString(text) > contentsLineChars || repeats(entries, key) {
				break
			}
			entries = append(entries, &contentsEntry{line: lines[end], text: text, key: key})
		}
		if len(entries) < contentsMinLines {
			continue
		}

		// Each line's title is the next line of the text that says the same,
		// one set as a title before one set as text.
		from, matched, last := end, 0, -1
		for i, e := range entries {
			pick := -1
			for j := from; j < len(lines); j++ {
				if !namesTitle(e.key, keys[j]) {
					continue
				}
				if pick < 0 {
					pick = j
				}
				if t.setAsTitle(lines[j], textSize) {
					pick = j
					break
				}
			}
			if pick < 0 {
				continue
			}
			e.title = lines[pick]
			from = pick + 1
			matched++
			last = i
		}
		if matched < contentsMinLines || 10*matched < 6*(last+1) {
			continue
		}
		entries = entries[:last+1]

		t.contentsLevels(entries)
		for i, e := range entries {
			if e.title == nil {
				continue
			}
			id := attrOf(e.title, "id")
			if id == "" {
				id = "printed-contents-" + strconv.Itoa(i+1)
				setAttr(e.title, "id", id)
			}
			t.src.TOC = append(t.src.TOC, mobiread.TOCEntry{Title: e.text, Depth: e.depth, Parent: e.parent, Target: id})
		}
		// Parents are positions among the entries kept.
		t.src.TOC = reparent(entries, t.src.TOC)
		t.report.contentsFromPage = true

		// The page goes, and a page break stands where it stood: in print
		// it had pages of its own, between the page before it and the page
		// after.
		var text []string
		stop := entries[last].line
		marker := &html.Node{Type: html.ElementNode, Data: "hr", DataAtom: atom.Hr, Attr: []html.Attribute{{Key: mobiread.PageBreakAttr}}}
		heading.Parent.InsertBefore(marker, heading)
		for j := at; j < len(lines); j++ {
			n := lines[j]
			text = append(text, spacedText(n))
			// The links that led nowhere go with the page, and are not the
			// book's broken links: a link the reader found no target for is
			// left as an <a> with nothing on it.
			walkElements(n, func(x *html.Node) bool {
				if x.DataAtom == atom.A && len(x.Attr) == 0 && t.src.Report.UnresolvedLinks > 0 {
					t.src.Report.UnresolvedLinks--
				}
				return true
			})
			removeLine(n)
			if n == stop {
				break
			}
		}
		t.report.excluded = append(t.report.excluded, mobiExcluded{reason: mobiExcludedContents, text: firstN(strings.Join(text, " "), 120)})
		for _, body := range t.bodies {
			liftPageBreaks(body)
			dropRedundantPageBreaks(body)
		}
		return
	}
}

// repeats reports whether a line says what one of the entries before it
// names: the title itself, where the entry may carry its page number.
func repeats(entries []*contentsEntry, key string) bool {
	for _, e := range entries {
		if namesTitle(e.key, key) {
			return true
		}
	}
	return false
}

// reparent rewrites the parents of the entries that found their titles as
// positions in the table of contents made of them.
func reparent(entries []*contentsEntry, toc []mobiread.TOCEntry) []mobiread.TOCEntry {
	position := map[int]int{}
	k := 0
	for i, e := range entries {
		if e.title != nil {
			position[i] = k
			k++
		}
	}
	k = 0
	for _, e := range entries {
		if e.title == nil {
			continue
		}
		parent := -1
		// The nearest entry above that found its title.
		for p := e.parent; p >= 0; p = entries[p].parent {
			if at, ok := position[p]; ok {
				parent = at
				break
			}
		}
		toc[k].Parent = parent
		k++
	}
	return toc
}

// setAsTitle reports whether a line is set as a title is: centred, or
// clearly larger than the text.
func (t *mobiText) setAsTitle(n *html.Node, textSize float64) bool {
	if headingLevel(n) > 0 || t.centred(n) {
		return true
	}
	size, _ := t.typeSize(n)
	return textSize > 0 && size >= styledTitleScale*textSize
}

// contentsLevels gives each entry its depth: the lines set largest are the
// top level, and each smaller size is a level under it. An entry is under
// the nearest entry before it that stands a level higher.
func (t *mobiText) contentsLevels(entries []*contentsEntry) {
	var sizes []float64
	for _, e := range entries {
		e.size, _ = t.typeSize(e.line)
		sizes = append(sizes, e.size)
	}
	sort.Sort(sort.Reverse(sort.Float64Slice(sizes)))
	// The sizes in steps: a size within a step of the one above it is the
	// same level.
	var steps []float64
	for _, s := range sizes {
		if len(steps) == 0 || steps[len(steps)-1] >= contentsLevelStep*s {
			steps = append(steps, s)
		}
	}
	for i, e := range entries {
		e.depth = len(steps) - 1
		for d, s := range steps {
			if contentsLevelStep*e.size > s {
				e.depth = d
				break
			}
		}
		e.parent = -1
		for p := i - 1; p >= 0; p-- {
			if entries[p].depth < e.depth {
				e.parent = p
				break
			}
		}
	}
}

// removeLine takes a line out of the text, and with it the containers it
// leaves empty: the row and the table of a contents page set as one.
func removeLine(n *html.Node) {
	for n != nil && n.Parent != nil && n.DataAtom != atom.Body {
		parent := n.Parent
		parent.RemoveChild(n)
		if parent.DataAtom == atom.Body || hasContent(parent) || hasID(parent) || findElement(parent, atom.Img) != nil {
			return
		}
		n = parent
	}
}
