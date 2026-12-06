package ebook

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/koliberal/koliber/ebook/mobiread"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Understanding a Kindle book.
//
// A Kindle book is finished HTML, written by whatever made it: KindleGen from
// a Word file, Calibre, an InDesign export. What it means is said in the
// markup and in the book's own table of contents, and that is what this
// reads, in the order the publisher would check it:
//
//   - The notes: a link to a passage that links back, or that starts with
//     the link's own number, is a note. The passage leaves the text for the
//     endnotes, the link becomes a note reference.
//   - The print pages: the cover, the title page, the copyright page and the
//     contents belong to the file's own edition. An ebook makes its own, so
//     they are left out and listed. A publisher may keep the title pages and
//     the copyright page: they are set aside while the text is read, and
//     placed back where they stood (printpages.go).
//   - The divisions: the table of contents says where each one starts and
//     what it is called. Headings it does not list are placed by their level
//     beside the ones it does. A book with no table of contents is divided by
//     its headings: the level that starts pages is the chapter. A book with
//     no titles at all is divided where it begins its text on a new page
//     (mobiuntitled.go).
//
// The markup itself is first put in the shape the converter reads: text that
// sits loose in a container is gathered into paragraphs, a page break nested
// in a container is lifted to the top, a picture standing alone becomes a
// figure. Everything that was decided is reported; nothing is dropped in
// silence.

// mobiText is a Kindle book read and understood.
type mobiText struct {
	src *mobiread.Book
	// reading is what the publisher chose about how the book is read.
	reading ReadOptions
	// css is what the book's stylesheets say about its classes.
	css *mobiCSS
	// bodies are the body of each document, in reading order.
	bodies []*html.Node

	notes []*mobiNote

	// divisions marks the nodes that open a division.
	divisions map[*html.Node]*mobiDivision
	// headings marks headings inside a division, by Word outline level.
	headings map[*html.Node]int
	// verses marks the elements that hold a poem.
	verses map[*html.Node]bool
	// hoisted are the pictures taken out of a title, placed after it.
	hoisted map[*html.Node][]*html.Node
	// subtitles are the lines a heading group sets under a title, and
	// subtitleOf marks them, so they are not placed again as text.
	subtitles  map[*html.Node][]*html.Node
	subtitleOf map[*html.Node]bool
	// printPages are the print pages kept, by the empty element left where
	// each stood while the text was read.
	printPages map[*html.Node]*mobiPrintPage
	// textStart is the first node of the first page of running text, and
	// afterCopyright the first of the first page after the copyright page
	// that opens the book, where a dedication can stand.
	textStart, afterCopyright *html.Node
	// textSize is the size most of the text is set in, which a kept title
	// page's lines are measured against.
	textSize float64
	// titles are the names the book goes by.
	titles []string
	// pageTitles are the lines placed on their page as a title is
	// (markPageTitles), whether or not they were made titles.
	pageTitles map[*html.Node]bool
	// shortLines are the lines of the short pages set apart as pages of
	// their own, and how each is set; textAfter marks where a chapter's
	// text begins after such a page (mobiuntitled.go). lineTextSize is the
	// size most of the text is set in, which those lines are measured
	// against.
	shortLines   map[*html.Node]printSetting
	textAfter    map[*html.Node]bool
	lineTextSize float64

	report mobiReport
}

// mobiPrintPage is a print page the publisher keeps.
type mobiPrintPage struct {
	reason string
	// afterText is set when the page stands after the text has begun, and
	// titleOnly when it says nothing but the book's title.
	afterText, titleOnly bool
	// named is the kind the book's own semantics give it, if any, and kind
	// the division it becomes, once every kept page is known.
	named, kind string
	nodes       []*html.Node
}

// mobiDivision is a division the book opens.
type mobiDivision struct {
	part bool
	// kind is the division the book's own semantics name: a section kind
	// such as dedication, or "notes" for the book's notes. Empty means a
	// chapter, or the kind its title names.
	kind string
	// topLevel marks a division that stands beside the parts rather than
	// inside one: the book's front and back matter.
	topLevel bool
	// visible is set when the node is the division's title as the book
	// shows it. Otherwise the node is where the division starts and label
	// is its title, from the table of contents.
	visible bool
	label   string
	// untitled marks a division the book gives no title: a chapter of a
	// book without titles, or one of its opening pages.
	untitled bool
}

// mobiNote is a note the text refers to.
type mobiNote struct {
	number int
	// body is the passage, taken out of the text.
	body []*html.Node
	// label is the reference's own text, "12" or "*".
	label string
	// backlinks are the links in the passage that lead back to the text.
	backlinks map[*html.Node]bool
	// refs are the references to it in the text.
	refs []*html.Node
}

// mobiExcluded is a print page left out of the book.
type mobiExcluded struct {
	reason string
	text   string
}

// mobiReport is what the reading found, for the publisher.
type mobiReport struct {
	excluded []mobiExcluded
	// kept are the print pages kept at the publisher's request.
	kept []mobiExcluded
	// fromContents counts divisions placed by the table of contents alone,
	// their titles taken from it because the text shows none.
	fromContents []string
	// tocDivisions counts divisions the table of contents named.
	tocDivisions int
	// contentsFromPage is set when the file gave no table of contents and
	// its printed contents page was read as one (mobicontents.go).
	contentsFromPage bool
	// titlesFromLayout are the titles read off the layout alone: their type
	// size or their place on the page.
	titlesFromLayout []string
	// untitled are the chapters of a book without titles, by their first
	// line.
	untitled []string
	// imagesWithoutAlt lists pictures with no description, by division.
	imagesWithoutAlt []Occurrence
	svgDrawings      int

	stats ManuscriptStats
}

// Exclusion reasons.
const (
	mobiExcludedCover     = "cover"
	mobiExcludedTitle     = printTitlePage
	mobiExcludedCopyright = printCopyrightPage
	mobiExcludedContents  = "contents"
)

// analyseMOBI understands a book. It changes the documents it is given.
func analyseMOBI(src *mobiread.Book, meta Metadata, reading ReadOptions) *mobiText {
	t := newMobiText(src)
	t.reading = reading
	t.shape()
	t.readPrintedContents()
	ids := t.index()
	t.findNotes(ids)
	pages := t.pages()
	t.excludePrintPages(pages, meta)
	t.keepReferencedNotes()
	t.promoteLayoutTitles()
	ids = t.index()
	t.findDivisions(ids, pages, meta)
	if !t.divideUntitled() {
		t.markDisplayPages()
	}
	t.settlePrintPages()
	t.hoistTitlePictures()
	t.makeFigures()
	t.findVerse()
	t.anchorLinkTargets(t.index())
	t.count()
	return t
}

func newMobiText(src *mobiread.Book) *mobiText {
	t := &mobiText{
		src:        src,
		css:        parseMobiCSS(src.Styles),
		divisions:  map[*html.Node]*mobiDivision{},
		headings:   map[*html.Node]int{},
		verses:     map[*html.Node]bool{},
		hoisted:    map[*html.Node][]*html.Node{},
		subtitles:  map[*html.Node][]*html.Node{},
		subtitleOf: map[*html.Node]bool{},
		printPages: map[*html.Node]*mobiPrintPage{},
		pageTitles: map[*html.Node]bool{},
		shortLines: map[*html.Node]printSetting{},
		textAfter:  map[*html.Node]bool{},
	}
	for _, p := range src.Parts {
		if body := findElement(p.Doc, atom.Body); body != nil {
			t.bodies = append(t.bodies, body)
		}
	}
	return t
}

