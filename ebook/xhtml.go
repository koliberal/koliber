package ebook

import (
	"fmt"
	"sort"
	"strings"
)

// XHTML rendering.
//
// Every content document in the book is written here, from the tree, with the
// semantics already decided. Nothing downstream rewrites this output, so the
// rules that keep an EPUB valid live in exactly one place: attributes are
// escaped, void elements are closed, the epub namespace is declared once on
// the root, and any vocabulary prefix a document uses is declared on that
// document rather than only in the package.

const (
	xhtmlNS = "http://www.w3.org/1999/xhtml"
	epubNS  = "http://www.idpf.org/2007/ops"
	// z3998Vocab is the DAISY structural vocabulary. A document using a
	// z3998: prefixed epub:type must declare the prefix on its own <html>
	// element; declaring it only in the package document is the mistake that
	// produced OPF-028 errors in the previous pipeline, because the package
	// declaration does not reach content documents.
	z3998Vocab = "http://www.daisy.org/z3998/2012/vocab/structure/"
	// seVocab is the Standard Ebooks vocabulary, for the few semantics the
	// DAISY one lacks: the label of a numbered division, a letter's
	// dateline.
	seVocab = "https://standardebooks.org/vocab/1.0"
)

// escapeText escapes a text node.
func escapeText(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}

// escapeAttr escapes an attribute value.
func escapeAttr(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

// docBuilder accumulates one XHTML document and records what vocabularies it
// used, so the root element can declare exactly the prefixes it needs.
type docBuilder struct {
	b        strings.Builder
	usesZ399 bool
	usesSE   bool
	indent   int
	// depth is how many levels deeper than a division's own every heading
	// in the document renders: 1 for a chapter inside a part.
	depth int
	// kind is the division being written, which decides what an epigraph
	// inside it is: the page itself, or the opening of a chapter.
	kind string
}

func (d *docBuilder) tabs() string { return strings.Repeat("\t", d.indent) }

func (d *docBuilder) line(format string, args ...any) {
	d.b.WriteString(d.tabs())
	if len(args) == 0 {
		d.b.WriteString(format)
	} else {
		fmt.Fprintf(&d.b, format, args...)
	}
	d.b.WriteString("\n")
}

func (d *docBuilder) raw(s string) { d.b.WriteString(s) }

// noteEPUBType records any vocabulary prefix used by an epub:type value.
func (d *docBuilder) noteEPUBType(v string) {
	if strings.Contains(v, "z3998:") {
		d.usesZ399 = true
	}
	if strings.Contains(v, "se:") {
		d.usesSE = true
	}
}

// prefixes is the epub:prefix value declaring the vocabularies a document
// used, or "" when it used none beyond the default.
func (d *docBuilder) prefixes() string {
	var p []string
	if d.usesZ399 {
		p = append(p, "z3998: "+z3998Vocab)
	}
	if d.usesSE {
		p = append(p, "se: "+seVocab)
	}
	return strings.Join(p, " ")
}

// attrs renders an attribute list, skipping empty values, in a stable order.
func attrs(pairs map[string]string) string {
	if len(pairs) == 0 {
		return ""
	}
	keys := make([]string, 0, len(pairs))
	for k, v := range pairs {
		if strings.TrimSpace(v) == "" {
			continue
		}
		keys = append(keys, k)
	}
	// Stable, and with the attributes a reader cares about first.
	rank := map[string]int{"id": 0, "epub:type": 1, "role": 2, "class": 3, "xml:lang": 4, "lang": 5}
	sort.Slice(keys, func(i, j int) bool {
		ri, oki := rank[keys[i]]
		rj, okj := rank[keys[j]]
		if oki && okj {
			return ri < rj
		}
		if oki != okj {
			return oki
		}
		return keys[i] < keys[j]
	})
	var b strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&b, ` %s="%s"`, k, escapeAttr(pairs[k]))
	}
	return b.String()
}

