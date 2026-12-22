package ebook

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/koliberal/koliber/ebook/pdfread"
)

// A print PDF.
//
// pdfread reads the pages: the running text, the headings, the notes, the
// print edition's own pages, and what each block of type is. This file puts
// what it read through the same converter the Word path uses, so a book that
// arrives as a PDF is divided into sections, typeset, checked and assembled
// exactly like one that arrives as a Word file. The only difference is where
// the structure comes from: the Word file says it in styles, the PDF says it
// in type sizes and indents.

// readPDF reads a print PDF once, for the manuscript check and for the
// conversion alike. What the publisher has told us about the book helps
// recognise the print edition's title page. The book's languages let the
// reader recognise text set in two languages on facing pages: the book's own
// language faces one of the others the publisher named.
func readPDF(ctx context.Context, path string, meta Metadata, mutool string, reading ReadOptions, skipImages bool) (*pdfread.Book, error) {
	hints := pdfread.Hints{
		Title:     meta.Title,
		Subtitle:  meta.Subtitle,
		Authors:   meta.AuthorNames(),
		Publisher: meta.Publisher,
	}
	for _, lang := range meta.Languages {
		if lang = strings.TrimSpace(lang); lang != "" {
			hints.Languages = append(hints.Languages, lang)
		}
	}
	return pdfread.Read(ctx, path, hints, pdfread.Options{
		MutoolPath:     mutool,
		KeepPrintPages: reading.KeepPrintPages,
		SkipImages:     skipImages,
	})
}

// convertPDFBook turns what was read off the pages into a document ready to
// assemble. A language the pages showed facing the book's own is declared
// even when the publisher did not name it.
func convertPDFBook(book *pdfread.Book, meta Metadata) *Document {
	if facing := book.Report.FacingLanguage; facing != "" && !meta.hasLanguage(facing) {
		meta.Languages = append(append([]string{}, meta.Languages...), facing)
	}
	c := &converter{
		meta:             meta,
		notesByID:        map[string]int{},
		mediaUse:         map[string]bool{},
		unknown:          map[string]*UnknownStyle{},
		untitledChapters: len(book.Report.UntitledChapters) > 1,
	}
	for _, n := range book.Notes {
		var blocks []Block
		for _, para := range n.Paras {
			blocks = append(blocks, &Paragraph{Content: pdfInlines(para)})
		}
		c.notes = append(c.notes, &Note{Number: n.Number, Blocks: blocks})
	}
	c.counts.Notes = len(book.Notes)

	p := &pdfPlacer{converter: c, lang: meta.Language(), printKinds: pdfPrintKinds(book.Report, meta), untitled: true}
	var titles []string
	for _, b := range book.Blocks {
		if b.Kind == pdfread.KindHeading && b.Level == 1 {
			titles = append(titles, InlineText(pdfInlines(titleRuns(b.Runs))))
		}
	}
	p.partsByLabel = partsByLabel(titles)
	for _, b := range book.Blocks {
		if b.Kind == pdfread.KindHeading && b.Level <= 1 {
			p.untitled = false
			break
		}
	}
	p.place(book.Blocks)
	p.flush()
	p.endPrintPage()
	p.settleClosing()
	c.finish()

	return &Document{
		Meta:     meta,
		Sections: c.sections,
		Notes:    c.notes,
		Media:    c.media,
		Report:   c.report(),
	}
}

// pdfPlacer puts the blocks read off the pages into the converter's
// divisions.
type pdfPlacer struct {
	// partsByLabel is set when the book's parts are set in its chapters'
	// style and told apart by their label.
	partsByLabel bool

	*converter
	// list and verse are the list and the poem being gathered: the reader
	// gives them an item and a stanza at a time.
	list    *List
	verse   *Verse
	figures int
	// lang is the language of the text being placed: the book's, or the
	// translation's while one is placed.
	lang string
	// translating is set while a translation is placed. Its title and its
	// text belong to the division it translates, which they never leave.
	translating bool
	// printKinds are the divisions the kept print pages become, by page.
	// printPage is the one being placed, and resume and resumePart are
	// where the text was before it.
	printKinds         map[int]string
	printPage          int
	resume, resumePart *Section
	// untitled is set for a book that sets no chapter titles.
	untitled bool
}

