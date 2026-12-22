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

// A dialogue-heavy novel sets more indented one-line paragraphs than wrapped
// continuation lines, and often carries a small space between paragraphs. Its
// left margin is still where wrapped lines begin, its running text is still
// justified, no page is read as verse, and a nearly full one-line paragraph
// does not run into the next.
func TestShortParagraphFictionIsNotReadAsVerse(t *testing.T) {
	dialoguePage := func(num int, title string) *page {
		p := newPage(num)
		if title != "" {
			p.heading(18, "Garamond-Bold", title, true)
		}
		short := func(s string) {
			p.lines = append(p.lines, textLine(left+15, p.y, 10, "Garamond", s))
			p.y += pitch + 1.5
		}
		wrapped := func(first, rest string) {
			l1 := textLine(left+15, p.y, 10, "Garamond", first)
			stretch(l1, right)
			p.lines = append(p.lines, l1)
			p.y += pitch
			p.lines = append(p.lines, textLine(left, p.y, 10, "Garamond", rest))
			p.y += pitch + 1.5
		}
		short("- Nga Bari, - u përgjigj italiani ftohtë.")
		short("- Kam qenë në Bari. Qytet i bukur.")
		short("- Po.")
		wrapped("- Pjesa e vjetër e qytetit më pëlqeu më shumë. Rrugicat", "e ngushta të shtruara me kalldrëm.")
		short("- Po, po… - mërmëriti Paolo.")
		short("Paolo pa celularin.")
		short("‘Po vonohet.’")
		// Nearly reaches the right edge (only 15pt short), followed by a new
		// indented paragraph whose first word is wider than 15pt.
		near := textLine(left+15, p.y, 10, "Garamond", "- E di që kur erdha të urreja, Gjeneral? - pëshpëriti.")
		stretch(near, right-15)
		p.lines = append(p.lines, near)
		p.y += pitch + 1.5
		wrapped("Bëri ngadalë përpara, u përkul, mori një grusht dhé", "dhe e hodhi mbi arkivol.")
		short("Buzëqeshi.")
		return p
	}
	doc := book(dialoguePage(1, "I PANDEHURI"), dialoguePage(2, ""), dialoguePage(3, ""), dialoguePage(4, ""))
	b := analyse(doc, Hints{}, Options{})
	if b.Blocks[0].Kind != KindHeading || b.Blocks[0].Poem {
		t.Fatalf("opening heading = %+v", b.Blocks[0])
	}
	merged, joined := false, false
	for _, bl := range b.Blocks {
		if bl.Kind == KindVerse {
			t.Fatalf("dialogue page %d read as verse: %s", bl.Page, kinds(b))
		}
		if strings.Contains(bl.Text(), "pëshpëriti. Bëri") {
			merged = true
		}
		if bl.Text() == "- Pjesa e vjetër e qytetit më pëlqeu më shumë. Rrugicat e ngushta të shtruara me kalldrëm." {
			joined = true
		}
	}
	if merged {
		t.Fatal("two indented paragraphs were merged")
	}
	if !joined {
		t.Fatal("wrapped dialogue paragraph was not joined")
	}
}

// Poems set in from the left margin of a justified prose preface remain verse
// and are not taken for justified prose.
func TestSetInVerseCollectionStaysVerse(t *testing.T) {
	p1 := preface(1, "PARATHËNIE", prefaceSq...)
	p2 := newPage(2)
	for _, s := range prefaceSq {
		p2.run(false, s)
	}
	setInPoem := func(num int, title string, lines ...string) *page {
		p := newPage(num)
		w := float64(len([]rune(title))) * advance
		p.lines = append(p.lines, textLine((left+right)/2-w/2, p.y, 10, "Garamond", title))
		p.y += pitch * 3
		p.verseLines(left+15, lines...)
		return p
	}
	p3 := setInPoem(3, "TË KAM PRITUR", "Të kam pritur", "edhe sot", "në stacionin e vjetër", "pa thënë asnjë fjalë")
	p4 := setInPoem(4, "SA SHPEJT", "Sa shpejt u tret veli", "në kohën që na shtang", "dhe pastaj heshtja", "si një dimër i gjatë")
	p5 := setInPoem(5, "KËRKIM", "Përsëri këto rrugë", "këto dritare të zbehta", "me perde që hapen pak", "nën qiellin e ftohtë")
	p6 := setInPoem(6, "GJENDJE", "Edhe më ti do të kridhesh", "në fundin e etjes", "përtej çdo pritjeje", "nën yjet e ftohtë")
	p7 := setInPoem(7, "MBRËMJE", "Drita bie ngadalë", "mbi çatitë e lagura", "dhe zërat shuhen", "një nga një")
	p8 := setInPoem(8, "NATA", "Rrugët mbeten bosh", "dhe vetëm era kalon", "pranë dritareve", "të mbyllura")
	b := analyse(book(p1, p2, p3, p4, p5, p6, p7, p8), Hints{}, Options{})
	want := "h1 p h1 verse h1 verse h1 verse h1 verse h1 verse h1 verse"
	if got := kinds(b); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if !b.Blocks[2].Poem || b.Blocks[0].Poem {
		t.Fatalf("poem flags: preface %v, poem %v", b.Blocks[0].Poem, b.Blocks[2].Poem)
	}
}

