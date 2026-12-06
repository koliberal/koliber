package ebook

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/koliberal/koliber/ebook/mobiread"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The divisions of a Kindle book.
//
// Three things say where a division starts and what it is, and they are
// read in order of how much they can be trusted:
//
//   - What the book says outright. A book made from an EPUB keeps the
//     semantics of its sections: a part, a chapter, a dedication. Those are
//     taken as they are.
//   - The table of contents. It names every division the publisher wanted a
//     reader to find, and how deep each one sits. Its entries are put in
//     reading order first: the file stores them level by level.
//   - The headings. Where the table of contents leaves a division out, a
//     heading at the level of the ones it names is one too.
//
// What is a chapter, and what is a part, is decided by where divisions
// start: a chapter begins a new page, and so does a part, but there are
// fewer parts, and a part holds little more than its title before its first
// chapter. Headings that do not start pages are the sections inside a
// chapter.

// semanticKinds maps the semantics a book can give a section, as a DPUB-ARIA
// role or an epub:type, onto the division it is.
var semanticKinds = map[string]string{
	"part": "part", "chapter": "chapter", "dedication": "dedication", "epigraph": "epigraph",
	"foreword": "foreword", "preface": "preface", "introduction": "introduction",
	"prologue": "prologue", "epilogue": "epilogue", "conclusion": "conclusion",
	"afterword": "afterword", "appendix": "appendix", "glossary": "glossary",
	"bibliography": "bibliography", "index": "index", "acknowledgments": "acknowledgments",
	"endnotes": "notes", "footnotes": "notes", "rearnotes": "notes",
	"colophon": "print:" + mobiExcludedCopyright, "imprint": "print:" + mobiExcludedCopyright,
	"copyright-page": "print:" + mobiExcludedCopyright, "titlepage": "print:" + mobiExcludedTitle,
	"halftitlepage": "print:" + mobiExcludedTitle, "toc": "print:" + mobiExcludedContents,
	"loi": "print:" + mobiExcludedContents, "cover": "print:" + mobiExcludedCover,
}

// semanticKind is what the section n opens says it is, or "": the nearest
// section around n that carries semantics, provided n is where its text
// begins. A heading further down a dedication is not a dedication.
func semanticKind(n *html.Node) string {
	return semanticKinds[semanticWord(n)]
}

// semanticWord is the word of the semantics semanticKind reads, as the book
// writes it without its prefix: "titlepage", "colophon".
func semanticWord(n *html.Node) string {
	if n == nil {
		return ""
	}
	if n.Type != html.ElementNode || (n.DataAtom != atom.P && headingLevel(n) == 0) {
		if b := firstTextBlockFrom(n); b != nil {
			n = b
		}
	}
	for x := n; x != nil && x.DataAtom != atom.Html; x = x.Parent {
		if x.Type != html.ElementNode {
			continue
		}
		switch x.DataAtom {
		case atom.Section, atom.Article, atom.Div, atom.Body, atom.Aside, atom.Nav, atom.Header:
		default:
			continue
		}
		for _, word := range strings.Fields(attrOf(x, "role") + " " + attrOf(x, "epub:type")) {
			word = strings.TrimPrefix(strings.TrimPrefix(word, "doc-"), "z3998:")
			if _, ok := semanticKinds[word]; ok {
				if firstTextBlock(x) != n {
					return ""
				}
				return word
			}
		}
	}
	return ""
}

// tocDivision is an entry of the table of contents, found in the text.
type tocDivision struct {
	entry mobiread.TOCEntry
	index int
	// start is where the entry points; title is the title the text shows
	// there, nil when it shows none.
	start, title *html.Node
	order        int
	depth        int
	rank         divisionRank
	semantic     string
}

// divisionRank orders entries from the outermost to the innermost: by depth
// in the table of contents, then by the level of their heading. A title that
// is not a heading ranks after every heading at its depth.
type divisionRank struct{ depth, level int }

