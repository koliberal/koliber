package ebook

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/koliberal/koliber/ebook/mobiread"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// What a Kindle book's stylesheets say.
//
// A book made in a layout program often says nothing in its markup: every
// paragraph is a <p> with a generated class, chapter titles included, the
// pages are cut by CSS, and a title of a work is italic only by its class.
// The stylesheets are read as far as the reading needs them and no further:
//
//   - Where a page breaks: page-break-before and -after (and break-before,
//     break-after), and Amazon's own marker for a break between the files a
//     book was made from.
//   - Which lines are titles, when the markup and the table of contents give
//     none: a short paragraph set clearly larger than the text, in a style
//     used more than once, or a short centred line opening a page with space
//     under it. It is what the print PDF reading reads off the page, here
//     read off the stylesheet.
//   - Which text is italic or bold, carried into the text as <i> and <b>.
//
// Only simple selectors are read (tag, .class, tag.class); a rule that needs
// the document's shape to apply is left alone.

// mobiCSS holds the declarations the simple rules make, by class and by tag.
type mobiCSS struct {
	classes map[string]map[string]cssDecl
	tags    map[string]map[string]cssDecl
}

// cssDecl is a value and where its rule stood, so the later rule wins.
type cssDecl struct {
	value string
	order int
}

var (
	cssComments  = regexp.MustCompile(`(?s)/\*.*?\*/`)
	cssAtBlocks  = regexp.MustCompile(`(?s)@[a-zA-Z-]+[^{;]*\{(?:[^{}]*\{[^{}]*\})*[^{}]*\}`)
	cssAtLines   = regexp.MustCompile(`@[a-zA-Z-]+[^{;]*;`)
	simpleSelect = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9]*)?(?:\.([a-zA-Z0-9_-]+))?$`)
)

func parseMobiCSS(sheets []string) *mobiCSS {
	c := &mobiCSS{classes: map[string]map[string]cssDecl{}, tags: map[string]map[string]cssDecl{}}
	order := 0
	for _, sheet := range sheets {
		sheet = cssComments.ReplaceAllString(sheet, "")
		// At-rules (@font-face, @media, @page) say nothing about a class.
		sheet = cssAtBlocks.ReplaceAllString(sheet, "")
		sheet = cssAtLines.ReplaceAllString(sheet, "")
		for _, rule := range strings.Split(sheet, "}") {
			selectors, body, ok := strings.Cut(rule, "{")
			if !ok {
				continue
			}
			decls := parseDeclarations(body)
			if len(decls) == 0 {
				continue
			}
			for _, sel := range strings.Split(selectors, ",") {
				m := simpleSelect.FindStringSubmatch(strings.TrimSpace(sel))
				if m == nil || (m[1] == "" && m[2] == "") {
					continue
				}
				order++
				target := c.tags
				key := strings.ToLower(m[1])
				if m[2] != "" {
					target, key = c.classes, m[2]
				}
				if target[key] == nil {
					target[key] = map[string]cssDecl{}
				}
				for name, value := range decls {
					target[key][name] = cssDecl{value: value, order: order}
				}
			}
		}
	}
	return c
}

// parseDeclarations reads "a: b; c: d" into lower-case names and values.
func parseDeclarations(body string) map[string]string {
	out := map[string]string{}
	for _, d := range strings.Split(body, ";") {
		name, value, ok := strings.Cut(d, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		value = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(value), "!important"))
		if name != "" && value != "" {
			out[name] = strings.ToLower(strings.TrimSpace(value))
		}
	}
	return out
}

// property is the value an element is given for a property: its own style
// attribute first, then the latest rule among its classes, then its tag.
func (c *mobiCSS) property(n *html.Node, name string) string {
	if v, ok := parseDeclarations(attrOf(n, "style"))[name]; ok {
		return v
	}
	best := cssDecl{order: -1}
	for _, class := range strings.Fields(attrOf(n, "class")) {
		if d, ok := c.classes[class][name]; ok && d.order > best.order {
			best = d
		}
	}
	if best.order >= 0 {
		return best.value
	}
	return c.tags[strings.ToLower(n.Data)][name].value
}

// breaksPage reports whether a break value starts a new page.
func breaksPage(v string) bool {
	switch v {
	case "always", "page", "left", "right", "recto", "verso":
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// Page breaks
// ---------------------------------------------------------------------------

// markPageBreaks turns the breaks the stylesheets and Amazon's markers make
// into the page-break markers the reading cuts pages at, as the reader does
// for an old Mobipocket text. It runs before anything is dropped: the
// element carrying a break is often an empty paragraph.
func (t *mobiText) markPageBreaks(body *html.Node) {
	marker := func() *html.Node {
		return &html.Node{Type: html.ElementNode, Data: "hr", DataAtom: atom.Hr, Attr: []html.Attribute{{Key: mobiread.PageBreakAttr}}}
	}
	type mark struct {
		n             *html.Node
		before, after bool
		amazon        bool
	}
	var marks []mark
	walkElements(body, func(n *html.Node) bool {
		if n == body || isPageBreak(n) {
			return true
		}
		m := mark{n: n}
		if strings.EqualFold(attrOf(n, "data-amznpagebreak"), "always") || strings.EqualFold(attrOf(n, "data-AmznPageBreak"), "always") {
			m.amazon = true
		}
		m.before = breaksPage(t.css.property(n, "page-break-before")) || breaksPage(t.css.property(n, "break-before"))
		m.after = breaksPage(t.css.property(n, "page-break-after")) || breaksPage(t.css.property(n, "break-after"))
		if m.amazon || m.before || m.after {
			marks = append(marks, m)
		}
		return true
	})
	for _, m := range marks {
		if m.n.Parent == nil {
			continue
		}
		if m.before || m.amazon {
			m.n.Parent.InsertBefore(marker(), m.n)
		}
		if m.after {
			m.n.Parent.InsertBefore(marker(), m.n.NextSibling)
		}
		// Amazon's marker is an empty element that is only the break.
		if m.amazon && !hasContent(m.n) && !hasID(m.n) {
			detach(m.n)
		}
	}
}

// dropRedundantPageBreaks leaves one break where several stand together, and
// none before the first page: a break that cuts nothing makes an empty page.
func dropRedundantPageBreaks(body *html.Node) {
	sawContent := false
	var last *html.Node
	for c := body.FirstChild; c != nil; {
		next := c.NextSibling
		switch {
		case isPageBreak(c):
			if !sawContent || last != nil {
				detach(c)
			} else {
				last = c
			}
		case c.Type == html.ElementNode && (hasContent(c) || hasID(c) || findElement(c, atom.Img) != nil):
			sawContent = true
			last = nil
		}
		c = next
	}
}

// ---------------------------------------------------------------------------
// Titles set in large type
// ---------------------------------------------------------------------------

// fontScale reads a font-size against the size it is relative to, giving
// the size in body-text units. ok is false when the value says nothing.
func fontScale(v string, parent float64) (size float64, ok bool) {
	v = strings.TrimSpace(v)
	keywords := map[string]float64{
		"xx-small": 0.6, "x-small": 0.75, "small": 0.89, "medium": 1, "large": 1.2,
		"x-large": 1.5, "xx-large": 2, "xxx-large": 3,
	}
	if k, ok := keywords[v]; ok {
		return k, true
	}
	switch v {
	case "smaller":
		return parent / 1.2, true
	case "larger":
		return parent * 1.2, true
	}
	for _, unit := range []struct {
		suffix   string
		relative bool
		factor   float64
	}{{"rem", false, 1}, {"em", true, 1}, {"%", true, 0.01}, {"px", false, 1.0 / 16}, {"pt", false, 1.0 / 12}} {
		if strings.HasSuffix(v, unit.suffix) {
			f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(v, unit.suffix)), 64)
			if err != nil || f <= 0 {
				return 0, false
			}
			if unit.relative {
				return parent * f * unit.factor, true
			}
			return f * unit.factor, true
		}
	}
	return 0, false
}

// typeSize is the size most of a paragraph's text is set in, and how many
// characters it holds.
func (t *mobiText) typeSize(p *html.Node) (size float64, chars int) {
	base := headingSizes[p.DataAtom]
	if base == 0 {
		base = 1
	}
	if s, ok := fontScale(t.css.property(p, "font-size"), 1); ok {
		base = s
	}
	bySize := map[float64]int{}
	var walk func(n *html.Node, size float64)
	walk = func(n *html.Node, size float64) {
		if n.Type == html.TextNode {
			if k := len([]rune(strings.TrimSpace(n.Data))); k > 0 {
				bySize[math.Round(size*100)/100] += k
				chars += k
			}
			return
		}
		if n.Type == html.ElementNode && n != p {
			if s, ok := fontScale(t.css.property(n, "font-size"), size); ok {
				size = s
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, size)
		}
	}
	walk(p, base)
	best := 0
	for s, k := range bySize {
		if k > best || (k == best && s > size) {
			size, best = s, k
		}
	}
	return size, chars
}

// mobiParagraph is a paragraph of the text and the size most of it is set
// in.
type mobiParagraph struct {
	n     *html.Node
	size  float64
	chars int
}

// paragraphs are the text's own paragraphs, outside tables, lists,
// quotations and figures, and the size most of the text is set in.
func (t *mobiText) paragraphs() ([]mobiParagraph, float64) {
	var paras []mobiParagraph
	textBySize := map[float64]int{}
	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			switch n.DataAtom {
			case atom.Table, atom.Ul, atom.Ol, atom.Dl, atom.Blockquote, atom.Figure, atom.Pre:
				return false
			case atom.P:
				size, chars := t.typeSize(n)
				if chars > 0 {
					paras = append(paras, mobiParagraph{n: n, size: size, chars: chars})
					textBySize[size] += chars
				}
				return false
			}
			return true
		})
	}
	textSize, most := 0.0, 0
	for s, k := range textBySize {
		if k > most {
			textSize, most = s, k
		}
	}
	return paras, textSize
}

// headingSizes are the sizes a reading system sets headings in when the
// stylesheets say nothing.
var headingSizes = map[atom.Atom]float64{
	atom.H1: 2, atom.H2: 1.5, atom.H3: 1.17, atom.H4: 1, atom.H5: 0.83, atom.H6: 0.67,
}

// Bounds for a title set in large type.
const (
	// styledTitleScale is how much larger than the text a title is set.
	styledTitleScale = 1.25
	// styledTitleWords and styledTitleChars bound a title's length.
	styledTitleWords = 12
	styledTitleChars = 120
)

// promoteLayoutTitles makes headings of the lines a book sets as titles only
// in its layout. It runs only when the markup and the table of contents give
// no titles. Two things make a title:
//
//   - Its type: a short paragraph set clearly larger than the text, in a
//     style used more than once and for nothing longer than a title. The
//     largest style is the highest level.
//   - Its place: a short centred line opening a page, with space under it
//     before the text begins (see markPageTitles). A line placed so is a
//     title at the level of the titles that open pages; on its own, without
//     titles in large type, it takes two such lines to make a book's
//     chapters.
//
// Which level is a chapter is then decided as for any heading, by which
// ones start pages.
func (t *mobiText) promoteLayoutTitles() {
	var placed []*html.Node
	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			if hasAttr(n, pageTitleAttr) {
				placed = append(placed, n)
				t.pageTitles[n] = true
			}
			return true
		})
	}
	defer t.dropLayoutMarks()
	if len(t.src.TOC) > 0 {
		return
	}
	headings := 0
	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			if headingLevel(n) > 0 && hasContent(n) {
				headings++
			}
			return true
		})
	}
	if headings >= 2 {
		return
	}

	paras, textSize := t.paragraphs()

	// Candidates, grouped by their style and size: a style the book uses
	// for anything longer than a title is not a title style.
	type group struct {
		size  float64
		nodes []*html.Node
		opens int
		bad   bool
		level int
	}
	groups := map[string]*group{}
	isPlaced := map[*html.Node]bool{}
	for _, n := range placed {
		isPlaced[n] = true
	}
	for _, p := range paras {
		key := strings.Join(strings.Fields(attrOf(p.n, "class")), " ") + "|" + strconv.FormatFloat(p.size, 'f', 2, 64)
		g := groups[key]
		if g == nil {
			g = &group{size: p.size}
			groups[key] = g
		}
		if !titleText(spacedText(p.n)) {
			g.bad = true
			continue
		}
		g.nodes = append(g.nodes, p.n)
		if isPlaced[p.n] {
			g.opens++
		}
	}
	var titles []*group
	for _, g := range groups {
		if textSize > 0 && !g.bad && len(g.nodes) >= 2 && g.size >= styledTitleScale*textSize {
			titles = append(titles, g)
		}
	}
	sort.Slice(titles, func(i, j int) bool { return titles[i].size > titles[j].size })
	// Groups set in the same size are the same level.
	level, last := 0, 0.0
	promoted := map[*html.Node]int{}
	for _, g := range titles {
		if g.size != last {
			level++
			last = g.size
		}
		g.level = min(level, 6)
		for _, n := range g.nodes {
			promoted[n] = g.level
		}
	}

	// The level of the titles that open pages: the type style most of whose
	// titles do, or the highest.
	pageLevel, best := 0, 0
	for _, g := range titles {
		if 2*g.opens >= len(g.nodes) && g.opens > best {
			pageLevel, best = g.level, g.opens
		}
	}
	if pageLevel == 0 && len(titles) > 0 {
		pageLevel = titles[0].level
	}
	var unplaced []*html.Node
	for _, n := range placed {
		if _, ok := promoted[n]; !ok {
			unplaced = append(unplaced, n)
		}
	}
	if pageLevel == 0 && len(unplaced) >= 2 {
		pageLevel = 1
	}
	if pageLevel > 0 {
		for _, n := range unplaced {
			promoted[n] = pageLevel
		}
	}
	if len(promoted) == 0 {
		return
	}

	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			l, ok := promoted[n]
			if !ok {
				return true
			}
			// A heading is set bold by the book's own stylesheet; the bold
			// carried from the source's says nothing more.
			unwrapCarried(n, atom.B)
			unwrapSmallCaps(n)
			tag := "h" + strconv.Itoa(l)
			n.Data, n.DataAtom = tag, atom.Lookup([]byte(tag))
			t.report.titlesFromLayout = append(t.report.titlesFromLayout, firstN(spacedText(n), 80))
			return false
		})
	}
}

// dropLayoutMarks takes out the marks the layout passes leave for each
// other.
func (t *mobiText) dropLayoutMarks() {
	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			removeAttr(n, pageTitleAttr)
			removeAttr(n, carriedAttr)
			return true
		})
	}
}

// titleText reports whether a line could be a title: short, and with a
// letter or a figure in it.
func titleText(text string) bool {
	text = strings.TrimSpace(collapseSpaces(strings.ReplaceAll(text, "\u00a0", " ")))
	if text == "" || utf8.RuneCountInString(text) > styledTitleChars || len(strings.Fields(text)) > styledTitleWords {
		return false
	}
	return strings.ContainsFunc(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

// ---------------------------------------------------------------------------
// Titles by their place on the page
// ---------------------------------------------------------------------------

// pageTitleAttr marks a line that opens a page the way a title does, for
// promoteLayoutTitles to weigh. It never reaches the book.
const pageTitleAttr = "data-koliber-page-title"

// markPageTitles marks the lines that open a page as a title does: short,
// centred, with space under them before the text begins. A page here is one
// the book's maker cut, a new file or a page break, not one a screen happens
// to fill, so its opening line is placed there on purpose. The space under
// it is the empty paragraphs a layout program writes for it; they are read
// here, before shaping drops them.
func (t *mobiText) markPageTitles(body *html.Node) {
	opening := true
	var candidate *html.Node
	walkElements(body, func(n *html.Node) bool {
		if isPageBreak(n) {
			opening, candidate = true, nil
			return false
		}
		if !isBlock(n) || hasBlockChild(n) {
			return true
		}
		text := strings.TrimSpace(strings.ReplaceAll(textOf(n), "\u00a0", " "))
		picture := findElement(n, atom.Img) != nil
		if candidate != nil {
			if text == "" && !picture {
				setAttr(candidate, pageTitleAttr, "")
			}
			candidate = nil
		}
		if opening && (text != "" || picture) {
			opening = false
			if !picture && headingLevel(n) == 0 && titleText(text) && !strings.ContainsAny(text[len(text)-1:], ".,;:") && t.centred(n) {
				candidate = n
			}
		}
		return false
	})
}

// centred reports whether a block is set centred.
func (t *mobiText) centred(n *html.Node) bool { return t.alignment(n) == "center" }

// alignment is how a block is set: left, center or right, by the
// stylesheets or by the old markup Mobipocket books use. Justified text is
// set from the left.
func (t *mobiText) alignment(n *html.Node) string {
	for x := n; x != nil && x.Type == html.ElementNode; x = x.Parent {
		if x.DataAtom == atom.Center {
			return "center"
		}
		v := t.css.property(x, "text-align")
		if v == "" {
			v = strings.ToLower(strings.TrimSpace(attrOf(x, "align")))
		}
		switch v {
		case "":
			continue
		case "center", "right":
			return v
		case "end":
			return "right"
		}
		return "left"
	}
	return "left"
}

// ---------------------------------------------------------------------------
// Italic, bold and small capitals
// ---------------------------------------------------------------------------

// carriedAttr marks the <i> and <b> written for the stylesheets' italic and
// bold, so a title made of a paragraph can shed the bold. It never reaches
// the book.
const carriedAttr = "data-koliber-carried"

// smallCapsClass is the class the converter reads as small capitals, the one
// Word's arrive with from pandoc.
const smallCapsClass = "smallcaps"

// carryTypeStyles writes the italic, the bold and the small capitals a book
// sets through its stylesheets into its text, as <i>, <b> and a span of the
// small capitals class. A book made in a layout program italicises the title
// of a work or a name with a class, and sets a sign or a headline read in the
// story in small capitals the same way, and that is all the text says of
// them; the rest of the stylesheets' typography is the book's own house
// style to set. Each is wrapped around the largest run set so that the
// markup does not already render: a whole paragraph when all of it is, the
// words that are when only they are.
func (t *mobiText) carryTypeStyles(body *html.Node) {
	italic := typeStyle{on: t.css.italic, renders: func(n *html.Node) bool {
		return n.DataAtom == atom.I || n.DataAtom == atom.Em
	}, tag: atom.I}
	bold := typeStyle{on: t.css.bold, renders: func(n *html.Node) bool {
		return n.DataAtom == atom.B || n.DataAtom == atom.Strong || headingLevel(n) > 0
	}, tag: atom.B}
	// A heading's small capitals, like its weight, are the book's own
	// setting of its titles.
	smallCaps := typeStyle{on: t.css.smallCaps, renders: func(n *html.Node) bool {
		return (n.DataAtom == atom.Span && hasClass(n, smallCapsClass)) || headingLevel(n) > 0
	}, tag: atom.Span, class: smallCapsClass}
	italic.carry(body, false, false)
	bold.carry(body, false, false)
	smallCaps.carry(body, false, false)
}

type typeStyle struct {
	// on reports whether an element is set in the style, given whether its
	// parent is.
	on func(n *html.Node, parent bool) bool
	// renders reports whether the markup sets an element in the style.
	renders func(n *html.Node) bool
	tag     atom.Atom
	// class is the class the wrapper carries, for a style no element of its
	// own renders.
	class string
}

// carry wraps the runs of n's children set in the style that the markup
// does not render so. Neighbours set alike share one wrapper, with the
// spaces between them; an element the markup renders in the style but the
// stylesheet sets otherwise ("<i>" set roman inside an italic line) is set
// as it shows.
func (s typeStyle) carry(n *html.Node, on, rendered bool) {
	var run []*html.Node
	needed := false
	flush := func() {
		// Spaces and line breaks at the ends stay outside.
		edge := func(k *html.Node) bool {
			return (k.Type == html.TextNode && strings.TrimSpace(k.Data) == "") ||
				(k.Type == html.ElementNode && k.DataAtom == atom.Br)
		}
		for len(run) > 0 && edge(run[0]) {
			run = run[1:]
		}
		for len(run) > 0 && edge(run[len(run)-1]) {
			run = run[:len(run)-1]
		}
		if needed && len(run) > 0 {
			w := s.wrapper()
			n.InsertBefore(w, run[0])
			for _, k := range run {
				n.RemoveChild(k)
				w.AppendChild(k)
			}
			// The markup's own elements of the kind inside it would only
			// repeat the wrapper.
			s.unwrapRendering(w)
		}
		run, needed = nil, false
	}
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		switch c.Type {
		case html.TextNode:
			switch {
			case strings.TrimSpace(c.Data) == "":
				if len(run) > 0 {
					run = append(run, c)
				}
			case on:
				run = append(run, c)
				needed = needed || !rendered
			default:
				flush()
			}
		case html.ElementNode:
			cOn := s.on(c, on)
			if !isBlock(c) && s.renders(c) && !cOn {
				// Set as it shows: a plain span, whose class still says
				// how.
				s.unrender(c)
			}
			cRendered := rendered || s.renders(c)
			all, need := s.coverage(c, cOn, cRendered)
			if !isBlock(c) && all && findElement(c, atom.Img) == nil {
				if need || len(run) > 0 || strings.TrimSpace(textOf(c)) != "" {
					run = append(run, c)
					needed = needed || need
				}
				break
			}
			flush()
			if need {
				s.carry(c, cOn, cRendered)
			}
		}
		c = next
	}
	flush()
}

// unrender makes an element that renders the style a plain span.
func (s typeStyle) unrender(n *html.Node) {
	if s.class == "" {
		n.Data, n.DataAtom = "span", atom.Span
		return
	}
	var kept []string
	for _, c := range strings.Fields(attrOf(n, "class")) {
		if c != s.class {
			kept = append(kept, c)
		}
	}
	setAttr(n, "class", strings.Join(kept, " "))
}

// coverage reports whether all the text under n is set in the style, and
// whether any of it is not yet rendered so.
func (s typeStyle) coverage(n *html.Node, on, rendered bool) (all, needed bool) {
	all = true
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case html.TextNode:
			if strings.TrimSpace(c.Data) == "" {
				continue
			}
			if !on {
				all = false
			} else if !rendered {
				needed = true
			}
		case html.ElementNode:
			a, nd := s.coverage(c, s.on(c, on), rendered || s.renders(c))
			all = all && a
			needed = needed || nd
		}
	}
	return all, needed
}

// unwrapRendering takes out the inline elements under n that render the
// style themselves.
func (s typeStyle) unwrapRendering(n *html.Node) {
	var found []*html.Node
	walkElements(n, func(x *html.Node) bool {
		if x != n && !isBlock(x) && s.renders(x) {
			found = append(found, x)
		}
		return true
	})
	for _, x := range found {
		unwrap(x)
	}
}

func (s typeStyle) wrapper() *html.Node {
	w := &html.Node{Type: html.ElementNode, Data: s.tag.String(), DataAtom: s.tag, Attr: []html.Attribute{{Key: carriedAttr}}}
	if s.class != "" {
		w.Attr = append(w.Attr, html.Attribute{Key: "class", Val: s.class})
	}
	return w
}

// unwrapCarried takes out the carried wrappers of one kind under n.
func unwrapCarried(n *html.Node, tag atom.Atom) {
	var found []*html.Node
	walkElements(n, func(x *html.Node) bool {
		if x.DataAtom == tag && hasAttr(x, carriedAttr) {
			found = append(found, x)
		}
		return true
	})
	for _, w := range found {
		unwrap(w)
	}
}

// unwrapSmallCaps takes the small capitals out of a title: how a book sets
// its titles is its own house style, and the edition sets them in its own.
func unwrapSmallCaps(n *html.Node) {
	var found []*html.Node
	walkElements(n, func(x *html.Node) bool {
		if x != n && x.DataAtom == atom.Span && hasClass(x, smallCapsClass) {
			found = append(found, x)
		}
		return true
	})
	for _, w := range found {
		unwrap(w)
	}
}

// unwrap puts an element's children in its place. Its id stays, as an
// empty span where it stood.
func unwrap(w *html.Node) {
	if w.Parent == nil {
		return
	}
	if id := attrOf(w, "id"); id != "" {
		w.Parent.InsertBefore(&html.Node{Type: html.ElementNode, Data: "span", DataAtom: atom.Span,
			Attr: []html.Attribute{{Key: "id", Val: id}}}, w)
	}
	for c := w.FirstChild; c != nil; {
		next := c.NextSibling
		w.RemoveChild(c)
		w.Parent.InsertBefore(c, w)
		c = next
	}
	detach(w)
}

// italic reports whether an element is set in italic.
func (c *mobiCSS) italic(n *html.Node, parent bool) bool {
	switch c.property(n, "font-style") {
	case "italic", "oblique":
		return true
	case "normal":
		return false
	case "inherit":
		return parent
	}
	switch n.DataAtom {
	case atom.I, atom.Em, atom.Cite, atom.Var, atom.Dfn, atom.Address:
		return true
	}
	return parent
}

// smallCaps reports whether an element is set in small capitals.
func (c *mobiCSS) smallCaps(n *html.Node, parent bool) bool {
	for _, name := range []string{"font-variant-caps", "font-variant"} {
		switch v := c.property(n, name); {
		case v == "":
		case v == "inherit":
			return parent
		default:
			return strings.Contains(v, "small-caps")
		}
	}
	return parent
}

// bold reports whether an element is set bold.
func (c *mobiCSS) bold(n *html.Node, parent bool) bool {
	switch v := c.property(n, "font-weight"); v {
	case "bold", "bolder":
		return true
	case "normal", "lighter":
		return false
	case "inherit":
		return parent
	default:
		if w, err := strconv.Atoi(v); err == nil {
			return w >= 600
		}
	}
	switch n.DataAtom {
	case atom.B, atom.Strong, atom.Th, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		return true
	}
	return parent
}
