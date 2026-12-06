package ebook

import (
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/koliberal/koliber/ebook/mobiread"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// A Kindle book.
//
// mobiread opens the file and gives back the book's own HTML; mobiprep.go
// works out what it means. This file puts it through the same converter the
// Word path uses, so a book that arrives as a Kindle file is divided, typeset,
// checked and assembled exactly like one that arrives as a Word file. The
// difference is only where the structure comes from: the Word file says it
// in styles, the Kindle file in its markup and its table of contents.
//
// Why the HTML is walked here rather than handed to pandoc: pandoc's HTML
// reader keeps the elements and drops the attributes, and the attributes are
// where a Kindle book keeps what it means. The note a link leads to, the
// paragraph its table of contents calls a chapter title, the class that says
// a block is a poem or a caption: all of it would be gone before the walk
// began, and the converter already reads ordinary HTML.

// readMOBI reads a Kindle book and understands it.
func readMOBI(path string, meta Metadata, reading ReadOptions) (*mobiText, error) {
	src, err := mobiread.Read(path)
	if err != nil {
		return nil, err
	}
	return analyseMOBI(src, meta, reading), nil
}

// convertMOBIBook turns an understood Kindle book into a document ready to
// assemble.
func convertMOBIBook(t *mobiText, meta Metadata) *Document {
	c := &converter{
		meta:      meta,
		notesByID: map[string]int{},
		mediaUse:  map[string]bool{},
		unknown:   map[string]*UnknownStyle{},
		// A book without titles begins with a chapter like the others, not
		// with text before its first title.
		untitledChapters: len(t.report.untitled) > 0,
	}
	p := &mobiPlacer{converter: c, t: t}

	// The notes first, so the references in the text find them.
	for _, n := range t.notes {
		c.notesByID[mobiNoteID(n.number)] = n.number
	}
	for _, n := range t.notes {
		c.notes = append(c.notes, &Note{Number: n.number, Blocks: p.noteBlocks(n)})
	}
	c.counts.Notes = len(t.notes)

	for _, body := range t.bodies {
		for ch := body.FirstChild; ch != nil; ch = ch.NextSibling {
			p.place(ch)
		}
	}
	p.dropEmptyNoteDivision()
	p.settlePoems()
	c.finish()
	p.loadMedia()

	doc := &Document{
		Meta:     meta,
		Sections: c.sections,
		Notes:    c.notes,
		Media:    c.media,
		Report:   c.report(),
	}
	unlinkMissingAnchors(doc)
	return doc
}

// mobiPlacer puts the book's blocks into the converter's divisions.
type mobiPlacer struct {
	*converter
	t *mobiText
	// noteDivision is the division the book kept its notes in.
	noteDivision *Section
}

func (p *mobiPlacer) place(n *html.Node) {
	switch n.Type {
	case html.TextNode:
		if strings.TrimSpace(n.Data) != "" {
			p.appendBlock(&Paragraph{Content: []Inline{&Text{Value: n.Data}}})
		}
		return
	case html.ElementNode:
	default:
		return
	}
	if p.t.subtitleOf[n] {
		return
	}
	if pg := p.t.printPages[n]; pg != nil {
		p.placePrintPage(pg)
		return
	}
	if p.t.textAfter[n] {
		p.continueOnNewPage()
	}
	if d := p.t.divisions[n]; d != nil {
		p.startDivision(n, d)
		return
	}
	p.placeContent(n)
}

// placeContent places an element that does not open a division.
func (p *mobiPlacer) placeContent(n *html.Node) {
	if id, ok := anchorOf(n); ok {
		p.pendingAnchors = append(p.pendingAnchors, id)
		return
	}
	if isPageBreak(n) {
		return
	}
	if s, ok := p.t.shortLines[n]; ok {
		if content := p.inlinesFrom(n); showsSomething(content) {
			p.appendBlock(&Paragraph{Class: s.class(), Content: content})
		}
		return
	}
	if lvl := p.t.headings[n]; lvl > 0 {
		if content := p.inlinesFrom(n); InlineText(content) != "" {
			p.appendBlock(&Heading{Level: innerHeadingLevel(lvl), Content: content, Subtitle: p.subtitle(n)})
		}
		p.placeHoisted(n)
		return
	}
	if p.t.verses[n] {
		p.placeVerse(n)
		return
	}
	if transparent[n.Data] || (n.DataAtom == atom.Blockquote && p.t.holdsMarks(n)) {
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			p.place(ch)
		}
		return
	}
	blocks := p.blockFromNode(n)
	if len(blocks) == 1 {
		if para, ok := blocks[0].(*Paragraph); ok && para.Render == RenderParagraph &&
			isSceneBreakText(InlineText(para.Content)) {
			p.appendBlock(&Rule{EPUBType: "transition"})
			return
		}
	}
	for _, b := range blocks {
		if para, ok := b.(*Paragraph); ok && emptyParagraph(para) {
			// A paragraph left holding nothing but link targets hands them
			// on to what follows.
			for _, in := range para.Content {
				if a, ok := in.(*Anchor); ok {
					p.pendingAnchors = append(p.pendingAnchors, a.ID)
				}
			}
			continue
		}
		p.appendBlock(b)
	}
}

