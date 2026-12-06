package pdfread

import (
	"fmt"
	"strings"
	"testing"
)

// verseLines sets lines of verse at x, one under another, with no
// stretching: each ends where its words end.
func (p *page) verseLines(x float64, lines ...string) *page {
	for _, t := range lines {
		p.line(textLine(x, p.y, 10, "Garamond", t))
	}
	return p
}

func TestOrnamentOverProseBreaksTheText(t *testing.T) {
	p1 := filler(newPage(1), 6)
	p2 := newPage(2)
	p2.line(textLine((left+right)/2-2, p2.y, 10, "Garamond", "*"))
	p2.line(textLine((left+right)/2-7, p2.y, 10, "Garamond", "*   *"))
	p2.y += pitch * 2
	filler(p2, 6)
	b := analyse(book(p1, p2, filler(newPage(3), 8)), Hints{}, Options{})
	breaks := 0
	for _, bl := range b.Blocks {
		if bl.Kind == KindHeading {
			t.Fatalf("an asterism over prose read as a heading: %s", kinds(b))
		}
		if bl.Kind == KindBreak {
			breaks++
		}
	}
	if breaks != 1 {
		t.Fatalf("want one break, got %s", kinds(b))
	}
}

func TestNumberOverATitleIsNotAFolio(t *testing.T) {
	// Folios at the foot of every page; letters numbered over their titles,
	// often at the top of a page.
	var pages []*page
	for i := 1; i <= 12; i++ {
		p := &page{y: textTop, num: i}
		p.lines = append(p.lines, textLine((left+right)/2, 560, 9, "Times-Roman", fmt.Sprintf("- %d -", i)))
		if i%4 == 1 {
			p.at(40).line(textLine((left+right)/2-5, 40, 16, "Garamond-Bold", fmt.Sprintf("%d.", i/4+1)))
			p.line(textLine(150, 54, 16, "Garamond-Bold", "Letër "+[]string{"Arbenit", "Blerinës", "Çlirimit"}[i/4]))
			p.at(textTop)
		}
		filler(p, 6)
		pages = append(pages, p)
	}
	b := analyse(book(pages...), Hints{}, Options{})
	for _, bl := range b.Blocks {
		if bl.Kind == KindHeading && bl.Text() == "Letër Arbenit" {
			t.Fatalf("the letter's number was taken for a folio: %q", bl.Text())
		}
		if bl.Kind == KindHeading && bl.Text() == "1. Letër Arbenit" {
			return
		}
	}
	t.Fatalf("no numbered title: %s", kinds(b))
}

func TestTitleAloneOnItsPageIsAPart(t *testing.T) {
	var pages []*page
	part := func(n int, title string) {
		p := newPage(n).at(200).heading(18, "BookAntiqua", title, true)
		pages = append(pages, p)
	}
	chapter := func(n int, title string) {
		p := newPage(n).at(160).heading(18, "BookAntiqua", title, true)
		filler(p, 6)
		pages = append(pages, p)
	}
	part(1, "Letrat e tij")
	chapter(2, "Letra e parë")
	chapter(3, "Letra e dytë")
	part(4, "Letrat drejtuar atij")
	chapter(5, "Letra e tretë")
	chapter(6, "Letra e katërt")
	b := analyse(book(pages...), Hints{}, Options{})
	if got := kinds(b); !strings.HasPrefix(got, "h0 h1 p p p p p p h1") || strings.Count(got, "h0") != 2 {
		t.Fatalf("got %s", got)
	}
}

func TestPageOfNamesInCapitalsIsNeitherTitleNorVerse(t *testing.T) {
	p1 := filler(newPage(1), 8)
	names := newPage(2)
	for _, n := range []string{"EDGAR ALLAN POE", "FRANK STOCKTON", "MARK TWAIN", "W. W. JACOBS", "FRANZ KAFKA", "ISAAC BABEL"} {
		w := float64(len([]rune(n))) * advance
		names.line(textLine((left+right)/2-w/2, names.y, 10, "Garamond", n))
	}
	b := analyse(book(p1, names, filler(newPage(3), 8)), Hints{}, Options{})
	for _, bl := range b.Blocks {
		if bl.Page == 2 && (bl.Kind == KindHeading || bl.Kind == KindVerse) {
			t.Fatalf("names read as %s: %s", bl.Kind, kinds(b))
		}
	}
}

func TestLineEndingInANoteMarkKeepsItsSpace(t *testing.T) {
	p1 := newPage(1)
	first := textLine(left+15, p1.y, 10, "Garamond", "Ai u ftua si shkrimtar")
	sup := &pdfSpan{Text: "1", Font: "Garamond", Size: 6, Super: true, X0: right - 3, X1: right, Top: p1.y - 9, Bottom: p1.y - 3, Baseline: p1.y - 4}
	stretch(first, right-3)
	first.Spans = append(first.Spans, sup)
	finishLine(first, p1.y)
	p1.line(first)
	p1.line(textLine(left, p1.y, 10, "Garamond", "nga një universitet."))
	filler(p1, 5)
	p1.at(500).line(textLine(left, 500, 8, "Garamond", "1 Në anglisht në origjinal."))
	b := analyse(book(p1, filler(newPage(2), 8), filler(newPage(3), 8)), Hints{}, Options{})
	if got := b.Blocks[0].Text(); !strings.HasSuffix(got, " nga një universitet.") {
		t.Fatalf("got %q", got)
	}
}