// renderInline writes inline content.
func (d *docBuilder) renderInline(content []Inline) string {
	var b strings.Builder
	d.writeInline(&b, content)
	return b.String()
}

func (d *docBuilder) writeInline(b *strings.Builder, content []Inline) {
	for _, in := range content {
		switch v := in.(type) {
		case *Text:
			b.WriteString(escapeText(v.Value))

		case *Styled:
			tag := v.Tag
			if tag == "" {
				tag = "span"
			}
			d.noteEPUBType(v.EPUBType)
			a := map[string]string{"epub:type": v.EPUBType, "title": v.Title, "class": v.Class}
			if v.Lang != "" {
				a["xml:lang"] = v.Lang
				a["lang"] = v.Lang
			}
			fmt.Fprintf(b, "<%s%s>", tag, attrs(a))
			d.writeInline(b, v.Content)
			fmt.Fprintf(b, "</%s>", tag)

		case *Link:
			fmt.Fprintf(b, `<a href="%s">`, escapeAttr(v.Href))
			d.writeInline(b, v.Content)
			b.WriteString("</a>")

		case *NoteRef:
			// Standard Ebooks shape: a superscript link carrying the
			// noteref semantic, with an id the endnote links back to.
			fmt.Fprintf(b,
				`<a href="endnotes.xhtml#note-%d" id="noteref-%d" epub:type="noteref" role="doc-noteref">%d</a>`,
				v.Number, v.Number, v.Number)

		case *LineBreak:
			b.WriteString("<br/>")

		case *Anchor:
			fmt.Fprintf(b, `<span id="%s"></span>`, escapeAttr(v.ID))

		case *InlineImage:
			fmt.Fprintf(b, `<img src="../images/%s" alt="%s"/>`,
				escapeAttr(v.Source), escapeAttr(v.Alt))
		}
	}
}

// renderBlocks writes a slice of blocks at the current indent.
func (d *docBuilder) renderBlocks(blocks []Block) {
	for _, blk := range blocks {
		d.renderBlock(blk)
	}
}