func (r divisionRank) less(o divisionRank) bool {
	if r.depth != o.depth {
		return r.depth < o.depth
	}
	return r.level < o.level
}

func (t *mobiText) findDivisions(ids map[string]*html.Node, pages []*mobiPage, meta Metadata) {
	titles := t.bookTitles(meta)

	// The entries, in reading order. An entry that names the book itself
	// and holds the rest wraps the whole book; it is the title page, and
	// the entries under it move up a level.
	toc := t.src.TOC
	children := map[int][]int{}
	for i, e := range toc {
		if e.Parent >= 0 {
			children[e.Parent] = append(children[e.Parent], i)
		}
	}
	lift := make([]int, len(toc))
	var liftUnder func(i int)
	liftUnder = func(i int) {
		for _, c := range children[i] {
			lift[c]++
			liftUnder(c)
		}
	}
	// Only an entry that holds the others can wrap the book: where several
	// top-level entries hold entries of their own they are the book's
	// parts, and a part may well be named after the book.
	holders := 0
	for i, e := range toc {
		if e.Depth == 0 && len(children[i]) > 0 {
			holders++
		}
	}
	skip := map[int]bool{}
	for i, e := range toc {
		if holders == 1 && e.Depth == 0 && len(children[i]) > 0 && matchesAny(e.Title, titles) {
			skip[i] = true
			liftUnder(i)
		}
	}
	starts := map[*html.Node]bool{}
	for i, e := range toc {
		if n := ids[e.Target]; n != nil && !skip[i] {
			starts[n] = true
		}
	}
	order := t.documentOrder(starts)
	var entries []*tocDivision
	for i, e := range toc {
		start := ids[e.Target]
		if skip[i] || start == nil || !attached(start) {
			continue
		}
		d := &tocDivision{entry: e, index: i, start: start, order: order[start], depth: e.Depth - lift[i]}
		d.title = titleNode(start, e.Title)
		if d.title != nil {
			d.semantic = semanticKind(d.title)
		} else {
			d.semantic = semanticKind(start)
		}
		level := 7
		if d.title != nil && headingLevel(d.title) > 0 {
			level = headingLevel(d.title)
		}
		d.rank = divisionRank{depth: d.depth, level: level}
		entries = append(entries, d)
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].order < entries[j].order })

	// The chapter rank: the innermost whose divisions start pages.
	pageStarts := pageStartNodes(pages)
	startsPage := func(d *tocDivision) bool {
		n := d.title
		if n == nil {
			n = firstTextBlockFrom(d.start)
		}
		return n != nil && pageStarts[n]
	}
	type tally struct{ n, starts int }
	tallies := map[divisionRank]*tally{}
	var ranks []divisionRank
	for _, d := range entries {
		if tallies[d.rank] == nil {
			tallies[d.rank] = &tally{}
			ranks = append(ranks, d.rank)
		}
		tallies[d.rank].n++
		if startsPage(d) {
			tallies[d.rank].starts++
		}
	}
	sort.Slice(ranks, func(i, j int) bool { return ranks[i].less(ranks[j]) })
	// Of the ranks whose divisions mostly start pages, the one with the
	// most divisions: the parts are fewer, and the sections a chapter is
	// cut into do not start pages.
	var chapter *divisionRank
	for i := range ranks {
		tl := tallies[ranks[i]]
		if tl.n >= 2 && 2*tl.starts >= tl.n && (chapter == nil || tl.n >= tallies[*chapter].n) {
			chapter = &ranks[i]
		}
	}
	if chapter == nil {
		best := 0
		for i := range ranks {
			if tallies[ranks[i]].n > best {
				best, chapter = tallies[ranks[i]].n, &ranks[i]
			}
		}
	}

	// Inner ranks become heading levels, one level each.
	innerLevel := map[divisionRank]int{}
	if chapter != nil {
		level := 2
		for _, r := range ranks {
			if chapter.less(r) {
				innerLevel[r] = clampLevel(level)
				level++
			}
		}
	}

	partLevels := map[int]int{}
	chapterLevels := map[int]int{}
	for i, d := range entries {
		node := d.start
		div := &mobiDivision{label: d.entry.Title}
		if d.title != nil {
			node, div.visible = d.title, true
		}
		if t.divisions[node] != nil || t.headings[node] > 0 {
			continue
		}
		switch {
		case strings.HasPrefix(d.semantic, "print:"):
			// A print page the page check did not take, the text's own
			// semantics say what it is.
			t.excludeNode(d.start, strings.TrimPrefix(d.semantic, "print:"))
			continue
		case d.semantic == "part":
			div.part = true
		case d.semantic == "chapter":
		case d.semantic != "":
			div.kind, div.topLevel = d.semantic, true
		case chapter == nil || *chapter == d.rank:
		case d.rank.less(*chapter):
			next := (*tocDivision)(nil)
			if i+1 < len(entries) {
				next = entries[i+1]
			}
			from := d.start
			if d.title != nil {
				from = d.title
			}
			if next != nil && next.rank == *chapter && textBetween(from, next.start, partPreambleChars+1) <= partPreambleChars {
				div.part = true
			} else {
				div.topLevel = true
			}
		default:
			if d.title == nil {
				// A section the text gives no heading is not one a reader
				// can see; it stays text.
				continue
			}
			t.markHeading(d.title, innerLevel[d.rank])
			continue
		}
		t.markDivision(node, div)
		t.report.tocDivisions++
		if !div.visible && !divisionDisplay(div) {
			t.report.fromContents = append(t.report.fromContents, div.label)
		}
		if l := headingLevel(node); l > 0 {
			if div.part {
				partLevels[l]++
			} else if !div.topLevel {
				chapterLevels[l]++
			}
		}
	}

	t.markNamedTitles(pages)
	t.placeUnlistedHeadings(commonest(chapterLevels), commonest(partLevels), pages)
}

