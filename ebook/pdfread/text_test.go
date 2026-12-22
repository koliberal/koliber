package pdfread

import (
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
)

// stextPage builds a one-page structured text document from glyph rows.
// Each row is a baseline, a size, a face and a list of glyphs with their left
// and right edges.
type glyph struct {
	c      string
	x0, x1 float64
}

type row struct {
	font     string
	size     float64
	baseline float64
	glyphs   []glyph
}

func stextXML(rows ...row) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><document><page id="page1" width="400" height="600"><block>`)
	for _, r := range rows {
		b.WriteString(`<line><font name="` + r.font + `" size="` + ftoa(r.size) + `">`)
		top := r.baseline - r.size*0.75
		for _, g := range r.glyphs {
			b.WriteString(`<char quad="` + ftoa(g.x0) + " " + ftoa(top) + " " + ftoa(g.x1) + " " + ftoa(top) + " " +
				ftoa(g.x0) + " " + ftoa(r.baseline) + " " + ftoa(g.x1) + " " + ftoa(r.baseline) +
				`" x="` + ftoa(g.x0) + `" y="` + ftoa(r.baseline) + `" c="` + g.c + `"/>`)
		}
		b.WriteString(`</font></line>`)
	}
	b.WriteString(`</block></page></document>`)
	return b.String()
}

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// glyphsOf lays text out at a fixed advance, which is all these tests need.
func glyphsOf(s string, x, advance float64) []glyph {
	var out []glyph
	for _, r := range s {
		out = append(out, glyph{c: xmlEscape(string(r)), x0: x, x1: x + advance})
		x += advance
	}
	return out
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", `"`, "&quot;").Replace(s)
}

func TestPhantomSpaceAfterLigatureIsDropped(t *testing.T) {
	// "rafi nuara" exactly as InDesign writes it: the fi ligature maps to two
	// letters, and a space glyph is placed back inside the ligature's box.
	glyphs := glyphsOf("ra", 10, 5)
	glyphs = append(glyphs,
		glyph{c: "f", x0: 20, x1: 27.5},
		glyph{c: "i", x0: 27.5, x1: 27.5},
		glyph{c: " ", x0: 23.7, x1: 26.8},
	)
	glyphs = append(glyphs, glyphsOf("nuara", 27.5, 5)...)
	doc, err := parseStext(strings.NewReader(stextXML(row{font: "Palatino-Roman", size: 12, baseline: 100, glyphs: glyphs})))
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Pages[0].Lines[0].Text(); got != "rafinuara" {
		t.Fatalf("got %q, want %q", got, "rafinuara")
	}
}

func TestRealSpaceIsKept(t *testing.T) {
	glyphs := glyphsOf("një", 10, 5)
	glyphs = append(glyphs, glyph{c: " ", x0: 25, x1: 28})
	glyphs = append(glyphs, glyphsOf("nga", 29, 5)...)
	doc, err := parseStext(strings.NewReader(stextXML(row{font: "Palatino-Roman", size: 12, baseline: 100, glyphs: glyphs})))
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Pages[0].Lines[0].Text(); got != "një nga" {
		t.Fatalf("got %q", got)
	}
}

// MuPDF 1.23 reports a still space twice at the same point, where 1.28
// reports it once; either way it is one space, and still.
func TestStillSpaceReportedTwiceIsOne(t *testing.T) {
	for _, n := range []int{1, 2} {
		glyphs := glyphsOf("dri", 49, 5)
		for i := 0; i < n; i++ {
			glyphs = append(glyphs, glyph{c: " ", x0: 64, x1: 66.75})
		}
		glyphs = append(glyphs, glyphsOf("taret", 64, 5)...)
		doc, err := parseStext(strings.NewReader(stextXML(row{font: "Palatino-Roman", size: 12, baseline: 100, glyphs: glyphs})))
		if err != nil {
			t.Fatal(err)
		}
		span := doc.Pages[0].Lines[0].Spans[0]
		if span.Text != "dri taret" || len(span.Still) != 1 || span.Still[0] != 3 {
			t.Fatalf("%d spaces: text %q, still %v", n, span.Text, span.Still)
		}
	}
}

// MuPDF 1.23 reads a line-end hyphen as a space and a hyphen set at the same
// point; the space moves the pen nothing and the word is broken, not spaced.
func TestSpaceUnderALineEndHyphenIsDropped(t *testing.T) {
	glyphs := glyphsOf("mbër", 10, 5)
	glyphs = append(glyphs, glyph{c: " ", x0: 30, x1: 32.8}, glyph{c: "-", x0: 30, x1: 33.4})
	doc, err := parseStext(strings.NewReader(stextXML(row{font: "Palatino-Roman", size: 12, baseline: 100, glyphs: glyphs})))
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Pages[0].Lines[0].Text(); got != "mbër-" {
		t.Fatalf("got %q, want %q", got, "mbër-")
	}
}

func TestSuperscriptAttachesToItsLine(t *testing.T) {
	body := row{font: "Garamond", size: 12, baseline: 100, glyphs: glyphsOf("fjala", 10, 5)}
	note := row{font: "Garamond", size: 7, baseline: 95, glyphs: glyphsOf("3", 35.2, 3)}
	doc, err := parseStext(strings.NewReader(stextXML(body, note)))
	if err != nil {
		t.Fatal(err)
	}
	lines := doc.Pages[0].Lines
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want the superscript inside its line", len(lines))
	}
	spans := lines[0].Spans
	if len(spans) != 2 || !spans[1].Super || spans[1].Text != "3" {
		t.Fatalf("spans = %+v", spans)
	}
}

func TestFaceNames(t *testing.T) {
	cases := []struct {
		name         string
		bold, italic bool
	}{
		{"PalatinoLinotype-Roman", false, false},
		{"PalatinoLinotype-BoldIta", true, true},
		{"TimesNewRomanPS-ItalicMT", false, true},
		{"Garamond-Bold", true, false},
		{"BookAntiqua", false, false},
		{"MinionPro-SemiboldIt", true, true},
		{"Aparajita", false, false},
		{"Aparajita-Italic", false, true},
		{"Aparajita-Bold", true, false},
		{"PalatinoLinotypeBoldIta", true, true},
	}
	for _, c := range cases {
		if isBoldFace(c.name) != c.bold || isItalicFace(c.name) != c.italic {
			t.Errorf("%s: bold=%v italic=%v", c.name, isBoldFace(c.name), isItalicFace(c.name))
		}
	}
	if stripSubsetTag("FEBBOL+PalatinoLinotype-Roman") != "PalatinoLinotype-Roman" {
		t.Error("subset tag kept")
	}
}

func TestControlCharacterIsUnmapped(t *testing.T) {
	// MuPDF writes a glyph mapped to a control character as a reference
	// XML forbids. Read a byte at a time, the reference is cut by every read.
	glyphs := glyphsOf("një", 10, 5)
	glyphs = append(glyphs, glyph{c: "&#x8;", x0: 25, x1: 27})
	glyphs = append(glyphs, glyphsOf("ri", 27, 5)...)
	doc, err := parseStext(iotest.OneByteReader(strings.NewReader(stextXML(row{font: "Garamond", size: 12, baseline: 100, glyphs: glyphs}))))
	if err != nil {
		t.Fatal(err)
	}
	if doc.Unmapped != 1 {
		t.Errorf("unmapped %d, want 1", doc.Unmapped)
	}
	if got := doc.Pages[0].Lines[0].Text(); got != "njëri" {
		t.Errorf("got %q", got)
	}
}

func TestSpaceThatMovesNothingIsMarked(t *testing.T) {
	// "mby tëse": the space glyph is placed, and the next letter is set
	// where it stands. The space after "nga" moves the pen as a space does.
	glyphs := glyphsOf("mby", 10, 5)
	glyphs = append(glyphs, glyph{c: " ", x0: 25, x1: 28})
	glyphs = append(glyphs, glyphsOf("tëse", 25, 5)...)
	glyphs = append(glyphs, glyph{c: " ", x0: 45, x1: 48})
	glyphs = append(glyphs, glyphsOf("nga", 48, 5)...)
	doc, err := parseStext(strings.NewReader(stextXML(row{font: "Garamond", size: 12, baseline: 100, glyphs: glyphs})))
	if err != nil {
		t.Fatal(err)
	}
	l := doc.Pages[0].Lines[0]
	if got := l.markedText(); got != "mby\x00tëse nga" {
		t.Errorf("got %q", got)
	}
}

func TestDropCapStartsItsLine(t *testing.T) {
	// A two-line drop cap sits on the second line's baseline, and the
	// lines beside it are set in by its width.
	first := row{font: "BookAntiqua", size: 11, baseline: 100, glyphs: glyphsOf("homa është e vogël.", 90, 5.5)}
	letter := row{font: "BookAntiqua", size: 34, baseline: 115, glyphs: []glyph{{c: "D", x0: 64, x1: 88}}}
	second := row{font: "BookAntiqua", size: 11, baseline: 115, glyphs: glyphsOf("Atmosfera mbytëse, me gjithë", 90, 5.5)}
	third := row{font: "BookAntiqua", size: 11, baseline: 130, glyphs: glyphsOf("muret e çelëta ngjyrë gurkali", 50, 5.5)}
	doc, err := parseStext(strings.NewReader(stextXML(first, letter, second, third)))
	if err != nil {
		t.Fatal(err)
	}
	lines := doc.Pages[0].Lines
	if len(lines) != 3 {
		t.Fatalf("got %d lines", len(lines))
	}
	if got := lines[0].Text(); got != "Dhoma është e vogël." {
		t.Errorf("first line %q", got)
	}
	if got := lines[1].Text(); got != "Atmosfera mbytëse, me gjithë" || lines[1].X0 != 50 {
		t.Errorf("second line %q from %.1f, want it at the paragraph's left edge", got, lines[1].X0)
	}
}

func TestQuotedDropCapStartsItsLine(t *testing.T) {
	first := row{font: "BookAntiqua", size: 11, baseline: 100, glyphs: glyphsOf("aolo doli në ballkon.", 96, 5.5)}
	letter := row{font: "BookAntiqua", size: 34, baseline: 115, glyphs: []glyph{{c: "“", x0: 60, x1: 72}, {c: "P", x0: 72, x1: 94}}}
	second := row{font: "BookAntiqua", size: 11, baseline: 115, glyphs: glyphsOf("Me kafazin në dorë.", 96, 5.5)}
	third := row{font: "BookAntiqua", size: 11, baseline: 130, glyphs: glyphsOf("Pastaj u ul në karrige.", 50, 5.5)}
	doc, err := parseStext(strings.NewReader(stextXML(first, letter, second, third)))
	if err != nil {
		t.Fatal(err)
	}
	lines := doc.Pages[0].Lines
	if len(lines) != 3 {
		t.Fatalf("got %d lines", len(lines))
	}
	if got := lines[0].Text(); got != "“Paolo doli në ballkon." {
		t.Errorf("first line %q, want %q", got, "“Paolo doli në ballkon.")
	}
}

func TestWideIntraLineGapSplitsSpanAndRecordsGap(t *testing.T) {
	g := append(glyphsOf("Emri", 50, 5), glyphsOf("Mbiemri", 180, 5)...)
	doc, err := parseStext(strings.NewReader(stextXML(row{font: "Garamond", size: 10, baseline: 100, glyphs: g})))
	if err != nil {
		t.Fatal(err)
	}
	l := doc.Pages[0].Lines[0]
	if len(l.Gaps) != 1 || l.Gaps[0].X0 != 70 || l.Gaps[0].X1 != 180 {
		t.Fatalf("gaps = %+v, want one gap 70..180", l.Gaps)
	}
	if len(l.Spans) != 2 {
		t.Fatalf("spans = %d, want 2", len(l.Spans))
	}
	if got := l.Text(); got != "Emri Mbiemri" {
		t.Fatalf("text = %q, want %q", got, "Emri Mbiemri")
	}
}

func TestTextPrintedTwiceIsReadOnce(t *testing.T) {
	// A line in two layers, and a heading struck again a third of a point to
	// the side for a bold face. "ll" at a quarter em apart stays two letters.
	line := row{font: "Meridien", size: 10, baseline: 100, glyphs: glyphsOf("Pallati ra", 10, 2.5)}
	heading := row{font: "Meridien", size: 14, baseline: 60, glyphs: glyphsOf("Parathënie", 10, 7)}
	struck := heading
	struck.glyphs = glyphsOf("Parathënie", 10.3, 7)
	doc, err := parseStext(strings.NewReader(stextXML(heading, struck, line, line)))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range doc.Pages[0].Lines {
		got = append(got, l.Text())
	}
	if strings.Join(got, "|") != "Parathënie|Pallati ra" {
		t.Errorf("got %q", got)
	}
}

func TestLigatureTwinIsNotPrintedTwice(t *testing.T) {
	// A word processor's "fl" ligature puts its "l" where the next "l"
	// begins, and a phantom space inside the ligature; a note's number
	// printed twice is two glyphs again.
	word := row{font: "Times", size: 12, baseline: 100, glyphs: []glyph{
		{"f", 212.9, 219.25}, {"l", 219.254, 222.5}, {" ", 216.08, 219.2},
		{"l", 219.249, 221.9}, {"u", 221.93, 227.6}, {"s", 227.66, 231.9},
		{"k", 231.93, 237.4}, {"a", 237.42, 242.1},
	}}
	note := row{font: "Times", size: 12, baseline: 140, glyphs: glyphsOf("32", 100, 6)}
	doc, err := parseStext(strings.NewReader(stextXML(word, note, note)))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range doc.Pages[0].Lines {
		got = append(got, l.Text())
	}
	if strings.Join(got, "|") != "flluska|32" {
		t.Errorf("got %q", got)
	}
}

// A title run up the side of its page: every glyph stands at one x, and the
// spaces, which move the pen up the page, must still part the words.
func TestLineRunUpThePageReadsAcross(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><document><page id="page1" width="400" height="600"><block>`)
	b.WriteString(`<line bbox="270 200 300 260" wmode="0" dir="0 -1"><font name="Garamond-Bold" size="30">`)
	y := 260.0
	for _, r := range "Dy fjalë" {
		adv := 8.0
		if r == ' ' {
			adv = 9
		}
		left, right := 270.0, 290.0
		if r == ' ' {
			left = right
		}
		b.WriteString(`<char quad="` + ftoa(left) + " " + ftoa(y) + " " + ftoa(left) + " " + ftoa(y-adv) + " " +
			ftoa(right) + " " + ftoa(y) + " " + ftoa(right) + " " + ftoa(y-adv) +
			`" x="290" y="` + ftoa(y) + `" c="` + string(r) + `"/>`)
		y -= adv
	}
	b.WriteString(`</font></line></block></page></document>`)
	doc, err := parseStext(strings.NewReader(b.String()))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(doc.Pages[0].Lines); n != 1 {
		t.Fatalf("%d lines, want 1", n)
	}
	l := doc.Pages[0].Lines[0]
	if got := l.Text(); got != "Dy fjalë" {
		t.Fatalf("got %q", got)
	}
	for _, s := range l.Spans {
		if len(s.Still) > 0 {
			t.Fatalf("space read as still: %v", s.Still)
		}
	}
	if l.X0 != 270 || l.Baseline != 220 {
		t.Fatalf("line at x %v baseline %v, want 270 and 220", l.X0, l.Baseline)
	}
}