func (d *docBuilder) renderBlock(blk Block) {
	switch v := blk.(type) {

	case *Paragraph:
		inner := d.renderInline(v.Content)
		switch v.Render {
		case RenderTransition:
			d.line(`<hr epub:type="transition"/>`)
		case RenderSignature:
			d.noteEPUBType("z3998:signature")
			d.line(`<p epub:type="z3998:signature">%s</p>`, inner)
		case RenderPersona:
			d.noteEPUBType("z3998:persona")
			d.line(`<p epub:type="z3998:persona">%s</p>`, inner)
		case RenderStageDirection:
			d.noteEPUBType("z3998:stage-direction")
			d.line(`<p epub:type="z3998:stage-direction">%s</p>`, inner)
		case RenderSalutation:
			d.noteEPUBType("z3998:salutation")
			d.line(`<p epub:type="z3998:salutation">%s</p>`, inner)
		case RenderPostscript:
			d.noteEPUBType("z3998:postscript")
			d.line(`<p epub:type="z3998:postscript">%s</p>`, inner)
		case RenderDateline:
			// Outside a letter a dateline has no term of its own: it is the
			// first line of a sign-off, and the footer around it says so.
			d.line("<p>%s</p>", inner)
		case RenderTitleSubtitle:
			d.line(`<p epub:type="subtitle">%s</p>`, inner)
		case RenderTitleAuthor:
			d.noteEPUBType("z3998:author")
			d.line(`<p epub:type="z3998:author">%s</p>`, inner)
		default:
			if strings.TrimSpace(inner) == "" {
				return
			}
			d.line("<p%s>%s</p>", attrs(map[string]string{"class": v.Class, "xml:lang": v.Lang, "lang": v.Lang}), inner)
		}

	case *Heading:
		level := v.Level + d.depth
		if level < 2 {
			level = 2
		}
		if level > 6 {
			level = 6
		}
		if len(v.Subtitle) == 0 {
			a := attrs(map[string]string{"id": v.ID})
			d.line("<h%d%s>%s</h%d>", level, a, d.renderInline(v.Content), level)
			return
		}
		d.line("<hgroup%s>", attrs(map[string]string{"id": v.ID}))
		d.indent++
		d.line("<h%d>%s</h%d>", level, d.renderInline(v.Content), level)
		d.line(`<p epub:type="subtitle">%s</p>`, d.renderInline(v.Subtitle))
		d.indent--
		d.line("</hgroup>")

	case *Quote:
		switch {
		case v.EPUBType == "z3998:letter":
			d.renderLetter(v)
			return
		case v.EPUBType == "epigraph" && d.kind == "epigraph":
			// The page is the epigraph, and the section says so. The
			// quotation on it is a plain one.
			d.line("<blockquote>")
		default:
			d.noteEPUBType(v.EPUBType)
			a := map[string]string{"epub:type": v.EPUBType}
			if v.EPUBType == "epigraph" {
				a["role"] = "doc-epigraph"
			}
			d.line("<blockquote%s>", attrs(a))
		}
		d.indent++
		d.renderBlocks(v.Blocks)
		d.indent--
		d.line("</blockquote>")

	case *Verse:
		// Standard Ebooks verse: a blockquote carrying z3998:poem, one
		// paragraph per stanza, one span per line, breaks between lines.
		// Indented lines keep their indent as a class local.css can style.
		// A poem's own text is written without the blockquote: its
		// division is the poem.
		if !v.Standalone {
			d.noteEPUBType("z3998:poem")
			d.line(`<blockquote epub:type="z3998:poem">`)
			d.indent++
		}
		for _, stanza := range v.Stanzas {
			if len(stanza) == 0 {
				continue
			}
			d.line("<p>")
			d.indent++
			for i, ln := range stanza {
				cls := ""
				if ln.Indent > 0 {
					n := ln.Indent
					if n > 4 {
						n = 4
					}
					cls = fmt.Sprintf("i%d", n)
				}
				span := fmt.Sprintf("<span%s>%s</span>",
					attrs(map[string]string{"class": cls}), d.renderVerseLine(ln.Content))
				if i < len(stanza)-1 {
					d.line("%s<br/>", span)
				} else {
					d.line("%s", span)
				}
			}
			d.indent--
			d.line("</p>")
		}
		if !v.Standalone {
			d.indent--
			d.line("</blockquote>")
		}

	case *List:
		tag := "ul"
		a := map[string]string{}
		if v.Ordered {
			tag = "ol"
			if v.Start > 1 {
				a["start"] = fmt.Sprintf("%d", v.Start)
			}
		}
		d.line("<%s%s>", tag, attrs(a))
		d.indent++
		for _, item := range v.Items {
			// A single-paragraph item is written inline, which is both
			// smaller and what a human would have written by hand.
			if len(item) == 1 {
				if p, ok := item[0].(*Paragraph); ok && p.Render == RenderParagraph {
					d.line("<li>%s</li>", d.renderInline(p.Content))
					continue
				}
			}
			d.line("<li>")
			d.indent++
			d.renderBlocks(item)
			d.indent--
			d.line("</li>")
		}
		d.indent--
		d.line("</%s>", tag)

	case *Table:
		d.line("<table>")
		d.indent++
		if len(v.Caption) > 0 {
			d.line("<caption>%s</caption>", d.renderInline(v.Caption))
		}
		if len(v.Head) > 0 {
			d.line("<thead>")
			d.indent++
			for _, r := range v.Head {
				d.renderTableRow(r, true)
			}
			d.indent--
			d.line("</thead>")
		}
		if len(v.Body) > 0 {
			d.line("<tbody>")
			d.indent++
			for _, r := range v.Body {
				d.renderTableRow(r, false)
			}
			d.indent--
			d.line("</tbody>")
		}
		d.indent--
		d.line("</table>")

	case *Figure:
		a := map[string]string{"id": v.ID, "class": "illustration"}
		d.line("<figure%s>", attrs(a))
		d.indent++
		d.line(`<img src="../images/%s" alt="%s"/>`, escapeAttr(v.Source), escapeAttr(v.Alt))
		if len(v.Caption) > 0 {
			d.line("<figcaption>%s</figcaption>", d.renderInline(v.Caption))
		}
		d.indent--
		d.line("</figure>")

	case *Cite:
		d.line("<cite>%s</cite>", d.renderInline(v.Content))

	case *Rule:
		d.noteEPUBType(v.EPUBType)
		d.line("<hr%s/>", attrs(map[string]string{"epub:type": v.EPUBType}))

	case *endnoteList:
		// Standard Ebooks shape: an ordered list of notes, each an <li>
		// carrying the endnote semantic, ending in a backlink to the
		// reference that pointed here.
		d.line("<ol>")
		d.indent++
		for _, n := range v.Notes {
			d.line(`<li id="note-%d" epub:type="endnote">`, n.Number)
			d.indent++
			d.renderEndnoteBody(n, v.Label)
			d.indent--
			d.line("</li>")
		}
		d.indent--
		d.line("</ol>")

	case *navList:
		d.noteEPUBType(v.EPUBType)
		d.line("<nav%s>", attrs(map[string]string{"epub:type": v.EPUBType, "role": dpubRole[v.EPUBType]}))
		d.indent++
		d.line("<ol>")
		d.indent++
		for _, e := range v.Entries {
			d.line(`<li><a href="%s#%s">%s</a></li>`,
				escapeAttr(e.File), escapeAttr(e.ID), escapeText(e.Text))
		}
		d.indent--
		d.line("</ol>")
		d.indent--
		d.line("</nav>")
	}
}

