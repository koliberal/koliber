package ebook

import (
	"math"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// A book laid out in InDesign and sent to Kindle, as many are: every
// line is a <p> with a generated class, the chapter number is a paragraph
// set large, and the pages are cut by CSS and Amazon's marker.
const indesignCSS = `
@font-face { font-family: "Minion Pro"; src: url(kindle:embed:0001); }
/* body text */
p.normal { font-size: 0.92rem; text-align: justify; }
span.text { font-size: 1.17rem; }
span.work { font-style: italic; }
p.numri { font-size: 1.67rem; text-align: center; }
p.centred { font-size: 0.92rem; text-align: center; }
@media amzn-kf8 { p.normal { font-size: 3rem; } }
`

func indesignPage(number, word string) string {
	return `<div class="text"><p class="numri">` + number + `</p><p class="normal"><span class="text"><br/></span></p>` +
		`<p class="normal"><span class="text">` + long(word) + `</span></p>` +
		`<p style="page-break-after:always;"></p><div data-amznpagebreak="always"></div></div>`
}

func TestKindleTitlesFromTheLayout(t *testing.T) {
	book := kindleBook(t, []string{
		indesignPage("1", "fjalë") + indesignPage("2", "tekst") + indesignPage("3", "libër") +
			`<div class="text"><p class="centred"><span class="text">Biografia e përkthyeses</span></p>` +
			`<p class="centred"><span class="text"><br/></span></p><p class="centred"><span class="text"><br/></span></p>` +
			`<p class="normal"><span class="text">Përktheu, si: </span><span class="work">Udhëtari</span><span class="text"> nga Ana Toska.</span></p></div>`,
	}, nil)
	book.Styles = []string{indesignCSS}
	tx, doc := convertKindle(t, book)

	want := "chapter:1|chapter:2|chapter:3|biographical-note:Biografia e përkthyeses"
	if got := strings.Join(sectionTitles(doc), "|"); got != want {
		t.Fatalf("sections %s, want %s", got, want)
	}
	rep := mobiManuscriptReport(tx)
	if !rep.Buildable || !hasFinding(rep.Findings, CodeMOBITitlesFromLayout) {
		t.Errorf("report %+v", rep.Findings)
	}
	if n := len(tx.report.titlesFromLayout); n != 4 {
		t.Errorf("titles from the layout %q", tx.report.titlesFromLayout)
	}

	// The class's italic is carried as the <i> it is, and the spaces at the
	// spans' edges stay in the line.
	sections := doc.AllSections()
	last := sections[len(sections)-1]
	p := last.Blocks[len(last.Blocks)-1].(*Paragraph)
	if got := InlineText(p.Content); got != "Përktheu, si: Udhëtari nga Ana Toska." {
		t.Errorf("line reads %q", got)
	}
	var italic string
	for _, in := range p.Content {
		if s, ok := in.(*Styled); ok && s.Tag == "i" {
			italic = InlineText(s.Content)
		}
	}
	if italic != "Udhëtari" {
		t.Errorf("italic %q in %#v", italic, p.Content)
	}
}

// A style used once, or for running text, is not a title style; a single
// centred line opening a page is not a book's chapters.
func TestKindleLayoutTitlesNeedEvidence(t *testing.T) {
	book := kindleBook(t, []string{
		`<p class="big">Një fjalë e madhe</p><p class="normal">` + long("fjalë") + `</p>` +
			`<p class="big">` + long("e gjatë") + `</p>` +
			`<div data-amznpagebreak="always"></div>` +
			`<p class="centred">Vetëm një</p><p class="normal"></p><p class="normal">` + long("tekst") + `</p>`,
	}, nil)
	book.Styles = []string{`p.normal { font-size: 1em } p.big { font-size: 2em } p.centred { text-align: center }`}
	tx := analyseMOBI(book, kindleMeta(), ReadOptions{})
	if len(tx.report.titlesFromLayout) != 0 || len(tx.divisions) != 0 {
		t.Fatalf("titles %q, %d divisions", tx.report.titlesFromLayout, len(tx.divisions))
	}
	if rep := mobiManuscriptReport(tx); rep.Buildable {
		t.Errorf("buildable without titles")
	}
}

// The layout is read only when the markup says nothing: a book with
// headings keeps them.
func TestKindleLayoutTitlesYieldToHeadings(t *testing.T) {
	book := kindleBook(t, []string{
		`<h2>Kreu i parë</h2><p class="numri">A</p><p>` + long("fjalë") + `</p>` +
			`<h2>Kreu i dytë</h2><p class="numri">B</p><p>` + long("tekst") + `</p>`,
	}, nil)
	book.Styles = []string{`p.numri { font-size: 3em }`}
	tx, doc := convertKindle(t, book)
	if got := strings.Join(sectionTitles(doc), "|"); got != "chapter:Kreu i parë|chapter:Kreu i dytë" {
		t.Errorf("sections %s", got)
	}
	if len(tx.report.titlesFromLayout) != 0 {
		t.Errorf("titles from the layout %q", tx.report.titlesFromLayout)
	}
}

func TestMobiCSS(t *testing.T) {
	css := parseMobiCSS([]string{`
		@font-face { font-family: X; src: url(a); }
		@media screen { p.a { font-size: 9em; } }
		@import url(x.css);
		/* p.a { font-style: italic } */
		p.a, .b { font-size: 1.5em; text-align: center !important }
		.b { font-size: 2em }
		div p.a { font-size: 7em }
		span { font-weight: bold }
	`})
	el := func(src string) *html.Node {
		doc, err := html.Parse(strings.NewReader("<body>" + src + "</body>"))
		if err != nil {
			t.Fatal(err)
		}
		return doc.FirstChild.LastChild.FirstChild
	}
	cases := []struct {
		src, prop, want string
	}{
		{`<p class="a">x</p>`, "font-size", "1.5em"},
		{`<p class="a">x</p>`, "text-align", "center"},
		{`<p class="a">x</p>`, "font-style", ""},
		{`<p class="a b">x</p>`, "font-size", "2em"},
		{`<p class="b" style="font-size: 3em">x</p>`, "font-size", "3em"},
		{`<span>x</span>`, "font-weight", "bold"},
	}
	for _, c := range cases {
		if got := css.property(el(c.src), c.prop); got != c.want {
			t.Errorf("%s %s = %q, want %q", c.src, c.prop, got, c.want)
		}
	}

	sizes := map[string]float64{"1.5rem": 1.5, "2em": 3, "50%": 0.75, "24px": 1.5, "18pt": 1.5, "x-large": 1.5, "larger": 1.8}
	for v, want := range sizes {
		if got, ok := fontScale(v, 1.5); !ok || math.Abs(got-want) > 1e-9 {
			t.Errorf("fontScale(%q) = %v, %v; want %v", v, got, ok, want)
		}
	}
	if _, ok := fontScale("inherit", 1); ok {
		t.Error("inherit read as a size")
	}
}

func TestKindlePageBreaksFromCSS(t *testing.T) {
	book := kindleBook(t, []string{
		`<div><p class="x">një</p><p style="page-break-after: always"></p><div data-amznpagebreak="always"></div>` +
			`<p class="x">dy</p><h2 class="new">tre</h2><p>katër</p></div>`,
	}, nil)
	book.Styles = []string{`h2.new { break-before: page }`}
	tx := newMobiText(book)
	tx.shape()
	var pages []string
	for _, p := range tx.pages() {
		pages = append(pages, p.text())
	}
	if got := strings.Join(pages, "|"); got != "një|dy|tre katër" {
		t.Errorf("pages %q", got)
	}
}

func TestFileNameAltIsNoDescription(t *testing.T) {
	for alt, want := range map[string]bool{"page 07.tif": true, "IMG_0001.JPG": true, "Harta e Tiranës": false, "": false, "fig. 2": false} {
		if got := fileNameAlt.MatchString(alt); got != want {
			t.Errorf("%q: %v", alt, got)
		}
	}
}

// Italic is carried as the source shows it: an attribution set in italic
// with the title in it set back to roman, the runs on either side sharing
// their emphasis, and a span holding only an <i> left as it is.
func TestKindleItalicAsItShows(t *testing.T) {
	book := kindleBook(t, []string{
		`<h2>A</h2><blockquote><p>“Kapitulli më i rëndë.”</p>` +
			`<cite class="by">—Burd, <i class="roman">Il Principe</i>, <abbr>f.</abbr> 297</cite></blockquote>` +
			`<p><span class="plain"><i>Vetëm</i></span> një fjalë.</p><p>` + long("x") + `</p>` +
			`<h2>B</h2><p>` + long("y") + `</p>`,
	}, nil)
	book.Styles = []string{`.by { display: block; font-style: italic } .roman { font-style: normal }`}
	_, doc := convertKindle(t, book)
	var got []string
	for _, b := range doc.AllSections()[0].Blocks {
		var content []Inline
		switch v := b.(type) {
		case *Paragraph:
			content = v.Content
		case *Quote:
			content = v.Blocks[len(v.Blocks)-1].(*Paragraph).Content
		}
		var line strings.Builder
		for _, in := range content {
			switch v := in.(type) {
			case *Styled:
				line.WriteString("<" + v.Tag + ">" + InlineText(v.Content) + "</" + v.Tag + ">")
			case *Text:
				line.WriteString(v.Value)
			}
		}
		got = append(got, line.String())
	}
	want := []string{"<i>—Burd,</i> Il Principe<i>, f. 297</i>", "<i>Vetëm</i> një fjalë."}
	for i, w := range want {
		if i >= len(got) || strings.ReplaceAll(got[i], "⁠", "") != w {
			t.Errorf("line %d reads %q, want %q", i, got[min(i, len(got)-1)], w)
		}
	}
}
