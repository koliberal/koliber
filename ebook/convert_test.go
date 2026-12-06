package ebook

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// The fixture is a real DOCX carrying every style in the contract, at
// testdata/contract.docx. It is a genuine Word-format file, not a hand-written
// approximation: the whole point of the converter is that it reads real
// OOXML, and a synthetic fixture is exactly how the previous pipeline's broken
// accessibility parser went unnoticed for months.
const contractFixture = "testdata/contract.docx"

func requirePandoc(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("pandoc"); err != nil {
		t.Skip("pandoc not installed")
	}
}

func convertFixture(t *testing.T) *Document {
	t.Helper()
	requirePandoc(t)

	meta := Metadata{
		Identifier:      "0f8fad5b-d9cb-469f-a165-70867728950e",
		Title:           "Prova e kontratës",
		Subtitle:        "Çdo stil, një herë",
		Languages:       []string{"sq"},
		Contributors:    []Contributor{{Name: "Autor Prove", Role: RoleAuthor}},
		Publisher:       "Botime Kolibër",
		PublicationDate: "2026-09-10",
		CopyrightHolder: "Botime Kolibër",
		CopyrightYear:   "2026",
	}

	doc, err := ConvertDOCX(context.Background(), contractFixture, meta, ConvertOptions{
		WorkDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("ConvertDOCX: %v", err)
	}
	return doc
}

// TestConvertRecognizesEverySectionStyle asserts that each Kolibër section
// style in the manuscript produced a division of the right kind.
func TestConvertRecognizesEverySectionStyle(t *testing.T) {
	doc := convertFixture(t)

	got := map[string]int{}
	for _, s := range doc.AllSections() {
		got[s.Kind.ID]++
	}

	want := []string{
		"dedication", "epigraph", "foreword", "introduction",
		"part", "chapter", "epilogue", "afterword",
		"appendix", "glossary", "bibliography",
	}
	for _, kind := range want {
		if got[kind] == 0 {
			t.Errorf("no %s section was produced; got %v", kind, got)
		}
	}
	if got["chapter"] != 2 {
		t.Errorf("chapters: got %d, want 2", got["chapter"])
	}
}

// TestConvertNestsChaptersUnderPart asserts the part gathers the chapters
// that follow it, which is what makes a two-level table of contents.
func TestConvertNestsChaptersUnderPart(t *testing.T) {
	doc := convertFixture(t)

	var part *Section
	for _, s := range doc.Sections {
		if s.Kind.ID == "part" {
			part = s
			break
		}
	}
	if part == nil {
		t.Fatal("no part section")
	}
	if len(part.Children) != 2 {
		t.Fatalf("part has %d children, want 2 chapters", len(part.Children))
	}
	if part.Children[0].TitleText != "Kapitulli i parë" {
		t.Errorf("first chapter title: %q", part.Children[0].TitleText)
	}
}

// TestConvertMarksForeignLanguageAndAbbreviations is the claim that a style
// contract can carry instructions no converter could infer from bare text.
func TestConvertMarksForeignLanguageAndAbbreviations(t *testing.T) {
	doc := convertFixture(t)

	var latin, abbr, name bool
	for _, s := range doc.AllSections() {
		forEachInline(s.Blocks, func(in Inline) {
			st, ok := in.(*Styled)
			if !ok {
				return
			}
			switch {
			case st.Lang == "la":
				latin = true
			case st.Tag == "abbr":
				abbr = true
			case st.EPUBType == "z3998:personal-name":
				name = true
			}
		})
	}
	if !latin {
		t.Error("the Latin character style did not produce an xml:lang span")
	}
	if !abbr {
		t.Error("the abbreviation character style did not produce an <abbr>")
	}
	if !name {
		t.Error("the personal-name character style did not produce a z3998:personal-name span")
	}
}

// TestConvertBuildsVerseStanzas asserts the verse convention: one Word
// paragraph is one stanza, and Shift+Enter separates the lines inside it.
//
// A blank Word paragraph cannot carry the stanza break, because pandoc drops
// empty paragraphs before we ever see them. This was verified against a real
// DOCX rather than assumed.
func TestConvertBuildsVerseStanzas(t *testing.T) {
	doc := convertFixture(t)

	var verse *Verse
	for _, s := range doc.AllSections() {
		ForEachBlock(s.Blocks, func(b Block) {
			if v, ok := b.(*Verse); ok && verse == nil {
				verse = v
			}
		})
	}
	if verse == nil {
		t.Fatal("no verse block was produced")
	}
	if len(verse.Stanzas) != 2 {
		t.Fatalf("stanzas: got %d, want 2 (%+v)", len(verse.Stanzas), verse.Stanzas)
	}
	for i, st := range verse.Stanzas {
		if len(st) != 2 {
			t.Errorf("stanza %d has %d lines, want 2", i+1, len(st))
		}
	}
}

// TestConvertCollectsNotes asserts Word footnotes become endnotes with the
// references wired to them.
func TestConvertCollectsNotes(t *testing.T) {
	doc := convertFixture(t)

	if len(doc.Notes) != 2 {
		t.Fatalf("notes: got %d, want 2", len(doc.Notes))
	}
	refs := 0
	for _, s := range doc.AllSections() {
		forEachInline(s.Blocks, func(in Inline) {
			if _, ok := in.(*NoteRef); ok {
				refs++
			}
		})
	}
	if refs != 2 {
		t.Errorf("note references: got %d, want 2", refs)
	}
	// Pandoc's own return arrow must not survive into our note bodies.
	for _, n := range doc.Notes {
		if strings.Contains(InlineText(n.Blocks[0].(*Paragraph).Content), "↩") {
			t.Errorf("note %d still carries pandoc's backlink", n.Number)
		}
	}
}

// TestConvertReportsUnknownStyles asserts nothing is dropped in silence: a
// style the contract does not know keeps its text and is named in the report.
func TestConvertReportsUnknownStyles(t *testing.T) {
	doc := convertFixture(t)

	found := false
	for _, u := range doc.Report.Unknown {
		if u.Name == "Stil i Panjohur" {
			found = true
			if u.Count == 0 {
				t.Error("unknown style reported with a zero count")
			}
			if u.Example == "" {
				t.Error("unknown style reported with no example text")
			}
		}
	}
	if !found {
		t.Errorf("the unknown style was not reported; got %+v", doc.Report.Unknown)
	}

	// Its text must still be in the book.
	body := ""
	for _, s := range doc.AllSections() {
		for _, b := range s.Blocks {
			if p, ok := b.(*Paragraph); ok {
				body += InlineText(p.Content) + "\n"
			}
		}
	}
	if !strings.Contains(body, "kontrata nuk e njeh") {
		t.Error("text carrying an unknown style was dropped")
	}
}

// TestConvertKeepsImagesAndAltText asserts the manuscript's images travel with
// the book and keep the description Word held.
func TestConvertKeepsImagesAndAltText(t *testing.T) {
	doc := convertFixture(t)

	if len(doc.Media) == 0 {
		t.Fatal("no media was carried over")
	}
	var fig *Figure
	for _, s := range doc.AllSections() {
		ForEachBlock(s.Blocks, func(b Block) {
			if f, ok := b.(*Figure); ok && fig == nil {
				fig = f
			}
		})
	}
	if fig == nil {
		t.Fatal("no figure was produced")
	}
	if fig.Alt == "" {
		t.Error("the figure lost its alt text")
	}
	if fig.Source == "" {
		t.Error("the figure has no image source")
	}
}

// TestConvertedFixtureValidates is the end-to-end assertion: a real Word file
// goes in, and a valid Kolibër edition comes out.
func TestConvertedFixtureValidates(t *testing.T) {
	bin := epubcheckBinary()
	if bin == "" {
		t.Skip("epubcheck not installed")
	}
	doc := convertFixture(t)

	path := assembleToTemp(t, doc, AssembleOptions{
		Cover:      &Cover{Data: tinyPNG, MediaType: "image/png", Filename: "cover.png"},
		Now:        time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC),
		Typography: true,
	})

	for _, m := range runEPUBCheck(t, bin, path) {
		switch strings.ToUpper(m.Severity) {
		case "ERROR", "FATAL", "WARNING":
			loc := ""
			if len(m.Locations) > 0 {
				loc = m.Locations[0].Path
			}
			t.Errorf("EPUBCheck %s %s: %s (%s)", m.Severity, m.ID, m.Message, loc)
		}
	}
}