func TestNoteMarksMatchByNumber(t *testing.T) {
	if noteKey("1*") != noteKey("1") || noteKey("†") != "†" || noteKey("2") == noteKey("12") {
		t.Fatal("note keys")
	}
}

func TestCellsOnOneBaselineAreARow(t *testing.T) {
	p := newPage(1)
	filler(p, 3)
	p.y += pitch
	for _, r := range [][2]string{{"MBRETI", "Arben Kodra"}, {"SHËRBËTORI", "Ilir Gjoka"}, {"ROJA", "Erion Marku"}, {"ÇOBANI", "Dritan Lleshi"}} {
		p.lines = append(p.lines, textLine(left+20, p.y, 10, "Garamond", r[0]), textLine(left+170, p.y, 10, "Garamond", r[1]))
		p.y += pitch
	}
	p.y += pitch
	filler(p, 3)
	b := analyse(book(p, filler(newPage(2), 8), filler(newPage(3), 8)), Hints{}, Options{})
	for _, bl := range b.Blocks {
		if bl.Kind == KindTable {
			if len(bl.Cells) != 4 || runsText(bl.Cells[2][1]) != "Erion Marku" {
				t.Fatalf("cells = %+v", bl.Cells)
			}
			return
		}
	}
	t.Fatalf("no table: %s", kinds(b))
}

func TestEpigraphOverTheOpeningText(t *testing.T) {
	p := newPage(1)
	p.line(textLine(left+15, p.y, 10, "Garamond-Italic", "“Mos e pyet udhën që e di,"))
	p.line(textLine(left+15, p.y, 10, "Garamond-Italic", "pyet atë që s’e ke bërë kurrë!”"))
	p.y += pitch
	p.line(textLine(left+15, p.y, 10, "Garamond", "( “Fjalë të urta” të fshatit )"))
	p.y += pitch * 2
	filler(p, 6)
	b := analyse(book(p, filler(newPage(2), 8), filler(newPage(3), 8)), Hints{}, Options{})
	if b.Blocks[0].Role != RoleEpigraph || b.Blocks[1].Kind != KindSignature || b.Blocks[2].Kind != KindParagraph {
		t.Fatalf("got %s", kinds(b))
	}
}

func TestStrayIndentInsideASentenceGoesOn(t *testing.T) {
	p := filler(newPage(1), 4)
	p.run(true, "Ai priste në stacion dhe dëgjonte zërat e udhëtarëve që nuk mund të")
	p.line(textLine(left+15, p.y, 10, "Garamond", "humbnin shumë kohë duke pritur."))
	filler(p, 4)
	b := analyse(book(p, filler(newPage(2), 8), filler(newPage(3), 8)), Hints{}, Options{})
	for _, bl := range b.Blocks {
		if strings.HasPrefix(bl.Text(), "humbnin") {
			t.Fatalf("a paragraph opened inside a sentence")
		}
	}
}

// prose sets a paragraph of full lines from the margin, so the measure
// begins at the margin and not at the indent.
func (p *page) prose(n int) *page {
	for i := 0; i < n; i++ {
		fillerCount++
		p.run(i == 0, fmt.Sprintf("Rreshti %d i një paragrafi të gjatë që mbush masën", fillerCount))
	}
	p.para("dhe mbaron.", "")
	return p
}

func TestVerseQuotedInProse(t *testing.T) {
	p := newPage(1).prose(6)
	p.run(false, "Poeti shkroi tre sonete, i fundit prej të cilëve thotë si vijon:")
	p.y += pitch
	p.verseLines(left+15,
		"Në mbrëmjen time prej udhëtari",
		"me shallin e vjetër mbi supe",
		"do të rrija gjatë pranë dritares,",
		"me një mik që s’flet kurrë për vete")
	p.y += pitch
	p.prose(4)
	// One-sentence paragraphs at the indent, with space around them, are
	// prose.
	q := newPage(2).prose(6)
	q.y += pitch
	q.verseLines(left+15, "Dielli perëndon.", "Armët zgjohen.", "Edhe këtë mbrëmje ka shkatërrime.", "Bie shi.")
	q.y += pitch
	q.prose(4)
	b := analyse(book(p, q, newPage(3).prose(20)), Hints{}, Options{})
	verse := 0
	for _, bl := range b.Blocks {
		if bl.Kind == KindVerse {
			verse++
			if bl.Page != 1 {
				t.Fatalf("prose read as verse on page %d", bl.Page)
			}
		}
	}
	if verse != 1 {
		t.Fatalf("got %s", kinds(b))
	}
}

func TestLabelOverAMessageIsNoHeading(t *testing.T) {
	var pages []*page
	for i := 1; i <= 3; i++ {
		p := filler(newPage(i), 3)
		p.y += pitch
		p.line(textLine(left+100, p.y, 10, "Arial-Bold", "Arbeni"))
		p.line(textLine(left+100, p.y, 10, "ArialMT", "Sillni fenerë, ujë, por jo nga ata"))
		p.line(textLine(left+100, p.y, 10, "ArialMT", "që gjenden në treg."))
		p.y += pitch
		filler(p, 3)
		pages = append(pages, p)
	}
	b := analyse(book(pages...), Hints{}, Options{})
	for _, bl := range b.Blocks {
		if bl.Kind == KindHeading {
			t.Fatalf("a sender's name read as a heading: %s", kinds(b))
		}
	}
}