// emptyParagraph reports whether a paragraph shows nothing: no text, no
// picture, no note reference.
func emptyParagraph(para *Paragraph) bool { return !showsSomething(para.Content) }

func showsSomething(content []Inline) bool {
	for _, in := range content {
		switch v := in.(type) {
		case *Text:
			if strings.TrimSpace(strings.ReplaceAll(v.Value, "\u00a0", " ")) != "" {
				return true
			}
		case *Styled:
			if showsSomething(v.Content) {
				return true
			}
		case *Link:
			if showsSomething(v.Content) {
				return true
			}
		case *InlineImage, *NoteRef:
			return true
		}
	}
	return false
}

// startDivision opens a division at n.
func (p *mobiPlacer) startDivision(n *html.Node, d *mobiDivision) {
	var title []Inline
	if d.visible {
		title = p.inlinesFrom(n)
	}
	if InlineText(title) == "" && d.label != "" {
		title = append(title, &Text{Value: d.label})
	}
	p.dropEmptyNoteDivision()
	kind := sectionKindForTitle(InlineText(title))
	switch {
	case d.part:
		kind = SectionKindByID("part")
	case d.kind != "" && d.kind != "notes" && SectionKindByID(d.kind) != nil:
		kind = SectionKindByID(d.kind)
	}
	if kind.Display {
		// A dedication or an epigraph is the page itself; what the table
		// of contents called it is not shown.
		if !d.visible {
			title = nil
		}
	}
	if d.topLevel {
		p.currentPart = nil
	}
	p.startSection(kind, title)
	if d.kind == "notes" {
		p.noteDivision = p.current
	}
	if d.visible {
		if sub := p.subtitle(n); len(sub) > 0 {
			p.attachSubtitle(sub)
		}
		p.placeHoisted(n)
		return
	}
	// The division starts here, and what stands here is its text.
	p.placeContent(n)
}

// placePrintPage places a kept print page as a division of its kind, line by
// line as it is set. The text around it goes on as it would have without it.
func (p *mobiPlacer) placePrintPage(pg *mobiPrintPage) {
	p.dropEmptyNoteDivision()
	current, part := p.current, p.currentPart
	p.startSection(SectionKindByID(pg.kind), nil)
	for _, l := range p.t.printLines(pg) {
		content := p.inlinesFrom(l.n)
		// A heading on the page is a line set large, and bold unless the
		// stylesheets say otherwise.
		if headingLevel(l.n) > 0 && p.t.css.bold(l.n, false) {
			content = []Inline{&Styled{Tag: "strong", Content: content}}
		}
		if !showsSomething(content) {
			continue
		}
		p.appendBlock(&Paragraph{Class: l.setting.class(), Content: content})
	}
	p.current, p.currentPart = current, part
	p.closeOpen()
}