// Ragged-right indented prose with mostly one-line paragraphs recovers its
// left margin from wrapped lines without misreading the book as justified.
func TestRaggedShortParagraphsRecoverMarginAndStayUnjustified(t *testing.T) {
	raggedPage := func(num int) *page {
		p := newPage(num)
		for _, s := range []string{
			"- Mirëmëngjes!",
			"- Mirëmëngjes, - ia ktheu ajo.",
			"U ul pranë dritares.",
			"- A do kafe?",
			"- Po, faleminderit.",
		} {
			p.line(textLine(left+15, p.y, 10, "Garamond", s))
		}
		// Wrapped paragraphs stopping at varied ragged widths near right.
		for _, pair := range [][2]string{
			{"Jashtë kishte filluar një shi i imët pranveror dhe rrugët e lagjes", "ishin bosh."},
			{"Ajo mori filxhanin mbi tryezën e drurit pranë dritares së hapur", "dhe buzëqeshi."},
		} {
			p.line(textLine(left+15, p.y, 10, "Garamond", pair[0]))
			p.line(textLine(left, p.y, 10, "Garamond", pair[1]))
		}
		return p
	}
	doc := book(raggedPage(1), raggedPage(2), raggedPage(3), raggedPage(4))
	a := &analysis{doc: doc, furniture: map[*pdfLine]bool{}, excluded: map[int]string{}, kept: map[int]bool{}, words: map[string]int{}}
	for _, p := range doc.Pages {
		for _, l := range p.Lines {
			l.page = p
		}
	}
	a.findBodyStyle()
	a.findFurniture()
	a.measurePages()
	if a.left[0] != left || a.left[1] != left {
		t.Fatalf("left = %v, want %v", a.left, left)
	}
	if !a.indented {
		t.Fatal("indented = false, want true")
	}
	if a.justified {
		t.Fatal("justified = true, want false")
	}
}

// A flush-left justified novel with short dialogue lines and a small extra
// space between paragraphs stays justified prose and is not read as verse.
func TestFlushLeftSpacedDialogueIsNotReadAsVerse(t *testing.T) {
	dialoguePage := func(num int, title string) *page {
		p := newPage(num)
		if title != "" {
			p.heading(18, "Garamond-Bold", title, true)
		}
		short := func(s string) {
			p.lines = append(p.lines, textLine(left, p.y, 10, "Garamond", s))
			p.y += pitch + 2
		}
		wrapped := func(first, rest string) {
			l1 := textLine(left, p.y, 10, "Garamond", first)
			stretch(l1, right)
			p.lines = append(p.lines, l1)
			p.y += pitch
			p.lines = append(p.lines, textLine(left, p.y, 10, "Garamond", rest))
			p.y += pitch + 2
		}
		short("— Nga Bari, — u përgjigj italiani ftohtë.")
		short("— Kam qenë në Bari. Qytet i bukur.")
		short("— Po.")
		wrapped("— Pjesa e vjetër e qytetit më pëlqeu më shumë. Rrugicat e", "ngushta të shtruara me kalldrëm.")
		short("— Po, po… — mërmëriti Paolo.")
		short("Paolo pa celularin.")
		wrapped("Tërhoqi karrigen plastike që ndodhej pranë tavolinës", "dhe u ul ngadalë.")
		short("— Dreq, u laga!")
		return p
	}
	doc := book(dialoguePage(1, "VIRUSI"), dialoguePage(2, ""), dialoguePage(3, ""), dialoguePage(4, ""))
	b := analyse(doc, Hints{}, Options{})
	if b.Blocks[0].Kind != KindHeading || b.Blocks[0].Poem {
		t.Fatalf("heading = %+v", b.Blocks[0])
	}
	for _, bl := range b.Blocks {
		if bl.Kind == KindVerse {
			t.Fatalf("flush-left spaced dialogue on page %d read as verse: %s", bl.Page, kinds(b))
		}
	}
}