func TestSmallCapsFaceNames(t *testing.T) {
	for font, want := range map[string]bool{
		"JansonSSi-SC700":        true,
		"MinionPro-RegularSC":    true,
		"MinionPro-BoldSC":       true,
		"AGaramond-SmallCaps":    true,
		"Garamond-Script":        false,
		"Garamond-Disc":          false,
		"TimesNewRomanPS-BoldMT": false,
		"ABCSC":                  false,
	} {
		if got := isSmallCapsFace(font); got != want {
			t.Errorf("%s: %v, want %v", font, got, want)
		}
	}
}

func TestOpeningQuoteDropCapStartsItsLine(t *testing.T) {
	quote := row{font: "Garamond", size: 34, baseline: 115, glyphs: []glyph{{c: "“", x0: 55, x1: 68}}}
	first := row{font: "Garamond", size: 12, baseline: 100, glyphs: glyphsOf("Xhorxhjani” krenohej me të.", 69, 5.5)}
	second := row{font: "Garamond", size: 12, baseline: 115, glyphs: glyphsOf("Frenku shkoi herët atje.", 69, 5.5)}
	third := row{font: "Garamond", size: 12, baseline: 130, glyphs: glyphsOf("Zuri një vend pranë derës.", 56, 5.5)}
	doc, err := parseStext(strings.NewReader(stextXML(first, quote, second, third)))
	if err != nil {
		t.Fatal(err)
	}
	lines := doc.Pages[0].Lines
	if len(lines) != 3 {
		t.Fatalf("got %d lines", len(lines))
	}
	if got := lines[0].Text(); got != "“Xhorxhjani” krenohej me të." {
		t.Errorf("first line %q", got)
	}
	if got := lines[1].Text(); got != "Frenku shkoi herët atje." || lines[1].X0 > 56.1 {
		t.Errorf("second line %q from %.1f", got, lines[1].X0)
	}
}

