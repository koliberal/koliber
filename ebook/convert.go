package ebook

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The converter.
//
// Pandoc reads the OOXML and hands back HTML. This file turns that HTML into
// the intermediate representation, guided by the style contract.
//
// Why pandoc rather than reading the DOCX directly: Word's numbering
// definitions, footnote reference linking, hyperlink and image relationships,
// table grids and style inheritance are a large amount of specification to
// implement, and implementing them subtly wrong is the hardest kind of bug to
// notice. Pandoc has done all of it correctly for years, it is a single
// pinned binary with no daemon and no JVM, and its custom-style passthrough
// preserves exactly the instruction the style contract depends on.
//
// What pandoc is not allowed to do is produce the EPUB. Its EPUB writer emits
// a generic book. Every decision that determines quality is made in this
// package, from this tree.

// ConvertOptions configures a conversion.
type ConvertOptions struct {
	// PandocPath is the binary. Empty means look it up on PATH.
	PandocPath string
	// WorkDir is a scratch directory for extracted media. The caller owns it.
	WorkDir string
}

// PandocCommand returns the configured pandoc binary.
func (o ConvertOptions) pandoc() string {
	if p := strings.TrimSpace(o.PandocPath); p != "" {
		return p
	}
	if p := strings.TrimSpace(os.Getenv("PANDOC_CMD")); p != "" {
		return p
	}
	return "pandoc"
}

// ConvertDOCX turns a Word manuscript into a document ready to assemble.
func ConvertDOCX(ctx context.Context, docxPath string, meta Metadata, opts ConvertOptions) (*Document, error) {
	if opts.WorkDir == "" {
		return nil, fmt.Errorf("convert: no work directory")
	}
	mediaDir := filepath.Join(opts.WorkDir, "media")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		return nil, err
	}

	htmlOut, err := runPandoc(ctx, docxPath, mediaDir, opts)
	if err != nil {
		return nil, err
	}

	doc, err := html.Parse(strings.NewReader(htmlOut))
	if err != nil {
		return nil, fmt.Errorf("convert: parse pandoc output: %w", err)
	}

	c := &converter{
		meta:      meta,
		mediaDir:  mediaDir,
		notesByID: map[string]int{},
		mediaUse:  map[string]bool{},
		unknown:   map[string]*UnknownStyle{},
	}
	body := findElement(doc, atom.Body)
	if body == nil {
		return nil, fmt.Errorf("convert: pandoc produced no document body")
	}

	c.extractFootnotes(body)
	c.walkBody(body)
	c.finish()

	if err := c.loadMedia(); err != nil {
		return nil, err
	}

	out := &Document{
		Meta:     meta,
		Sections: c.sections,
		Notes:    c.notes,
		Media:    c.media,
		Report:   c.report(),
	}
	return out, nil
}

// runPandoc invokes the converter.
//
// --wrap=none keeps text nodes intact, so a sentence is not broken across
// lines and the typography pass sees whole words. --extract-media pulls the
// manuscript's images out of the DOCX where we can read them. --sandbox keeps
// the reader to the manuscript itself: a publisher's file cannot make pandoc
// read anything else on the server.
func runPandoc(ctx context.Context, docxPath, mediaDir string, opts ConvertOptions) (string, error) {
	args := []string{
		"--sandbox",
		"--from=docx+styles",
		"--to=html5",
		"--wrap=none",
		"--extract-media=" + mediaDir,
		docxPath,
	}
	cmd := exec.CommandContext(ctx, opts.pandoc(), args...)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("convert: pandoc failed: %s", msg)
	}
	return stdout.String(), nil
}

// converter holds the state of one conversion.
type converter struct {
	meta     Metadata
	mediaDir string

	sections []*Section
	// current is the section being filled.
	current *Section
	// open is the block-level container being filled, so consecutive
	// paragraphs of one style become a single quotation or a single letter
	// rather than a run of one-paragraph ones. openKind is the block kind
	// that opened it.
	open     *Quote
	openKind BlockRender
	// currentPart is the most recent part, so chapters nest under it.
	currentPart *Section

	notes []*Note
	// notesByID maps pandoc's footnote element id onto our note number.
	notesByID map[string]int

	media    []*Media
	mediaUse map[string]bool

	unknown   map[string]*UnknownStyle
	anomalies []MappingAnomaly
	counts    MappingCounts

	// pendingAnchors are link targets met between blocks, waiting for the
	// block or the division they stand in front of. Only a manuscript that
	// arrives as finished HTML has them.
	pendingAnchors []string
	// untitledChapters is set for a book whose chapters have no titles of
	// their own, which the book was read as.
	untitledChapters bool
}

// anchorAttr marks an element that is a link target and nothing else. The
// Kindle reader writes it; a Word manuscript never carries it.
const anchorAttr = "data-kolibook-anchor"

func anchorOf(n *html.Node) (string, bool) {
	if n.Type != html.ElementNode || n.DataAtom != atom.Span {
		return "", false
	}
	id := attrOf(n, anchorAttr)
	return id, id != ""
}

// attachAnchors puts link targets at the start of a block's first run of
// text, and reports whether the block had one.
func attachAnchors(b Block, ids []string) bool {
	anchors := make([]Inline, 0, len(ids))
	for _, id := range ids {
		anchors = append(anchors, &Anchor{ID: id})
	}
	switch v := b.(type) {
	case *Paragraph:
		v.Content = append(anchors, v.Content...)
		return true
	case *Heading:
		v.Content = append(anchors, v.Content...)
		return true
	case *Cite:
		v.Content = append(anchors, v.Content...)
		return true
	case *Quote:
		return len(v.Blocks) > 0 && attachAnchors(v.Blocks[0], ids)
	case *List:
		return len(v.Items) > 0 && len(v.Items[0]) > 0 && attachAnchors(v.Items[0][0], ids)
	case *Verse:
		if len(v.Stanzas) > 0 && len(v.Stanzas[0]) > 0 {
			v.Stanzas[0][0].Content = append(anchors, v.Stanzas[0][0].Content...)
			return true
		}
	case *Table:
		for _, rows := range [][]TableRow{v.Head, v.Body} {
			if len(rows) > 0 && len(rows[0].Cells) > 0 && len(rows[0].Cells[0].Blocks) > 0 {
				return attachAnchors(rows[0].Cells[0].Blocks[0], ids)
			}
		}
	case *Figure:
		if len(v.Caption) > 0 {
			v.Caption = append(anchors, v.Caption...)
			return true
		}
	}
	return false
}