// Word-processor PDFs let trailing word spaces hang past the right margin by
// varying amounts; inkEnd keeps the true justified edge intact.
func TestHangingTrailingSpacesKeepJustification(t *testing.T) {
	hangPage := func(num int) *page {
		p := newPage(num)
		hangs := []float64{3.2, 7.5, 5.1, 9.8, 4.4, 8.2}
		for i, h := range hangs {
			l1 := textLine(left+15, p.y, 10, "Garamond", fmt.Sprintf("Fjalia %d e paragrafit mbush rreshtin e plotë ", i))
			l1.Spans[0].InkX0 = left + 15
			l1.Spans[0].InkX1 = right
			l1.Spans[0].X1 = right + h
			finishLine(l1, p.y)
			p.lines = append(p.lines, l1)
			p.y += pitch
			l2 := textLine(left, p.y, 10, "Garamond", "dhe mbaron shkurt.")
			l2.Spans[0].InkX0 = left
			l2.Spans[0].InkX1 = l2.X1
			p.lines = append(p.lines, l2)
			p.y += pitch
		}
		return p
	}
	doc := book(hangPage(1), hangPage(2), hangPage(3))
	a := &analysis{doc: doc, furniture: map[*pdfLine]bool{}, excluded: map[int]string{}, kept: map[int]bool{}, words: map[string]int{}}
	for _, p := range doc.Pages {
		for _, l := range p.Lines {
			l.page = p
		}
	}
	a.findBodyStyle()
	a.findFurniture()
	a.measurePages()
	if !a.justified {
		t.Fatalf("justified = false with hanging trailing spaces (right=%v)", a.right)
	}
	if a.right[0] != right || a.right[1] != right {
		t.Fatalf("right = %v, want %v", a.right, right)
	}
}

// Unicode hyphens (U+2010) and hyphens breaking ALL-CAPS headings are mended,
// while a trailing speech dash after a space is not treated as a broken word.
func TestUnicodeAndAllCapsHyphensAreMended(t *testing.T) {
	p1 := newPage(1)
	p1.heading(18, "Garamond-Bold", "SHQIPË-", true)
	p1.y -= pitch * 1.5
	h2 := textLine((left+right)/2-15, p1.y, 18, "Garamond-Bold", "RIA")
	p1.lines = append(p1.lines, h2)
	p1.y += pitch * 2
	p1.para("Fjala Shqipëria dhe fjala kryeqyteti shkruhen kështu.", "")
	p1.run(true, "Ai udhëtoi drejt kryeqyte\u2010")
	p1.para("tit në mbrëmje.", "")
	// A short line ending in a spaced dash must still end its paragraph.
	p1.para("Ai ndaloi -", "")
	p1.para("Dhe pastaj u kthye.", "")
	filler(p1, 4)
	b := analyse(book(p1, filler(newPage(2), 8), filler(newPage(3), 8)), Hints{}, Options{})
	if b.Blocks[0].Kind != KindHeading || b.Blocks[0].Text() != "SHQIPËRIA" {
		t.Fatalf("heading = %q, want SHQIPËRIA", b.Blocks[0].Text())
	}
	foundUnicode, mergedDash := false, false
	for _, bl := range b.Blocks {
		if strings.Contains(bl.Text(), "kryeqytetit") {
			foundUnicode = true
		}
		if strings.Contains(bl.Text(), "ndaloi - Dhe") {
			mergedDash = true
		}
	}
	if !foundUnicode {
		t.Fatalf("U+2010 hyphenated word was not mended")
	}
	if mergedDash {
		t.Fatalf("line ending in spaced dash merged into next paragraph")
	}
}

// Consumed caption lines are tracked by line identity, so a hyphenated caption
// is never emitted twice and a following body line matching part of the
// caption is never dropped.
func TestCaptionMatchingUsesLineIdentity(t *testing.T) {
	p1 := filler(newPage(1), 3)
	imgTop := p1.y
	imgBot := imgTop + 80
	p1.y = imgBot + 10
	// Two-line italic caption with a hyphenated word ("qytet-" + "it").
	p1.lines = append(p1.lines, textLine(left+40, p1.y, 9, "Garamond-Italic", "Pamje e qyte-"))
	p1.y += 11
	p1.lines = append(p1.lines, textLine(left+60, p1.y, 9, "Garamond-Italic", "tit të vjetër."))
	p1.y += pitch * 2
	// Body paragraph whose text is a substring of the caption.
	p1.para("Pamje", "")
	filler(p1, 3)
	doc := book(p1, filler(newPage(2), 8), filler(newPage(3), 8))
	doc.Pages[0].Images = []*pdfImage{{X0: left + 30, Y0: imgTop, X1: right - 30, Y1: imgBot, MediaType: "image/png", Data: []byte("png")}}
	b := analyse(doc, Hints{}, Options{})
	var figCap string
	bodyPamje, dupCap := 0, 0
	for _, bl := range b.Blocks {
		if bl.Kind == KindFigure {
			figCap = runsText(bl.Caption)
		}
		if bl.Kind == KindParagraph {
			if bl.Text() == "Pamje" {
				bodyPamje++
			}
			if strings.Contains(bl.Text(), "qyte-") || strings.Contains(bl.Text(), "vjetër.") {
				dupCap++
			}
		}
	}
	if figCap != "Pamje e qytetit të vjetër." {
		t.Fatalf("caption = %q", figCap)
	}
	if dupCap != 0 {
		t.Fatalf("caption lines duplicated into body (%d)", dupCap)
	}
	if bodyPamje != 1 {
		t.Fatalf("body line matching caption substring was dropped (count=%d)", bodyPamje)
	}
}