// renderEndnoteBody writes a note's paragraphs and appends the backlink to
// the last one, which is where a reader expects to find it.
func (d *docBuilder) renderEndnoteBody(n *Note, label string) {
	// A note nothing references has nowhere to go back to, and a link to a
	// fragment that does not exist is an EPUBCheck error. The arrow carries
	// the text presentation selector (U+FE0E): bare, iOS draws it as a
	// colour emoji whenever the book's font lacks it.
	backlink := ""
	if n.RefFile != "" {
		backlink = fmt.Sprintf(
			` <a href="%s#noteref-%d" epub:type="backlink" role="doc-backlink" aria-label="%s">↩&#xFE0E;</a>`,
			escapeAttr(n.RefFile), n.Number, escapeAttr(label))
	}

	lastPara := -1
	for i, b := range n.Blocks {
		if _, ok := b.(*Paragraph); ok {
			lastPara = i
		}
	}
	if lastPara < 0 {
		d.renderBlocks(n.Blocks)
		if backlink != "" {
			d.line("<p>%s</p>", strings.TrimSpace(backlink))
		}
		return
	}
	for i, b := range n.Blocks {
		if i == lastPara {
			p := b.(*Paragraph)
			d.line("<p>%s%s</p>", d.renderInline(p.Content), backlink)
			continue
		}
		d.renderBlock(b)
	}
}

func (d *docBuilder) renderTableRow(r TableRow, header bool) {
	d.line("<tr>")
	d.indent++
	for _, c := range r.Cells {
		tag := "td"
		a := map[string]string{}
		if c.Header || header {
			tag = "th"
			scope := c.Scope
			if scope == "" {
				if header {
					scope = "col"
				} else {
					scope = "row"
				}
			}
			a["scope"] = scope
		}
		if c.ColSpan > 1 {
			a["colspan"] = fmt.Sprintf("%d", c.ColSpan)
		}
		if c.RowSpan > 1 {
			a["rowspan"] = fmt.Sprintf("%d", c.RowSpan)
		}
		if c.Align != "" {
			a["class"] = "align-" + c.Align
		}
		// A cell holding one plain paragraph is written inline.
		if len(c.Blocks) == 1 {
			if p, ok := c.Blocks[0].(*Paragraph); ok && p.Render == RenderParagraph {
				d.line("<%s%s>%s</%s>", tag, attrs(a), d.renderInline(p.Content), tag)
				continue
			}
		}
		d.line("<%s%s>", tag, attrs(a))
		d.indent++
		d.renderBlocks(c.Blocks)
		d.indent--
		d.line("</%s>", tag)
	}
	d.indent--
	d.line("</tr>")
}