// ---------------------------------------------------------------------------
// Shaping the markup
// ---------------------------------------------------------------------------

// shape puts the markup in the shape the converter reads.
func (t *mobiText) shape() {
	for _, body := range t.bodies {
		t.markPageBreaks(body)
		t.markPageTitles(body)
		t.carryTypeStyles(body)
		t.dropNonText(body)
		liftInlineWrappers(body)
		preformattedToParagraphs(body)
		collapseHTMLSpace(body)
		liftBlocksOutOfParagraphs(body)
		collapseQuoteChains(body)
		gatherParagraphs(body)
		liftPageBreaks(body)
		dropRedundantPageBreaks(body)
	}
}

// blockTags are the elements that stand as blocks.
var blockTags = map[string]bool{
	"p": true, "div": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"ul": true, "ol": true, "li": true, "dl": true, "dt": true, "dd": true,
	"table": true, "thead": true, "tbody": true, "tfoot": true, "tr": true, "td": true, "th": true,
	"caption": true, "colgroup": true, "col": true,
	"blockquote": true, "figure": true, "figcaption": true, "hr": true, "pre": true,
	"section": true, "article": true, "aside": true, "header": true, "footer": true, "nav": true,
	"main": true, "address": true, "center": true, "hgroup": true, "details": true, "summary": true,
	"body": true, "html": true,
	"mbp:section": true, "mbp:frameset": true, "mbp:frame": true, "mbp:slave-frame": true,
}

func isBlock(n *html.Node) bool {
	return n.Type == html.ElementNode && blockTags[n.Data]
}

// containers are the blocks whose loose text is gathered into paragraphs.
var containers = map[string]bool{
	"body": true, "div": true, "section": true, "article": true, "aside": true, "header": true,
	"footer": true, "nav": true, "main": true, "center": true, "blockquote": true, "li": true,
	"dt": true, "dd": true, "td": true, "th": true, "figure": true, "details": true, "address": true,
	"mbp:section": true, "mbp:frameset": true, "mbp:frame": true, "mbp:slave-frame": true,
}

// transparent are the containers that say nothing about their content: the
// placer reads through them.
var transparent = map[string]bool{
	"body": true, "html": true, "div": true, "section": true, "article": true, "main": true,
	"header": true, "footer": true, "center": true, "nav": true, "aside": true, "hgroup": true,
	"mbp:section": true, "mbp:frameset": true, "mbp:frame": true, "mbp:slave-frame": true,
}

// formatting are the inline elements whose meaning survives conversion.
var formatting = map[string]bool{
	"i": true, "em": true, "b": true, "strong": true, "sub": true, "sup": true, "code": true,
	"tt": true, "cite": true, "dfn": true, "var": true, "kbd": true, "samp": true,
}

// fileNameAlt matches a picture's description that is only an image file's
// name: "page 07.tif".
var fileNameAlt = regexp.MustCompile(`(?i)^[^/\\]+\.(tiff?|jpe?g|png|gif|bmp|psd|eps|ai|svg|webp|heic|pdf)$`)

// dropNonText removes what is not text and never will be: scripts, forms,
// media, and drawings. A drawing is counted, since it is lost.
func (t *mobiText) dropNonText(body *html.Node) {
	var doomed []*html.Node
	walkElements(body, func(n *html.Node) bool {
		switch n.Data {
		case "script", "style", "noscript", "template", "object", "embed", "iframe", "audio",
			"video", "form", "input", "button", "select", "textarea", "map", "head", "link", "meta", "title":
			doomed = append(doomed, n)
			return false
		case "svg":
			t.report.svgDrawings++
			doomed = append(doomed, n)
			return false
		case "img":
			// A picture whose data the file does not carry is gone; the
			// reader has counted it.
			if attrOf(n, "src") == "" {
				doomed = append(doomed, n)
			}
			// A layout program writes the name of the placed file where
			// the description goes. It describes nothing, and read aloud
			// it is noise: the picture has no description.
			if fileNameAlt.MatchString(strings.TrimSpace(attrOf(n, "alt"))) {
				setAttr(n, "alt", "")
			}
		}
		return true
	})
	for _, n := range doomed {
		detach(n)
	}
}

// liftInlineWrappers takes inline elements that hold blocks out of the way:
// <i><p>…</p></i> becomes <p><i>…</i></p>, and a <font> or a bare <span>
// around paragraphs simply goes. An id on a wrapper that goes is kept, as an
// empty span where the wrapper stood.
func liftInlineWrappers(body *html.Node) {
	// Each pass lifts the outermost wrappers; one nested in another is
	// lifted on the next. Nesting is bounded by the document's depth.
	for pass := 0; pass < 256; pass++ {
		var found []*html.Node
		walkElements(body, func(n *html.Node) bool {
			if !isBlock(n) && hasBlockChild(n) {
				found = append(found, n)
				return false
			}
			return true
		})
		if len(found) == 0 {
			return
		}
		for _, n := range found {
			liftWrapper(n)
		}
	}
}

// preformattedToParagraphs turns preformatted text into a paragraph whose
// lines keep their breaks. Books set summaries, epitaphs and letters this
// way to hold the lines; the spaces that indented them in a fixed-width
// face mean nothing in a book's own.
func preformattedToParagraphs(body *html.Node) {
	var pres []*html.Node
	walkElements(body, func(n *html.Node) bool {
		if n.DataAtom == atom.Pre {
			pres = append(pres, n)
			return false
		}
		return true
	})
	for _, pre := range pres {
		var texts []*html.Node
		var visit func(*html.Node)
		visit = func(n *html.Node) {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.TextNode {
					texts = append(texts, c)
				} else {
					visit(c)
				}
			}
		}
		visit(pre)
		for _, tn := range texts {
			lines := strings.Split(strings.ReplaceAll(tn.Data, "\r\n", "\n"), "\n")
			if len(lines) == 1 {
				continue
			}
			parent := tn.Parent
			for i, line := range lines {
				if i > 0 {
					parent.InsertBefore(&html.Node{Type: html.ElementNode, Data: "br", DataAtom: atom.Br}, tn)
				}
				if strings.TrimSpace(line) != "" {
					parent.InsertBefore(&html.Node{Type: html.TextNode, Data: strings.TrimLeft(line, " \t")}, tn)
				}
			}
			parent.RemoveChild(tn)
		}
		pre.Data, pre.DataAtom = "p", atom.P
	}
}

// htmlSpace is the white space HTML collapses: not the no-break space,
// which an author typed on purpose.
var htmlSpace = regexp.MustCompile(`[ \t\n\r\f]+`)

// collapseHTMLSpace reads the text's white space the way HTML does: a run
// of spaces, tabs and line ends is one space. The line ends of the file's
// own layout are not the author's.
func collapseHTMLSpace(body *html.Node) {
	var visit func(*html.Node)
	visit = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.TextNode {
				c.Data = htmlSpace.ReplaceAllString(c.Data, " ")
			} else {
				visit(c)
			}
		}
	}
	visit(body)
}