// On pages with tight top margins, a repeated short body line or scene-break
// ornament inside the top 16% band is not mistaken for a running head.
func TestTightMarginBodyLinesAndBreaksAreNotFurniture(t *testing.T) {
	var pages []*page
	for i := 1; i <= 4; i++ {
		p := &page{y: 55, num: i} // inside top 16% of 595pt (95.2pt)
		p.lines = append(p.lines, textLine(right-10, 560, 9, "Times-Roman", fmt.Sprintf("%d", i)))
		p.line(textLine(left+15, p.y, 10, "Garamond", "— Po."))
		p.line(textLine(left+15, p.y, 10, "Garamond", fmt.Sprintf("U përgjigj ai në faqen %d.", i)))
		p.y += pitch
		p.line(textLine((left+right)/2-12, p.y, 10, "Garamond", "* * *"))
		p.y += pitch
		filler(p, 6)
		pages = append(pages, p)
	}
	b := analyse(book(pages...), Hints{}, Options{})
	poCount, breakCount := 0, 0
	for _, bl := range b.Blocks {
		if bl.Kind == KindParagraph && bl.Text() == "— Po." {
			poCount++
		}
		if bl.Kind == KindBreak {
			breakCount++
		}
	}
	if len(b.Report.RunningHeads) != 0 {
		t.Fatalf("running heads = %q, want none", b.Report.RunningHeads)
	}
	if poCount != 4 {
		t.Fatalf("kept %d of 4 '— Po.' lines", poCount)
	}
	if breakCount != 4 {
		t.Fatalf("kept %d of 4 scene breaks", breakCount)
	}
}

// A small-type date at the foot of a page is not a footnote, and a real
// footnote broken across a page break with a hyphen mends its broken word.
func TestFootnotesIgnoreDatesAndMendCrossPageHyphens(t *testing.T) {
	p1 := newPage(1)
	ref := textLine(left+15, p1.y, 10, "Garamond", "Një fjali me shënim për kryeqytetin")
	sup := &pdfSpan{Text: "1", Font: "Garamond", Size: 6, Super: true, X0: ref.X1, X1: ref.X1 + 3, Top: p1.y - 9, Bottom: p1.y - 3, Baseline: p1.y - 4}
	ref.Spans = append(ref.Spans, sup)
	finishLine(ref, p1.y)
	p1.line(ref)
	filler(p1, 5)
	p1.at(500).line(textLine(left, 500, 8, "Garamond", "1 Shënim i gjatë që vazhdon në kryeqyte-"))

	p2 := filler(newPage(2), 5)
	p2.at(500).line(textLine(left, 500, 8, "Garamond", "tin e vendit."))

	p3 := filler(newPage(3), 5)
	p3.at(500).line(textLine(left, 500, 8, "Garamond", "12 mars 1990"))

	b := analyse(book(p1, p2, p3), Hints{}, Options{})
	if len(b.Notes) != 1 {
		t.Fatalf("got %d notes, want 1: %+v", len(b.Notes), b.Notes)
	}
	if got := runsText(b.Notes[0].Paras[0]); got != "Shënim i gjatë që vazhdon në kryeqytetin e vendit." {
		t.Fatalf("cross-page note = %q", got)
	}
	foundDate := false
	for _, bl := range b.Blocks {
		if strings.Contains(bl.Text(), "12 mars 1990") {
			foundDate = true
		}
	}
	if !foundDate {
		t.Fatal("small-type date at foot of page was dropped as a footnote")
	}
}

// An incomplete stem of an ordinary word broken at the start of a sentence
// (e.g. "Karrig-ja" when "karrige" appears elsewhere) drops its hyphen, while
// foreign names and abbreviations keep theirs.
func TestSentenceInitialStemHyphenIsNotKeptAsForeignName(t *testing.T) {
	p1 := newPage(1)
	p1.para("Në dhomë kishte një karrige druri pranë dritares.", "")
	p1.run(true, "Ai pa dhomën. Karrig-")
	p1.para("ja ishte e vjetër.", "")
	p1.run(true, "Historia e Hitler-")
	p1.para("it u shkrua më vonë.", "")
	filler(p1, 5)
	b := analyse(book(p1, filler(newPage(2), 8), filler(newPage(3), 8)), Hints{}, Options{})
	gotKarrigja, gotHitler := false, false
	for _, bl := range b.Blocks {
		if strings.Contains(bl.Text(), "Karrigja") {
			gotKarrigja = true
		}
		if strings.Contains(bl.Text(), "Hitler-it") {
			gotHitler = true
		}
	}
	if !gotKarrigja {
		t.Fatal("sentence-initial Karrig-ja was not mended to Karrigja")
	}
	if !gotHitler {
		t.Fatal("foreign name Hitler-it lost its hyphen")
	}
}