// dpubRole maps an epub:type onto its DPUB-ARIA role.
//
// Only mappings that are correct on the element the assembler puts them on
// are listed. doc-cover is deliberately absent: it is defined for images, and
// putting it on a section is an EPUBCheck error.
var dpubRole = map[string]string{
	"foreword":        "doc-foreword",
	"preface":         "doc-preface",
	"introduction":    "doc-introduction",
	"prologue":        "doc-prologue",
	"chapter":         "doc-chapter",
	"part":            "doc-part",
	"epilogue":        "doc-epilogue",
	"afterword":       "doc-afterword",
	"conclusion":      "doc-conclusion",
	"appendix":        "doc-appendix",
	"glossary":        "doc-glossary",
	"bibliography":    "doc-bibliography",
	"index":           "doc-index",
	"acknowledgments": "doc-acknowledgments",
	"dedication":      "doc-dedication",
	"epigraph":        "doc-epigraph",
	"endnotes":        "doc-endnotes",
	"toc":             "doc-toc",
}

// Deliberately absent from dpubRole:
//
//   - doc-cover, which is defined for images; on a section EPUBCheck rejects it.
//   - doc-loi and doc-lot, which DPUB-ARIA does not define at all. A <nav>
//     element accepts only doc-index, doc-pagelist, doc-toc and the generic
//     navigation roles, so a list of illustrations carries its epub:type and
//     no role.
//   - doc-endnote (singular), deprecated in DPUB-ARIA 1.1. The plural
//     doc-endnotes on the containing section is still current and is emitted.

// renderSectionDocument writes one complete content document for a section.
//
// A division's document holds that division alone. The chapters of a part
// have documents of their own, so a part's document is its title page and
// nothing more; the table of contents is where the two are nested.
func renderSectionDocument(s *Section, lang, bookTitle string, L *localeStrings) string {
	d := &docBuilder{indent: 2, depth: s.depth, kind: s.Kind.ID}

	renderOne(d, s)

	// A translation's document is in the translation's language.
	if s.Lang != "" {
		lang = s.Lang
	}

	// A document title is required and must not be empty, so a page with no
	// name of its own is named after the book.
	title := s.TitleText
	if title == "" {
		title = L.sectionTitle(s.Kind.ID)
	}
	if title == "" {
		title = bookTitle
	}
	if title == "" {
		title = "Libri"
	}
	return wrapDocument(d, title, lang, string(s.Kind.Matter))
}

// renderOne writes a section element.
func renderOne(d *docBuilder, s *Section) {
	epubType := s.Kind.EPUBType
	d.noteEPUBType(epubType)
	a := map[string]string{
		"id":        s.ID,
		"epub:type": epubType,
		"role":      dpubRole[epubType],
	}
	element := "section"
	if s.Kind.Article {
		element = "article"
	}
	d.line("<%s%s>", element, attrs(a))
	d.indent++

	blocks := s.Blocks
	if hasSectionHeading(s) {
		// A division whose title is followed by an epigraph carries both in
		// a <header>. A bare title needs none, per the Standard Ebooks
		// manual.
		n := 0
		for n < len(blocks) && isEpigraphQuote(blocks[n]) {
			n++
		}
		if n > 0 {
			d.line("<header>")
			d.indent++
			d.renderSectionHeading(s)
			d.renderBlocks(blocks[:n])
			d.indent--
			d.line("</header>")
			blocks = blocks[n:]
		} else {
			d.renderSectionHeading(s)
		}
	}

	// A preface, a dedication or a chapter that ends with a place and date
	// and a name signs off in a <footer>.
	body, signoff := splitSignoff(blocks)
	d.renderBlocks(body)
	if len(signoff) > 0 {
		d.line("<footer>")
		d.indent++
		d.renderBlocks(signoff)
		d.indent--
		d.line("</footer>")
	}

	d.indent--
	d.line("</%s>", element)
}