// continueOnNewPage goes on with the division in progress in a document of
// its own: its opening page stood alone, and its text begins on the next
// page.
func (p *mobiPlacer) continueOnNewPage() {
	host := p.current
	if host == nil {
		return
	}
	p.closeOpen()
	rest := &Section{Kind: host.Kind, Continues: host}
	host.Children = append(host.Children, rest)
	p.current = rest
}

// subtitle is the content of the lines a heading group sets under a title.
func (p *mobiPlacer) subtitle(n *html.Node) []Inline {
	var out []Inline
	for i, s := range p.t.subtitles[n] {
		if i > 0 {
			out = append(out, &LineBreak{})
		}
		out = append(out, p.inlinesFrom(s)...)
	}
	return out
}

// placeHoisted places the pictures taken out of a title, under it.
func (p *mobiPlacer) placeHoisted(n *html.Node) {
	for _, img := range p.t.hoisted[n] {
		for _, b := range p.figureFromImg(img, nil) {
			p.appendBlock(b)
		}
	}
}

// noteSectionNames are the titles of a division that holds a book's notes.
var noteSectionNames = map[string]bool{
	"notes": true, "endnotes": true, "footnotes": true, "note": true,
	"shënime": true, "shënimet": true, "shënim": true, "fusnota": true, "fusnotat": true,
	"shenime": true, "shenimet": true,
}

// dropEmptyNoteDivision removes the division in progress when it was the
// book's notes and the notes have all gone to the endnotes page: an empty
// "Notes" would stand beside the real one.
func (p *mobiPlacer) dropEmptyNoteDivision() {
	s := p.current
	if s == nil || len(p.t.notes) == 0 || len(s.Blocks) > 0 || len(s.Children) > 0 {
		return
	}
	if s != p.noteDivision && !noteSectionNames[matchKey(s.TitleText)] {
		return
	}
	remove := func(list []*Section) []*Section {
		for i, x := range list {
			if x == s {
				return append(list[:i], list[i+1:]...)
			}
		}
		return list
	}
	p.sections = remove(p.sections)
	if p.currentPart != nil {
		p.currentPart.Children = remove(p.currentPart.Children)
	}
	p.counts.Sections--
	if s.Kind.ID == "chapter" {
		p.counts.Chapters--
	}
	p.pendingAnchors = append(s.Anchors, p.pendingAnchors...)
	p.current = nil
	if p.currentPart == s {
		p.currentPart = nil
	}
}

// settlePoems makes a division that holds nothing but verse a poem.
//
// A book that lost its markup on the way to Kindle still shows its poems by
// their shape: every paragraph of the division is lines of verse length
// broken by hand. Such a division is read as stanzas; one paragraph of
// prose among them, and it is left as it is.
func (p *mobiPlacer) settlePoems() {
	for _, s := range (&Document{Sections: p.sections}).AllSections() {
		// A division whose opening page stands alone is prose.
		if s.Kind.ID != "chapter" || len(s.Blocks) == 0 || s.Continues != nil || len(s.Children) > 0 {
			continue
		}
		if v := versesByShape(s.Blocks); v != nil {
			s.Blocks = []Block{v}
			for _, st := range v.Stanzas {
				p.counts.VerseLines += len(st)
			}
		}
		all := true
		for _, b := range s.Blocks {
			if _, ok := b.(*Verse); !ok {
				all = false
				break
			}
		}
		if !all {
			continue
		}
		s.Kind = SectionKindByID("poem")
		for _, b := range s.Blocks {
			b.(*Verse).Standalone = true
		}
		p.counts.Chapters--
	}
}