func TestSpacedDropCapKeepsSpaceAndUsesInkWidth(t *testing.T) {
	letter := row{font: "Garamond", size: 35, baseline: 115, glyphs: []glyph{{c: "I", x0: 60, x1: 70}, {c: " ", x0: 70, x1: 80}}}
	first := row{font: "Garamond", size: 12, baseline: 100, glyphs: glyphsOf("lënë vetëm në dhomë,", 71, 5.5)}
	second := row{font: "Garamond", size: 12, baseline: 115, glyphs: glyphsOf("ai kishte qartësuar idetë.", 71, 5.5)}
	third := row{font: "Garamond", size: 12, baseline: 130, glyphs: glyphsOf("Pastaj doli në korridor.", 42, 5.5)}
	doc, err := parseStext(strings.NewReader(stextXML(first, letter, second, third)))
	if err != nil {
		t.Fatal(err)
	}
	lines := doc.Pages[0].Lines
	if len(lines) != 3 {
		t.Fatalf("got %d lines", len(lines))
	}
	if got := lines[0].Text(); got != "I lënë vetëm në dhomë," {
		t.Errorf("first line %q, want %q", got, "I lënë vetëm në dhomë,")
	}
}

func TestTabbedDialogueDashAndTwoSuperscriptsOnOneLine(t *testing.T) {
	dash := row{font: "Times", size: 10.5, baseline: 100, glyphs: []glyph{{c: "-", x0: 74, x1: 80}}}
	speech := row{font: "Garamond", size: 12.8, baseline: 100, glyphs: glyphsOf("Në atë kohë të luftës,", 93, 5.5)}
	next := row{font: "Garamond", size: 12.8, baseline: 115, glyphs: glyphsOf("krejt e zakonshme në qytet.", 56, 5.5)}
	sup1 := row{font: "Garamond", size: 7, baseline: 108, glyphs: glyphsOf("21", 110, 4)}
	sup2 := row{font: "Garamond", size: 7, baseline: 108, glyphs: glyphsOf("22", 180, 4)}
	doc, err := parseStext(strings.NewReader(stextXML(dash, speech, next, sup1, sup2)))
	if err != nil {
		t.Fatal(err)
	}
	lines := doc.Pages[0].Lines
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2", len(lines))
	}
	if got := lines[0].Text(); got != "- Në atë kohë të luftës," {
		t.Errorf("line 0 = %q", got)
	}
	if len(lines[0].Gaps) != 0 {
		t.Errorf("dialogue dash recorded table gap: %+v", lines[0].Gaps)
	}
	supers := 0
	for _, s := range lines[1].Spans {
		if s.Super {
			supers++
		}
	}
	if supers != 2 {
		t.Errorf("got %d superscripts on line 1, want 2: %q", supers, lines[1].Text())
	}
}