func hasSectionHeading(s *Section) bool {
	return len(s.Title) > 0 || len(s.Label) > 0 || len(s.Ordinal) > 0
}

func isEpigraphQuote(b Block) bool {
	q, ok := b.(*Quote)
	return ok && q.EPUBType == "epigraph"
}

// splitSignoff separates the trailing dateline and signature from the blocks
// before them.
func splitSignoff(blocks []Block) (body, signoff []Block) {
	i := len(blocks)
	for i > 0 {
		p, ok := blocks[i-1].(*Paragraph)
		if !ok || (p.Render != RenderSignature && p.Render != RenderDateline) {
			break
		}
		i--
	}
	return blocks[:i], blocks[i:]
}

// renderSectionHeading writes a division's title.
//
// A division's title is a bare heading, h2 by default and one level deeper
// for every division around it. h1 is reserved for the full title on the
// title page, which asks for it explicitly. A numbered division marks its
// label and ordinal, and when it also has a name, or a subtitle, the lines
// are kept together in an <hgroup> the Standard Ebooks way.
func (d *docBuilder) renderSectionHeading(s *Section) {
	level := s.TitleLevel
	if level == 0 {
		level = 2
	}
	level += d.depth
	if level > 6 {
		level = 6
	}
	typ := s.TitleType
	if typ == "" {
		typ = "title"
	}

	numbered := len(s.Label) > 0 || len(s.Ordinal) > 0
	main := d.renderInline(s.Title)
	if numbered {
		main = d.renderLabelOrdinal(s)
	}
	hasName := numbered && len(s.Title) > 0
	if !hasName && len(s.Subtitle) == 0 {
		d.noteEPUBType(typ)
		d.line("<h%d%s>%s</h%d>", level, attrs(map[string]string{"epub:type": typ}), main, level)
		return
	}

	d.line("<hgroup>")
	d.indent++
	if hasName {
		d.line("<h%d>%s</h%d>", level, main, level)
		d.noteEPUBType(typ)
		d.line("<p%s>%s</p>", attrs(map[string]string{"epub:type": typ}), d.renderInline(s.Title))
	} else {
		d.noteEPUBType(typ)
		d.line("<h%d%s>%s</h%d>", level, attrs(map[string]string{"epub:type": typ}), main, level)
	}
	if len(s.Subtitle) > 0 {
		d.line(`<p epub:type="subtitle">%s</p>`, d.renderInline(s.Subtitle))
	}
	d.indent--
	d.line("</hgroup>")
}

// renderLabelOrdinal writes "Kapitulli i parë" as its two halves.
func (d *docBuilder) renderLabelOrdinal(s *Section) string {
	var parts []string
	if len(s.Label) > 0 {
		d.noteEPUBType("se:label")
		parts = append(parts, `<span epub:type="se:label">`+d.renderInline(s.Label)+`</span>`)
	}
	if len(s.Ordinal) > 0 {
		typ := "z3998:ordinal"
		if s.OrdinalRoman {
			typ += " z3998:roman"
		}
		d.noteEPUBType(typ)
		parts = append(parts, `<span epub:type="`+typ+`">`+d.renderInline(s.Ordinal)+`</span>`)
	}
	return strings.Join(parts, " ")
}