// placeVerse places a poem: its stanzas are the blocks inside it, its lines
// the line elements or the runs between line breaks.
func (p *mobiPlacer) placeVerse(n *html.Node) {
	var stanzaNodes []*html.Node
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if id, ok := anchorOf(ch); ok {
			p.pendingAnchors = append(p.pendingAnchors, id)
			continue
		}
		if isBlock(ch) && hasContent(ch) {
			stanzaNodes = append(stanzaNodes, ch)
		}
	}
	if len(stanzaNodes) == 0 {
		stanzaNodes = []*html.Node{n}
	}
	v := &Verse{}
	for _, st := range stanzaNodes {
		var stanza []VerseLine
		for _, line := range verseLines(st) {
			content := p.inlinesFrom(line.node)
			if InlineText(content) == "" {
				continue
			}
			stanza = append(stanza, VerseLine{Indent: line.indent, Content: content})
		}
		if len(stanza) > 0 {
			v.Stanzas = append(v.Stanzas, stanza)
			p.counts.VerseLines += len(stanza)
		}
	}
	if len(v.Stanzas) == 0 {
		return
	}
	// The stanzas of one poem, set as blocks one after another, are one
	// poem.
	if p.current != nil && len(p.current.Blocks) > 0 && len(p.pendingAnchors) == 0 {
		if last, ok := p.current.Blocks[len(p.current.Blocks)-1].(*Verse); ok {
			last.Stanzas = append(last.Stanzas, v.Stanzas...)
			return
		}
	}
	p.appendBlock(v)
}

// verseLineChars is the longest a line of verse runs. Longer, and the
// break is prose's.
const verseLineChars = 90

// versesByShape reads a run of paragraphs as one poem when every one of
// them is short lines broken by hand, and returns nil otherwise.
func versesByShape(blocks []Block) *Verse {
	v := &Verse{}
	lines := 0
	for _, b := range blocks {
		para, ok := b.(*Paragraph)
		if !ok || para.Render != RenderParagraph {
			return nil
		}
		stanza := splitVerseLines(para.Content)
		if len(stanza) == 0 {
			continue
		}
		for _, l := range stanza {
			if len([]rune(InlineText(l.Content))) > verseLineChars {
				return nil
			}
		}
		lines += len(stanza)
		v.Stanzas = append(v.Stanzas, stanza)
	}
	// Two lines at least, and more lines than stanzas: verse, not a list of
	// short paragraphs.
	if lines < 2 || lines <= len(v.Stanzas) {
		return nil
	}
	return v
}

type verseLine struct {
	node   *html.Node
	indent int
}

var indentClass = regexp.MustCompile(`(?i)(?:^|\s)(?:i|indent|ind)-?(\d{1,2})(?:\s|$)`)

// verseLines splits a stanza into lines: each element a book marks as a
// line, or each run between line breaks. A line's indent is read from its
// class, "i2" or "indent2".
func verseLines(st *html.Node) []verseLine {
	var lines []verseLine
	var run []*html.Node
	flush := func(indent int) {
		if len(run) == 0 {
			return
		}
		holder := &html.Node{Type: html.ElementNode, Data: "span", DataAtom: atom.Span}
		for _, r := range run {
			if r.Parent != nil {
				r.Parent.RemoveChild(r)
			}
			holder.AppendChild(r)
		}
		run = nil
		lines = append(lines, verseLine{node: holder, indent: indent})
	}
	var visit func(n *html.Node)
	visit = func(n *html.Node) {
		var kids []*html.Node
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			kids = append(kids, c)
		}
		for _, c := range kids {
			switch {
			case c.Type == html.ElementNode && c.DataAtom == atom.Br:
				flush(0)
			case c.Type == html.ElementNode && (isBlock(c) || isLineElement(c)):
				flush(0)
				if hasBlockChild(c) || hasLineChild(c) {
					visit(c)
					continue
				}
				indent := 0
				if m := indentClass.FindStringSubmatch(attrOf(c, "class")); m != nil {
					indent, _ = strconv.Atoi(m[1])
				}
				// A line that ends in a break is still one line.
				var inner []*html.Node
				for x := c.FirstChild; x != nil; x = x.NextSibling {
					inner = append(inner, x)
				}
				for _, x := range inner {
					if x.Type == html.ElementNode && x.DataAtom == atom.Br {
						flush(indent)
						continue
					}
					run = append(run, x)
				}
				flush(indent)
			default:
				run = append(run, c)
			}
		}
	}
	visit(st)
	flush(0)
	// Indents counted in half steps, as some books write them, are
	// halved.
	allEven := true
	for _, l := range lines {
		if l.indent%2 != 0 {
			allEven = false
		}
	}
	for i := range lines {
		if allEven {
			lines[i].indent /= 2
		}
		if lines[i].indent > 6 {
			lines[i].indent = 6
		}
	}
	return lines
}