// takeTitleAnchors moves link targets out of a division's title: a title is
// text, and a link to the division opens its document.
func takeTitleAnchors(title []Inline) (kept []Inline, ids []string) {
	for _, in := range title {
		if a, ok := in.(*Anchor); ok {
			ids = append(ids, a.ID)
			continue
		}
		kept = append(kept, in)
	}
	return kept, ids
}

// extractFootnotes pulls pandoc's footnotes section out of the body before
// the main walk, so the notes do not appear twice, and numbers them in the
// order pandoc emitted them.
func (c *converter) extractFootnotes(body *html.Node) {
	var fnSection *html.Node
	var findFn func(*html.Node)
	findFn = func(n *html.Node) {
		if fnSection != nil {
			return
		}
		if n.Type == html.ElementNode && n.DataAtom == atom.Section &&
			strings.Contains(attrOf(n, "class"), "footnotes") {
			fnSection = n
			return
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			findFn(ch)
		}
	}
	findFn(body)
	if fnSection == nil {
		return
	}
	fnSection.Parent.RemoveChild(fnSection)

	ol := findElement(fnSection, atom.Ol)
	if ol == nil {
		return
	}
	n := 0
	for li := ol.FirstChild; li != nil; li = li.NextSibling {
		if li.Type != html.ElementNode || li.DataAtom != atom.Li {
			continue
		}
		n++
		id := attrOf(li, "id")
		c.notesByID[id] = n
		removePandocBacklinks(li)
		blocks := c.blocksFrom(li)
		blocks = stripBacklinks(blocks)
		c.notes = append(c.notes, &Note{Number: n, Blocks: blocks})
	}
	c.counts.Notes = n
}

// removePandocBacklinks deletes pandoc's return arrow from a note.
//
// Pandoc hangs it off the <li> as a sibling of the note body, not inside a
// paragraph, so walking the item would otherwise turn the bare arrow into a
// paragraph of its own. The assembler writes its own backlink, pointing at
// the document that actually holds the reference.
func removePandocBacklinks(li *html.Node) {
	var doomed []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type == html.ElementNode && ch.DataAtom == atom.A &&
				(strings.Contains(attrOf(ch, "class"), "footnote-back") ||
					strings.EqualFold(attrOf(ch, "role"), "doc-backlink") ||
					strings.HasPrefix(attrOf(ch, "href"), "#fnref")) {
				doomed = append(doomed, ch)
				continue
			}
			walk(ch)
		}
	}
	walk(li)
	for _, n := range doomed {
		n.Parent.RemoveChild(n)
	}
}

// stripBacklinks removes pandoc's own return arrows. The assembler writes its
// own backlink, pointing at the real document rather than at pandoc's
// numbering, and two backlinks on one note would be one too many.
func stripBacklinks(blocks []Block) []Block {
	for _, b := range blocks {
		p, ok := b.(*Paragraph)
		if !ok {
			continue
		}
		var kept []Inline
		for _, in := range p.Content {
			if l, ok := in.(*Link); ok && strings.HasPrefix(l.Href, "#fnref") {
				continue
			}
			kept = append(kept, in)
		}
		p.Content = trimInlineSpace(kept)
	}
	return blocks
}

// walkBody processes the top level of the document in order.
func (c *converter) walkBody(body *html.Node) {
	for n := body.FirstChild; n != nil; n = n.NextSibling {
		c.walkTop(n)
	}
}

func (c *converter) walkTop(n *html.Node) {
	switch n.Type {
	case html.TextNode:
		if strings.TrimSpace(n.Data) != "" {
			c.appendBlock(&Paragraph{Content: []Inline{&Text{Value: n.Data}}})
		}
		return
	case html.ElementNode:
	default:
		return
	}

	// A heading opens a division. Heading 1 is a chapter; deeper headings are
	// subheadings inside the current one.
	if lvl := headingLevel(n); lvl > 0 {
		if lvl == 1 {
			title := c.inlinesFrom(n)
			c.startSection(sectionKindForTitle(InlineText(title)), title)
			return
		}
		c.appendBlock(&Heading{Level: innerHeadingLevel(lvl), Content: c.inlinesFrom(n)})
		return
	}

	if n.DataAtom == atom.Div {
		style := attrOf(n, "data-custom-style")
		if style != "" {
			c.walkStyledDiv(n, style)
			return
		}
		// An unstyled wrapper contributes nothing of its own.
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			c.walkTop(ch)
		}
		return
	}

	blocks := c.blockFromNode(n)
	// A paragraph that is only a dash or a row of asterisks is a scene break
	// the author typed by hand. Recognised here, at section level, and never
	// inside a table, where a lone dash means "no value".
	if len(blocks) == 1 {
		if para, ok := blocks[0].(*Paragraph); ok && para.Render == RenderParagraph &&
			isSceneBreakText(InlineText(para.Content)) {
			c.appendBlock(&Rule{EPUBType: "transition"})
			return
		}
	}
	for _, b := range blocks {
		c.appendBlock(b)
	}
}

// walkStyledDiv handles a paragraph or run of paragraphs carrying a Word
// style, which is where the whole contract is applied.
func (c *converter) walkStyledDiv(n *html.Node, style string) {
	// A section style opens a new division, and the styled paragraph is its
	// title, unless the division is a display page whose paragraph is the
	// content itself.
	if kind, ok := SectionKindForStyle(style); ok && c.sectionStyleApplies(kind) {
		if kind.Display {
			c.startSection(kind, nil)
			if bk, ok := BlockKindForStyle(style); ok {
				c.applyBlockStyle(n, bk)
			} else {
				for _, p := range c.paragraphsFrom(n) {
					c.appendBlock(p)
				}
			}
			return
		}
		c.startSection(kind, c.inlinesFrom(n))
		return
	}

	if bk, ok := BlockKindForStyle(style); ok {
		c.applyBlockStyle(n, bk)
		return
	}

	if !IsBodyTextStyle(style) {
		c.noteUnknown(style, textOf(n))
	}
	// Unknown and body-text styles alike keep their content; only the
	// instruction is missing, and the report says so.
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		c.walkTop(ch)
	}
}

