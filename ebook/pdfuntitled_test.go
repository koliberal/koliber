package ebook

import (
	"strings"
	"testing"

	"github.com/koliberal/koliber/ebook/pdfread"
)

// divisionKinds lists a document's divisions by kind.
func divisionKinds(doc *Document) string {
	var kinds []string
	for _, s := range doc.Sections {
		kinds = append(kinds, s.Kind.ID)
	}
	return strings.Join(kinds, " ")
}

// A print PDF that sets no titles is one text: its display pages stay
// before it, it is built rather than refused, and the contents name it by
// the book's title.
func TestPDFWithoutTitlesIsOneText(t *testing.T) {
	run := func(s string) []pdfread.Run { return []pdfread.Run{{Text: s}} }
	book := &pdfread.Book{
		Blocks: []pdfread.Block{
			{Kind: pdfread.KindParagraph, Role: pdfread.RoleDedication, Runs: run("Për N."), Page: 5},
			{Kind: pdfread.KindLines, Role: pdfread.RoleEpigraph, Lines: [][]pdfread.Run{run("Nga guri te uji"), run("Nga uji te guri")}, Page: 7},
			{Kind: pdfread.KindSignature, Role: pdfread.RoleEpigraph, Runs: run("— Fjalë e vjetër"), Page: 7},
			{Kind: pdfread.KindParagraph, Role: pdfread.RoleDedication, Runs: run("Diku në një qytet bregdetar"), Page: 9},
			{Kind: pdfread.KindParagraph, OpensChapter: true, Runs: run("Dhoma është e ftohtë."), Page: 11},
			{Kind: pdfread.KindBreak, Page: 12},
			{Kind: pdfread.KindParagraph, Runs: run("Një derë."), Page: 12},
		},
		Report: pdfread.Report{Pages: 20, Glyphs: 9000, TextPages: 3, TextStart: 11, UntitledChapters: []int{11}},
	}
	meta := Metadata{Title: "Guri i heshtjes", Languages: []string{"sq"}}
	doc := convertPDFBook(book, meta)
	if got := divisionKinds(doc); got != "dedication epigraph opening chapter" {
		t.Fatalf("sections %s", got)
	}
	epigraph := doc.Sections[1].Blocks[0].(*Quote).Blocks[0].(*Paragraph)
	if !hasLineBreak(epigraph.Content) {
		t.Error("the epigraph lost the author's line break")
	}
	text := doc.Sections[3]
	if len(text.Blocks) != 3 {
		t.Fatalf("text has %d blocks", len(text.Blocks))
	}
	if _, ok := text.Blocks[1].(*Rule); !ok {
		t.Errorf("block 2 is %T, want the scene break", text.Blocks[1])
	}
	if soleText(doc.Sections) != text {
		t.Error("the text is not read as the book's only one")
	}
	if title := doc.Report.Sections[len(doc.Report.Sections)-1].Title; title != meta.Title {
		t.Errorf("listed as %q", title)
	}
	for _, a := range doc.Report.Anomalies {
		if a.Code == "text_before_first_heading" {
			t.Error("the text was reported as standing before a heading")
		}
	}

	rep := pdfManuscriptReport(book)
	if !rep.Buildable {
		t.Fatalf("refused: %+v", rep.Findings)
	}
	if f := findingByCode(rep, CodePDFOneText); f == nil || f.Severity != SeverityInfo {
		t.Errorf("findings %+v", rep.Findings)
	}
}

// A print PDF that sets no titles but opens its chapters low on new pages
// is divided there, each chapter untitled.
func TestPDFUntitledChaptersAreDivided(t *testing.T) {
	run := func(s string) []pdfread.Run { return []pdfread.Run{{Text: s}} }
	book := &pdfread.Book{
		Blocks: []pdfread.Block{
			{Kind: pdfread.KindParagraph, OpensChapter: true, Runs: run("Sado e pabesueshme t’i duket."), Page: 9},
			{Kind: pdfread.KindParagraph, Runs: run("Të nesërmen."), Page: 11},
			{Kind: pdfread.KindParagraph, OpensChapter: true, Runs: run("Tri ditë më vonë."), Page: 21},
		},
		Report: pdfread.Report{Pages: 20, Glyphs: 9000, TextPages: 3, TextStart: 9, UntitledChapters: []int{9, 21}},
	}
	doc := convertPDFBook(book, Metadata{Title: "Udhëtimi i karvanit", Languages: []string{"sq"}})
	if got := divisionKinds(doc); got != "chapter chapter" {
		t.Fatalf("sections %s", got)
	}
	if soleText(doc.Sections) != nil {
		t.Error("two chapters read as one text")
	}
	rep := pdfManuscriptReport(book)
	if f := findingByCode(rep, CodePDFUntitledChapters); !rep.Buildable || f == nil || f.Count != 2 {
		t.Errorf("findings %+v", rep.Findings)
	}
}

func hasLineBreak(content []Inline) bool {
	for _, in := range content {
		if _, ok := in.(*LineBreak); ok {
			return true
		}
	}
	return false
}

// Small capitals are display capitals in a title and a style in the text.
func TestPDFSmallCapitals(t *testing.T) {
	book := &pdfread.Book{
		Blocks: []pdfread.Block{
			{Kind: pdfread.KindHeading, Level: 1, Runs: []pdfread.Run{{Text: "fjalët e vjetra", SmallCaps: true}}, Page: 7},
			{Kind: pdfread.KindParagraph, Runs: []pdfread.Run{{Text: "Siç thotë "}, {Text: "a. kodra", SmallCaps: true}, {Text: "."}}, Page: 7},
		},
		Report: pdfread.Report{Pages: 10, Glyphs: 900, TextPages: 1, TextStart: 7},
	}
	doc := convertPDFBook(book, Metadata{Title: "Libri", Languages: []string{"sq"}})
	if got := InlineText(doc.Sections[0].Title); got != "FJALËT E VJETRA" {
		t.Fatalf("title %q", got)
	}
	p := doc.Sections[0].Blocks[0].(*Paragraph)
	sc, ok := p.Content[1].(*Styled)
	if !ok || sc.Class != "smallcaps" || InlineText(sc.Content) != "a. kodra" {
		t.Fatalf("content %#v", p.Content)
	}
}