// findQuotes returns every block-level quotation in a named section.
func findQuotes(t *testing.T, doc *Document, sectionKind, title string) []*Quote {
	t.Helper()
	var out []*Quote
	for _, s := range doc.AllSections() {
		if sectionKind != "" && s.Kind.ID != sectionKind {
			continue
		}
		if title != "" && s.TitleText != title {
			continue
		}
		for _, b := range s.Blocks {
			if q, ok := b.(*Quote); ok {
				out = append(out, q)
			}
		}
	}
	return out
}

// TestConvertAssemblesALetter is the shape a letter has to have.
//
// In Word a letter is a run of separately styled paragraphs: a salutation,
// body paragraphs, a signature, sometimes a postscript. All of them belong to
// one letter. Before this was handled, each paragraph became its own
// blockquote and the signature landed outside the letter entirely.
func TestConvertAssemblesALetter(t *testing.T) {
	doc := convertFixture(t)

	letters := []*Quote{}
	for _, q := range findQuotes(t, doc, "chapter", "Kapitulli i dytë") {
		if q.EPUBType == "z3998:letter" {
			letters = append(letters, q)
		}
	}
	if len(letters) != 2 {
		t.Fatalf("letters: got %d, want 2", len(letters))
	}

	// The first letter holds all six of its parts, in order. The dateline
	// was written above the salutation, on its own, and the salutation took
	// it in.
	first := letters[0]
	if len(first.Blocks) != 6 {
		t.Fatalf("the first letter has %d blocks, want 6: %+v", len(first.Blocks), first.Blocks)
	}
	wantRenders := []BlockRender{
		RenderDateline, RenderSalutation, RenderParagraph, RenderParagraph,
		RenderSignature, RenderPostscript,
	}
	for i, want := range wantRenders {
		p, ok := first.Blocks[i].(*Paragraph)
		if !ok {
			t.Fatalf("letter block %d is %T, want a paragraph", i, first.Blocks[i])
		}
		if p.Render != want {
			t.Errorf("letter block %d renders as %d, want %d (%q)", i, p.Render, want, InlineText(p.Content))
		}
	}

	// An ordinary paragraph between two letters keeps them apart.
	if len(letters[1].Blocks) != 2 {
		t.Errorf("the second letter has %d blocks, want 2", len(letters[1].Blocks))
	}
}

