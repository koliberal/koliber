package pdfread

import (
	"fmt"
	"strings"
	"testing"
)

// A synthetic book: A5 pages, a 10pt text face on a 12pt pitch, a measure
// from 50 to 370 with a 15pt first-line indent, a running head and a folio
// on every page.

const (
	pageW, pageH = 420.0, 595.0
	left, right  = 50.0, 370.0
	pitch        = 12.0
	textTop      = 110.0
	advance      = 5.0
)

type page struct {
	lines []*pdfLine
	y     float64
	num   int
}

func newPage(num int) *page {
	p := &page{y: textTop, num: num}
	p.furniture()
	return p
}

func (p *page) furniture() {
	folio := fmt.Sprintf("%d", p.num)
	p.lines = append(p.lines,
		textLine(left, 40, 8, "Times-Italic", "Libri i provës"),
		textLine(right-10, 40, 9, "Times-Roman", folio),
	)
}

// textLine sets text from x at a baseline in a face and size, at a fixed
// advance so widths are predictable.
func textLine(x, baseline, size float64, font, text string) *pdfLine {
	w := float64(len([]rune(text))) * advance * size / 10
	s := &pdfSpan{
		Text: text, Font: font, Size: size,
		Bold: isBoldFace(font), Italic: isItalicFace(font), SmallCaps: isSmallCapsFace(font),
		X0: x, X1: x + w, Top: baseline - size*0.75, Bottom: baseline + size*0.2, Baseline: baseline,
	}
	l := &pdfLine{Spans: []*pdfSpan{s}}
	finishLine(l, baseline)
	return l
}

// para sets a paragraph: an indented first line, full lines, and a short
// last line, each line given as text. Full lines are stretched to the right
// margin the way justification does.
func (p *page) para(lines ...string) *page {
	for i, t := range lines {
		x := left
		if i == 0 {
			x = left + 15
		}
		l := textLine(x, p.y, 10, "Garamond", t)
		if i < len(lines)-1 {
			stretch(l, right)
		}
		p.lines = append(p.lines, l)
		p.y += pitch
	}
	return p
}

// run sets lines that all fill the measure: a paragraph that goes on over
// the page.
func (p *page) run(indent bool, lines ...string) *page {
	for i, t := range lines {
		x := left
		if i == 0 && indent {
			x = left + 15
		}
		l := textLine(x, p.y, 10, "Garamond", t)
		stretch(l, right)
		p.lines = append(p.lines, l)
		p.y += pitch
	}
	return p
}

func stretch(l *pdfLine, to float64) {
	l.Spans[len(l.Spans)-1].X1 = to
	finishLine(l, l.Baseline)
}

func (p *page) heading(size float64, font, text string, centred bool) *page {
	p.y += pitch
	x := left
	w := float64(len([]rune(text))) * advance * size / 10
	if centred {
		x = (left+right)/2 - w/2
	}
	p.lines = append(p.lines, textLine(x, p.y, size, font, text))
	p.y += pitch * 2
	return p
}

func (p *page) at(y float64) *page { p.y = y; return p }

func (p *page) line(l *pdfLine) *page {
	p.lines = append(p.lines, l)
	p.y += pitch
	return p
}

func (p *page) build() *pdfPage {
	return &pdfPage{Number: p.num, Width: pageW, Height: pageH, Lines: mergeBaselines(p.lines)}
}

func book(pages ...*page) *pdfDocument {
	d := &pdfDocument{}
	for _, p := range pages {
		d.Pages = append(d.Pages, p.build())
	}
	return d
}

// filler is enough running text for the body style to be the commonest.
// Every paragraph is worded differently, as a book's are.
func filler(p *page, n int) *page {
	for i := 0; i < n; i++ {
		fillerCount++
		p.para(fmt.Sprintf("Fjalia %d e paragrafit, e cila mbush rreshtin e plotë", fillerCount),
			fmt.Sprintf("dhe vazhdon te rreshti %d, që mbaron shkurt.", fillerCount))
	}
	return p
}

var fillerCount int

func kinds(b *Book) string {
	var parts []string
	for _, bl := range b.Blocks {
		k := bl.Kind.String()
		if bl.Kind == KindHeading {
			k += fmt.Sprint(bl.Level)
		}
		parts = append(parts, k)
	}
	return strings.Join(parts, " ")
}