// pdfPrintKinds decides what each kept print page is.
func pdfPrintKinds(rep pdfread.Report, meta Metadata) map[int]string {
	titles := []string{meta.Title}
	if m := mainTitle(meta.Title); m != "" {
		titles = append(titles, m)
	}
	kept := make([]keptPage, len(rep.Kept))
	for i, k := range rep.Kept {
		kept[i] = keptPage{
			reason:    k.Reason,
			afterText: rep.TextStart > 0 && k.Page > rep.TextStart,
			titleOnly: titleOnly(k.Text, titles),
		}
	}
	out := map[int]string{}
	for i, kind := range keptKinds(kept) {
		out[rep.Kept[i].Page] = kind
	}
	return out
}

// endPrintPage ends a kept print page: the text goes on where it was.
func (p *pdfPlacer) endPrintPage() {
	if p.printPage == 0 {
		return
	}
	p.current, p.currentPart = p.resume, p.resumePart
	p.closeOpen()
	p.printPage, p.resume, p.resumePart = 0, nil, nil
}

// printLine places a line of a kept print page, in a division of its kind.
func (p *pdfPlacer) printLine(b pdfread.Block) {
	if b.Page != p.printPage {
		if p.printPage == 0 {
			p.resume, p.resumePart = p.current, p.currentPart
		}
		p.startSection(SectionKindByID(p.printKinds[b.Page]), nil)
		p.printPage = b.Page
	}
	var content []Inline
	for i, line := range b.Lines {
		if i > 0 {
			content = append(content, &LineBreak{})
		}
		content = append(content, pdfInlines(line)...)
	}
	if b.Image != nil {
		ext := pdfImageExtension(b.Image.MediaType)
		if ext == "" {
			p.anomalies = append(p.anomalies, MappingAnomaly{Code: "unsupported_image", Where: b.Image.MediaType})
			return
		}
		p.figures++
		key := fmt.Sprintf("figure-%d%s", p.figures, ext)
		p.media = append(p.media, &Media{Key: key, Filename: key, MediaType: b.Image.MediaType, Data: b.Image.Data})
		content = []Inline{&InlineImage{Source: key}}
	}
	setting := printSetting{align: b.Align, scale: b.Scale, gap: b.Gap}
	p.appendBlock(&Paragraph{Class: setting.class(), Lang: p.foreign(b.Lang), Content: content})
}

func (p *pdfPlacer) flush() {
	if p.list != nil {
		p.appendBlock(p.list)
		p.list = nil
	}
	if p.verse != nil {
		p.appendBlock(p.verse)
		p.verse = nil
	}
}