// sectionStyleApplies decides whether a style that names both a section and a
// block should open a division here.
//
// The only such style is the epigraph. An epigraph standing on its own before
// the body begins is the book's epigraph and gets its own page; one inside a
// chapter opens that chapter and stays where it is. That is how books work,
// so it needs no second style name.
func (c *converter) sectionStyleApplies(kind *SectionKind) bool {
	if kind.ID != "epigraph" {
		return true
	}
	return c.current == nil || c.current.Kind.Matter != MatterBody
}

func (c *converter) applyBlockStyle(n *html.Node, bk *BlockKind) {
	switch bk.Render {
	case RenderVerse:
		c.appendVerse(n)
		return

	case RenderTransition:
		c.appendBlock(&Rule{EPUBType: "transition"})
		return

	case RenderSubtitle:
		// A subtitle belongs to the title just before it. Two paragraphs in
		// the style are one subtitle set on two lines.
		var content []Inline
		for i, p := range c.paragraphsFrom(n) {
			if i > 0 {
				content = append(content, &LineBreak{})
			}
			content = append(content, p.Content...)
		}
		if len(content) == 0 || c.attachSubtitle(content) {
			return
		}
		// With no title to hang from it is kept as text, and the publisher
		// is told the instruction could not be followed.
		c.anomalies = append(c.anomalies, MappingAnomaly{
			Code:  "subtitle_without_title",
			Where: firstN(InlineText(content), 80),
		})
		c.appendBlock(&Paragraph{Content: content})
		return

	case RenderFigcaption:
		// A caption belongs to the figure just before it. When there is no
		// such figure the text is kept as an ordinary paragraph rather than
		// dropped.
		if fig := c.lastFigure(); fig != nil && len(fig.Caption) == 0 {
			fig.Caption = c.inlinesFrom(n)
			return
		}
		c.appendBlock(&Paragraph{Content: c.inlinesFrom(n)})
		return
	}

	paragraphs := c.paragraphsFrom(n)
	if len(paragraphs) == 0 {
		return
	}

	for _, p := range paragraphs {
		c.placeStyledParagraph(p, bk.Render)
	}
}

// placeStyledParagraph puts one styled paragraph where it belongs: inside the
// quotation or letter already open, or in a new one, or on its own.
//
// This is what makes a letter a letter. A letter is written in Word as a run
// of paragraphs, a signature and sometimes a postscript, each with its own
// style; without this they would each become a separate blockquote and the
// signature would land outside the letter entirely.
func (c *converter) placeStyledParagraph(p *Paragraph, render BlockRender) {
	// A salutation always begins a new letter: it is how a letter opens.
	if render == RenderSalutation {
		c.closeOpen()
	}

	// Can this paragraph join what is already open?
	if c.open != nil && c.canJoinOpen(render) {
		p.Render = containedRender(render)
		if render == RenderCite {
			c.open.Blocks = append(c.open.Blocks, &Cite{Content: p.Content})
			// An attribution ends the thing it attributes.
			c.closeOpen()
			return
		}
		c.open.Blocks = append(c.open.Blocks, p)
		return
	}

	c.closeOpen()

	if render.opensContainer() {
		q := &Quote{EPUBType: containerEPUBType(render)}
		p.Render = containedRender(render)
		// A place and date written above a letter head that letter. They
		// were set down on their own because nothing said a letter was
		// coming; now something has.
		if render == RenderSalutation || render == RenderLetter {
			q.Blocks = c.takeTrailingDatelines()
		}
		q.Blocks = append(q.Blocks, p)
		c.open = q
		c.openKind = render
		c.appendBlock(q)
		return
	}

	// A signature under a preface, or an attribution with nothing to
	// attribute: it keeps its meaning and stands on its own.
	if render == RenderCite {
		c.appendBlock(&Cite{Content: p.Content})
		return
	}
	p.Render = render
	c.appendBlock(p)
}

// takeTrailingDatelines removes the datelines that end the division so far
// and returns them, for the letter about to open beneath them.
func (c *converter) takeTrailingDatelines() []Block {
	if c.current == nil {
		return nil
	}
	blocks := c.current.Blocks
	i := len(blocks)
	for i > 0 {
		p, ok := blocks[i-1].(*Paragraph)
		if !ok || p.Render != RenderDateline {
			break
		}
		i--
	}
	taken := append([]Block(nil), blocks[i:]...)
	c.current.Blocks = blocks[:i]
	return taken
}

// attachSubtitle hangs a subtitle on the title it follows: the division's
// own, when nothing has been written under it yet, or the heading just
// before it.
func (c *converter) attachSubtitle(content []Inline) bool {
	s := c.current
	if s == nil {
		return false
	}
	c.closeOpen()
	if len(s.Blocks) == 0 {
		if len(s.Title) > 0 && len(s.Subtitle) == 0 {
			s.Subtitle = content
			return true
		}
		return false
	}
	if h, ok := s.Blocks[len(s.Blocks)-1].(*Heading); ok && len(h.Subtitle) == 0 {
		h.Subtitle = content
		return true
	}
	return false
}

// canJoinOpen decides whether a paragraph continues the open container.
func (c *converter) canJoinOpen(render BlockRender) bool {
	// An attribution can close any quotation, letter or epigraph.
	if render == RenderCite {
		return true
	}
	if c.openKind.letterPart() {
		return render.letterPart()
	}
	// A quotation or an epigraph is continued only by more of itself.
	return render == c.openKind
}

// containedRender is how a paragraph renders once it is inside its container.
// A letter's body paragraphs are ordinary paragraphs; only the parts that
// carry their own semantics keep them.
func containedRender(render BlockRender) BlockRender {
	switch render {
	case RenderSalutation, RenderSignature, RenderPostscript, RenderDateline:
		return render
	}
	return RenderParagraph
}