func TestFurnitureIsRemovedAndParagraphsJoin(t *testing.T) {
	p1 := newPage(1).heading(16, "Garamond-Bold", "Kapitulli i parë", false)
	p1.para("Ky është paragrafi i parë, i cili mbush rreshtin", "dhe mbaron këtu.")
	p1.para("Paragrafi i dytë nis me kryeradhë dhe vazhdon", "në rreshtin tjetër.")
	filler(p1, 6)
	p2 := filler(newPage(2), 8)
	p3 := filler(newPage(3), 8)
	b := analyse(book(p1, p2, p3), Hints{}, Options{})
	if len(b.Report.RunningHeads) != 1 || b.Report.RunningHeads[0] != "Libri i provës" {
		t.Fatalf("running heads = %q", b.Report.RunningHeads)
	}
	if got := b.Blocks[0]; got.Kind != KindHeading || got.Text() != "Kapitulli i parë" {
		t.Fatalf("first block = %v %q", got.Kind, got.Text())
	}
	if got := b.Blocks[1].Text(); got != "Ky është paragrafi i parë, i cili mbush rreshtin dhe mbaron këtu." {
		t.Fatalf("paragraph = %q", got)
	}
	for _, bl := range b.Blocks {
		if strings.Contains(bl.Text(), "Libri i provës") {
			t.Fatalf("running head left in the text: %q", bl.Text())
		}
	}
}

func TestParagraphRunsOnOverThePageBreak(t *testing.T) {
	p1 := filler(newPage(1), 8)
	p1.run(true, "Ky paragraf mbush rreshtat deri në fund të faqes dhe")
	p2 := newPage(2).run(false, "vazhdon në faqen tjetër pa kryeradhë, si një paragraf")
	p2.para("i vetëm.", "")
	filler(p2, 6)
	b := analyse(book(p1, p2, filler(newPage(3), 8)), Hints{}, Options{})
	want := "Ky paragraf mbush rreshtat deri në fund të faqes dhe vazhdon në faqen tjetër pa kryeradhë, si një paragraf"
	found := false
	for _, bl := range b.Blocks {
		if strings.HasPrefix(bl.Text(), want) {
			found = true
		}
	}
	if !found {
		t.Fatalf("paragraph broken at the page; blocks: %s", kinds(b))
	}
}

func TestBrokenWordsAreMendedByTheBooksOwnSpelling(t *testing.T) {
	p1 := newPage(1)
	p1.para("Fjala shqipëria shkruhet kështu, dhe po ashtu fjala ish-ministri.", "")
	p1.run(true, "Ai foli për Shqipë-")
	p1.para("rinë dhe për BE-", "")
	p1.run(true, "Fjala tjetër: zë-")
	p1.para("vendës mbetet e pasigurt, ndërsa ish-", "ministri mbetet me vizë.")
	filler(p1, 4)
	b := analyse(book(p1, filler(newPage(2), 8), filler(newPage(3), 8)), Hints{}, Options{})
	text := ""
	for _, bl := range b.Blocks {
		text += bl.Text() + "\n"
	}
	for _, want := range []string{"Shqipërinë", "ish-ministri"} {
		if !strings.Contains(text, want) {
			t.Errorf("want %q in:\n%s", want, text)
		}
	}
}

func TestChaptersOpenPagesAndSubheadingsNest(t *testing.T) {
	var pages []*page
	for i := 1; i <= 6; i++ {
		p := newPage(i)
		if i%2 == 1 {
			p.at(160).heading(18, "BookAntiqua", fmt.Sprintf("Kapitulli %d", i), true)
		}
		filler(p, 3)
		p.heading(11, "Garamond-Bold", "Një nënkrye", false)
		filler(p, 2)
		pages = append(pages, p)
	}
	b := analyse(book(pages...), Hints{}, Options{})
	want := "h1 p p p h2 p p p p p h2 p p"
	if got := kinds(b); !strings.HasPrefix(got, want) {
		t.Fatalf("got  %s\nwant %s…", got, want)
	}
}

func TestCompanionStyleIsASubtitle(t *testing.T) {
	// Two parts, each a label and a title, over six chapters.
	var pages []*page
	for i := 1; i <= 6; i++ {
		p := newPage(i).at(120)
		if i == 1 || i == 4 {
			p.heading(20, "BrushScript", fmt.Sprintf("Pjesa %d", i), true)
			p.heading(16, "BookAntiqua-Bold", fmt.Sprintf("Titulli i pjesës %d", i), true)
		}
		p.heading(14, "BookAntiqua", fmt.Sprintf("Kreu %d", i), true)
		filler(p, 4)
		pages = append(pages, p)
	}
	b := analyse(book(pages...), Hints{}, Options{})
	if got := kinds(b); !strings.HasPrefix(got, "h0 subtitle h1 p p p p h1 p p p p h1 p p p p h0 subtitle h1") {
		t.Fatalf("got %s", got)
	}
}