// markNamedTitles opens a division at a line that names one of the book's
// closing divisions by its own words and opens a page after the text:
// "Falënderime", "Biografia e përkthyeses Lorena Dedja". A table of contents
// may leave such a page out, and a layout may set its title no larger than
// the text; the words alone say what it is. A line that ends a sentence is
// text, not a title.
func (t *mobiText) markNamedTitles(pages []*mobiPage) {
	for _, p := range pages {
		var n *html.Node
		for _, x := range p.nodes {
			if n = firstTextBlock(x); n != nil || hasContent(x) {
				break
			}
		}
		if n == nil || !attached(n) || t.divisions[n] != nil || t.headings[n] > 0 || t.subtitleOf[n] {
			continue
		}
		if t.textStart == nil || !t.precedes(t.textStart, n) {
			continue
		}
		text := spacedText(n)
		if last, _ := utf8.DecodeLastRuneInString(text); !titleText(text) || strings.ContainsRune(".,;!?…", last) {
			continue
		}
		if k := sectionKindForTitle(text); k.Matter == MatterBack {
			t.markDivision(n, &mobiDivision{kind: k.ID, visible: true, topLevel: true})
		}
	}
}

// partPreambleChars is how much text may stand between a part's title and
// its first chapter: an epigraph, a short note. A chapter divided into
// sections has more of its own.
const partPreambleChars = 900

// divisionDisplay reports whether a division is a page whose content is the
// whole of it, with no heading: a dedication, an epigraph.
func divisionDisplay(d *mobiDivision) bool {
	if d.kind == "" {
		return false
	}
	k := SectionKindByID(d.kind)
	return k != nil && k.Display
}

