package pdfread

import (
	"strings"
	"testing"
)

func blockTexts(b *Book) string {
	var parts []string
	for _, bl := range b.Blocks {
		parts = append(parts, bl.Text())
	}
	return strings.Join(parts, "\n")
}

func TestStillSpacesAreMendedByTheBooksWords(t *testing.T) {
	p1 := filler(newPage(1), 4)
	p1.para("Ai e ndjente frymëmarrjen e qenit në oborrin e errët, kur", "të gjithë flinin.")
	text := "Ai numëron fry mëmarrje, në cepin e errët të një nate mby tëse."
	l := textLine(left+15, p1.y, 10, "Garamond", text)
	for _, w := range []string{"fry mëmarrje", "errët të", "mby tëse"} {
		at := strings.Index(text, w) + strings.Index(w, " ")
		l.Spans[0].Still = append(l.Spans[0].Still, at)
	}
	p1.line(l)
	filler(p1, 4)
	b := analyse(book(p1, filler(newPage(2), 8), filler(newPage(3), 8)), Hints{}, Options{})
	want := "Ai numëron frymëmarrje, në cepin e errët të një nate mbytëse."
	if !strings.Contains(blockTexts(b), want) {
		t.Errorf("want %q in:\n%s", want, blockTexts(b))
	}
}

// sentences sets paragraphs that each end a sentence, with an empty line
// before every group after the first.
func sentences(p *page, groups ...int) *page {
	for i, n := range groups {
		if i > 0 {
			p.y += pitch
		}
		filler(p, n)
	}
	return p
}

func countKind(b *Book, k Kind) int {
	n := 0
	for _, bl := range b.Blocks {
		if bl.Kind == k {
			n++
		}
	}
	return n
}

func TestEmptyLineIsASceneBreakWhereTheBookPartsScenesSo(t *testing.T) {
	p1 := sentences(newPage(1), 3, 3, 3)
	// The second page keeps the empty line of a break that fell at the
	// page break at its top.
	p2 := sentences(newPage(2).at(textTop+pitch), 3, 3)
	pages := []*page{p1, p2}
	for n := 3; n <= 6; n++ {
		pages = append(pages, filler(newPage(n), 8))
	}
	b := analyse(book(pages...), Hints{}, Options{})
	if got := countKind(b, KindBreak); got != 4 {
		t.Errorf("%d breaks, want 4: %s", got, kinds(b))
	}
}

func TestEmptyLinesAroundSetApartLinesAreNoBreaks(t *testing.T) {
	// Letters: the place and date, and the salutation, each with an empty
	// line under it.
	letter := func(p *page) *page {
		p.line(textLine(left, p.y, 10, "Garamond", "Kairo, 8 maj 1906"))
		p.y += pitch
		p.line(textLine(left, p.y, 10, "Garamond", "I dashur mik,"))
		p.y += pitch
		return filler(p, 2)
	}
	var pages []*page
	for n := 1; n <= 4; n++ {
		pages = append(pages, letter(letter(newPage(n))))
	}
	b := analyse(book(pages...), Hints{}, Options{})
	if got := countKind(b, KindBreak); got != 0 {
		t.Errorf("%d breaks, want none: %s", got, kinds(b))
	}
}

// A still space inside a word broken at the line's end leaves a fragment
// on its right, "r" of "mbërthyer": the fragment is no word, whatever the book
// spells as "r" elsewhere, and the space goes.
func TestStillSpaceBeforeALineEndHyphenIsMended(t *testing.T) {
	p1 := filler(newPage(1), 4)
	// The book's word list holds stray fragments, "r" and "mbë" among them,
	// as a PDF read badly elsewhere leaves them.
	p1.para("Shkronja r vjen pas shkronjës q në alfabet, dhe mbë si", "fjalë nuk e mësuan.")
	p1.para("Ai u mbërthye pas derës.")
	text := "Dritarja ku i kishte mbë r-"
	l := textLine(left, p1.y, 10, "Garamond", text)
	stretch(l, right)
	l.Spans[0].Still = []int{strings.Index(text, "mbë r") + len("mbë")}
	p1.line(l)
	p1.para("thyer sytë ndriçonte një shesh.")
	filler(p1, 4)
	b := analyse(book(p1, filler(newPage(2), 8), filler(newPage(3), 8)), Hints{}, Options{})
	if got := blockTexts(b); !strings.Contains(got, "kishte mbërthyer sytë") {
		t.Errorf("want “kishte mbërthyer sytë” in:\n%s", got)
	}
}