func TestFootnotesAreWiredToTheirReferences(t *testing.T) {
	p1 := newPage(1)
	ref := textLine(left+15, p1.y, 10, "Garamond", "Një fjali me shënim")
	sup := &pdfSpan{Text: "1", Font: "Garamond", Size: 6, Super: true, X0: ref.X1, X1: ref.X1 + 3, Top: p1.y - 9, Bottom: p1.y - 3, Baseline: p1.y - 4}
	ref.Spans = append(ref.Spans, sup)
	finishLine(ref, p1.y)
	p1.line(ref)
	filler(p1, 5)
	p1.at(500).line(textLine(left, 500, 8, "Garamond", "1 Burimi i shënimit, faqe 12."))
	b := analyse(book(p1, filler(newPage(2), 8), filler(newPage(3), 8)), Hints{}, Options{})
	if len(b.Notes) != 1 || runsText(b.Notes[0].Paras[0]) != "Burimi i shënimit, faqe 12." {
		t.Fatalf("notes = %+v", b.Notes)
	}
	found := false
	for _, r := range b.Blocks[0].Runs {
		if r.Note == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("reference not wired: %+v", b.Blocks[0].Runs)
	}
	for _, bl := range b.Blocks {
		if strings.Contains(bl.Text(), "Burimi") {
			t.Fatalf("note left in the text")
		}
	}
}

func TestPrintPagesAreLeftOut(t *testing.T) {
	title := newPage(1).at(200)
	title.heading(24, "Palatino-Bold", "LIBRI I PROVËS", true)
	title.heading(14, "Palatino", "Autori", true)
	copyright := newPage(2).at(300).line(textLine(150, 300, 9, "Garamond", "ISBN 978-9928-183-77-4")).line(textLine(150, 312, 9, "Garamond", "© Botuesi, 2026"))
	dedication := newPage(3).at(200).para("Ky libër u kushtohet atyre që lexojnë në heshtje çdo", "mbrëmje.")
	ch := newPage(4).at(160).heading(18, "BookAntiqua", "Hyrje", true)
	filler(ch, 6)
	ch2 := newPage(5).at(160).heading(18, "BookAntiqua", "Kapitulli i dytë", true)
	filler(ch2, 6)
	// Contents set the usual way: titles flush left, page numbers flush
	// right on the measure.
	contents := newPage(6)
	entry := func(title, page string) *pdfLine {
		l := textLine(left, contents.y, 10, "Garamond", title)
		n := textLine(right-float64(len(page))*advance, contents.y, 10, "Garamond", page)
		joinLine(l, n)
		return l
	}
	contents.line(entry("Hyrje", "4"))
	contents.line(entry("Kapitulli i dytë", "5"))
	contents.line(entry("Kapitulli i tretë", "17"))
	b := analyse(book(title, copyright, dedication, ch, ch2, contents), Hints{Title: "Libri i provës", Authors: []string{"Autori"}}, Options{})
	reasons := map[int]string{}
	for _, e := range b.Report.Excluded {
		reasons[e.Page] = e.Reason
	}
	if reasons[1] != ExcludedTitle || reasons[2] != ExcludedCopyright || reasons[6] != ExcludedContents {
		t.Fatalf("excluded = %+v", b.Report.Excluded)
	}
	if b.Blocks[0].Role != RoleDedication {
		t.Fatalf("first block %s role %d, want the dedication", b.Blocks[0].Kind, b.Blocks[0].Role)
	}
	if got := kinds(b); !strings.HasPrefix(got, "p h1 p") {
		t.Fatalf("got %s", got)
	}
}

func TestEpigraphPage(t *testing.T) {
	ep := newPage(1).at(200)
	ep.line(textLine(120, 200, 11, "Garamond", "“Kundërshtoni shumë dhe binduni pak!”"))
	ep.line(textLine(right-60, 214, 10, "Garamond-Italic", "Walt Whitman"))
	ch := newPage(2).at(160).heading(18, "BookAntiqua", "Hyrje", true)
	filler(ch, 6)
	b := analyse(book(ep, ch, filler(newPage(3), 8)), Hints{}, Options{})
	if b.Blocks[0].Role != RoleEpigraph || b.Blocks[0].Kind != KindQuote || b.Blocks[1].Kind != KindSignature {
		t.Fatalf("got %s", kinds(b))
	}
}