// TestConvertGroupsQuotationsAndKeepsTheirSource asserts a multi-paragraph
// quotation is one quotation, and that its attribution travels inside it.
func TestConvertGroupsQuotationsAndKeepsTheirSource(t *testing.T) {
	doc := convertFixture(t)

	var quote *Quote
	for _, q := range findQuotes(t, doc, "chapter", "Kapitulli i parë") {
		if q.EPUBType == "" {
			quote = q
		}
	}
	if quote == nil {
		t.Fatal("no plain quotation was produced")
	}
	if len(quote.Blocks) != 3 {
		t.Fatalf("the quotation has %d blocks, want 2 paragraphs and a source", len(quote.Blocks))
	}
	if _, ok := quote.Blocks[2].(*Cite); !ok {
		t.Errorf("the quotation's last block is %T, want a source attribution", quote.Blocks[2])
	}
}

// TestConvertMakesDisplayPagesContentNotHeadings asserts that a dedication and
// a book epigraph become the page, not a heading for it. Otherwise the whole
// sentence would appear in the table of contents as a chapter title.
func TestConvertMakesDisplayPagesContentNotHeadings(t *testing.T) {
	doc := convertFixture(t)

	for _, s := range doc.AllSections() {
		switch s.Kind.ID {
		case "dedication", "epigraph", "halftitlepage":
			if len(s.Title) > 0 {
				t.Errorf("the %s page has a heading %q; its text is the page, not a title for it",
					s.Kind.ID, s.TitleText)
			}
			if len(s.Blocks) == 0 {
				t.Errorf("the %s page has no content", s.Kind.ID)
			}
		}
	}

	// The epigraph's source belongs inside the epigraph.
	for _, q := range findQuotes(t, doc, "epigraph", "") {
		if len(q.Blocks) < 2 {
			t.Fatalf("the epigraph has %d blocks, want the quotation and its source", len(q.Blocks))
		}
		if _, ok := q.Blocks[len(q.Blocks)-1].(*Cite); !ok {
			t.Error("the epigraph's source did not travel inside it")
		}
	}
}

// TestConvertKeepsSubtitlesSmallCapsAndAlignment asserts three instructions
// the manuscript carries reach the tree: a subtitle styled under a chapter
// title joins that title, Word's small capitals keep their class, and a cell
// aligned right stays aligned right.
func TestConvertKeepsSubtitlesSmallCapsAndAlignment(t *testing.T) {
	doc := convertFixture(t)

	var second *Section
	for _, s := range doc.AllSections() {
		if s.TitleText == "Kapitulli i dytë" {
			second = s
		}
	}
	if second == nil {
		t.Fatal("no second chapter")
	}
	if got := InlineText(second.Subtitle); got != "Një nëntitull" {
		t.Errorf("subtitle: got %q", got)
	}
	if first := firstWords(second.Blocks[0]); strings.Contains(first, "nëntitull") {
		t.Errorf("the subtitle was also kept as a paragraph: %q", first)
	}

	var smallcaps bool
	var aligned string
	for _, s := range doc.AllSections() {
		forEachInline(s.Blocks, func(in Inline) {
			if st, ok := in.(*Styled); ok && st.Class == "smallcaps" && InlineText(st.Content) == "kapitale të vogla" {
				smallcaps = true
			}
		})
		ForEachBlock(s.Blocks, func(b Block) {
			if tb, ok := b.(*Table); ok && len(tb.Body) > 0 && len(tb.Body[0].Cells) > 1 {
				aligned = tb.Body[0].Cells[1].Align
			}
		})
	}
	if !smallcaps {
		t.Error("Word's small capitals were dropped")
	}
	if aligned != "right" {
		t.Errorf("the right-aligned column arrived as %q", aligned)
	}
}