func stextMultiPageXML(pages []struct {
	w, h   float64
	rows   []row
	images [][4]float64
}) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0"?><document>`)
	for i, p := range pages {
		b.WriteString(`<page id="page` + strconv.Itoa(i+1) + `" width="` + ftoa(p.w) + `" height="` + ftoa(p.h) + `">`)
		if len(p.rows) > 0 {
			b.WriteString(`<block>`)
			for _, r := range p.rows {
				b.WriteString(`<line><font name="` + r.font + `" size="` + ftoa(r.size) + `">`)
				top := r.baseline - r.size*0.75
				for _, g := range r.glyphs {
					b.WriteString(`<char quad="` + ftoa(g.x0) + " " + ftoa(top) + " " + ftoa(g.x1) + " " + ftoa(top) + " " +
						ftoa(g.x0) + " " + ftoa(r.baseline) + " " + ftoa(g.x1) + " " + ftoa(r.baseline) +
						`" x="` + ftoa(g.x0) + `" y="` + ftoa(r.baseline) + `" c="` + g.c + `"/>`)
				}
				b.WriteString(`</font></line>`)
			}
			b.WriteString(`</block>`)
		}
		for _, bb := range p.images {
			b.WriteString(`<image bbox="` + ftoa(bb[0]) + " " + ftoa(bb[1]) + " " + ftoa(bb[2]) + " " + ftoa(bb[3]) + `"/>`)
		}
		b.WriteString(`</page>`)
	}
	b.WriteString(`</document>`)
	return b.String()
}