func TestTableIsRebuiltFromItsColumns(t *testing.T) {
	p := newPage(1)
	filler(p, 3)
	row := func(cells ...string) *pdfLine {
		xs := []float64{left, left + 120, left + 220}
		var l *pdfLine
		for i, c := range cells {
			cl := textLine(xs[i], p.y, 10, "Garamond", c)
			if l == nil {
				l = cl
				continue
			}
			joinLine(l, cl)
		}
		return l
	}
	p.line(row("Partia", "1975", "1976"))
	p.line(row("PK e Brazilit", "50.000", "25.000"))
	p.line(row("PK e Italisë", "25.000", "25.000"))
	p.line(row("PK e Spanjës", "20.000", "20.000"))
	filler(p, 3)
	b := analyse(book(p, filler(newPage(2), 8), filler(newPage(3), 8)), Hints{}, Options{})
	var table *Block
	for i := range b.Blocks {
		if b.Blocks[i].Kind == KindTable {
			table = &b.Blocks[i]
		}
	}
	if table == nil {
		t.Fatalf("no table: %s", kinds(b))
	}
	if len(table.Cells) != 4 || runsText(table.Cells[1][0]) != "PK e Brazilit" || runsText(table.Cells[1][2]) != "25.000" {
		t.Fatalf("cells = %+v", table.Cells)
	}
}

// A catalogue record or a copyright notice is found by its words, bounded by
// letters of any alphabet: a glossary's "cipë" is not a CIP record.
func TestCatalogueWords(t *testing.T) {
	for s, want := range map[string]bool{
		"napë e hollë, cipë e hollë": false, "çip": false, "ISBNë": false,
		"ISBN 978-9928-376-46-6": true, "isbn: 978": true,
		"CIP Katalogimi në botim": true, "Katalogimi (CIP)": true,
	} {
		if catalogueRe.MatchString(s) != want {
			t.Errorf("catalogue %q: %v", s, !want)
		}
	}
	for s, want := range map[string]bool{
		"Copyright © 2023": true, "mbajtësit të copyright-it.": true, "(c) 2019": true, "copyrightë": false,
	} {
		if copyrightRe.MatchString(s) != want {
			t.Errorf("copyright %q: %v", s, !want)
		}
	}
}

// Kept, the print pages are read back where they stand, line by line as the
// page sets them; the contents are still left out.
func TestPrintPagesKept(t *testing.T) {
	title := newPage(1).at(200)
	title.heading(24, "Palatino-Bold", "LIBRI I PROVËS", true)
	title.heading(14, "Palatino", "Autori", true)
	copyright := newPage(2).at(300).line(textLine(150, 300, 9, "Garamond", "ISBN 978-9928-183-77-4")).line(textLine(150, 312, 9, "Garamond", "© Botuesi, 2026"))
	ch := newPage(3).at(160).heading(18, "BookAntiqua", "Hyrje", true)
	filler(ch, 6)
	ch2 := newPage(4).at(160).heading(18, "BookAntiqua", "Kapitulli i dytë", true)
	filler(ch2, 6)
	contents := newPage(5)
	entry := func(title, page string) *pdfLine {
		l := textLine(left, contents.y, 10, "Garamond", title)
		joinLine(l, textLine(right-float64(len(page))*advance, contents.y, 10, "Garamond", page))
		return l
	}
	contents.line(entry("Hyrje", "3"))
	contents.line(entry("Kapitulli i dytë", "4"))
	contents.line(entry("Kapitulli i tretë", "17"))
	b := analyse(book(title, copyright, ch, ch2, contents), Hints{Title: "Libri i provës", Authors: []string{"Autori"}}, Options{KeepPrintPages: true})

	if len(b.Report.Excluded) != 1 || b.Report.Excluded[0].Reason != ExcludedContents {
		t.Fatalf("excluded = %+v", b.Report.Excluded)
	}
	if len(b.Report.Kept) != 2 || b.Report.Kept[0].Reason != ExcludedTitle || b.Report.Kept[1].Reason != ExcludedCopyright {
		t.Fatalf("kept = %+v", b.Report.Kept)
	}
	if got := kinds(b); !strings.HasPrefix(got, "print print print h1") {
		t.Fatalf("got %s", got)
	}
	type line struct {
		page        int
		text, align string
		scale       float64
		gap         int
	}
	want := []line{
		// The title stands eight empty lines below where the text begins,
		// the author two below the title; both are measured against the
		// text. The copyright lines, short, keep their break, are measured
		// against their own size, and sit low on their page.
		{1, "LIBRI I PROVËS", "center", 2.4, 8},
		{1, "Autori", "center", 1.4, 2},
		{2, "ISBN 978-9928-183-77-4 / © Botuesi, 2026", "left", 1, 18},
	}
	for i, w := range want {
		bl := b.Blocks[i]
		got := line{bl.Page, bl.Text(), bl.Align, bl.Scale, bl.Gap}
		if got.page != w.page || got.text != w.text || got.align != w.align || got.gap != w.gap || got.scale < w.scale-0.01 || got.scale > w.scale+0.01 {
			t.Errorf("line %d = %+v, want %+v", i, got, w)
		}
	}
}