func (p *pdfPlacer) place(blocks []pdfread.Block) {
	for i, b := range blocks {
		if (p.list != nil && (b.Kind != pdfread.KindListItem || b.Ordered != p.list.Ordered)) || (b.Kind != pdfread.KindVerse && p.verse != nil) {
			p.flush()
		}
		if b.Kind != pdfread.KindPrintLine {
			p.endPrintPage()
		}
		switch {
		case b.OpensChapter:
			// A chapter of a book that sets no titles.
			p.flush()
			p.startSection(SectionKindByID("chapter"), nil)
		case (p.onDisplayPage() || (p.current == nil && p.untitled)) && b.Role == pdfread.RoleText && !p.translating:
			switch b.Kind {
			case pdfread.KindBreak:
				// Space after a display page parts nothing.
				continue
			case pdfread.KindHeading, pdfread.KindSubtitle, pdfread.KindPrintLine, pdfread.KindTranslation:
			default:
				// The text of a book with no titles begins in a division of
				// its own, after its display pages if it has any.
				p.flush()
				p.startSection(SectionKindByID("chapter"), nil)
			}
		}
		switch b.Kind {
		case pdfread.KindPrintLine:
			p.printLine(b)

		case pdfread.KindHeading:
			title := pdfInlines(titleRuns(b.Runs))
			switch {
			case p.translating:
				p.appendBlock(&Heading{Level: innerHeadingLevel(2), Content: title})
			case b.Level == 0, b.Level == 1 && p.partsByLabel && isPartHeading(InlineText(title)):
				// A part set in the chapters' style is a part by its label.
				p.startSection(SectionKindByID("part"), title)
			case b.Level == 1 && b.Poem:
				p.startSection(SectionKindByID("poem"), title)
			case b.Level == 1:
				p.startSection(sectionKindForTitle(InlineText(title)), title)
			case p.current == nil || len(p.current.Title) == 0 && (p.current.Kind.Matter == MatterFront || onlyFigures(p.current)):
				// The book's first heading opens a division whatever its
				// size: under nothing, under a dedication or under a
				// frontispiece, it heads no chapter.
				p.startSection(sectionKindForTitle(InlineText(title)), title)
			default:
				p.appendBlock(&Heading{Level: innerHeadingLevel(b.Level), Content: title})
			}

		case pdfread.KindSubtitle:
			content := p.inLanguage(pdfInlines(titleRuns(b.Runs)), b.Lang)
			if !p.attachSubtitle(content) {
				p.anomalies = append(p.anomalies, MappingAnomaly{Code: "subtitle_without_title", Where: InlineText(content)})
				p.appendBlock(&Paragraph{Content: content})
			}

		case pdfread.KindParagraph:
			para := &Paragraph{Content: pdfInlines(b.Runs), Lang: p.foreign(b.Lang)}
			if b.Continued {
				para.Class = "continued"
			}
			switch {
			case p.translating:
			case b.Role == pdfread.RoleDedication:
				// A dedication in two languages is one page. A book is
				// dedicated before its epigraph, so a page of text set apart
				// after one is not a dedication but a line the book opens
				// with, which has no name.
				kind := "dedication"
				if p.placedKind("epigraph") {
					kind = "opening"
				}
				if p.current == nil || p.current.Kind.ID != kind {
					p.startSection(SectionKindByID(kind), nil)
				}
			case b.StartsDivision:
				p.startSection(SectionKindByID("closing"), nil)
			}
			p.appendBlock(para)

		case pdfread.KindQuote:
			if b.Role == pdfread.RoleEpigraph {
				p.placeEpigraph(pdfInlines(plainRuns(b.Runs)))
				continue
			}
			p.placeStyledParagraph(&Paragraph{Content: pdfInlines(b.Runs)}, RenderBlockquote)

		case pdfread.KindSignature:
			content := pdfInlines(plainRuns(b.Runs))
			prev := pdfread.KindParagraph
			if i > 0 {
				prev = blocks[i-1].Kind
			}
			if b.Role == pdfread.RoleEpigraph || prev == pdfread.KindQuote || prev == pdfread.KindLines {
				p.placeStyledParagraph(&Paragraph{Content: content}, RenderCite)
				continue
			}
			p.placeStyledParagraph(&Paragraph{Content: content}, RenderSignature)

		case pdfread.KindLines:
			// Lines set as a unit, with the breaks the author made. They are
			// set off from the text, so they read as a quotation whose line
			// breaks are kept.
			var content []Inline
			for j, line := range b.Lines {
				if j > 0 {
					content = append(content, &LineBreak{})
				}
				if b.Role == pdfread.RoleEpigraph {
					line = plainRuns(line)
				}
				content = append(content, pdfInlines(line)...)
			}
			if b.Role == pdfread.RoleEpigraph {
				p.placeEpigraph(content)
				continue
			}
			p.placeStyledParagraph(&Paragraph{Content: content}, RenderBlockquote)

		case pdfread.KindVerse:
			// Stanza by stanza into one poem.
			if p.verse == nil {
				p.verse = &Verse{}
			}
			var stanza []VerseLine
			for j, line := range b.Lines {
				indent := 0
				if j < len(b.Indents) {
					indent = b.Indents[j]
				}
				stanza = append(stanza, VerseLine{Indent: indent, Content: pdfInlines(line)})
			}
			p.verse.Stanzas = append(p.verse.Stanzas, stanza)

		case pdfread.KindTranslation:
			p.translation(b)

		case pdfread.KindListItem:
			if p.list == nil {
				p.list = &List{Ordered: b.Ordered}
				if b.Ordered {
					p.list.Start, _ = strconv.Atoi(b.Marker)
				}
			}
			p.list.Items = append(p.list.Items, []Block{&Paragraph{Content: pdfInlines(b.Runs)}})

		case pdfread.KindFigure:
			ext := pdfImageExtension(b.Image.MediaType)
			if ext == "" {
				p.anomalies = append(p.anomalies, MappingAnomaly{Code: "unsupported_image", Where: b.Image.MediaType})
				continue
			}
			p.figures++
			key := fmt.Sprintf("figure-%d%s", p.figures, ext)
			p.media = append(p.media, &Media{Key: key, Filename: key, MediaType: b.Image.MediaType, Data: b.Image.Data})
			p.appendBlock(&Figure{Source: key, Caption: pdfInlines(b.Caption)})

		case pdfread.KindBreak:
			p.appendBlock(&Rule{EPUBType: "transition"})

		case pdfread.KindTable:
			p.appendBlock(pdfTable(b))
		}
	}
}