// A wrapped cell in a table's first column merges into the row above instead
// of starting an orphan row with empty trailing columns.
func TestTableWrappedFirstColumnMergesIntoRow(t *testing.T) {
	p := filler(newPage(1), 3)
	p.y += pitch
	row2col := func(col0, col1 string) {
		p.lines = append(p.lines, textLine(left+10, p.y, 10, "Garamond", col0), textLine(left+170, p.y, 10, "Garamond", col1))
		p.y += pitch
	}
	row2col("Drejtori i përgjithshëm i", "Arben Kodra")
	p.lines = append(p.lines, textLine(left+10, p.y, 10, "Garamond", "departamentit të artit"))
	p.y += pitch
	row2col("Sekretari i shtypit", "Ilir Gjoka")
	row2col("Kryeredaktori i botimit", "Erion Marku")
	p.y += pitch
	filler(p, 3)
	b := analyse(book(p, filler(newPage(2), 8), filler(newPage(3), 8)), Hints{}, Options{})
	for _, bl := range b.Blocks {
		if bl.Kind != KindTable {
			continue
		}
		if len(bl.Cells) != 3 {
			t.Fatalf("got %d rows, want 3: %+v", len(bl.Cells), bl.Cells)
		}
		if got := runsText(bl.Cells[0][0]); got != "Drejtori i përgjithshëm i departamentit të artit" {
			t.Fatalf("row 0 col 0 = %q", got)
		}
		if got := runsText(bl.Cells[0][1]); got != "Arben Kodra" {
			t.Fatalf("row 0 col 1 = %q", got)
		}
		return
	}
	t.Fatalf("no table found: %s", kinds(b))
}

// A footnote reference late in a paragraph that crosses a page break matches
// the footnote on its own page rather than an earlier unmatched note with the
// same number on the page where the paragraph began.
func TestCrossPageNoteRefMatchesOwnPage(t *testing.T) {
	p1 := filler(newPage(1), 5)
	p1.run(true, "Ky paragraf i gjatë fillon në faqen e parë dhe vazhdon")
	// Unreferenced footnote 1 on page 1 (e.g. a mark that was not raised).
	p1.at(500).line(textLine(left, 500, 8, "Garamond", "1 Shënimi i faqes së parë."))

	p2 := newPage(2)
	cont := textLine(left, p2.y, 10, "Garamond", "në faqen e dytë me një shënim të ri")
	sup := &pdfSpan{Text: "1", Font: "Garamond", Size: 6, Super: true, X0: cont.X1, X1: cont.X1 + 3, Top: p2.y - 9, Bottom: p2.y - 3, Baseline: p2.y - 4}
	cont.Spans = append(cont.Spans, sup)
	finishLine(cont, p2.y)
	p2.line(cont)
	filler(p2, 5)
	p2.at(500).line(textLine(left, 500, 8, "Garamond", "1 Shënimi i faqes së dytë."))

	b := analyse(book(p1, p2, filler(newPage(3), 8)), Hints{}, Options{})
	wired := 0
	for _, bl := range b.Blocks {
		for _, r := range bl.Runs {
			if r.Note > 0 {
				wired = r.Note
			}
		}
	}
	if wired == 0 {
		t.Fatal("note reference was not wired")
	}
	for _, n := range b.Notes {
		if n.Number == wired {
			if got := runsText(n.Paras[0]); got != "Shënimi i faqes së dytë." {
				t.Fatalf("wired to %q, want page 2's note", got)
			}
			return
		}
	}
	t.Fatalf("wired note %d not found", wired)
}

// A poem set deeper than 2 em from the left margin still begins the book's
// text and is not mistaken for a title page.
func TestDeeplyIndentedOpeningPoemIsNotTitlePage(t *testing.T) {
	title := newPage(1).at(200)
	title.heading(24, "Palatino-Bold", "POEZI", true)
	title.heading(14, "Palatino", "Autori", true)

	p2 := newPage(2).at(120)
	p2.verseLines(left+45, "Në mbrëmjen e ftohtë", "drita u shua ngadalë", "mbi rrugët e vjetra", "ku askush nuk kalon")

	p3 := preface(3, "SHËNIM", prefaceSq...)
	p4 := preface(4, "PASFJALË", prefaceSq...)

	b := analyse(book(title, p2, p3, p4), Hints{}, Options{})
	if b.Report.TextStart != 2 {
		t.Fatalf("TextStart = %d, want 2", b.Report.TextStart)
	}
	for _, e := range b.Report.Excluded {
		if e.Page == 2 {
			t.Fatalf("opening poem on page 2 was excluded as %s", e.Reason)
		}
	}
}

// A short foreword mentioning "ISBN" inside a full-measure prose paragraph is
// not excluded as a copyright page.
func TestForewordMentioningISBNIsNotCopyrightPage(t *testing.T) {
	title := newPage(1).at(200)
	title.heading(24, "Palatino-Bold", "LIBRI", true)
	title.heading(14, "Palatino", "Autori", true)

	foreword := newPage(2).at(140)
	foreword.heading(16, "Garamond-Bold", "Parathënie", true)
	foreword.para(
		"Ky botim u përgatit me kujdes pas marrjes së kodit ISBN nga biblioteka",
		"kombëtare dhe sjell tekstin e plotë për lexuesit e sotëm.")

	b := analyse(book(title, foreword, filler(newPage(3), 8), filler(newPage(4), 8)), Hints{Title: "Libri", Authors: []string{"Autori"}}, Options{})
	for _, e := range b.Report.Excluded {
		if e.Page == 2 {
			t.Fatalf("foreword on page 2 was excluded as %s", e.Reason)
		}
	}
}