var lineClass = regexp.MustCompile(`(?i)(?:^|\s)(?:line|verse-line|l|i\d{1,2}|indent\d{1,2})(?:\s|$)`)

func isLineElement(n *html.Node) bool {
	return (n.DataAtom == atom.Span || n.DataAtom == atom.Div) && lineClass.MatchString(attrOf(n, "class"))
}

func hasLineChild(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && isLineElement(c) {
			return true
		}
	}
	return false
}

// noteLabelLead is a note's own number at the start of its text, with what
// a removed backlink leaves around it.
var noteLabelLead = regexp.MustCompile(`^\s*[\[(]?\s*(\d{1,4}[a-z]?|[ivxlcdm]{1,7}|[*†‡§¶#]{1,3})\s*[\])]?([.:)])?\s*(\(\s*\)|\[\s*\])?`)

var backlinkLeftover = regexp.MustCompile(`^\s*[.:)\]]\s+`)

// noteBlocks converts a note's passage, without its backlinks and without
// the number it carried in the book: the endnotes page numbers its notes.
func (p *mobiPlacer) noteBlocks(n *mobiNote) []Block {
	for l := range n.backlinks {
		detach(l)
	}
	var blocks []Block
	for _, part := range n.body {
		if !hasContent(part) {
			continue
		}
		if part.DataAtom == atom.Blockquote || part.DataAtom == atom.Li || part.DataAtom == atom.Aside || transparent[part.Data] {
			blocks = append(blocks, p.blocksFrom(part)...)
		} else {
			blocks = append(blocks, p.blockFromNode(part)...)
		}
	}
	// What the backlinks left, and the book's own number.
	for len(blocks) > 0 {
		para, ok := blocks[0].(*Paragraph)
		if !ok {
			break
		}
		stripNoteLabel(para, n.label, len(n.backlinks) > 0)
		if !emptyParagraph(para) {
			break
		}
		blocks = blocks[1:]
	}
	if len(blocks) == 0 {
		return []Block{&Paragraph{}}
	}
	return blocks
}

func stripNoteLabel(para *Paragraph, refLabel string, hadBacklink bool) {
	i := 0
	for i < len(para.Content) {
		if _, ok := para.Content[i].(*Anchor); !ok {
			break
		}
		i++
	}
	if i >= len(para.Content) {
		return
	}
	t, ok := para.Content[i].(*Text)
	if !ok {
		para.Content = trimInlineSpace(para.Content)
		return
	}
	if m := noteLabelLead.FindStringSubmatchIndex(t.Value); m != nil {
		label := t.Value[m[2]:m[3]]
		marked := m[4] >= 0 || m[6] >= 0 || strings.HasPrefix(strings.TrimSpace(t.Value), "[") || strings.HasPrefix(strings.TrimSpace(t.Value), "(")
		if label == strings.Trim(refLabel, "[]() ") || marked || hadBacklink && m[6] >= 0 {
			t.Value = t.Value[m[1]:]
		}
	} else if hadBacklink {
		// The number was the backlink, and the punctuation after it is
		// what is left: "1. The mutineers" became ". The mutineers".
		t.Value = backlinkLeftover.ReplaceAllString(t.Value, "")
	}
	para.Content = trimInlineSpace(para.Content)
}