// onDisplayPage reports whether the division in progress is a display page
// before the text: a dedication or an epigraph.
func (p *pdfPlacer) onDisplayPage() bool {
	return p.current != nil && p.current.Kind.Matter == MatterFront && p.current.Kind.Display
}

// placedKind reports whether a division of a kind has been placed.
func (p *pdfPlacer) placedKind(id string) bool {
	for _, s := range p.sections {
		if s.Kind != nil && s.Kind.ID == id {
			return true
		}
	}
	return false
}

// placeEpigraph places an epigraph. Before the text begins it is the book's
// and has a page of its own; under a chapter's title it opens that chapter.
func (p *pdfPlacer) placeEpigraph(content []Inline) {
	if p.current == nil || p.current.Kind.Matter != MatterBody || (len(p.current.Title) == 0 && len(p.current.Blocks) > 0) {
		p.startSection(SectionKindByID("epigraph"), nil)
	}
	p.placeStyledParagraph(&Paragraph{Content: content}, RenderEpigraph)
}

// translation places a translation as a division of the one it translates,
// of the same kind: the translation of a poem is a poem. Its text is placed
// the same way as any other.
func (p *pdfPlacer) translation(b pdfread.Block) {
	p.flush()
	p.closeOpen()
	if p.current == nil {
		p.startSection(SectionKindByID("chapter"), nil)
	}
	host, lang := p.current, p.lang
	title := pdfInlines(titleRuns(b.Runs))
	tr := &Section{Kind: host.Kind, Title: title, TitleText: InlineText(title), TranslationOf: host, Lang: b.Lang}
	host.Children = append(host.Children, tr)
	p.current = tr
	p.translating, p.lang = true, b.Lang
	p.place(b.Children)
	p.flush()
	p.closeOpen()
	p.current, p.translating, p.lang = host, false, lang
}

// settleClosing keeps an untitled division read as the book's closing text
// only where it closes the book. One with more of the book after it is an
// untitled chapter.
func (p *pdfPlacer) settleClosing() {
	for i, s := range p.sections {
		if s.Kind.ID != "closing" {
			continue
		}
		for _, later := range p.sections[i+1:] {
			if later.Kind.Matter == MatterBody {
				s.Kind = SectionKindByID("chapter")
				p.counts.Chapters++
				break
			}
		}
	}
}

// foreign is a block's language when it is not the language of the text
// around it.
func (p *pdfPlacer) foreign(lang string) string {
	if lang == p.lang {
		return ""
	}
	return lang
}

// inLanguage marks content set in a language other than the text's own.
func (p *pdfPlacer) inLanguage(content []Inline, lang string) []Inline {
	if l := p.foreign(lang); l != "" && len(content) > 0 {
		return []Inline{&Styled{Tag: "span", Lang: l, Content: content}}
	}
	return content
}