// placeUnlistedHeadings decides what the headings the table of contents
// does not name are. Without a table of contents, the levels are found from
// which headings start pages.
func (t *mobiText) placeUnlistedHeadings(chapterLevel, partLevel int, pages []*mobiPage) {
	if chapterLevel == 0 {
		chapterLevel, partLevel = t.levelsByPages(pages)
	}
	if chapterLevel == 0 {
		return
	}
	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			l := headingLevel(n)
			if l == 0 {
				return true
			}
			if t.divisions[n] != nil || t.headings[n] > 0 || t.subtitleOf[n] || !hasContent(n) {
				return false
			}
			div := &mobiDivision{visible: true}
			switch k := semanticKind(n); {
			case strings.HasPrefix(k, "print:"):
				return false
			case k == "part":
				div.part = true
			case k != "" && k != "chapter":
				div.kind, div.topLevel = k, true
			case partLevel > 0 && l <= partLevel:
				div.part = true
			case l <= chapterLevel:
			default:
				t.markHeading(n, clampLevel(l-chapterLevel+1))
				return false
			}
			t.markDivision(n, div)
			return false
		})
	}
}

// markDivision records a division and, when its title stands in a heading
// group, the lines set under it.
func (t *mobiText) markDivision(n *html.Node, d *mobiDivision) {
	t.divisions[n] = d
	if d.visible {
		unwrapSmallCaps(n)
	}
	t.markSubtitles(n)
}

func (t *mobiText) markHeading(n *html.Node, level int) {
	t.headings[n] = level
	unwrapSmallCaps(n)
	t.markSubtitles(n)
}

// markSubtitles finds the lines a heading group sets under its heading:
// <hgroup><h2>Part I</h2><p>The Old Buccaneer</p></hgroup>.
func (t *mobiText) markSubtitles(n *html.Node) {
	g := n.Parent
	if g == nil || g.DataAtom != atom.Hgroup {
		return
	}
	for c := n.NextSibling; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && hasContent(c) && headingLevel(c) == 0 {
			t.subtitles[n] = append(t.subtitles[n], c)
			t.subtitleOf[c] = true
			unwrapSmallCaps(c)
		}
	}
}

// excludeNode leaves out the section a print page stands in, as the page
// check would have, or sets it aside when such pages are kept.
func (t *mobiText) excludeNode(start *html.Node, reason string) {
	section := start
	for x := start; x != nil && x.DataAtom != atom.Body; x = x.Parent {
		if semanticKind(x) != "" && (x.DataAtom == atom.Section || x.DataAtom == atom.Div || x.DataAtom == atom.Article || x.DataAtom == atom.Aside || x.DataAtom == atom.Nav) {
			section = x
			break
		}
	}
	if section == start && start.Parent != nil && start.Parent.DataAtom == atom.Body {
		return
	}
	t.leaveOut([]*html.Node{section}, reason, spacedText(section), t.precedes(t.textStart, section))
}

// documentOrder gives each of the nodes its place in reading order.
func (t *mobiText) documentOrder(nodes map[*html.Node]bool) map[*html.Node]int {
	order := map[*html.Node]int{}
	i := 0
	for _, body := range t.bodies {
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if nodes[n] {
				order[n] = i
			}
			i++
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(body)
	}
	return order
}

// pageStartNodes are the first blocks with text on each page.
func pageStartNodes(pages []*mobiPage) map[*html.Node]bool {
	starts := map[*html.Node]bool{}
	for _, p := range pages {
		for _, n := range p.nodes {
			if first := firstTextBlock(n); first != nil {
				starts[first] = true
				break
			}
			if hasContent(n) {
				break
			}
		}
	}
	return starts
}

// firstTextBlockFrom is the first block with text at or after n.
func firstTextBlockFrom(n *html.Node) *html.Node {
	for steps := 0; n != nil && steps < 4096; steps++ {
		if n.Type == html.TextNode && strings.TrimSpace(strings.ReplaceAll(n.Data, " ", " ")) != "" {
			for b := blockOf(n); b != nil; b = b.Parent {
				if b.DataAtom == atom.P || headingLevel(b) > 0 {
					return b
				}
			}
			return blockOf(n)
		}
		n = nextInOrder(n, nil)
	}
	return nil
}