// renderLetter writes a letter the Standard Ebooks way: the place, the date
// and the greeting in a <header>, the body, the dateline and the signature in
// a <footer>, and any postscript after it.
func (d *docBuilder) renderLetter(q *Quote) {
	blocks := q.Blocks
	head := 0
	for head < len(blocks) && isLetterPart(blocks[head], RenderDateline, RenderSalutation) {
		head++
	}
	tail := len(blocks)
	for tail > head && isLetterPart(blocks[tail-1], RenderPostscript) {
		tail--
	}
	foot := tail
	for foot > head && isLetterPart(blocks[foot-1], RenderDateline, RenderSignature) {
		foot--
	}

	d.noteEPUBType("z3998:letter")
	d.line(`<blockquote epub:type="z3998:letter">`)
	d.indent++
	if head > 0 {
		d.line(`<header role="presentation">`)
		d.indent++
		d.renderLetterParts(blocks[:head])
		d.indent--
		d.line("</header>")
	}
	d.renderBlocks(blocks[head:foot])
	if foot < tail {
		d.line(`<footer role="presentation">`)
		d.indent++
		d.renderLetterParts(blocks[foot:tail])
		d.indent--
		d.line("</footer>")
	}
	d.renderBlocks(blocks[tail:])
	d.indent--
	d.line("</blockquote>")
}

func isLetterPart(b Block, renders ...BlockRender) bool {
	p, ok := b.(*Paragraph)
	if !ok {
		return false
	}
	for _, r := range renders {
		if p.Render == r {
			return true
		}
	}
	return false
}

// renderLetterParts writes the lines of a letter's header or footer. A
// letter's dateline and its signer have terms of their own.
func (d *docBuilder) renderLetterParts(blocks []Block) {
	for _, b := range blocks {
		p := b.(*Paragraph)
		inner := d.renderInline(p.Content)
		switch p.Render {
		case RenderDateline:
			d.noteEPUBType("se:letter.dateline")
			d.line(`<p epub:type="se:letter.dateline">%s</p>`, inner)
		case RenderSignature:
			d.noteEPUBType("z3998:sender z3998:signature")
			d.line(`<p epub:type="z3998:sender z3998:signature">%s</p>`, inner)
		default:
			d.renderBlock(b)
		}
	}
}

// renderVerseLine writes a line of verse. A line of speech opens with an em
// dash, and the dash is hung in the margin so the words of every line start
// at the same place.
func (d *docBuilder) renderVerseLine(content []Inline) string {
	if len(content) > 0 {
		if t, ok := content[0].(*Text); ok {
			rest := strings.TrimLeft(t.Value, " \u00a0\u2060")
			if strings.HasPrefix(rest, string(emDash)) {
				rest = strings.TrimLeft(strings.TrimPrefix(rest, string(emDash)), " \u00a0\u2060")
				tail := append([]Inline{&Text{Value: rest}}, content[1:]...)
				return `<span class="dash">` + string(emDash) + " </span>" + d.renderInline(tail)
			}
		}
	}
	return d.renderInline(content)
}

// wrapDocument puts the XHTML shell around a rendered body. matter is the
// EPUB structural division the document belongs to, placed on <body>, which
// is where the vocabulary expects frontmatter, bodymatter and backmatter to
// be declared.
func wrapDocument(d *docBuilder, title, lang, matter string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	rootAttrs := map[string]string{
		"xmlns":      xhtmlNS,
		"xmlns:epub": epubNS,
		"xml:lang":   lang,
		"lang":       lang,
	}
	if p := d.prefixes(); p != "" {
		rootAttrs["epub:prefix"] = p
	}
	fmt.Fprintf(&b, "<html%s>\n", attrs(rootAttrs))
	b.WriteString("\t<head>\n")
	fmt.Fprintf(&b, "\t\t<title>%s</title>\n", escapeText(title))
	b.WriteString("\t\t<link href=\"../css/core.css\" rel=\"stylesheet\" type=\"text/css\"/>\n")
	b.WriteString("\t\t<link href=\"../css/local.css\" rel=\"stylesheet\" type=\"text/css\"/>\n")
	b.WriteString("\t</head>\n")
	fmt.Fprintf(&b, "\t<body%s>\n", attrs(map[string]string{"epub:type": matter}))
	b.WriteString(d.b.String())
	b.WriteString("\t</body>\n")
	b.WriteString("</html>\n")
	return b.String()
}