// pdfInlines turns styled runs into inline content. Space at the edge of an
// italic or bold run is moved outside it, so emphasis never starts or ends on
// a space.
func pdfInlines(runs []pdfread.Run) []Inline {
	var out []Inline
	for _, r := range runs {
		if r.Note > 0 {
			out = append(out, &NoteRef{Number: r.Note})
			continue
		}
		if r.Text == "" {
			continue
		}
		if !r.Italic && !r.Bold && !r.Super && !r.SmallCaps {
			out = append(out, &Text{Value: r.Text})
			continue
		}
		core := strings.TrimFunc(r.Text, unicode.IsSpace)
		if core == "" {
			out = append(out, &Text{Value: r.Text})
			continue
		}
		lead := r.Text[:strings.Index(r.Text, core)]
		trail := r.Text[len(lead)+len(core):]
		if lead != "" {
			out = append(out, &Text{Value: lead})
		}
		var in Inline = &Text{Value: core}
		if r.SmallCaps {
			in = &Styled{Tag: "span", Class: "smallcaps", Content: []Inline{in}}
		}
		if r.Super {
			in = &Styled{Tag: "sup", Content: []Inline{in}}
		}
		if r.Bold {
			in = &Styled{Tag: "strong", Content: []Inline{in}}
		}
		if r.Italic {
			in = &Styled{Tag: "em", Content: []Inline{in}}
		}
		out = append(out, in)
		if trail != "" {
			out = append(out, &Text{Value: trail})
		}
	}
	return out
}

// plainRuns drops a style every run of a block shares. A heading set in bold
// is a heading, not a heading made of strong text, and an epigraph set in
// italic gets its italic from the stylesheet; only the runs that differ from
// the rest keep their emphasis.
func plainRuns(runs []pdfread.Run) []pdfread.Run {
	allItalic, allBold := true, true
	any := false
	for _, r := range runs {
		if strings.TrimSpace(r.Text) == "" || r.Note > 0 {
			continue
		}
		any = true
		allItalic = allItalic && r.Italic
		allBold = allBold && r.Bold
	}
	if !any || (!allItalic && !allBold) {
		return runs
	}
	out := make([]pdfread.Run, len(runs))
	for i, r := range runs {
		if allItalic {
			r.Italic = false
		}
		if allBold {
			r.Bold = false
		}
		out[i] = r
	}
	return out
}

// titleRuns are the runs of a title as plainRuns gives them, with the
// small capitals spelled as the capitals they print: in a title they are
// display type, as its size is, and the title is cased as a title in
// capitals is.
func titleRuns(runs []pdfread.Run) []pdfread.Run {
	out := append([]pdfread.Run(nil), plainRuns(runs)...)
	for i, r := range out {
		if r.SmallCaps {
			out[i].Text = strings.ToUpper(r.Text)
			out[i].SmallCaps = false
		}
	}
	return out
}

func pdfTable(b pdfread.Block) *Table {
	t := &Table{}
	for i, row := range b.Cells {
		var tr TableRow
		for _, cell := range row {
			tc := TableCell{Header: i < b.HeaderRows}
			if tc.Header {
				tc.Scope = "col"
			}
			if content := pdfInlines(cell); len(content) > 0 {
				tc.Blocks = []Block{&Paragraph{Content: content}}
			}
			tr.Cells = append(tr.Cells, tc)
		}
		if i < b.HeaderRows {
			t.Head = append(t.Head, tr)
		} else {
			t.Body = append(t.Body, tr)
		}
	}
	return t
}

func pdfImageExtension(mediaType string) string {
	switch mediaType {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	}
	return ""
}

// onlyFigures reports whether a division holds pictures and nothing else: a
// frontispiece.
func onlyFigures(s *Section) bool {
	for _, b := range s.Blocks {
		if _, ok := b.(*Figure); !ok {
			return false
		}
	}
	return len(s.Blocks) > 0 && len(s.Children) == 0
}