// containerEPUBType is the semantic on the container a rendering opens.
func containerEPUBType(render BlockRender) string {
	switch render {
	case RenderEpigraph:
		return "epigraph"
	case RenderLetter, RenderSalutation:
		return "z3998:letter"
	}
	return ""
}

// closeOpen ends the container being filled, so what follows starts fresh.
func (c *converter) closeOpen() {
	c.open = nil
	c.openKind = RenderParagraph
}

// appendVerse adds stanzas of poetry.
//
// One Word paragraph is one stanza, and the lines inside it are separated by
// Shift+Enter. That is the convention the template teaches, and it is the one
// that survives: a truly empty Word paragraph is dropped by pandoc before we
// ever see it, so a blank line cannot carry the stanza break. It also maps
// exactly onto the Standard Ebooks verse markup, where a stanza is a
// paragraph and its lines are spans separated by breaks.
//
// Consecutive verse paragraphs are stanzas of the same poem, so they merge
// into one verse block rather than starting a new one each time.
func (c *converter) appendVerse(n *html.Node) {
	for _, p := range c.paragraphsFrom(n) {
		lines := splitVerseLines(p.Content)
		if len(lines) == 0 {
			continue
		}
		c.counts.VerseLines += len(lines)
		c.pushStanza(lines)
	}
}

// splitVerseLines breaks a stanza's inline content into lines at each break.
func splitVerseLines(content []Inline) []VerseLine {
	var lines []VerseLine
	var current []Inline
	flush := func() {
		// The indent is measured before the line is trimmed, since the
		// trim is what removes it.
		indent := leadingIndent(current)
		trimmed := trimInlineSpace(current)
		current = nil
		if InlineText(trimmed) == "" {
			return
		}
		lines = append(lines, VerseLine{
			Indent:  indent,
			Content: trimmed,
		})
	}
	for _, in := range content {
		if _, ok := in.(*LineBreak); ok {
			flush()
			continue
		}
		current = append(current, in)
	}
	flush()
	return lines
}

// leadingIndent measures how far a verse line was indented, so a stepped
// line keeps its shape. Word's paragraph indent does not survive conversion,
// but leading spaces typed by the editor do, and in verse they are
// deliberate.
func leadingIndent(content []Inline) int {
	if len(content) == 0 {
		return 0
	}
	t, ok := content[0].(*Text)
	if !ok {
		return 0
	}
	spaces := 0
	// Pandoc writes a newline after every <br />, so a line after the first
	// begins with one. It is markup layout, not indent.
	for _, r := range strings.TrimLeft(t.Value, "\r\n") {
		switch r {
		case ' ', '\u00a0':
			spaces++
		case '\t':
			spaces += 4
		default:
			return spaces / 2
		}
	}
	return spaces / 2
}

// pushStanza appends a stanza to the verse block in progress, or starts one.
func (c *converter) pushStanza(lines []VerseLine) {
	if c.current != nil && len(c.current.Blocks) > 0 {
		if v, ok := c.current.Blocks[len(c.current.Blocks)-1].(*Verse); ok {
			v.Stanzas = append(v.Stanzas, lines)
			return
		}
	}
	c.appendBlock(&Verse{Stanzas: [][]VerseLine{lines}})
}

func (c *converter) lastFigure() *Figure {
	if c.current == nil || len(c.current.Blocks) == 0 {
		return nil
	}
	if f, ok := c.current.Blocks[len(c.current.Blocks)-1].(*Figure); ok {
		return f
	}
	return nil
}

// startSection closes the division in progress and opens a new one.
func (c *converter) startSection(kind *SectionKind, title []Inline) {
	title, titleAnchors := takeTitleAnchors(title)
	s := &Section{
		Kind:      kind,
		Title:     title,
		TitleText: InlineText(title),
		Anchors:   append(c.pendingAnchors, titleAnchors...),
	}
	c.pendingAnchors = nil
	// A part gathers the chapters that follow it, until the next part.
	//
	// Only chapters and poems nest. An epilogue or a conclusion is body
	// matter but belongs to the book, not to "Part One", so it closes the
	// part and sits beside it.
	switch {
	case kind.ID == "part":
		c.sections = append(c.sections, s)
		c.currentPart = s
	case (kind.ID == "chapter" || kind.ID == "poem") && c.currentPart != nil:
		c.currentPart.Children = append(c.currentPart.Children, s)
	default:
		c.currentPart = nil
		c.sections = append(c.sections, s)
	}
	c.current = s
	c.closeOpen()
	c.counts.Sections++
	if kind.ID == "chapter" {
		c.counts.Chapters++
	}
}

// appendBlock adds a block to the division in progress, opening an untitled
// chapter when the manuscript starts with text before any heading.
func (c *converter) appendBlock(b Block) {
	if b == nil {
		return
	}
	if c.current == nil {
		c.startSection(SectionKindByID("chapter"), nil)
		c.anomalies = append(c.anomalies, MappingAnomaly{
			Code:  "text_before_first_heading",
			Where: firstWords(b),
		})
	}
	// Anything other than the container currently being filled ends it.
	if q, ok := b.(*Quote); !ok || q != c.open {
		c.closeOpen()
	}
	if len(c.pendingAnchors) > 0 {
		if !attachAnchors(b, c.pendingAnchors) {
			c.current.Anchors = append(c.current.Anchors, c.pendingAnchors...)
		}
		c.pendingAnchors = nil
	}
	switch v := b.(type) {
	case *Verse:
		// In a poem's own division the verse is the poem, not a quotation.
		v.Standalone = c.current.Kind.ID == "poem"
	case *Figure:
		c.counts.Images++
		c.mediaUse[v.Source] = true
	case *Table:
		c.counts.Tables++
	case *List:
		c.counts.Lists++
	}
	c.current.Blocks = append(c.current.Blocks, b)
}

// blocksFrom converts the children of a node into blocks.
func (c *converter) blocksFrom(n *html.Node) []Block {
	var out []Block
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		out = append(out, c.blockFromNode(ch)...)
	}
	return out
}