// liftBlocksOutOfParagraphs takes blocks out of paragraphs. A file without a doctype
// is read the way old browsers read it, where a table does not end the
// paragraph it starts in.
func liftBlocksOutOfParagraphs(body *html.Node) {
	var found []*html.Node
	walkElements(body, func(n *html.Node) bool {
		if n.DataAtom == atom.P && hasBlockChild(n) {
			found = append(found, n)
		}
		return true
	})
	for _, p := range found {
		parent := p.Parent
		if parent == nil {
			continue
		}
		cur := shallowCopy(p)
		if id := attrOf(p, "id"); id != "" {
			cur.Attr = append(cur.Attr, html.Attribute{Key: "id", Val: id})
		}
		for c := p.FirstChild; c != nil; {
			next := c.NextSibling
			p.RemoveChild(c)
			if isBlock(c) {
				if cur.FirstChild != nil {
					parent.InsertBefore(cur, p)
				}
				parent.InsertBefore(c, p)
				cur = shallowCopy(p)
			} else {
				cur.AppendChild(c)
			}
			c = next
		}
		if cur.FirstChild != nil {
			parent.InsertBefore(cur, p)
		}
		parent.RemoveChild(p)
	}
}

func hasBlockChild(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if isBlock(c) {
			return true
		}
	}
	return false
}

func liftWrapper(w *html.Node) {
	parent := w.Parent
	if parent == nil {
		return
	}
	keep := formatting[w.Data] || (w.Data == "a" && attrOf(w, "href") != "")
	if id := attrOf(w, "id"); id != "" {
		parent.InsertBefore(&html.Node{Type: html.ElementNode, Data: "span", DataAtom: atom.Span,
			Attr: []html.Attribute{{Key: "id", Val: id}}}, w)
	}
	var run []*html.Node
	flush := func() {
		if len(run) == 0 {
			return
		}
		if keep {
			c := shallowCopy(w)
			parent.InsertBefore(c, w)
			for _, r := range run {
				c.AppendChild(r)
			}
		} else {
			for _, r := range run {
				parent.InsertBefore(r, w)
			}
		}
		run = nil
	}
	for c := w.FirstChild; c != nil; {
		next := c.NextSibling
		w.RemoveChild(c)
		if isBlock(c) {
			flush()
			parent.InsertBefore(c, w)
			if keep {
				pushInto(c, w)
			}
		} else {
			run = append(run, c)
		}
		c = next
	}
	flush()
	parent.RemoveChild(w)
}

// pushInto wraps every run of inline content inside a block in a copy of an
// inline element, descending into the block's own blocks.
func pushInto(b, w *html.Node) {
	if b.Data == "hr" || b.Data == "col" || b.Data == "colgroup" {
		return
	}
	var run []*html.Node
	flush := func() {
		if len(run) == 0 {
			return
		}
		c := shallowCopy(w)
		b.InsertBefore(c, run[0])
		for _, r := range run {
			b.RemoveChild(r)
			c.AppendChild(r)
		}
		run = nil
	}
	for c := b.FirstChild; c != nil; {
		next := c.NextSibling
		if isBlock(c) {
			flush()
			pushInto(c, w)
		} else {
			run = append(run, c)
		}
		c = next
	}
	flush()
}

func shallowCopy(n *html.Node) *html.Node {
	c := &html.Node{Type: n.Type, Data: n.Data, DataAtom: n.DataAtom, Namespace: n.Namespace}
	for _, a := range n.Attr {
		if a.Key != "id" {
			c.Attr = append(c.Attr, a)
		}
	}
	return c
}

// collapseQuoteChains turns a quotation nested in nothing but another
// quotation into one. Calibre writes indents as stacks of them.
func collapseQuoteChains(body *html.Node) {
	var chains []*html.Node
	walkElements(body, func(n *html.Node) bool {
		if n.DataAtom == atom.Blockquote {
			chains = append(chains, n)
		}
		return true
	})
	for _, q := range chains {
		for {
			only := onlyElementChild(q)
			if only == nil || only.DataAtom != atom.Blockquote {
				break
			}
			for c := only.FirstChild; c != nil; {
				next := c.NextSibling
				only.RemoveChild(c)
				q.InsertBefore(c, only)
				c = next
			}
			q.RemoveChild(only)
		}
	}
}

// onlyElementChild returns n's single element child when n has nothing
// else but space.
func onlyElementChild(n *html.Node) *html.Node {
	var only *html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case html.TextNode:
			if strings.TrimSpace(c.Data) != "" {
				return nil
			}
		case html.ElementNode:
			if only != nil {
				return nil
			}
			only = c
		}
	}
	return only
}

// gatherParagraphs puts text that sits loose in a container into
// paragraphs: what a browser shows as one paragraph becomes one. A run that
// holds nothing but link targets stays as it is, between the blocks.
func gatherParagraphs(body *html.Node) {
	var conts []*html.Node
	walkElements(body, func(n *html.Node) bool {
		if containers[n.Data] {
			conts = append(conts, n)
		}
		return true
	})
	for _, c := range conts {
		gatherIn(c)
	}
}

func gatherIn(c *html.Node) {
	var run []*html.Node
	flush := func() {
		defer func() { run = nil }()
		if len(run) == 0 {
			return
		}
		switch runContent(run) {
		case runEmpty:
			for _, r := range run {
				c.RemoveChild(r)
			}
		case runAnchors:
			for _, r := range run {
				if r.Type != html.ElementNode {
					c.RemoveChild(r)
				}
			}
		case runText:
			p := &html.Node{Type: html.ElementNode, Data: "p", DataAtom: atom.P}
			c.InsertBefore(p, run[0])
			for _, r := range run {
				c.RemoveChild(r)
				p.AppendChild(r)
			}
		}
	}
	for ch := c.FirstChild; ch != nil; {
		next := ch.NextSibling
		if isBlock(ch) {
			flush()
		} else if ch.Type == html.TextNode || ch.Type == html.ElementNode {
			run = append(run, ch)
		}
		ch = next
	}
	flush()
}

type runKind int

const (
	runEmpty runKind = iota
	runAnchors
	runText
)

// runContent says what a run of inline nodes holds: text or a picture,
// only link targets, or nothing.
func runContent(run []*html.Node) runKind {
	kind := runEmpty
	for _, r := range run {
		if hasContent(r) {
			return runText
		}
		if r.Type == html.ElementNode && hasID(r) {
			kind = runAnchors
		}
	}
	return kind
}

func hasID(n *html.Node) bool {
	found := false
	walkElements(n, func(x *html.Node) bool {
		if attrOf(x, "id") != "" {
			found = true
		}
		return !found
	})
	return found
}

// hasContent reports whether a node holds text or a picture.
func hasContent(n *html.Node) bool {
	if n.Type == html.TextNode {
		return strings.TrimSpace(strings.ReplaceAll(n.Data, " ", " ")) != ""
	}
	if n.Type != html.ElementNode {
		return false
	}
	if n.DataAtom == atom.Img {
		return true
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if hasContent(c) {
			return true
		}
	}
	return false
}