func TestTwoUpSpreadsAreSplit(t *testing.T) {
	type pg = struct {
		w, h   float64
		rows   []row
		images [][4]float64
	}
	// Three landscape sheets (800×600 = two 400×600 portrait pages side by side):
	// Sheet 1: blank verso + right title/image (leading blank verso dropped).
	// Sheet 2: two full pages with mirrored margins around x=400.
	// Sheet 3: left closing page + blank recto (trailing blank recto dropped).
	xmlStr := stextMultiPageXML([]pg{
		{
			w: 800, h: 600,
			rows: []row{
				{font: "Garamond", size: 12, baseline: 120, glyphs: glyphsOf("Kulla e Sahatit", 460, 5.5)},
			},
			images: [][4]float64{{520, 300, 620, 360}},
		},
		{
			w: 800, h: 600,
			rows: []row{
				{font: "Garamond", size: 11, baseline: 80, glyphs: glyphsOf("Rreshti i parë majtas.", 58, 5.5)},
				{font: "Garamond", size: 11, baseline: 96, glyphs: glyphsOf("Rreshti i dytë majtas.", 58, 5.5)},
				{font: "Garamond", size: 11, baseline: 80, glyphs: glyphsOf("Rreshti i parë djathtas.", 458, 5.5)},
				{font: "Garamond", size: 11, baseline: 96, glyphs: glyphsOf("Rreshti i dytë djathtas.", 458, 5.5)},
			},
		},
		{
			w: 800, h: 600,
			rows: []row{
				{font: "Garamond", size: 11, baseline: 80, glyphs: glyphsOf("Faqja e tretë majtas.", 58, 5.5)},
				{font: "Garamond", size: 11, baseline: 96, glyphs: glyphsOf("Vazhdon teksti majtas.", 58, 5.5)},
				{font: "Garamond", size: 11, baseline: 80, glyphs: glyphsOf("Faqja e katërt djathtas.", 458, 5.5)},
				{font: "Garamond", size: 11, baseline: 96, glyphs: glyphsOf("Vazhdon teksti djathtas.", 458, 5.5)},
			},
		},
		{
			w: 800, h: 600,
			rows: []row{
				{font: "Garamond", size: 11, baseline: 80, glyphs: glyphsOf("Fundi i librit.", 58, 5.5)},
			},
		},
	})
	doc, err := parseStext(strings.NewReader(xmlStr))
	if err != nil {
		t.Fatal(err)
	}
	// 4 sheets -> 8 halves minus leading blank verso (sheet 1 left) and trailing blank recto (sheet 4 right) = 6 pages.
	if len(doc.Pages) != 6 {
		t.Fatalf("got %d pages, want 6", len(doc.Pages))
	}
	for i, p := range doc.Pages {
		if p.Number != i+1 || p.Width != 400 || p.Height != 600 {
			t.Errorf("page %d: number=%d size=%.0f×%.0f, want %d 400×600", i, p.Number, p.Width, p.Height, i+1)
		}
	}
	// Sheet 1 right became page 1, with coordinates and image shifted by -400.
	if got := doc.Pages[0].Lines[0].X0; got != 60 {
		t.Errorf("page 1 line X0 = %.1f, want 60", got)
	}
	if len(doc.Pages[0].Images) != 1 || doc.Pages[0].Images[0].X0 != 120 {
		t.Errorf("page 1 images = %+v, want 1 image at X0=120", doc.Pages[0].Images)
	}
	// sourceImages preserves original PDF sheet 1 mapping pointing to the same pdfImage struct.
	if len(doc.sourceImages[1]) != 1 || doc.sourceImages[1][0] != doc.Pages[0].Images[0] {
		t.Errorf("sourceImages[1] did not keep pointer to split image")
	}
	// Sheet 2 split into page 2 (left) and page 3 (right, shifted by -400).
	if got := doc.Pages[1].Lines[0].Text(); got != "Rreshti i parë majtas." {
		t.Errorf("page 2 line 0 = %q", got)
	}
	if got := doc.Pages[2].Lines[0].Text(); got != "Rreshti i parë djathtas." {
		t.Errorf("page 3 line 0 = %q", got)
	}
	if got := doc.Pages[2].Lines[0].X0; got != 58 {
		t.Errorf("page 3 line 0 X0 = %.1f, want 58", got)
	}
}