// loadMedia adds the pictures the book uses.
func (p *mobiPlacer) loadMedia() {
	keys := make([]string, 0, len(p.mediaUse))
	for k := range p.mediaUse {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		res := p.t.src.Resources[key]
		if res == nil {
			continue
		}
		if MediaTypeForFilename(key) == "" || res.MediaType == "image/bmp" {
			p.anomalies = append(p.anomalies, MappingAnomaly{Code: "unsupported_image", Where: key})
			continue
		}
		p.media = append(p.media, &Media{Key: key, Filename: key, MediaType: res.MediaType, Data: res.Data})
	}
}

// unlinkMissingAnchors keeps the text of an internal link whose target did
// not make it into the book, and drops the link: a link that leads nowhere
// fails validation and helps no reader.
func unlinkMissingAnchors(d *Document) {
	have := map[string]bool{}
	for _, s := range d.AllSections() {
		for _, id := range s.Anchors {
			have[id] = true
		}
		forEachSectionInline(s, func(in Inline) {
			if a, ok := in.(*Anchor); ok {
				have[a.ID] = true
			}
		})
	}
	for _, n := range d.Notes {
		forEachInline(n.Blocks, func(in Inline) {
			if a, ok := in.(*Anchor); ok {
				have[a.ID] = true
			}
		})
	}
	fix := func(content []Inline) []Inline {
		return mapLinks(content, func(l *Link) []Inline {
			if strings.HasPrefix(l.Href, "#") && !have[l.Href[1:]] {
				return l.Content
			}
			return []Inline{l}
		})
	}
	for _, s := range d.AllSections() {
		s.Title, s.Subtitle = fix(s.Title), fix(s.Subtitle)
		mapBlockInlines(s.Blocks, fix)
	}
	for _, n := range d.Notes {
		mapBlockInlines(n.Blocks, fix)
	}
}

// mapLinks rewrites every link in a run, at any depth.
func mapLinks(content []Inline, fn func(*Link) []Inline) []Inline {
	var out []Inline
	for _, in := range content {
		switch v := in.(type) {
		case *Link:
			v.Content = mapLinks(v.Content, fn)
			out = append(out, fn(v)...)
		case *Styled:
			v.Content = mapLinks(v.Content, fn)
			out = append(out, v)
		default:
			out = append(out, in)
		}
	}
	return out
}

// mapBlockInlines applies fn to every run of inline content under blocks.
func mapBlockInlines(blocks []Block, fn func([]Inline) []Inline) {
	for _, b := range blocks {
		switch v := b.(type) {
		case *Paragraph:
			v.Content = fn(v.Content)
		case *Heading:
			v.Content, v.Subtitle = fn(v.Content), fn(v.Subtitle)
		case *Quote:
			mapBlockInlines(v.Blocks, fn)
		case *Verse:
			for i := range v.Stanzas {
				for j := range v.Stanzas[i] {
					v.Stanzas[i][j].Content = fn(v.Stanzas[i][j].Content)
				}
			}
		case *List:
			for _, item := range v.Items {
				mapBlockInlines(item, fn)
			}
		case *Table:
			v.Caption = fn(v.Caption)
			for _, rows := range [][]TableRow{v.Head, v.Body} {
				for _, r := range rows {
					for _, c := range r.Cells {
						mapBlockInlines(c.Blocks, fn)
					}
				}
			}
		case *Figure:
			v.Caption = fn(v.Caption)
		case *Cite:
			v.Content = fn(v.Content)
		}
	}
}

// mobiReadError turns a reading failure into the check's finding.
func mobiReadError(err error) *ManuscriptReport {
	code := CodeMOBIUnreadable
	switch {
	case errors.Is(err, mobiread.ErrEncrypted):
		code = CodeMOBIEncrypted
	case errors.Is(err, mobiread.ErrPrintReplica):
		code = CodeMOBIPrintReplica
	}
	return &ManuscriptReport{
		Format:    FormatMOBI,
		Buildable: false,
		Findings:  []Finding{{Code: code, Severity: SeverityBlocking, Count: 1}},
	}
}