func isPageBreak(n *html.Node) bool {
	return n.Type == html.ElementNode && n.DataAtom == atom.Hr && hasAttr(n, mobiread.PageBreakAttr)
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

// liftPageBreaks brings every page break up to the top of the document by
// splitting the containers around it, so pages can be told apart. A break
// inside a table or a list stays where it is.
func liftPageBreaks(body *html.Node) {
	var breaks []*html.Node
	walkElements(body, func(n *html.Node) bool {
		if isPageBreak(n) {
			breaks = append(breaks, n)
		}
		return true
	})
	for _, br := range breaks {
		// A break that stood in an emptied remainder went with it: nothing
		// stood between it and the break lifted before it.
		if !isAncestor(body, br) {
			continue
		}
		for br.Parent != nil && br.Parent != body && transparent[br.Parent.Data] {
			parent := br.Parent
			after := shallowCopy(parent)
			for c := br.NextSibling; c != nil; {
				next := c.NextSibling
				parent.RemoveChild(c)
				after.AppendChild(c)
				c = next
			}
			parent.RemoveChild(br)
			grand := parent.Parent
			grand.InsertBefore(br, parent.NextSibling)
			grand.InsertBefore(after, br.NextSibling)
			if !hasContent(parent) && !hasID(parent) {
				grand.RemoveChild(parent)
			}
			if !hasContent(after) && !hasID(after) {
				grand.RemoveChild(after)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Ids and links
// ---------------------------------------------------------------------------

// index maps every id in the book onto its element.
func (t *mobiText) index() map[string]*html.Node {
	ids := map[string]*html.Node{}
	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			if id := attrOf(n, "id"); id != "" {
				ids[id] = n
			}
			return true
		})
	}
	return ids
}

// internalLinks lists the links to a place in the book, in reading order.
func (t *mobiText) internalLinks() []*html.Node {
	var out []*html.Node
	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			if n.DataAtom == atom.A && strings.HasPrefix(attrOf(n, "href"), "#") {
				out = append(out, n)
			}
			return true
		})
	}
	return out
}

func targetOf(link *html.Node, ids map[string]*html.Node) *html.Node {
	href := attrOf(link, "href")
	if !strings.HasPrefix(href, "#") {
		return nil
	}
	n := ids[href[1:]]
	if n == nil || !attached(n) {
		return nil
	}
	return n
}

