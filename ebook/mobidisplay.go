package ebook

import (
	"regexp"
	"sort"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Pages of their own.
//
// A book sets some pages apart that no title names, and they are not the
// text around them:
//
//   - Before the text, a list of the author's other books, which its first
//     line names ("Nga e njëjta autore") or whose lines number the volumes of
//     a series, and a dedication: a few short lines
//     of text alone on a page after the copyright page, with no picture and
//     no source under them. Before the copyright page such a page is the
//     edition's, a printer's or a series' notice, and stays an opening page.
//   - After the text, a page of a picture and a few short lines standing
//     after a closing division's own pages, another book's advertisement
//     say. It is not that division's, and with nothing to name it, it closes
//     the book unnamed.
//
// Each becomes a division of its own, its lines set as they stand. The page
// after one before the text opens the book's opening pages again, so it is
// not taken into the list or the dedication.

// alsoByLines are the first lines of a page listing the author's other
// books, as titleWords writes them.
var alsoByLines = []string{
	"nga i njejti autor", "nga e njejta autore", "nga te njejtit autore", "nga te njejtat autore",
	"po nga i njejti autor", "po nga e njejta autore", "po nga ky autor", "po nga kjo autore",
	"te tjera nga i njejti autor", "te tjera nga e njejta autore",
	"vepra te tjera te autorit", "vepra te tjera te autores",
	"by the same author", "also by", "other books by",
}

// thanksLines are the words a page of thanks opens with.
var thanksLines = []string{
	"faleminderit", "falenderoj", "falenderojme", "falenderime", "falenderimet", "mirenjohje",
	"thanks", "thank you", "with thanks", "acknowledgments", "acknowledgements",
}

// opensWith reports whether a line's words begin with one of the phrases,
// whole words only.
func opensWith(text string, phrases []string) bool {
	words := titleWords(text)
	for _, p := range phrases {
		if words == p || strings.HasPrefix(words, p+" ") {
			return true
		}
	}
	return false
}

// alsoByLine reports whether text opens a list of the author's other books.
func alsoByLine(text string) bool { return opensWith(text, alsoByLines) }

// volumeLine is a line that names one volume of a series, as titleWords
// writes it: "Vëllimi i dytë: Të zhdukurit e Dritëhënës", "Book Two".
var volumeLine = regexp.MustCompile(`^(vellimi|libri|volumi|volume|book|tome) (i |e )?` +
	`(pare|dyte|trete|katert|peste|gjashte|shtate|tete|nente|dhjete|[0-9]+|[ivx]+|` +
	`one|two|three|four|five|six|seven|eight|nine|ten|first|second|third|fourth|fifth)( |$)`)

// seriesList reports whether a page's lines list the volumes of a series:
// two of them at least name a volume by its number. Such a page names this
// book among the others, as a list of the author's books does, and is no
// more a title page than that is.
func seriesList(lines []string) bool {
	volumes := 0
	for _, l := range lines {
		if volumeLine.MatchString(titleWords(l)) {
			volumes++
		}
	}
	return volumes >= 2
}

// lineTexts are the texts of the lines under a set of nodes: the blocks
// that hold text and no other block.
func lineTexts(nodes []*html.Node) []string {
	var out []string
	for _, n := range nodes {
		walkElements(n, func(x *html.Node) bool {
			if !isBlock(x) || hasBlockChild(x) {
				return true
			}
			if text := spacedText(x); text != "" {
				out = append(out, text)
			}
			return false
		})
	}
	return out
}

// thanksLine reports whether text opens the author's thanks.
func thanksLine(text string) bool { return opensWith(text, thanksLines) }

// frontPageKind is what a page before the text is, by what it holds: a list
// of the author's other books or a dedication. "" when it is neither.
func (t *mobiText) frontPageKind(p *untitledPage) string {
	if !p.short() || headingLevel(p.lines[0]) > 0 {
		return ""
	}
	if alsoByLine(spacedText(p.lines[0])) || seriesList(lineTexts(p.lines)) {
		return "published-works"
	}
	if t.afterCopyright == nil || (p.start != t.afterCopyright && !t.precedes(t.afterCopyright, p.start)) {
		return ""
	}
	for _, l := range p.lines {
		if lineBlocks[l.DataAtom] || findElement(l, atom.Img) != nil {
			return ""
		}
	}
	// A quotation over its source is an epigraph, not a dedication.
	if len(p.lines) > 1 {
		last := p.lines[len(p.lines)-1]
		text := strings.TrimSpace(spacedText(last))
		if t.alignment(last) == "right" || strings.HasPrefix(text, "—") || strings.HasPrefix(text, "–") || strings.HasPrefix(text, "-") {
			return ""
		}
	}
	return "dedication"
}

// markDisplayPages marks the pages of their own in a book whose divisions
// its titles name. A book without titles marks its own (divideUntitled).
func (t *mobiText) markDisplayPages() {
	pages := t.untitledPages()
	if len(pages) == 0 {
		return
	}
	nodes := map[*html.Node]bool{}
	for n := range t.divisions {
		nodes[n] = true
	}
	for _, p := range pages {
		nodes[p.start] = true
		nodes[p.lines[len(p.lines)-1]] = true
	}
	if t.textStart != nil {
		nodes[t.textStart] = true
	}
	order := t.documentOrder(nodes)
	// before reports whether a page stands before the text begins.
	before := func(p *untitledPage) bool {
		at, ok := order[t.textStart]
		return t.textStart == nil || !ok || order[p.start] < at
	}
	// The divisions in reading order, to find the one a page stands in.
	var starts []*html.Node
	for n := range t.divisions {
		if _, ok := order[n]; ok {
			starts = append(starts, n)
		}
	}
	sort.Slice(starts, func(i, j int) bool { return order[starts[i]] < order[starts[j]] })
	// inDivision is the division a page stands in, nil before the first.
	inDivision := func(p *untitledPage) *html.Node {
		var in *html.Node
		for _, s := range starts {
			if order[s] >= order[p.start] {
				break
			}
			in = s
		}
		return in
	}
	opensDivision := func(p *untitledPage) bool {
		first, last := order[p.start], order[p.lines[len(p.lines)-1]]
		for _, s := range starts {
			if order[s] >= first && order[s] <= last {
				return true
			}
		}
		return false
	}

	kinds := make([]string, len(pages))
	for i, p := range pages {
		if opensDivision(p) {
			continue
		}
		in := inDivision(p)
		switch {
		case in == nil && before(p):
			kinds[i] = t.frontPageKind(p)
		case t.closingPage(p, in):
			kinds[i] = "closing"
		}
	}
	for i, p := range pages {
		if kinds[i] == "" {
			continue
		}
		t.markDivision(p.start, &mobiDivision{kind: kinds[i], topLevel: true, untitled: true})
		t.keepLineSettings([]*untitledPage{p})
		if kinds[i] == "closing" || i+1 >= len(pages) {
			continue
		}
		next := pages[i+1]
		if kinds[i+1] == "" && !opensDivision(next) && inDivision(next) == nil {
			t.markDivision(next.start, &mobiDivision{kind: "opening", topLevel: true, untitled: true})
		}
	}
}

// closingPage reports whether a page stands apart from the closing division
// it is in: a picture and a few short lines, after the division's own text.
func (t *mobiText) closingPage(p *untitledPage, division *html.Node) bool {
	if !p.short() || t.divisionKind(division).Matter != MatterBack {
		return false
	}
	for _, l := range p.lines {
		if findElement(l, atom.Img) != nil {
			return true
		}
	}
	return false
}

// divisionKind is the kind of division a marked node opens, as the placer
// will decide it.
func (t *mobiText) divisionKind(n *html.Node) *SectionKind {
	d := t.divisions[n]
	switch {
	case d == nil:
		return SectionKindByID("chapter")
	case d.part:
		return SectionKindByID("part")
	case d.kind != "" && SectionKindByID(d.kind) != nil:
		return SectionKindByID(d.kind)
	case d.visible:
		return sectionKindForTitle(spacedText(n))
	}
	return sectionKindForTitle(d.label)
}