func TestBookWithoutTitles(t *testing.T) {
	halfTitle := newPage(1).at(200)
	halfTitle.line(textLine(170, 200, 10, "Garamond", "Libri i provës"))
	mark := newPage(2)
	epigraph := newPage(3).at(180)
	epigraph.line(textLine(100, 180, 10, "Garamond", "Nga guri te uji"))
	epigraph.line(textLine(100, 192, 10, "Garamond", "Nga uji deri te guri"))
	epigraph.line(textLine(260, 210, 10, "Garamond", "— Fjalë e vjetër"))
	setting := newPage(4).at(200)
	setting.line(textLine(140, 200, 10, "Garamond", "Diku në një qytet bregdetar"))
	opening := filler(newPage(5).at(200), 6)
	pages := []*page{halfTitle, mark, epigraph, setting, opening}
	for n := 6; n <= 9; n++ {
		pages = append(pages, filler(newPage(n), 8))
	}
	// Chapter two opens low on its page, as the first does.
	pages = append(pages, filler(newPage(10).at(200), 6), filler(newPage(11), 8))
	doc := book(pages...)
	doc.Pages[1].Images = []*pdfImage{{X0: 180, Y0: 150, X1: 240, Y1: 200}}
	b := analyse(doc, Hints{Title: "Libri i provës", Authors: []string{"Autori"}}, Options{})

	excluded := map[int]bool{}
	for _, e := range b.Report.Excluded {
		excluded[e.Page] = true
	}
	if !excluded[1] || !excluded[2] || excluded[3] || excluded[4] || len(excluded) != 2 {
		t.Fatalf("excluded %+v", b.Report.Excluded)
	}
	if b.Blocks[0].Kind != KindLines || b.Blocks[0].Role != RoleEpigraph || len(b.Blocks[0].Lines) != 2 || b.Blocks[1].Kind != KindSignature {
		t.Fatalf("got %s, want the epigraph line by line", kinds(b))
	}
	if b.Blocks[2].Role != RoleDedication || b.Blocks[2].Text() != "Diku në një qytet bregdetar" {
		t.Fatalf("block 3 is %s %q", b.Blocks[2].Kind, b.Blocks[2].Text())
	}
	if !b.Blocks[3].OpensChapter {
		t.Error("the text does not open a chapter")
	}
	if got := b.Report.UntitledChapters; len(got) != 2 || got[0] != 5 || got[1] != 10 {
		t.Errorf("untitled chapters open on %v, want 5 and 10", got)
	}
}

func TestMultiStillSpacesAndBrokenWordTailsAreMended(t *testing.T) {
	p1 := filler(newPage(1), 4)
	// Hyphenated line break producing "shme" on the next line must not add
	// "shme" to the book's standalone vocabulary.
	l0 := textLine(left, p1.y, 10, "Garamond", "Pamja e mrekullueshme dhe tejet e duk-")
	stretch(l0, right)
	p1.line(l0)
	p1.line(textLine(left, p1.y, 10, "Garamond", "shme e qytetit pa krye e fund."))

	// Multi-still-space cluster ("tej duk shmërisë"), single still-space where
	// only the left part is a word ("pa rathënëse"), and line-start continuation
	// after a hyphen ("mja-" / "ftue shme").
	l1 := textLine(left, p1.y, 10, "Garamond", "Përtej tej duk shmërisë dhe pa rathënëse mja-")
	stretch(l1, right)
	for _, w := range []string{"tej duk", "duk shmërisë", "pa rathënëse"} {
		at := strings.Index(l1.Spans[0].Text, w) + strings.Index(w, " ")
		l1.Spans[0].Still = append(l1.Spans[0].Still, at)
	}
	p1.line(l1)

	l2 := textLine(left, p1.y, 10, "Garamond", "ftue shme për të kuptuar pamjen.")
	l2.Spans[0].Still = []int{strings.Index(l2.Spans[0].Text, "ftue shme") + len("ftue")}
	p1.line(l2)
	filler(p1, 4)

	b := analyse(book(p1, filler(newPage(2), 8), filler(newPage(3), 8)), Hints{}, Options{})
	got := blockTexts(b)
	for _, want := range []string{"tejdukshmërisë", "parathënëse", "mjaftueshme"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
}