// A title page set from the left edge, its long title run over two lines.
func TestTitleRunOverLinesNamesTheTitlePage(t *testing.T) {
	title := newPage(1).at(80)
	title.heading(20, "Palatino", "AUTORI", false)
	title.heading(28, "Palatino-Bold", "LIBRI I GJATË", false)
	title.heading(28, "Palatino-Bold", "I PROVËS", false)
	title.heading(17, "Palatino", "NËNTITULL I SHKURTËR", false)
	copyright := newPage(2).at(300).line(textLine(150, 300, 9, "Garamond", "ISBN 978-9928-183-77-4")).line(textLine(150, 312, 9, "Garamond", "© Botuesi, 2026"))
	ch := newPage(3).at(160).heading(18, "BookAntiqua", "Hyrje", true)
	filler(ch, 6)
	ch2 := newPage(4).at(160).heading(18, "BookAntiqua", "Kapitulli i dytë", true)
	filler(ch2, 6)
	b := analyse(book(title, copyright, ch, ch2), Hints{Title: "Libri i gjatë i provës", Authors: []string{"Autori"}}, Options{})
	reasons := map[int]string{}
	for _, e := range b.Report.Excluded {
		reasons[e.Page] = e.Reason
	}
	if reasons[1] != ExcludedTitle {
		t.Fatalf("excluded = %+v", b.Report.Excluded)
	}
	if got := kinds(b); !strings.HasPrefix(got, "h1 p") {
		t.Fatalf("got %s", got)
	}
}

// Poems titled in a sans face at the verse's size, flush left at the top of
// each page with space under the title, or under a subtitle.
func TestTitlesInAFaceOfTheirOwn(t *testing.T) {
	var pages []*page
	for i, title := range []string{"Fillimet", "Algoritmi", "Rënia", "Vrima"} {
		p := newPage(i + 1).at(60)
		p.line(textLine(left, 60, 10, "SansSerif", title))
		if i == 1 {
			// A subtitle in the verse's face, set close under the title.
			p.line(textLine(left, 73, 10, "Janson", "[një shënim]"))
		}
		p.at(100)
		for n := 0; n < 8; n++ {
			p.line(textLine(left, p.y, 10, "Janson", fmt.Sprintf("varg %d i poezisë %d,", n, i)))
		}
		pages = append(pages, p)
	}
	b := analyse(book(pages...), Hints{}, Options{})
	h := 0
	for _, bl := range b.Blocks {
		if bl.Kind == KindHeading {
			h++
		}
	}
	if h != 4 {
		t.Fatalf("%d headings, want 4: %s", h, kinds(b))
	}
}

// A chapter titled in small capitals, set smaller than the text and centred,
// with a subtitle close under it; a poem quoted in the text titled in bold
// at the text's size heads no chapter.
func TestSmallTitleWithSubtitle(t *testing.T) {
	var pages []*page
	for i, title := range []string{"HYRJE", "KAPITULLI TJETËR", "I FUNDIT"} {
		p := newPage(2*i + 1).at(60)
		w := float64(len([]rune(title))) * advance * 0.9
		p.line(textLine((left+right)/2-w/2, 60, 9, "Garamond", title))
		if i == 2 {
			sub := "(shkruar për këtë botim)"
			w := float64(len([]rune(sub))) * advance
			p.line(textLine((left+right)/2-w/2, 73, 10, "Garamond", sub))
		}
		p.at(120).prose(8)
		if i == 1 {
			p.y += pitch * 2
			p.line(textLine(left+15, p.y, 10, "Garamond-Bold", "Mëngjes"))
			p.y += pitch
			p.line(textLine(left+15, p.y, 10, "Garamond", "Si gur i ftohtë në dorë,"))
			p.line(textLine(left+15, p.y, 10, "Garamond", "U fsheh hëna pas reve."))
			p.y += pitch
			p.prose(3)
		}
		pages = append(pages, p, newPage(2*i+2).at(60).prose(20))
	}
	b := analyse(book(pages...), Hints{}, Options{})
	var got []string
	for _, bl := range b.Blocks {
		if bl.Kind == KindHeading {
			got = append(got, fmt.Sprintf("%d %s", bl.Level, bl.Text()))
		}
	}
	want := []string{"1 HYRJE", "1 KAPITULLI TJETËR", "2 Mëngjes", "1 I FUNDIT"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("headings %q, want %q", got, want)
	}
}