func TestSoftHyphensStrippedAndMendedAcrossFigure(t *testing.T) {
	p1 := filler(newPage(1), 8)
	p2 := newPage(2).at(60)
	l1 := textLine(left, p2.y, 10, "Garamond", "Grekët dhanë shenjën e betejës dhe nisën të zbri\u00adtur e thërra\u00ad")
	stretch(l1, right)
	p2.line(l1)
	imgTop := p2.y + 4
	p2.y += 96
	p2.line(textLine(left, p2.y, 10, "Garamond", "sin me zë të lartë kundër armiqve të tyre."))

	doc := book(p1, p2, filler(newPage(3), 8))
	doc.Pages[1].Images = append(doc.Pages[1].Images, &pdfImage{X0: 80, Y0: imgTop, X1: 280, Y1: imgTop + 80, MediaType: "image/jpeg", Data: []byte{1, 2, 3}})
	b := analyse(doc, Hints{}, Options{})
	var p2Blocks []Block
	for _, bl := range b.Blocks {
		if bl.Page == 2 {
			if strings.ContainsRune(bl.Text(), '\u00ad') {
				t.Fatalf("stray soft hyphen in block: %q", bl.Text())
			}
			p2Blocks = append(p2Blocks, bl)
		}
	}
	if len(p2Blocks) != 3 || p2Blocks[1].Kind != KindFigure {
		t.Fatalf("got %d blocks on p2: %+v", len(p2Blocks), p2Blocks)
	}
	if !strings.HasSuffix(p2Blocks[0].Text(), "zbritur e thërrasin") {
		t.Errorf("before figure = %q", p2Blocks[0].Text())
	}
	if !p2Blocks[2].Continued || !strings.HasPrefix(p2Blocks[2].Text(), "me zë të lartë") {
		t.Errorf("after figure = %q (continued=%v)", p2Blocks[2].Text(), p2Blocks[2].Continued)
	}
}

func TestFootnoteUnderSmallerExtractIsSplit(t *testing.T) {
	p1 := filler(newPage(1), 10)
	p2 := newPage(2).at(60)
	// Quoted letter set in 9pt (smaller than 10pt body) with an 8pt footnote below it.
	for i := 0; i < 4; i++ {
		l := textLine(left+10, p2.y, 9, "Garamond", "Kjo letër e gjatë flet për udhëtimin tonë në liqenin e")
		if i == 3 {
			l.Spans = append(l.Spans, &pdfSpan{Text: "1", Font: "Garamond", Size: 6, Super: true, X0: l.X1, X1: l.X1 + 4, Top: l.Top, Bottom: l.Bottom, Baseline: l.Baseline - 3})
			finishLine(l, l.Baseline)
		}
		p2.line(l)
	}
	p2.y += pitch * 3
	p2.line(textLine(left, p2.y, 8, "Garamond", "1) Liqeni i Pëllumbit Vajtues."))

	b := analyse(book(p1, p2, filler(newPage(3), 10)), Hints{}, Options{})
	if len(b.Notes) != 1 || !strings.Contains(runsText(b.Notes[0].Paras[0]), "Liqeni i Pëllumbit") {
		t.Fatalf("notes = %+v", b.Notes)
	}
}

func TestWideFlatPublisherLogoExcluded(t *testing.T) {
	p1 := newPage(1)
	doc := book(p1, filler(newPage(2), 10), filler(newPage(3), 10))
	// Wide, flat publisher logo: 35% of page width, 9% of page height (~3% area).
	doc.Pages[0].Images = append(doc.Pages[0].Images, &pdfImage{X0: 130, Y0: 270, X1: 270, Y1: 324, MediaType: "image/png", Data: []byte{1, 2, 3}})
	b := analyse(doc, Hints{}, Options{})
	if len(b.Report.Excluded) == 0 || b.Report.Excluded[0].Page != 1 {
		t.Fatalf("logo page not excluded: %+v", b.Report.Excluded)
	}
}