// attached reports whether a node is still in a document.
func attached(n *html.Node) bool {
	for ; n != nil; n = n.Parent {
		if n.Type == html.DocumentNode {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Notes
// ---------------------------------------------------------------------------

// noteLabel is the text of a note reference: a number, a letter after it,
// a roman numeral or a printer's mark, bracketed or not.
var noteLabel = regexp.MustCompile(`^[\[(]?\s*([0-9]{1,4}[a-z]?|[ivxlcdm]{1,7}|[*†‡§¶#]{1,3})\s*[\])]?$`)

func (t *mobiText) findNotes(ids map[string]*html.Node) {
	links := t.internalLinks()
	targeted := map[*html.Node]bool{}
	for _, l := range links {
		if n := targetOf(l, ids); n != nil {
			targeted[n] = true
		}
	}
	byBody := map[*html.Node]*mobiNote{}
	byTarget := map[*html.Node]*mobiNote{}
	for _, a := range links {
		if !attached(a) {
			// It was inside a note taken out already.
			continue
		}
		// A second reference to a note already taken out of the text.
		if n := ids[strings.TrimPrefix(attrOf(a, "href"), "#")]; n != nil && byTarget[n] != nil {
			note := byTarget[n]
			note.refs = append(note.refs, a)
			makeNoteRef(a, note.number)
			continue
		}
		target := targetOf(a, ids)
		if target == nil {
			continue
		}
		body := noteBody(target, targeted)
		if len(body) == 0 || containsNode(body, a) {
			continue
		}
		main := body[len(body)-1]
		note := byBody[main]
		if note == nil {
			label := strings.TrimSpace(textOf(a))
			backlinks := map[*html.Node]bool{}
			for _, part := range body {
				walkElements(part, func(l *html.Node) bool {
					if l.DataAtom == atom.A {
						if r := targetOf(l, ids); r != nil && leadsTo(r, a) {
							backlinks[l] = true
						}
					}
					return true
				})
			}
			// A note is referred to by its number or its mark. A link with
			// other words, even one that has a way back, is a link: a
			// picture opened large, a cross-reference.
			explicit := strings.Contains(attrOf(a, "epub:type"), "noteref") || strings.EqualFold(attrOf(a, "role"), "doc-noteref")
			labelled := noteLabel.MatchString(label)
			numbered := labelled && startsWithLabel(textOf(main), label)
			if !explicit && !(labelled && (len(backlinks) > 0 || numbered)) {
				continue
			}
			note = &mobiNote{number: len(t.notes) + 1, body: body, label: label, backlinks: backlinks}
			t.notes = append(t.notes, note)
			byBody[main] = note
			for _, part := range body {
				detach(part)
			}
		}
		byTarget[target] = note
		note.refs = append(note.refs, a)
		makeNoteRef(a, note.number)
	}
}

// noteBody finds the passage a link leads to: the block holding its target,
// past any empty block the target sits in alone, widened to the note's own
// container when the book wraps each note in one.
func noteBody(target *html.Node, targeted map[*html.Node]bool) []*html.Node {
	b := blockOf(target)
	// A marker standing between blocks marks the block after it, not the
	// section around it.
	if b == nil || b == target.Parent && containers[b.Data] && !hasContent(target) {
		b = nextBlock(target)
	}
	var skipped []*html.Node
	for b != nil && !hasContent(b) {
		skipped = append(skipped, b)
		b = nextBlock(b)
	}
	if b == nil || b.DataAtom == atom.Body {
		return nil
	}
	// A heading is never a note: a link to it is a cross-reference.
	if headingLevel(b) > 0 {
		return nil
	}
	for {
		parent := b.Parent
		if parent == nil || parent.DataAtom == atom.Body || !noteContainer(parent) {
			break
		}
		// The container of one note holds no heading and no other note:
		// one that does is the book's notes, all of them.
		if holdsOtherTarget(parent, b, targeted) || holdsHeading(parent) {
			break
		}
		b = parent
	}
	return append(skipped, b)
}

// noteContainer reports whether an element is how a book wraps one note:
// a list item, an aside, or a block named a note or a footnote. A block
// named for notes in the plural holds them all.
func noteContainer(n *html.Node) bool {
	switch n.Data {
	case "aside", "li":
		return true
	case "div", "section", "p", "blockquote":
		for _, w := range strings.Fields(strings.ToLower(attrOf(n, "epub:type") + " " + attrOf(n, "role") + " " + attrOf(n, "class"))) {
			if strings.HasSuffix(w, "notes") {
				continue
			}
			if strings.Contains(w, "note") || strings.Contains(w, "foot") {
				return true
			}
		}
	}
	return false
}

func holdsHeading(n *html.Node) bool {
	found := false
	walkElements(n, func(x *html.Node) bool {
		if headingLevel(x) > 0 {
			found = true
		}
		return !found
	})
	return found
}

func holdsOtherTarget(container, own *html.Node, targeted map[*html.Node]bool) bool {
	found := false
	walkElements(container, func(n *html.Node) bool {
		if n == own {
			return false
		}
		if targeted[n] {
			found = true
		}
		return !found
	})
	return found
}

// blockOf is the nearest block holding n, n itself when it is one.
func blockOf(n *html.Node) *html.Node {
	for x := n; x != nil; x = x.Parent {
		if isBlock(x) {
			return x
		}
	}
	return nil
}

// nextBlock is the block that follows n, n's next sibling or, at the end of
// its container, the container's.
func nextBlock(n *html.Node) *html.Node {
	for x := n; x != nil && x.DataAtom != atom.Body; x = x.Parent {
		for s := x.NextSibling; s != nil; s = s.NextSibling {
			if isBlock(s) {
				return s
			}
			if hasContent(s) {
				return nil
			}
		}
	}
	return nil
}

// leadsTo reports whether a link target is the place of a note reference:
// the reference itself, something holding it, or an empty marker right in
// front of it.
func leadsTo(target, ref *html.Node) bool {
	if target == ref || isAncestor(target, ref) || isAncestor(ref, target) {
		return true
	}
	// The first content after the target must be the reference.
	n := target
	for steps := 0; steps < 64; steps++ {
		n = nextInOrder(n, target)
		if n == nil {
			return false
		}
		if n == ref || isAncestor(ref, n) {
			return true
		}
		if n.Type == html.TextNode && strings.TrimSpace(n.Data) != "" {
			return false
		}
		if n.Type == html.ElementNode && n.DataAtom == atom.Img {
			return false
		}
	}
	return false
}

// nextInOrder is the node after n in document order, not descending into
// skip.
func nextInOrder(n, skip *html.Node) *html.Node {
	if n != skip && n.FirstChild != nil {
		return n.FirstChild
	}
	for x := n; x != nil; x = x.Parent {
		if x.NextSibling != nil {
			return x.NextSibling
		}
	}
	return nil
}

func isAncestor(a, n *html.Node) bool {
	for x := n.Parent; x != nil; x = x.Parent {
		if x == a {
			return true
		}
	}
	return false
}

func containsNode(roots []*html.Node, n *html.Node) bool {
	for _, r := range roots {
		if r == n || isAncestor(r, n) {
			return true
		}
	}
	return false
}

func startsWithLabel(text, label string) bool {
	core := strings.Trim(label, "[]() ")
	text = strings.TrimLeft(strings.TrimSpace(text), "[( ")
	if core == "" || !strings.HasPrefix(text, core) {
		return false
	}
	rest := strings.TrimPrefix(text, core)
	if rest == "" {
		return true
	}
	r := []rune(rest)[0]
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

// keepReferencedNotes drops the notes whose every reference stood on a
// print page that was left out, and numbers the rest again in order.
func (t *mobiText) keepReferencedNotes() {
	var kept []*mobiNote
	for _, n := range t.notes {
		var refs []*html.Node
		for _, r := range n.refs {
			if attached(r) {
				refs = append(refs, r)
			}
		}
		if len(refs) == 0 {
			continue
		}
		n.refs = refs
		kept = append(kept, n)
	}
	t.notes = kept
	for i, n := range t.notes {
		n.number = i + 1
		for _, r := range n.refs {
			makeNoteRef(r, n.number)
		}
	}
}

// mobiNoteID is the fragment a note reference names, for the converter.
func mobiNoteID(n int) string { return "kolibook-note-" + strconv.Itoa(n) }

// makeNoteRef turns a link into a reference to note n. A superscript or
// span holding nothing but the link goes: the reference carries its own
// semantics and the stylesheet raises it.
func makeNoteRef(a *html.Node, n int) {
	for c := a.FirstChild; c != nil; {
		next := c.NextSibling
		a.RemoveChild(c)
		c = next
	}
	a.AppendChild(&html.Node{Type: html.TextNode, Data: strconv.Itoa(n)})
	a.Attr = []html.Attribute{{Key: "href", Val: "#" + mobiNoteID(n)}, {Key: "class", Val: "footnote-ref"}}
	for {
		w := a.Parent
		if w == nil || w.Type != html.ElementNode {
			return
		}
		switch w.Data {
		case "sup", "span", "small", "font", "u":
		default:
			return
		}
		if onlyElementChild(w) != a {
			return
		}
		w.RemoveChild(a)
		w.Parent.InsertBefore(a, w)
		w.Parent.RemoveChild(w)
	}
}

// ---------------------------------------------------------------------------
// Print pages
// ---------------------------------------------------------------------------

// mobiPage is a run of top-level nodes between page breaks: one printed
// page of the file's own edition, or one of its documents.
type mobiPage struct {
	nodes []*html.Node
}

func (t *mobiText) pages() []*mobiPage {
	var out []*mobiPage
	for _, body := range t.bodies {
		cur := &mobiPage{}
		for c := body.FirstChild; c != nil; c = c.NextSibling {
			if isPageBreak(c) {
				if len(cur.nodes) > 0 {
					out = append(out, cur)
				}
				cur = &mobiPage{}
				continue
			}
			cur.nodes = append(cur.nodes, c)
		}
		if len(cur.nodes) > 0 {
			out = append(out, cur)
		}
	}
	return out
}

func (p *mobiPage) text() string {
	var b strings.Builder
	for _, n := range p.nodes {
		b.WriteString(spacedText(n))
		b.WriteByte(' ')
	}
	return strings.TrimSpace(collapseSpaces(b.String()))
}

// links describes a page's links into the book: how many there are, how
// many lead to the start of a division, and how much of the page's text
// stands in the lines that carry them.
func (p *mobiPage) links(ids map[string]*html.Node, starts map[*html.Node]bool) (count, toStarts int, lineShare float64) {
	total := len([]rune(p.text()))
	if total == 0 {
		return 0, 0, 0
	}
	lines := map[*html.Node]bool{}
	for _, n := range p.nodes {
		walkElements(n, func(x *html.Node) bool {
			if x.DataAtom != atom.A || !strings.HasPrefix(attrOf(x, "href"), "#") {
				return true
			}
			count++
			if target := ids[attrOf(x, "href")[1:]]; target != nil && leadsToDivision(target, starts) {
				toStarts++
			}
			if line := lineOf(x); line != nil {
				lines[line] = true
			}
			return false
		})
	}
	inLines := 0
	for line := range lines {
		inLines += len([]rune(strings.TrimSpace(collapseSpaces(textOf(line)))))
	}
	return count, toStarts, float64(inLines) / float64(total)
}

// lineOf is the line of a contents page a link stands in: its table row,
// or else its paragraph or list item. A row is the line even when its cells
// hold paragraphs: the number in one cell, the title in the next.
func lineOf(n *html.Node) *html.Node {
	var line *html.Node
	for x := n.Parent; x != nil && x.DataAtom != atom.Body; x = x.Parent {
		switch x.DataAtom {
		case atom.Tr:
			return x
		case atom.P, atom.Li, atom.Dt, atom.Dd, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Div, atom.Blockquote:
			if line == nil {
				line = x
			}
		}
	}
	return line
}

// leadsToDivision reports whether a link target opens a division: the
// table of contents names it, or a heading follows it.
func leadsToDivision(target *html.Node, starts map[*html.Node]bool) bool {
	if starts[target] {
		return true
	}
	for x := target; x != nil; x = x.Parent {
		if headingLevel(x) > 0 {
			return true
		}
	}
	return titleNode(target, "") != nil && headingLevel(titleNode(target, "")) > 0
}

func (p *mobiPage) holds(n *html.Node) bool { return containsNode(p.nodes, n) }

func (p *mobiPage) longestBlock() int {
	longest := 0
	for _, n := range p.nodes {
		walkElements(n, func(x *html.Node) bool {
			if x.DataAtom == atom.P || headingLevel(x) > 0 {
				if l := len([]rune(textOf(x))); l > longest {
					longest = l
				}
				return false
			}
			return true
		})
	}
	return longest
}

// frontPageChars is how much text a page may hold and still be one of the
// printed edition's opening pages. The first page longer than this is where
// the text begins.
const frontPageChars = 1500

var copyrightMarks = []string{"©", "copyright", "isbn", "all rights reserved", "të gjitha të drejtat", "te gjitha te drejtat", "të drejtat e autorit"}

func (t *mobiText) excludePrintPages(pages []*mobiPage, meta Metadata) {
	titles := t.bookTitles(meta)
	t.titles = titles
	guideTOC := map[*html.Node]bool{}
	ids := t.index()
	for _, g := range t.src.Guide {
		if g.Type == "toc" && g.Target != "" {
			if n := ids[g.Target]; n != nil {
				guideTOC[n] = true
			}
		}
	}
	// Entries of the table of contents that name the book itself point at
	// its title page, wherever that is: the first entries, or the one that
	// holds all the others.
	titleTargets := map[*html.Node]bool{}
	for i, e := range t.src.TOC {
		wraps := i+1 < len(t.src.TOC) && hasTOCChildren(t.src.TOC, i)
		if (i < 3 || wraps) && e.Depth == 0 && e.Target != "" && matchesAny(e.Title, titles) {
			if n := ids[e.Target]; n != nil {
				titleTargets[n] = true
			}
		}
	}

	starts := map[*html.Node]bool{}
	for _, e := range t.src.TOC {
		if n := ids[e.Target]; n != nil {
			starts[n] = true
		}
	}

	front, copyright := true, false
	for _, p := range pages {
		text := p.text()
		links, toStarts, lineShare := p.links(ids, starts)
		holdsGuideTOC := false
		for n := range guideTOC {
			if p.holds(n) {
				holdsGuideTOC = true
			}
		}
		// A contents page is lines of links to where divisions start; an
		// index is lines of links to anywhere, and stays.
		contents := links >= 3 && 10*toStarts >= 6*links &&
			(lineShare >= 0.6 || (holdsGuideTOC && lineShare >= 0.4))
		reason := ""
		switch {
		case t.printSemantics(p) != "":
			reason = t.printSemantics(p)
		case contents:
			reason = mobiExcludedContents
		case front && text == "" && t.holdsCover(p):
			reason = mobiExcludedCover
		case (front || t.holdsAny(p, titleTargets)) && t.isTitlePage(p, text, titles):
			reason = mobiExcludedTitle
		case front && len([]rune(text)) <= 2500 && hasCopyrightMark(text):
			reason = mobiExcludedCopyright
		case len([]rune(text)) <= 2500 && rightsPageTitle(p):
			reason = mobiExcludedCopyright
		}
		if reason == "" {
			if front && copyright && t.afterCopyright == nil {
				t.afterCopyright = p.nodes[0]
			}
			if front && len([]rune(text)) >= frontPageChars {
				front = false
				t.textStart = p.nodes[0]
			}
			continue
		}
		copyright = copyright || (front && reason == mobiExcludedCopyright)
		t.leaveOut(p.nodes, reason, text, !front)
	}
}

// printPageAttr marks the empty element a kept print page leaves where it
// stood. It never reaches the book.
const printPageAttr = "data-koliber-print-page"

// leaveOut takes a print page out of the text: out of the book, or, when the
// publisher keeps such pages, aside until the text is placed.
func (t *mobiText) leaveOut(nodes []*html.Node, reason, text string, afterText bool) {
	entry := mobiExcluded{reason: reason, text: firstN(text, 120)}
	if !t.reading.KeepPrintPages || !keepsPrintPage(reason) {
		t.report.excluded = append(t.report.excluded, entry)
		for _, n := range nodes {
			detach(n)
		}
		return
	}
	mark := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div, Attr: []html.Attribute{{Key: printPageAttr}}}
	nodes[0].Parent.InsertBefore(mark, nodes[0])
	for _, n := range nodes {
		detach(n)
	}
	t.printPages[mark] = &mobiPrintPage{
		reason: reason, afterText: afterText, titleOnly: titleOnly(text, t.titles),
		named: namedPrintKind(nodes), nodes: nodes,
	}
	t.report.kept = append(t.report.kept, entry)
}

// namedPrintKind is the kind of print page the book's own semantics give
// the page these nodes make, or "". A copyright page is a rights page or a
// colophon by where it stands.
func namedPrintKind(nodes []*html.Node) string {
	for _, n := range nodes {
		if !hasContent(n) {
			continue
		}
		first := n
		if first.Type == html.ElementNode {
			if b := firstTextBlock(first); b != nil {
				first = b
			}
		}
		switch semanticWord(first) {
		case "titlepage":
			return keptTitle
		case "halftitlepage":
			return keptHalfTitle
		case "imprint":
			return keptImprint
		case "colophon":
			return keptColophon
		}
		return ""
	}
	return ""
}

// settlePrintPages decides what each kept page is, now that all are known.
func (t *mobiText) settlePrintPages() {
	var pages []*mobiPrintPage
	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			if pg := t.printPages[n]; pg != nil {
				pages = append(pages, pg)
			}
			return true
		})
	}
	kept := make([]keptPage, len(pages))
	for i, pg := range pages {
		kept[i] = keptPage{reason: pg.reason, afterText: pg.afterText, titleOnly: pg.titleOnly}
	}
	for i, kind := range keptKinds(kept) {
		pages[i].kind = kind
		// What the book calls a page is what it is.
		if pages[i].named != "" {
			pages[i].kind = pages[i].named
		}
	}
	if len(pages) > 0 {
		_, t.textSize = t.paragraphs()
	}
}