// Chapter titles set in a small capitals face, which prints lowercase
// letters as capitals, centred over the text.
func TestSmallCapitalsTitle(t *testing.T) {
	var pages []*page
	for i, title := range []string{"hyrje", "fonetika", "morfologjia"} {
		p := newPage(2*i + 1).at(60)
		w := float64(len([]rune(title))) * advance * 0.9
		p.line(textLine((left+right)/2-w/2, 60, 9, "Janson-SC700", title))
		p.at(120).prose(8)
		pages = append(pages, p, newPage(2*i+2).at(60).prose(20))
	}
	b := analyse(book(pages...), Hints{}, Options{})
	var got []string
	for _, bl := range b.Blocks {
		if bl.Kind == KindHeading {
			got = append(got, bl.Text())
			if len(bl.Runs) != 1 || !bl.Runs[0].SmallCaps {
				t.Fatalf("runs %+v", bl.Runs)
			}
		}
	}
	if strings.Join(got, "|") != "hyrje|fonetika|morfologjia" {
		t.Fatalf("headings %q", got)
	}
}

// A section's title stacked over its first subsection's, both in bold at the
// text's size and set at the edge, are two headings.
func TestStackedHeadingsAtTheEdge(t *testing.T) {
	p := newPage(1).at(60).prose(6)
	p.y += pitch * 2
	p.line(textLine(left+15, p.y, 10, "Garamond-Bold", "Zgjedhimi vepror"))
	p.line(textLine(left+15, p.y, 10, "Garamond-Bold", "Mënyra dëftore"))
	p.line(textLine(left+15, p.y, 10, "Garamond-Bold", "Koha e tashme"))
	p.y += pitch
	p.prose(6)
	b := analyse(book(p, newPage(2).at(60).prose(20), newPage(3).at(60).prose(20)), Hints{}, Options{})
	var got []string
	for _, bl := range b.Blocks {
		if bl.Kind == KindHeading || bl.Kind == KindSubtitle {
			got = append(got, fmt.Sprintf("%d %s", bl.Kind, bl.Text()))
		}
	}
	want := []string{"1 Zgjedhimi vepror", "1 Mënyra dëftore", "1 Koha e tashme"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q (%s)", got, kinds(b))
	}
}

// A parenthesis set smaller after a name does not set the name's style.
func TestAsideSetSmallerKeepsTheLinesStyle(t *testing.T) {
	l := textLine(left, 100, 16, "Iowan-Bold", "PETRO LIKA ")
	aside := textLine(l.X1, 100, 13, "Iowan-Bold", "(Petrit Lika)")
	joinLine(l, aside)
	if k := lineKey(l); k.size != 16 {
		t.Fatalf("style %+v", k)
	}
	plain := textLine(left, 120, 12, "Iowan", "Një varg i gjatë (me një shënim)")
	if k := lineKey(plain); k.size != 12 {
		t.Fatalf("style %+v", k)
	}
}

// Verse alone on a page before the text, its source in italic under it, is
// an epigraph, set flush as the text is.
func TestVerseWithItsSourceIsAnEpigraph(t *testing.T) {
	ep := newPage(1).at(120)
	ep.verseLines(left, "The lamps go dark along the quay,", "And every window turns to stone,", "The tide forgets the names of ships,", "And I walk home alone.")
	ep.y += pitch
	ep.line(textLine(right-80, ep.y, 10, "Garamond-Italic", "John Marrow"))
	ch := newPage(2).at(160).heading(18, "BookAntiqua", "Hyrje", true).prose(8)
	b := analyse(book(ep, ch, newPage(3).at(60).prose(20)), Hints{}, Options{})
	if b.Blocks[0].Role != RoleEpigraph || b.Blocks[1].Kind != KindSignature {
		t.Fatalf("got %s, role %d", kinds(b), b.Blocks[0].Role)
	}
}