// paragraphsFrom converts the children of a node into paragraphs, which is
// what the styles that only change a paragraph's meaning need.
func (c *converter) paragraphsFrom(n *html.Node) []*Paragraph {
	var out []*Paragraph
	for _, b := range c.blocksFrom(n) {
		if p, ok := b.(*Paragraph); ok {
			out = append(out, p)
			continue
		}
		// A styled div holding something that is not a paragraph keeps its
		// own shape; the caller decides what to do with it.
		if q, ok := b.(*Quote); ok {
			for _, qb := range q.Blocks {
				if p, ok := qb.(*Paragraph); ok {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

// blockFromNode converts one element into zero or more blocks.
func (c *converter) blockFromNode(n *html.Node) []Block {
	if n.Type == html.TextNode {
		if strings.TrimSpace(n.Data) == "" {
			return nil
		}
		return []Block{&Paragraph{Content: []Inline{&Text{Value: n.Data}}}}
	}
	if n.Type != html.ElementNode {
		return nil
	}

	if id, ok := anchorOf(n); ok {
		c.pendingAnchors = append(c.pendingAnchors, id)
		return nil
	}

	if lvl := headingLevel(n); lvl > 0 {
		return []Block{&Heading{Level: innerHeadingLevel(lvl), Content: c.inlinesFrom(n)}}
	}

	switch n.DataAtom {
	case atom.P:
		content := c.inlinesFrom(n)
		return []Block{&Paragraph{Content: content}}

	case atom.Blockquote:
		return []Block{&Quote{Blocks: c.blocksFrom(n)}}

	case atom.Ul, atom.Ol:
		list := &List{Ordered: n.DataAtom == atom.Ol}
		if s := attrOf(n, "start"); s != "" {
			if v, err := strconv.Atoi(s); err == nil {
				list.Start = v
			}
		}
		for li := n.FirstChild; li != nil; li = li.NextSibling {
			if li.Type != html.ElementNode || li.DataAtom != atom.Li {
				continue
			}
			item := c.blocksFrom(li)
			if len(item) == 0 {
				item = []Block{&Paragraph{Content: c.inlinesFrom(li)}}
			}
			list.Items = append(list.Items, item)
		}
		if len(list.Items) == 0 {
			return nil
		}
		return []Block{list}

	case atom.Table:
		return c.tableFrom(n)

	case atom.Figure:
		return c.figureFrom(n)

	case atom.Img:
		return c.figureFromImg(n, nil)

	case atom.Hr:
		return []Block{&Rule{}}

	case atom.Div, atom.Section:
		if style := attrOf(n, "data-custom-style"); style != "" {
			if bk, ok := BlockKindForStyle(style); ok {
				switch bk.Render {
				case RenderBlockquote:
					return []Block{&Quote{Blocks: c.blocksFrom(n)}}
				case RenderEpigraph:
					return []Block{&Quote{EPUBType: "epigraph", Blocks: c.blocksFrom(n)}}
				case RenderLetter:
					return []Block{&Quote{EPUBType: "z3998:letter", Blocks: c.blocksFrom(n)}}
				case RenderTransition:
					return []Block{&Rule{EPUBType: "transition"}}
				}
			} else if !IsBodyTextStyle(style) {
				c.noteUnknown(style, textOf(n))
			}
		}
		return c.blocksFrom(n)
	}

	// Anything else contributes its children.
	return c.blocksFrom(n)
}

func (c *converter) tableFrom(n *html.Node) []Block {
	t := &Table{}
	var walk func(*html.Node, bool)
	walk = func(node *html.Node, header bool) {
		for ch := node.FirstChild; ch != nil; ch = ch.NextSibling {
			if ch.Type != html.ElementNode {
				continue
			}
			switch ch.DataAtom {
			case atom.Caption:
				t.Caption = c.inlinesFrom(ch)
			case atom.Thead:
				walk(ch, true)
			case atom.Tbody, atom.Tfoot:
				walk(ch, false)
			case atom.Tr:
				row := TableRow{}
				for cell := ch.FirstChild; cell != nil; cell = cell.NextSibling {
					if cell.Type != html.ElementNode {
						continue
					}
					if cell.DataAtom != atom.Td && cell.DataAtom != atom.Th {
						continue
					}
					tc := TableCell{
						Header:  cell.DataAtom == atom.Th || header,
						ColSpan: atoiOr(attrOf(cell, "colspan"), 1),
						RowSpan: atoiOr(attrOf(cell, "rowspan"), 1),
						Align:   cellAlign(attrOf(cell, "style")),
					}
					tc.Blocks = c.blocksFrom(cell)
					if len(tc.Blocks) == 0 {
						tc.Blocks = []Block{&Paragraph{Content: c.inlinesFrom(cell)}}
					}
					row.Cells = append(row.Cells, tc)
				}
				if len(row.Cells) == 0 {
					return
				}
				if header {
					t.Head = append(t.Head, row)
				} else {
					t.Body = append(t.Body, row)
				}
			case atom.Colgroup:
			default:
				walk(ch, header)
			}
		}
	}
	walk(n, false)
	if len(t.Head) == 0 && len(t.Body) == 0 {
		return nil
	}
	return []Block{t}
}

func (c *converter) figureFrom(n *html.Node) []Block {
	img := findElement(n, atom.Img)
	if img == nil {
		return c.blocksFrom(n)
	}
	var caption []Inline
	if fc := findElement(n, atom.Figcaption); fc != nil {
		caption = c.inlinesFrom(fc)
	}
	return c.figureFromImg(img, caption)
}

func (c *converter) figureFromImg(img *html.Node, caption []Inline) []Block {
	src := attrOf(img, "src")
	if src == "" {
		return nil
	}
	key := filepath.Base(src)
	// The picture is used wherever the figure ends up, a table cell or a
	// quotation included, not only at the top of a division.
	c.mediaUse[key] = true
	alt := attrOf(img, "alt")
	// Pandoc repeats the alt text as the caption when Word supplied only alt
	// text. One of them is enough, and the alt is the one a screen reader
	// needs, so an identical caption is dropped.
	if InlineText(caption) == strings.TrimSpace(alt) {
		caption = nil
	}
	return []Block{&Figure{Source: key, Alt: strings.TrimSpace(alt), Caption: caption}}
}

// inlinesFrom converts the children of a block into inline content, trimmed
// at the block's edges.
func (c *converter) inlinesFrom(n *html.Node) []Inline {
	return trimInlineSpace(c.inlineChildren(n))
}

// inlineChildren converts the children of an inline element as they stand.
// A space at its edge belongs to the line: "si:<i> Murkaluesi </i>nga" reads
// "si: Murkaluesi nga", so only a block's own edges are trimmed.
func (c *converter) inlineChildren(n *html.Node) []Inline {
	var out []Inline
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		out = append(out, c.inlineFromNode(ch)...)
	}
	return out
}

func (c *converter) inlineFromNode(n *html.Node) []Inline {
	switch n.Type {
	case html.TextNode:
		if n.Data == "" {
			return nil
		}
		return []Inline{&Text{Value: n.Data}}
	case html.ElementNode:
		var out []Inline
		for _, in := range c.inlineElement(n) {
			out = append(out, spacedOut(in)...)
		}
		return out
	}
	return nil
}

// spacedOut moves the spaces at the edges of an element's content outside
// it, where they belong to the line: "si:<i> Murkaluesi </i>nga" is set
// "si: <i>Murkaluesi</i> nga". Emphasis left with nothing in it goes.
func spacedOut(in Inline) []Inline {
	var content *[]Inline
	switch v := in.(type) {
	case *Styled:
		content = &v.Content
	case *Link:
		content = &v.Content
	default:
		return []Inline{in}
	}
	before := edgeIsSpace(*content, true)
	if before {
		*content = trimEdgeSpace(*content, true)
	}
	after := edgeIsSpace(*content, false)
	if after {
		*content = trimEdgeSpace(*content, false)
	}
	var out []Inline
	if before {
		out = append(out, &Text{Value: " "})
	}
	if _, styled := in.(*Styled); !styled || !blankInlines(*content) {
		out = append(out, in)
	}
	if after {
		out = append(out, &Text{Value: " "})
	}
	return out
}

// edgeIsSpace reports whether a run opens (or closes) with whitespace,
// looking past link targets, which hold no text.
func edgeIsSpace(content []Inline, leading bool) bool {
	for k := range content {
		i := k
		if !leading {
			i = len(content) - 1 - k
		}
		switch v := content[i].(type) {
		case *Anchor:
			continue
		case *Text:
			if v.Value == "" {
				continue
			}
			r, _ := utf8.DecodeRuneInString(v.Value)
			if !leading {
				r, _ = utf8.DecodeLastRuneInString(v.Value)
			}
			return r == ' ' || r == '\t' || r == '\n' || r == '\r'
		}
		return false
	}
	return false
}

// blankInlines reports whether a run holds nothing at all.
func blankInlines(content []Inline) bool {
	for _, in := range content {
		if t, ok := in.(*Text); !ok || t.Value != "" {
			return false
		}
	}
	return true
}

// inlineElement converts an inline element.
func (c *converter) inlineElement(n *html.Node) []Inline {
	switch n.DataAtom {
	case atom.Br:
		return []Inline{&LineBreak{}}

	case atom.Img:
		key := filepath.Base(attrOf(n, "src"))
		c.mediaUse[key] = true
		return []Inline{&InlineImage{Source: key, Alt: attrOf(n, "alt")}}

	case atom.A:
		href := attrOf(n, "href")
		// A footnote reference, which becomes a note pointer.
		if strings.Contains(attrOf(n, "class"), "footnote-ref") ||
			strings.EqualFold(attrOf(n, "role"), "doc-noteref") {
			id := strings.TrimPrefix(href, "#")
			if num, ok := c.notesByID[id]; ok {
				return []Inline{&NoteRef{Number: num}}
			}
			return nil
		}
		if href == "" {
			return c.inlineChildren(n)
		}
		return []Inline{&Link{Href: href, Content: c.inlineChildren(n)}}

	// Emphasis and importance are what <em> and <strong> say. <i> and <b>
	// say only that the words are set apart, the title of a work, a word in
	// another language, a letter read in the story, and that is all a book
	// made in a layout program can say of its italic and bold, so each is
	// kept as the source wrote it. Word's italic and bold reach here as
	// pandoc's <em> and <strong>.
	case atom.Em:
		return []Inline{&Styled{Tag: "em", Content: c.inlineChildren(n)}}

	case atom.I:
		return []Inline{&Styled{Tag: "i", Content: c.inlineChildren(n)}}

	case atom.Strong:
		return []Inline{&Styled{Tag: "strong", Content: c.inlineChildren(n)}}

	case atom.B:
		return []Inline{&Styled{Tag: "b", Content: c.inlineChildren(n)}}

	case atom.Sub:
		return []Inline{&Styled{Tag: "sub", Content: c.inlineChildren(n)}}

	case atom.Sup:
		return []Inline{&Styled{Tag: "sup", Content: c.inlineChildren(n)}}

	case atom.Code:
		return []Inline{&Styled{Tag: "code", Content: c.inlineChildren(n)}}

	case atom.Span:
		if id, ok := anchorOf(n); ok {
			return []Inline{&Anchor{ID: id}}
		}
		style := attrOf(n, "data-custom-style")
		if style == "" {
			// Word's small capitals arrive as pandoc's smallcaps class. They
			// are the author's typography, not markup noise, and keep their
			// class so the stylesheet can set them.
			if hasClass(n, "smallcaps") {
				return []Inline{&Styled{Tag: "span", Class: "smallcaps", Content: c.inlineChildren(n)}}
			}
			return c.inlineChildren(n)
		}
		if ik, ok := InlineKindForStyle(style); ok {
			return []Inline{&Styled{
				Tag:      ik.Tag,
				EPUBType: ik.EPUBType,
				Lang:     ik.Lang,
				Content:  c.inlineChildren(n),
			}}
		}
		if !IsBodyTextStyle(style) {
			c.noteUnknown(style, textOf(n))
		}
		return c.inlineChildren(n)
	}

	return c.inlineChildren(n)
}

// finish tidies up after the walk.
func (c *converter) finish() {
	if len(c.pendingAnchors) > 0 && c.current != nil {
		c.current.Anchors = append(c.current.Anchors, c.pendingAnchors...)
		c.pendingAnchors = nil
	}
	c.reclassifyOpening()
	c.settleTitledDivisions()

	// Drop divisions that ended up with nothing in them, which happens when a
	// manuscript carries a stray heading.
	var kept []*Section
	for _, s := range c.sections {
		s.Children = pruneEmpty(s.Children)
		if len(s.Blocks) == 0 && len(s.Children) == 0 && len(s.Title) == 0 {
			continue
		}
		if len(s.Blocks) == 0 && len(s.Children) == 0 {
			c.anomalies = append(c.anomalies, MappingAnomaly{
				Code:  "empty_section",
				Where: s.TitleText,
			})
		}
		kept = append(kept, s)
	}
	c.sections = kept

	for _, s := range (&Document{Sections: c.sections}).AllSections() {
		c.counts.Words += WordCount(s.Blocks)
	}
}

// reclassifyOpening moves text that preceded the manuscript's first heading
// out of body matter.
//
// settleTitledDivisions keeps a division named by its heading only where that
// division can stand. Front matter comes before the text, so a heading that
// reads "Hyrje" once the chapters have begun is a chapter that happens to be
// called that; back matter comes after it, so a "Shtojca" followed by more
// chapters is one too. Nothing is ever moved out of the order the author put
// it in.
func (c *converter) settleTitledDivisions() {
	chapter := SectionKindByID("chapter")
	titled := func(s *Section) bool {
		return s.Kind != chapter && sectionKindForTitle(s.TitleText) == s.Kind
	}
	bodySeen := false
	for _, s := range c.sections {
		if s.Kind.Matter == MatterBody {
			bodySeen = true
			continue
		}
		if s.Kind.Matter == MatterFront && bodySeen && titled(s) {
			s.Kind = chapter
		}
	}
	bodyAfter := false
	for i := len(c.sections) - 1; i >= 0; i-- {
		s := c.sections[i]
		if s.Kind.Matter == MatterBody {
			bodyAfter = true
			continue
		}
		if s.Kind.Matter == MatterBack && bodyAfter && titled(s) {
			s.Kind = chapter
		}
	}
}

// It was given a chapter to live in because it had to go somewhere, but a
// chapter with no title is not a chapter: it shows up in the contents as a
// nameless entry and in the spine as the first thing a reader meets. Whatever
// it is, it belongs in front matter, unnamed.
//
// The print edition's own pages, when the publisher keeps them, open the book
// before it.
func (c *converter) reclassifyOpening() {
	// In a book whose chapters have no titles, the first is one of them.
	if c.untitledChapters {
		return
	}
	i := 0
	for i < len(c.sections) && openingOrder[c.sections[i].Kind.ID] > 0 {
		i++
	}
	if len(c.sections)-i < 2 {
		return
	}
	first := c.sections[i]
	if first.Kind == nil || first.Kind.ID != "chapter" || len(first.Title) > 0 {
		return
	}
	first.Kind = SectionKindByID("opening")
	// The mapping report must describe the book that was built, not the
	// one that was briefly imagined.
	if c.counts.Chapters > 0 {
		c.counts.Chapters--
	}
}

func pruneEmpty(ss []*Section) []*Section {
	var out []*Section
	for _, s := range ss {
		if len(s.Blocks) == 0 && len(s.Children) == 0 && len(s.Title) == 0 {
			continue
		}
		out = append(out, s)
	}
	return out
}

// loadMedia reads the images pandoc extracted, keeping only the ones the book
// actually references.
func (c *converter) loadMedia() error {
	if c.mediaDir == "" {
		return nil
	}
	return filepath.Walk(c.mediaDir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		key := filepath.Base(p)
		if !c.mediaUse[key] {
			return nil
		}
		mt := MediaTypeForFilename(key)
		if mt == "" {
			c.anomalies = append(c.anomalies, MappingAnomaly{
				Code:  "unsupported_image",
				Where: key,
			})
			return nil
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		c.media = append(c.media, &Media{
			Key: key, Filename: key, MediaType: mt, Data: data,
		})
		return nil
	})
}

func (c *converter) noteUnknown(style, example string) {
	if c.unknown == nil {
		c.unknown = map[string]*UnknownStyle{}
	}
	u, ok := c.unknown[style]
	if !ok {
		u = &UnknownStyle{Name: style, Example: firstN(strings.TrimSpace(example), 120)}
		c.unknown[style] = u
	}
	u.Count++
}

func (c *converter) report() MappingReport {
	r := MappingReport{Counts: c.counts, Anomalies: c.anomalies}
	sole := soleText(c.sections)
	at := map[*Section]int{}
	for _, s := range (&Document{Sections: c.sections}).AllSections() {
		// The rest of a division after its opening page is the division.
		if s.Continues != nil {
			if i, ok := at[s.Continues]; ok {
				r.Sections[i].Words += WordCount(s.Blocks)
			}
			continue
		}
		kind := s.Kind.ID
		if s.TranslationOf != nil {
			kind = "translation"
		}
		// A division with no title is listed as the contents will list it.
		title := s.TitleText
		if title == "" {
			title = divisionNavText(s)
		}
		if s == sole {
			title = c.meta.Title
		}
		at[s] = len(r.Sections)
		r.Sections = append(r.Sections, SectionSummary{
			Kind:     kind,
			EPUBType: s.Kind.EPUBType,
			Title:    title,
			Words:    WordCount(s.Blocks),
		})
	}
	for _, u := range c.unknown {
		r.Unknown = append(r.Unknown, *u)
	}
	sort.Slice(r.Unknown, func(i, j int) bool {
		if r.Unknown[i].Count != r.Unknown[j].Count {
			return r.Unknown[i].Count > r.Unknown[j].Count
		}
		return r.Unknown[i].Name < r.Unknown[j].Name
	})
	return r
}

// HTML helpers.

func hasClass(n *html.Node, class string) bool {
	for _, c := range strings.Fields(attrOf(n, "class")) {
		if c == class {
			return true
		}
	}
	return false
}

// cellAlign reads the alignment pandoc writes on a table cell as an inline
// style: "text-align: right;".
func cellAlign(style string) string {
	for _, decl := range strings.Split(style, ";") {
		k, v, ok := strings.Cut(decl, ":")
		if !ok || strings.TrimSpace(strings.ToLower(k)) != "text-align" {
			continue
		}
		switch strings.TrimSpace(strings.ToLower(v)) {
		case "center":
			return "center"
		case "right":
			return "right"
		}
	}
	return ""
}

func findElement(n *html.Node, a atom.Atom) *html.Node {
	if n.Type == html.ElementNode && n.DataAtom == a {
		return n
	}
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if got := findElement(ch, a); got != nil {
			return got
		}
	}
	return nil
}

func attrOf(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		if x.Type == html.TextNode {
			b.WriteString(x.Data)
		}
		for ch := x.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(n)
	return collapseSpaces(b.String())
}

// innerHeadingLevel shifts a Word heading down one level.
//
// A division's own title is an h2, so a Word Heading 2 inside it is a
// subsection of that title and has to be an h3. Without the shift a chapter
// title and the headings under it are both h2 and the book has no hierarchy.
func innerHeadingLevel(wordLevel int) int {
	lvl := wordLevel + 1
	if lvl < 3 {
		lvl = 3
	}
	if lvl > 6 {
		lvl = 6
	}
	return lvl
}

func headingLevel(n *html.Node) int {
	if n.Type != html.ElementNode {
		return 0
	}
	switch n.DataAtom {
	case atom.H1:
		return 1
	case atom.H2:
		return 2
	case atom.H3:
		return 3
	case atom.H4:
		return 4
	case atom.H5:
		return 5
	case atom.H6:
		return 6
	}
	return 0
}

// trimInlineSpace removes leading and trailing whitespace from a run without
// disturbing the spaces inside it, and drops line breaks at its edges.
//
// A manual line break at the start of a paragraph is how an author adds space
// in Word. Carried through, it renders as a blank first line.
func trimInlineSpace(content []Inline) []Inline {
	content = trimEdgeBreaks(content)
	if len(content) == 0 {
		return nil
	}
	content = trimEdgeSpace(content, true)
	if len(content) == 0 {
		return nil
	}
	content = trimEdgeSpace(content, false)
	trimAroundBreaks(content)
	return content
}

// trimAroundBreaks trims the spaces either side of a line break, which
// would otherwise open or close a line.
func trimAroundBreaks(content []Inline) {
	var leaves []Inline
	var walk func([]Inline)
	walk = func(cs []Inline) {
		for _, in := range cs {
			switch v := in.(type) {
			case *Styled:
				walk(v.Content)
			case *Link:
				walk(v.Content)
			default:
				leaves = append(leaves, in)
			}
		}
	}
	walk(content)
	trim := func(from, step int, leading bool) {
		for j := from; j >= 0 && j < len(leaves); j += step {
			switch v := leaves[j].(type) {
			case *Anchor:
				continue
			case *Text:
				if leading {
					v.Value = strings.TrimLeft(v.Value, " \t\n\r")
				} else {
					v.Value = strings.TrimRight(v.Value, " \t\n\r")
				}
				if v.Value == "" {
					continue
				}
			}
			return
		}
	}
	for i, l := range leaves {
		if _, ok := l.(*LineBreak); ok {
			trim(i+1, 1, true)
			trim(i-1, -1, false)
		}
	}
}

// trimEdgeSpace trims the whitespace at one edge of a run. A link target
// holds no text, so the space to trim is the text just inside it; an
// element at the edge has its own edge trimmed, its spaces being the run's.
func trimEdgeSpace(content []Inline, leading bool) []Inline {
	for len(content) > 0 {
		i, step := 0, 1
		if !leading {
			i, step = len(content)-1, -1
		}
		for i+step >= 0 && i+step < len(content) {
			if _, ok := content[i].(*Anchor); !ok {
				break
			}
			i += step
		}
		switch v := content[i].(type) {
		case *Text:
			if leading {
				v.Value = strings.TrimLeft(v.Value, " \t\n\r")
			} else {
				v.Value = strings.TrimRight(v.Value, " \t\n\r")
			}
			if v.Value != "" || len(content) == 1 {
				return content
			}
			content = append(content[:i], content[i+1:]...)
		case *Styled:
			v.Content = trimEdgeSpace(v.Content, leading)
			return content
		case *Link:
			v.Content = trimEdgeSpace(v.Content, leading)
			return content
		default:
			return content
		}
	}
	return content
}

// trimEdgeBreaks drops line breaks at the start and end of a run, looking
// inside a single wrapping element at each end.
func trimEdgeBreaks(content []Inline) []Inline {
	for len(content) > 0 {
		if _, ok := content[0].(*LineBreak); ok {
			content = content[1:]
			continue
		}
		if st, ok := content[0].(*Styled); ok && len(st.Content) > 0 {
			if trimmed := trimEdgeBreaks(st.Content); len(trimmed) != len(st.Content) {
				st.Content = trimmed
				continue
			}
		}
		break
	}
	for len(content) > 0 {
		last := len(content) - 1
		if _, ok := content[last].(*LineBreak); ok {
			content = content[:last]
			continue
		}
		if st, ok := content[last].(*Styled); ok && len(st.Content) > 0 {
			if trimmed := trimEdgeBreaks(st.Content); len(trimmed) != len(st.Content) {
				st.Content = trimmed
				continue
			}
		}
		break
	}
	return content
}

// isSceneBreakText reports whether a paragraph is nothing but a separator.
//
// No prose consists solely of asterisks or a dash, so this is safe to act on,
// and the alternative is a stray dash floating in the text.
func isSceneBreakText(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	for _, r := range text {
		switch r {
		case '*', '~', '-', ' ', '\t', '\u2013', '\u2014', '\u00b7', '\u2022', '#':
		default:
			return false
		}
	}
	// A single hyphen is a separator here; two or more characters of any of
	// the above are too.
	return true
}

func atoiOr(s string, def int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && v > 0 {
		return v
	}
	return def
}

func firstN(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func firstWords(b Block) string {
	p, ok := b.(*Paragraph)
	if !ok {
		return ""
	}
	return firstN(InlineText(p.Content), 80)
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