// precedes reports whether a comes before b in reading order.
func (t *mobiText) precedes(a, b *html.Node) bool {
	if a == nil || b == nil {
		return false
	}
	seenA, found := false, false
	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			switch {
			case found:
			case n == a:
				seenA = true
			case n == b:
				found = true
			}
			return !found
		})
		if found {
			break
		}
	}
	return found && seenA
}

func hasTOCChildren(toc []mobiread.TOCEntry, i int) bool {
	for _, e := range toc {
		if e.Parent == i {
			return true
		}
	}
	return false
}

// printSemantics is the print page a page says it is, when the book carries
// the semantics of its sections and the page holds nothing else.
func (t *mobiText) printSemantics(p *mobiPage) string {
	reason := ""
	for _, n := range p.nodes {
		if !hasContent(n) {
			continue
		}
		first := n
		if first.Type == html.ElementNode {
			if b := firstTextBlock(first); b != nil {
				first = b
			}
		}
		k := semanticKind(first)
		if !strings.HasPrefix(k, "print:") {
			return ""
		}
		reason = strings.TrimPrefix(k, "print:")
	}
	return reason
}

// rightsPageTitles are the headings of an edition's rights and credits
// pages, which belong to that edition and not to this one.
var rightsPageTitles = map[string]bool{
	"imprint": true, "colophon": true, "uncopyright": true, "copyright": true, "copyright page": true,
	"kolofon": true, "kolofoni": true, "të drejtat": true, "te drejtat": true, "të drejtat e autorit": true,
}

