package ebook

import (
	"strings"
	"testing"

	"github.com/koliberal/koliber/ebook/mobiread"
)

// A book with titles, laid out for print: before the text a list of the
// author's books that names this one, the printer's notice, the copyright
// page, a dedication and a summary of the volume before; after the text the
// thanks its contents lists, a note on the translator it does not, and a
// page offering the other volume.
func TestKindlePagesOfTheirOwn(t *testing.T) {
	brk := `<div data-amznpagebreak="always"></div>`
	book := kindleBook(t, []string{
		`<div class="text"><p class="c">Nga e njëjta autore</p><p class="t"><br/></p>` +
			`<p class="c">Vëllimi i parë: Libri tjetër</p><p class="c">Vëllimi i dytë: Kopshti i të tjerëve</p></div>` + brk +
			`<div class="text"><p class="c">SHTYPSHKRONJA “ILAR”, TIRANË.</p></div>` + brk +
			`<div class="text"><p class="c">© Botuesi, 2026</p></div>` + brk +
			`<div class="text"><p class="c">Për nënën time.</p></div>` + brk +
			`<div class="text"><p class="c">KUJTIMET E LIBRIT 1</p><p class="t">` + long("kujtim") + `</p></div>` + brk +
			`<div class="text"><p class="h" id="c1">Kreu i parë</p><p class="t">` + long("tekst") + `</p></div>` + brk +
			`<div class="text"><p class="h" id="c2">Kreu i dytë</p><p class="t">` + long("fjalë") + `</p></div>` + brk +
			`<div class="text"><p class="h" id="f">Falënderime</p><p class="t">Faleminderit të gjithëve.</p></div>` + brk +
			`<div class="text"><p class="c">Biografia e përkthyeses Ana Dema</p><p class="t"><br/></p>` +
			`<p class="t">Ana Dema ka lindur në Tiranë. ` + long("përkthim") + `</p></div>` + brk +
			`<div class="text"><p class="c"><img src="a.jpg" alt="kopertina.jpg"/></p>` +
			`<p class="c">Libri tjetër</p><p class="c">436 f., 1400 lekë</p></div>`,
	}, toc("Kreu i parë", "c1", "Kreu i dytë", "c2", "Falënderime", "f"))
	book.Resources["a.jpg"] = &mobiread.Resource{Name: "a.jpg", MediaType: "image/jpeg", Data: []byte{0xff, 0xd8, 0xff, 0xd9}}
	book.Styles = []string{`
p.c { text-align: center; }
p.h { text-align: center; font-size: 1.5rem; }
p.t { text-align: justify; }
`}
	_, doc := convertKindle(t, book)

	// The printer's notice stands before the copyright page, so it is not
	// a dedication; the page after the dedication opens the opening pages
	// again.
	want := "published-works:|opening:|dedication:|opening:|chapter:Kreu i parë|chapter:Kreu i dytë|" +
		"acknowledgments:Falënderime|biographical-note:Biografia e përkthyeses Ana Dema|closing:"
	if got := strings.Join(sectionTitles(doc), "|"); got != want {
		t.Fatalf("sections\n%s\nwant\n%s", got, want)
	}
	// The pages set apart keep their lines as they are set.
	firstLine := func(i int) *Paragraph { return doc.Sections[i].Blocks[0].(*Paragraph) }
	if p := firstLine(0); p.Class != "align-center" || InlineText(p.Content) != "Nga e njëjta autore" {
		t.Errorf("the list opens with %q, set %q", InlineText(p.Content), p.Class)
	}
	if got := InlineText(firstLine(1).Content); got != "SHTYPSHKRONJA “ILAR”, TIRANË." {
		t.Errorf("the first opening page reads %q", got)
	}
	if p := firstLine(2); p.Class != "align-center" || InlineText(p.Content) != "Për nënën time." {
		t.Errorf("the dedication reads %q, set %q", InlineText(p.Content), p.Class)
	}
	if got := InlineText(firstLine(3).Content); got != "KUJTIMET E LIBRIT 1" {
		t.Errorf("the opening pages go on with %q", got)
	}
	if n := len(doc.Sections[len(doc.Sections)-1].Blocks); n != 3 {
		t.Errorf("the closing page holds %d lines, want 3", n)
	}
}