func TestInlineSymbolFootnoteWiredAcrossLongParagraph(t *testing.T) {
	p1 := filler(newPage(1), 12)

	p2 := newPage(2).at(60)
	p2.run(true,
		"Ky paragraf shumë i gjatë fillon në faqen e dytë dhe vazhdon",
		"pa u ndërprerë nëpër qytete të ndryshme evropiane me trena",
		"të vjetër që kalojnë pranë stacioneve të mëdha të hekurudhës",
		"dhe mbërrijnë vonë në mbrëmje te stacionet e trenit")

	p3 := newPage(3).at(60)
	p3.run(false,
		"që shtrihen në periferi të qytetit të vjetër të Antverpenit.*",
		"Pastaj udhëtimi vijoi drejt jugut në heshtje të plotë",
		"përgjatë rrugëve të lagura nga shiu i vjeshtës së vonë",
		"ku dritat e rrugës reflektoheshin mbi kalldrëmin e zi")

	p4 := newPage(4).at(60)
	p4.line(textLine(left, p4.y, 10, "Garamond", "dhe kështu mbërritëm në mbrëmje në hotelin pranë lumit."))
	p4.y += pitch * 3
	p4.line(textLine(left, p4.y, 8, "Garamond", "* Duke lexuar këto shënime shumë vite më vonë."))

	b := analyse(book(p1, p2, p3, p4, filler(newPage(5), 10)), Hints{}, Options{})
	if len(b.Notes) != 1 || len(b.Report.UnreferencedNotes) != 0 {
		t.Fatalf("notes=%d unref=%v", len(b.Notes), b.Report.UnreferencedNotes)
	}
	linked := false
	for _, bl := range b.Blocks {
		if bl.Page != 2 {
			continue
		}
		for _, r := range bl.Runs {
			if r.Note == 1 {
				linked = true
			}
		}
	}
	if !linked {
		t.Fatalf("inline symbol note not wired into multi-page paragraph starting on p2")
	}
}

func TestRightSetDedicationAfterCopyrightPreserved(t *testing.T) {
	title := newPage(1).at(160)
	title.heading(22, "Garamond-Bold", "PUTRA E MAJMUNIT", true)
	title.heading(12, "Garamond", "Botime Dudaj", true)

	copy := newPage(2).at(200)
	for _, s := range []string{
		"Copyright © 2020 Botime Dudaj",
		"Të gjitha të drejtat e rezervuara.",
		"ISBN 978-9928-176-26-4",
		"Tiranë, 2020",
	} {
		copy.line(textLine(left, copy.y, 8.5, "Helvetica", s))
	}

	ded := newPage(3).at(160)
	l1 := textLine(right-160, ded.y, 13, "MyriadPro", "Kujtimit të babait tonë,")
	l1.X1 = right
	ded.line(l1)
	l2 := textLine(right-95, ded.y, 13, "MyriadPro", "Mahmud Bobrati")
	l2.X1 = right
	ded.line(l2)

	ch := newPage(4).at(60).heading(16, "Garamond-Bold", "Tregimi i parë", true).prose(12)
	b := analyse(book(title, copy, ded, ch, filler(newPage(5), 10)), Hints{Title: "Putra e majmunit", Publisher: "Botime Dudaj"}, Options{})
	found := false
	for _, bl := range b.Blocks {
		if bl.Role == RoleDedication && strings.Contains(bl.Text(), "Mahmud Bobrati") {
			found = true
		}
	}
	if !found {
		t.Fatalf("dedication after copyright not preserved: blocks=%+v excluded=%+v", b.Blocks[:min(4, len(b.Blocks))], b.Report.Excluded)
	}
}

func TestHeadingAtTextTopNotEatenAsRunningHead(t *testing.T) {
	// Running heads sit at y=36 in 9pt Garamond across body pages. A lone
	// section title at the top of the text block (y=72) in the same 9pt style
	// sits far below the running-head band and must not be stripped as furniture.
	var pages []*page
	for n := 1; n <= 6; n++ {
		p := newPage(n)
		p.line(textLine(left, 36, 9, "Garamond", "Kulla e Sahatit"))
		p.at(72)
		filler(p, 8)
		pages = append(pages, p)
	}
	last := newPage(7).at(72)
	last.line(textLine(160, 72, 9, "Garamond", "ALBUME PIKTURASH"))
	last.at(102)
	filler(last, 4)
	pages = append(pages, last)

	b := analyse(book(pages...), Hints{}, Options{})
	for _, h := range b.Report.RunningHeads {
		if h == "ALBUME PIKTURASH" {
			t.Fatalf("heading at text top was stripped as running head: %v", b.Report.RunningHeads)
		}
	}
	if !strings.Contains(blockTexts(b), "ALBUME PIKTURASH") {
		t.Fatalf("ALBUME PIKTURASH missing from blocks")
	}
}

func TestStackedChapterHeadingsDemoteSmallerSubheading(t *testing.T) {
	ch1 := newPage(1).at(72).heading(18, "Garamond-Bold", "Kulla e Sahatit", true).prose(12)
	p2 := filler(newPage(2), 10)
	p3 := newPage(3).at(72)
	p3.heading(14, "Garamond", "BOTIME ÇABEJ", true)
	p3.y += pitch
	p3.heading(11, "Garamond", "VERBA MUNDI", true)
	p3.y += pitch
	p3.prose(8)
	p4 := newPage(4).at(72).heading(11, "Garamond", "EXCIPERE", true).prose(8)

	b := analyse(book(ch1, p2, p3, p4), Hints{}, Options{})
	var cabeLvl, verbaLvl int
	for _, bl := range b.Blocks {
		if bl.Kind == KindHeading && bl.Text() == "BOTIME ÇABEJ" {
			cabeLvl = bl.Level
		}
		if bl.Kind == KindHeading && bl.Text() == "VERBA MUNDI" {
			verbaLvl = bl.Level
		}
	}
	if cabeLvl != 1 || verbaLvl != 2 {
		t.Fatalf("BOTIME ÇABEJ level=%d, VERBA MUNDI level=%d; want 1 and 2", cabeLvl, verbaLvl)
	}
}