// rightsPageTitle reports whether a page is headed as a rights page.
func rightsPageTitle(p *mobiPage) bool {
	for _, n := range p.nodes {
		if b := firstTextBlock(n); b != nil {
			return headingLevel(b) > 0 && rightsPageTitles[matchKey(textOf(b))]
		}
	}
	return false
}

func (t *mobiText) holdsAny(p *mobiPage, nodes map[*html.Node]bool) bool {
	for n := range nodes {
		if p.holds(n) {
			return true
		}
	}
	return false
}

func (t *mobiText) holdsCover(p *mobiPage) bool {
	if t.src.Cover == nil {
		return false
	}
	found := false
	for _, n := range p.nodes {
		walkElements(n, func(x *html.Node) bool {
			if x.DataAtom == atom.Img && attrOf(x, "src") == t.src.Cover.Name {
				found = true
			}
			return !found
		})
	}
	return found
}

// isTitlePage reports whether a page says little more than the book's
// title and who wrote it.
func (t *mobiText) isTitlePage(p *mobiPage, text string, titles []string) bool {
	// A title page set as a picture says what it is in its description.
	for _, n := range p.nodes {
		walkElements(n, func(x *html.Node) bool {
			if x.DataAtom == atom.Img {
				text += " " + attrOf(x, "alt")
			}
			return true
		})
	}
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > 600 || p.longestBlock() > 300 {
		return false
	}
	// A list of the author's books, or of a series' volumes, names this one
	// among them.
	if alsoByLine(text) || seriesList(lineTexts(p.nodes)) {
		return false
	}
	norm := matchKey(text)
	for _, title := range titles {
		if k := matchKey(title); k != "" && strings.Contains(norm, k) {
			return true
		}
	}
	return false
}

// mainTitle is a title without what follows its first colon or semicolon:
// "Frankenstein" for "Frankenstein: Or, the Modern Prometheus".
func mainTitle(s string) string {
	if i := strings.IndexAny(s, ":;"); i > 0 {
		return strings.TrimSpace(s[:i])
	}
	return ""
}

// bookTitles are the names the book goes by: the publisher's title and the
// file's own.
func (t *mobiText) bookTitles(meta Metadata) []string {
	var out []string
	for _, s := range []string{meta.Title, t.src.Meta.Title} {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
			if m := mainTitle(s); m != "" {
				out = append(out, m)
			}
		}
	}
	return out
}

func hasCopyrightMark(text string) bool {
	lower := strings.ToLower(text)
	for _, m := range copyrightMarks {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}

// matchKey reduces text to its letters and digits, lower case, words
// separated by single spaces, so "CHAPTER I.  Down the Rabbit-Hole" and
// "Chapter I. Down the Rabbit-Hole" compare equal.
func matchKey(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		case unicode.IsSpace(r) || unicode.IsPunct(r):
			space = true
		}
	}
	return b.String()
}

// sameTitle reports whether two texts name the same thing: equal, or one
// holding the other where the shorter is at least half the longer.
func sameTitle(a, b string) bool {
	ka, kb := matchKey(a), matchKey(b)
	if ka == "" || kb == "" {
		return false
	}
	if ka == kb {
		return true
	}
	if len(ka) > len(kb) {
		ka, kb = kb, ka
	}
	return len(ka) >= 3 && strings.Contains(kb, ka) && 2*len(ka) >= len(kb)
}

func matchesAny(s string, titles []string) bool {
	for _, t := range titles {
		if sameTitle(s, t) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Pictures and poems
// ---------------------------------------------------------------------------

// hoistTitlePictures takes the pictures out of division titles and
// headings: a title is text, and the picture that decorates it stands under
// it as a figure.
func (t *mobiText) hoistTitlePictures() {
	take := func(n *html.Node) {
		// A title set as a picture of its words is the picture, and its
		// description is the title's text.
		if strings.TrimSpace(textOf(n)) == "" {
			return
		}
		var imgs []*html.Node
		walkElements(n, func(x *html.Node) bool {
			if x.DataAtom == atom.Img {
				imgs = append(imgs, x)
			}
			return true
		})
		for _, img := range imgs {
			detach(img)
		}
		if len(imgs) > 0 {
			t.hoisted[n] = imgs
		}
	}
	for n, d := range t.divisions {
		if d.visible {
			take(n)
		}
	}
	for n := range t.headings {
		take(n)
	}
}

// makeFigures turns a block that holds one picture and, at most, its
// caption into a figure.
func (t *mobiText) makeFigures() {
	var blocks []*html.Node
	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			switch n.Data {
			case "p", "div", "center", "figure":
				// A line of a short page is set as it stands.
				_, short := t.shortLines[n]
				if t.divisions[n] == nil && t.headings[n] == 0 && !short && !t.textAfter[n] {
					blocks = append(blocks, n)
				}
			}
			return true
		})
	}
	// Innermost first, so a picture in a paragraph in a figure division
	// becomes one figure, not two.
	for i := len(blocks) - 1; i >= 0; i-- {
		b := blocks[i]
		if !attached(b) {
			continue
		}
		var imgs []*html.Node
		var captions []*html.Node
		loose := false
		var visit func(*html.Node)
		visit = func(n *html.Node) {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				switch {
				case c.Type == html.TextNode:
					if strings.TrimSpace(strings.ReplaceAll(c.Data, " ", " ")) != "" {
						loose = true
					}
				case c.Type != html.ElementNode:
				case c.DataAtom == atom.Img:
					imgs = append(imgs, c)
				case isCaption(c):
					captions = append(captions, c)
				default:
					visit(c)
				}
			}
		}
		visit(b)
		if len(imgs) != 1 || loose {
			continue
		}
		fig := &html.Node{Type: html.ElementNode, Data: "figure", DataAtom: atom.Figure}
		// Link targets inside stay, in front of the figure.
		walkElements(b, func(x *html.Node) bool {
			if id := attrOf(x, "id"); id != "" {
				b.Parent.InsertBefore(&html.Node{Type: html.ElementNode, Data: "span", DataAtom: atom.Span,
					Attr: []html.Attribute{{Key: "id", Val: id}}}, b)
				removeAttr(x, "id")
			}
			return true
		})
		img := imgs[0]
		detach(img)
		fig.AppendChild(img)
		if len(captions) > 0 {
			fc := &html.Node{Type: html.ElementNode, Data: "figcaption", DataAtom: atom.Figcaption}
			for i, c := range captions {
				if i > 0 {
					fc.AppendChild(&html.Node{Type: html.ElementNode, Data: "br", DataAtom: atom.Br})
				}
				for _, line := range captionLines(c) {
					fc.AppendChild(line)
				}
			}
			fig.AppendChild(fc)
		}
		b.Parent.InsertBefore(fig, b)
		detach(b)
	}
}

func isCaption(n *html.Node) bool {
	if n.DataAtom == atom.Figcaption || n.DataAtom == atom.Caption {
		return true
	}
	t := strings.ToLower(attrOf(n, "class") + " " + attrOf(n, "role") + " " + attrOf(n, "epub:type"))
	return strings.Contains(t, "caption")
}