// A name in a sentence is a sentence, and a division the words name is
// only named so after the text.
func TestKindleNamedTitlesOnlyCloseTheBook(t *testing.T) {
	brk := `<div data-amznpagebreak="always"></div>`
	book := kindleBook(t, []string{
		`<div class="text"><p class="h" id="c1">Kreu i parë</p><p class="t">` + long("tekst") + `</p></div>` + brk +
			`<div class="text"><p class="t">Falënderime.</p><p class="t">` + long("vazhdim") + `</p></div>` + brk +
			`<div class="text"><p class="h" id="c2">Kreu i dytë</p><p class="t">` + long("fjalë") + `</p></div>`,
	}, toc("Kreu i parë", "c1", "Kreu i dytë", "c2"))
	_, doc := convertKindle(t, book)
	if got := strings.Join(sectionTitles(doc), "|"); got != "chapter:Kreu i parë|chapter:Kreu i dytë" {
		t.Fatalf("sections %s", got)
	}
}

// Small capitals the stylesheets set in the text are carried; a title's,
// like its weight, are the book's way of setting titles and are not, whether
// the title is a heading or a paragraph the contents names.
func TestKindleSmallCapitals(t *testing.T) {
	css := `
.sc { font-variant: small-caps; }
span.n { font-variant: normal; }
h1 { font-variant: small-caps; }
`
	text := `<p class="sc">fundi i dragonjve:</p>` +
		`<p>Lexoi tabelën “<span class="sc">vetëm për personelin</span>” dhe <span class="n">iku</span>.</p>` +
		`<p class="sc">madhëria <span class="n">Faruk</span> fton</p>` +
		`<p><span class="sc">Kushtuar</span><br/>mikut tim</p>` +
		`<p>` + long("tekst") + `</p>`
	var write func(*strings.Builder, []Inline)
	write = func(line *strings.Builder, content []Inline) {
		for _, in := range content {
			switch v := in.(type) {
			case *Styled:
				line.WriteString("[" + v.Class + ":")
				write(line, v.Content)
				line.WriteString("]")
			case *Text:
				line.WriteString(v.Value)
			case *LineBreak:
				line.WriteString("|")
			}
		}
	}
	for _, title := range []string{"h1", "p"} {
		open := func(id, name string) string {
			return `<` + title + ` class="sc" id="` + id + `">` + name + `</` + title + `>`
		}
		book := kindleBook(t, []string{
			open("c1", "Kreu") + text,
			open("c2", "Kreu i dytë") + `<p>` + long("tekst") + `</p>`,
		}, toc("Kreu", "c1", "Kreu i dytë", "c2"))
		book.Styles = []string{css}
		_, doc := convertKindle(t, book)
		if got := strings.Join(sectionTitles(doc), "|"); got != "chapter:Kreu|chapter:Kreu i dytë" {
			t.Fatalf("%s titles: sections %s", title, got)
		}
		var got []string
		for _, b := range doc.Sections[0].Blocks[:4] {
			var line strings.Builder
			write(&line, b.(*Paragraph).Content)
			got = append(got, strings.ReplaceAll(line.String(), "\u2060", ""))
		}
		want := []string{
			"[smallcaps:fundi i dragonjve:]",
			"Lexoi tabelën “[smallcaps:vetëm për personelin]” dhe iku.",
			"[smallcaps:madhëria] Faruk [smallcaps:fton]",
			"[smallcaps:Kushtuar]|mikut tim",
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s titles: lines\n%s\nwant\n%s", title, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		for _, s := range doc.Sections {
			var line strings.Builder
			write(&line, s.Title)
			if strings.Contains(line.String(), "smallcaps") {
				t.Errorf("%s title %q carries the book's small capitals", title, line.String())
			}
		}
	}
}