func clampLevel(l int) int {
	if l < 2 {
		return 2
	}
	if l > 6 {
		return 6
	}
	return l
}

func commonest(votes map[int]int) int {
	best, bestN := 0, 0
	for l, n := range votes {
		if n > bestN || (n == bestN && l < best) {
			best, bestN = l, n
		}
	}
	return best
}

// levelsByPages finds the chapter and part heading levels of a book with no
// table of contents: a heading that starts a page opens a division, and the
// deepest level that mostly does is the chapter.
func (t *mobiText) levelsByPages(pages []*mobiPage) (chapter, part int) {
	starts := pageStartNodes(pages)
	count := map[int]int{}
	opening := map[int]int{}
	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			if l := headingLevel(n); l > 0 && hasContent(n) {
				count[l]++
				if starts[n] {
					opening[l]++
				}
				return false
			}
			return true
		})
	}
	var levels []int
	for l := range count {
		levels = append(levels, l)
	}
	sort.Ints(levels)
	for _, l := range levels {
		if count[l] >= 2 && 2*opening[l] >= count[l] {
			if chapter != 0 {
				part = chapter
			}
			chapter = l
		}
	}
	if chapter == 0 {
		for _, l := range levels {
			if count[l] >= 2 {
				return l, 0
			}
		}
		if len(levels) > 0 {
			return levels[0], 0
		}
	}
	return chapter, part
}

// firstTextBlock is the first paragraph or heading under n that holds
// text.
func firstTextBlock(n *html.Node) *html.Node {
	var found *html.Node
	walkElements(n, func(x *html.Node) bool {
		if found != nil {
			return false
		}
		if (x.DataAtom == atom.P || headingLevel(x) > 0) && strings.TrimSpace(textOf(x)) != "" {
			found = x
			return false
		}
		return true
	})
	return found
}

// titleNode finds the title a table of contents entry points at: the first
// heading after its target, or the first paragraph when it reads as the
// entry does. Nil when the text shows no title there.
func titleNode(start *html.Node, label string) *html.Node {
	n := start
	for steps := 0; n != nil && steps < 4096; steps++ {
		if n.Type == html.TextNode && strings.TrimSpace(strings.ReplaceAll(n.Data, " ", " ")) != "" {
			b := blockOf(n)
			if b == nil {
				return nil
			}
			for h := b; h != nil; h = h.Parent {
				if headingLevel(h) > 0 {
					return h
				}
			}
			if b.DataAtom == atom.P && label != "" && sameTitle(spacedText(b), label) {
				return b
			}
			return nil
		}
		if n.Type == html.ElementNode && n.DataAtom == atom.Img && strings.TrimSpace(attrOf(n, "alt")) != "" {
			// A heading set as a picture of its words.
			for h := n.Parent; h != nil; h = h.Parent {
				if headingLevel(h) > 0 {
					return h
				}
			}
		}
		n = nextInOrder(n, nil)
	}
	return nil
}

// spacedText is an element's text with its line breaks and the bounds of
// its blocks read as spaces, as a title set on two lines reads.
func spacedText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		switch {
		case x.Type == html.TextNode:
			b.WriteString(x.Data)
		case x.Type == html.ElementNode && (x.DataAtom == atom.Br || isBlock(x)):
			b.WriteByte(' ')
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if isBlock(x) {
			b.WriteByte(' ')
		}
	}
	walk(n)
	return strings.TrimSpace(collapseSpaces(b.String()))
}

// textBetween counts the characters of text from a up to b in reading
// order, stopping at limit.
func textBetween(a, b *html.Node, limit int) int {
	total := 0
	for n := nextInOrder(a, a); n != nil && n != b && total < limit; n = nextInOrder(n, nil) {
		if n.Type == html.TextNode {
			total += len([]rune(strings.TrimSpace(n.Data)))
		}
	}
	return total
}