// captionLines takes a caption's content out as inline nodes, its
// paragraphs separated by line breaks.
func captionLines(c *html.Node) []*html.Node {
	var out []*html.Node
	var paras []*html.Node
	walkElements(c, func(x *html.Node) bool {
		if x != c && x.DataAtom == atom.P {
			paras = append(paras, x)
			return false
		}
		return true
	})
	if len(paras) == 0 {
		paras = []*html.Node{c}
	}
	for i, p := range paras {
		if i > 0 {
			out = append(out, &html.Node{Type: html.ElementNode, Data: "br", DataAtom: atom.Br})
		}
		for ch := p.FirstChild; ch != nil; {
			next := ch.NextSibling
			p.RemoveChild(ch)
			out = append(out, ch)
			ch = next
		}
	}
	return out
}

var verseClass = regexp.MustCompile(`(?i)(^|[\s_-])(poem|poetry|verse|stanza)s?($|[\s_-])`)

// findVerse marks the elements a book says hold poetry.
func (t *mobiText) findVerse() {
	for _, body := range t.bodies {
		walkElements(body, func(n *html.Node) bool {
			if !isBlock(n) || n.DataAtom == atom.Body {
				return true
			}
			sem := attrOf(n, "epub:type")
			if strings.Contains(sem, "z3998:poem") || strings.Contains(sem, "z3998:verse") || verseClass.MatchString(attrOf(n, "class")) {
				if !t.holdsMarks(n) {
					t.verses[n] = true
					return false
				}
				// A poem that holds its own title: its stanzas are the
				// blocks beside the title.
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					if isBlock(c) && hasContent(c) && !t.holdsMarks(c) && !t.subtitleOf[c] && headingLevel(c) == 0 && c.DataAtom != atom.Hgroup && c.DataAtom != atom.Header {
						t.verses[c] = true
					}
				}
				return false
			}
			return true
		})
	}
}

// holdsMarks reports whether a division or a heading starts inside n.
func (t *mobiText) holdsMarks(n *html.Node) bool {
	found := false
	walkElements(n, func(x *html.Node) bool {
		if t.divisions[x] != nil || t.headings[x] > 0 || t.verses[x] || t.textAfter[x] {
			found = true
		}
		return !found
	})
	return found
}

// ---------------------------------------------------------------------------
// Link targets
// ---------------------------------------------------------------------------

// anchorLinkTargets turns every element a link points at into an anchor the
// converter carries through, and takes the href off links whose target has
// gone with a page that was left out.
func (t *mobiText) anchorLinkTargets(ids map[string]*html.Node) {
	// The notes are out of the text but still in the book, and their links
	// and the links to them are kept.
	inNote := map[*html.Node]bool{}
	backlink := map[*html.Node]bool{}
	var links []*html.Node
	links = append(links, t.internalLinks()...)
	for _, n := range t.notes {
		for _, part := range n.body {
			inNote[part] = true
			walkElements(part, func(x *html.Node) bool {
				if id := attrOf(x, "id"); id != "" && ids[id] == nil {
					ids[id] = x
				}
				if x.DataAtom == atom.A && strings.HasPrefix(attrOf(x, "href"), "#") {
					links = append(links, x)
				}
				return true
			})
		}
		for l := range n.backlinks {
			backlink[l] = true
		}
	}
	reachable := func(n *html.Node) bool {
		root := n
		for root.Parent != nil {
			root = root.Parent
		}
		return root.Type == html.DocumentNode || inNote[root]
	}
	names := map[*html.Node]string{}
	for _, a := range links {
		if backlink[a] || strings.HasPrefix(attrOf(a, "href"), "#kolibook-note-") {
			continue
		}
		target := ids[strings.TrimPrefix(attrOf(a, "href"), "#")]
		if target == nil || !reachable(target) || target.Parent == nil {
			removeAttr(a, "href")
			continue
		}
		name, ok := names[target]
		if !ok {
			name = "ref-" + strconv.Itoa(len(names)+1)
			names[target] = name
			anchor := &html.Node{Type: html.ElementNode, Data: "span", DataAtom: atom.Span,
				Attr: []html.Attribute{{Key: anchorAttr, Val: name}}}
			switch {
			case target.DataAtom == atom.Span && target.FirstChild == nil:
				target.Attr = anchor.Attr
			case target.DataAtom == atom.Img || target.DataAtom == atom.Br || target.DataAtom == atom.Hr ||
				target.DataAtom == atom.A || target.DataAtom == atom.Figure || target.DataAtom == atom.Table ||
				target.DataAtom == atom.Ul || target.DataAtom == atom.Ol || t.verses[target] ||
				(transparent[target.Data] && target.DataAtom != atom.Body) || target.DataAtom == atom.Blockquote:
				target.Parent.InsertBefore(anchor, target)
			case target.DataAtom == atom.Body:
				target.InsertBefore(anchor, target.FirstChild)
			default:
				target.InsertBefore(anchor, target.FirstChild)
			}
		}
		setAttr(a, "href", "#"+name)
	}
}

// ---------------------------------------------------------------------------
// Counting
// ---------------------------------------------------------------------------

func (t *mobiText) count() {
	st := &t.report.stats
	st.Notes = len(t.notes)
	// A division the book gives no title has no heading.
	for _, d := range t.divisions {
		if !d.untitled {
			st.Headings++
		}
	}
	var visit func(n *html.Node) bool
	visit = func(n *html.Node) bool {
		// A kept print page is in the book, so it is counted where it
		// stands.
		if pg := t.printPages[n]; pg != nil {
			for _, k := range pg.nodes {
				walkElements(k, visit)
				st.Words += len(strings.Fields(spacedText(k)))
			}
			return false
		}
		switch n.DataAtom {
		case atom.P:
			if hasContent(n) {
				st.Paragraphs++
			}
		case atom.Img:
			st.Images++
			if strings.TrimSpace(attrOf(n, "alt")) == "" {
				t.report.imagesWithoutAlt = append(t.report.imagesWithoutAlt, Occurrence{Text: attrOf(n, "src")})
			}
		case atom.Table:
			st.Tables++
		case atom.Ul, atom.Ol:
			st.Lists++
		}
		return true
	}
	for _, body := range t.bodies {
		walkElements(body, visit)
		st.Words += len(strings.Fields(spacedText(body)))
	}
	for imgs := range t.hoisted {
		for _, img := range t.hoisted[imgs] {
			st.Images++
			if strings.TrimSpace(attrOf(img, "alt")) == "" {
				t.report.imagesWithoutAlt = append(t.report.imagesWithoutAlt, Occurrence{Text: attrOf(img, "src")})
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// walkElements visits every element under n, n included, in document order.
// Returning false skips the element's children. The children are listed
// before they are visited, so fn may move or remove the node it is given.
func walkElements(n *html.Node, fn func(*html.Node) bool) {
	if n.Type == html.ElementNode && !fn(n) {
		return
	}
	var kids []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		kids = append(kids, c)
	}
	for _, c := range kids {
		walkElements(c, fn)
	}
}

func detach(n *html.Node) {
	if n.Parent != nil {
		n.Parent.RemoveChild(n)
	}
}

func setAttr(n *html.Node, key, val string) {
	for i := range n.Attr {
		if n.Attr[i].Key == key {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: key, Val: val})
}

func removeAttr(n *html.Node, key string) {
	for i, a := range n.Attr {
		if a.Key == key {
			n.Attr = append(n.Attr[:i], n.Attr[i+1:]...)
			return
		}
	}
}