func TestLeadingNumberContentsPageExcluded(t *testing.T) {
	ch1 := newPage(1).at(72).heading(18, "Garamond-Bold", "Parathënie", true).prose(12)
	ch2 := newPage(2).at(72).heading(18, "Garamond-Bold", "Kulari", true).prose(12)
	ch3 := newPage(3).at(72).heading(18, "Garamond-Bold", "Fillimi", true).prose(12)
	toc := newPage(4).at(72)
	toc.line(textLine(left+30, toc.y, 12, "Garamond-Bold", "TITULLOR"))
	toc.y += pitch * 2
	for _, e := range []struct{ num, title string }{
		{"5", "Parathënie"},
		{"13", "Kulari me aromë parfumi"},
		{"14", "Fillimi i fundit"},
		{"16", "Sirena"},
		{"19", "Liria"},
	} {
		n := textLine(left, toc.y, 10, "Garamond", e.num)
		tt := textLine(left+30, toc.y, 10, "Garamond", e.title)
		toc.lines = append(toc.lines, n, tt)
		toc.y += pitch
	}
	b := analyse(book(ch1, ch2, ch3, toc), Hints{}, Options{})
	excluded := false
	for _, e := range b.Report.Excluded {
		if e.Page == 4 && e.Reason == ExcludedContents {
			excluded = true
		}
	}
	if !excluded {
		t.Fatalf("leading-number contents page not excluded: %+v", b.Report.Excluded)
	}
}

func TestTighterPrefaceDoesNotBreakVersePitchAndScaledAllCapsTitles(t *testing.T) {
	// Preface prose at 13pt leading; poems at 15pt leading, set in at the
	// preface's paragraph indent, with one long ALL-CAPS poem title scaled
	// down 1pt (12pt bold) to fit on one line.
	p1 := newPage(1).at(72)
	p1.lines = append(p1.lines, textLine(left+9, p1.y, 13, "Aparajita-Bold", "PARATHËNIE"))
	p1.y += 28
	for i, s := range []string{
		"Vëllimi me poezi të zgjedhura plotëson profilin poetik të një poeteje të zëshme",
		"të dhjetëvjeçarëve të fundit në poezinë moderne shqipe me një ligjërim të qartë",
		"që përmban një rrëfim lirik pa u kujdesur për rimat e masat formale të vargut",
		"duke ravijëzuar tiparet e një poezie avangardiste dhe plotësisht autentike.",
		"Secila poezi është një rrëfenjë e shkurtër ku gjithçka merr frymë nga përjetimi",
		"intensiv i një përvoje pothuajse sfilitëse, e zhveshur nga shtresat kulturore",
		"dhe nga elementet e qytetërimeve, sepse ajo kthehet te ndjenjat parake njerëzore",
		"që e sjellin më afër zanafillës së ndjenjave më të thella të qenies.",
	} {
		x := left
		if i == 0 || i == 4 {
			x = left + 9
		}
		l := textLine(x, p1.y, 13, "Aparajita", s)
		if i != 3 && i != 7 {
			stretch(l, right)
		}
		p1.lines = append(p1.lines, l)
		p1.y += 13
	}
	poemPage := func(num int, title string, titleSize float64, lines ...string) *page {
		p := newPage(num).at(90)
		p.lines = append(p.lines, textLine(left+9, p.y, titleSize, "Aparajita-Bold", title))
		p.y += 30
		for _, s := range lines {
			p.lines = append(p.lines, textLine(left+9, p.y, 13, "Aparajita", s))
			p.y += 15
		}
		return p
	}
	p2 := poemPage(2, "KULARI ME AROMË PARFUMI", 13, "Prapa qafës tënde të fortë", "Si qafa e demit", "Kam lidhur duart e mia", "Rri tunduar në kularin")
	p3 := poemPage(3, "FILLIMI I FUNDIT", 13, "Ky do të jetë fillimi", "Vëllai im", "E nëse do të durojmë", "Një jetë tjetër na pret")
	p4 := poemPage(4, "ËNDRRA PËR GJËRAT QË KAM BRAKTISUR", 12, "Asnjëherë nuk më janë ndarë", "Eci rrugës dhe mbeten", "të mëdhenj të vjetër", "Janë pendë të bardha")
	p5 := poemPage(5, "SIRENA", 13, "Unë kam lindur sirenë", "Shumë kohë më parë", "E dashuruar me Princin", "Që ditën kur hapa sytë")

	b := analyse(book(p1, p2, p3, p4, p5), Hints{}, Options{})
	poems := 0
	for _, bl := range b.Blocks {
		if bl.Kind == KindHeading && bl.Level == 1 && bl.Poem {
			poems++
		}
	}
	if poems != 4 {
		t.Fatalf("got %d poems (want 4): %s", poems, kinds(b))
	}
}