func TestLandscapePageWithCrossingTextIsNotSplit(t *testing.T) {
	type pg = struct {
		w, h   float64
		rows   []row
		images [][4]float64
	}
	lineAcross := glyphsOf("Ky është një rresht i gjatë që kalon qartë përmes mesit të faqes horizontale.", 60, 8)
	xmlStr := stextMultiPageXML([]pg{
		{w: 800, h: 600, rows: []row{{font: "Garamond", size: 12, baseline: 80, glyphs: lineAcross}}},
		{w: 800, h: 600, rows: []row{{font: "Garamond", size: 12, baseline: 80, glyphs: lineAcross}}},
		{w: 800, h: 600, rows: []row{{font: "Garamond", size: 12, baseline: 80, glyphs: lineAcross}}},
	})
	doc, err := parseStext(strings.NewReader(xmlStr))
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Pages) != 3 || doc.Pages[0].Width != 800 {
		t.Fatalf("landscape pages with crossing text were split: %d pages width=%.0f", len(doc.Pages), doc.Pages[0].Width)
	}
}

func TestSkipImagesPreservesFiguresAndDecorativeCounts(t *testing.T) {
	makeDoc := func(withBytes bool) *pdfDocument {
		p1 := newPage(1).prose(8)
		p2 := newPage(2).prose(6)
		p3 := newPage(3).prose(8)
		doc := book(p1, p2, p3)
		big := &pdfImage{X0: 80, Y0: 260, X1: 280, Y1: 360}
		small := &pdfImage{X0: 180, Y0: 380, X1: 200, Y1: 400}
		if withBytes {
			big.MediaType, big.Data = "image/jpeg", []byte{1, 2, 3}
			small.MediaType, small.Data = "image/png", []byte{4, 5, 6}
		} else {
			big.present = true
			small.present = true
		}
		doc.Pages[1].Images = []*pdfImage{big, small}
		return doc
	}

	loaded := analyse(makeDoc(true), Hints{}, Options{})
	skipped := analyse(makeDoc(false), Hints{}, Options{SkipImages: true})

	countFigures := func(b *Book) int {
		n := 0
		for _, blk := range b.Blocks {
			if blk.Kind == KindFigure {
				n++
			}
		}
		return n
	}
	if got, want := countFigures(skipped), countFigures(loaded); got != want || got != 1 {
		t.Fatalf("figures with SkipImages = %d, want %d (loaded=%d)", got, 1, want)
	}
	if skipped.Report.DecorativeImages != loaded.Report.DecorativeImages || skipped.Report.DecorativeImages != 1 {
		t.Fatalf("decorative images with SkipImages = %d, want 1 (loaded=%d)",
			skipped.Report.DecorativeImages, loaded.Report.DecorativeImages)
	}
}
