package ebook

import (
	"strings"
	"testing"

	"github.com/koliberal/koliber/ebook/mobiread"
	"github.com/koliberal/koliber/ebook/pdfread"
)

// A book laid out for print and sent to Kindle: a half title, a title page set
// with the title large and the publisher's mark, a copyright page, two
// chapters and a colophon.
const printPagesCSS = `
p.c { text-align: center; font-size: 1rem; }
p.t { text-align: justify; font-size: 1rem; }
span.big { font-size: 3rem; }
span.small { font-size: 0.8rem; }
span.i { font-style: italic; }
`

func printPagesBook(t *testing.T) *mobiread.Book {
	brk := `<div data-amznpagebreak="always"></div>`
	book := kindleBook(t, []string{
		`<p class="c"><br/></p><p class="c"><br/></p><p class="c">Kopshti i të tjerëve</p>` + brk +
			`<p class="c">Autori</p><p class="c"><br/></p><p class="c"><br/></p>` +
			`<p class="c"><span class="big">Kopshti i të tjerëve</span></p>` +
			`<p class="c"><br/></p><p class="c"><img src="mark.jpg" alt="mark.tif"/></p><p class="c">Botuesi</p>` + brk +
			`<p class="c"><span class="small">Titulli origjinal: <span class="i">Others</span></span></p>` +
			`<p class="c"><span class="small">© Botuesi, 2026</span></p>` + brk +
			`<h2>Kreu i parë</h2><p class="t">` + long("fjalë") + `</p>` + brk +
			`<h2>Kreu i dytë</h2><p class="t">` + long("tekst") + `</p>` + brk +
			`<h3>Kolofoni</h3><p class="t">U shtyp në shtypshkronjën e qytetit.</p>`,
	}, nil)
	book.Styles = []string{printPagesCSS}
	book.Resources["mark.jpg"] = &mobiread.Resource{Name: "mark.jpg", MediaType: "image/jpeg", Data: []byte{0xff, 0xd8, 0xff}}
	return book
}

func TestKindleKeepsItsPrintPages(t *testing.T) {
	meta := kindleMeta()
	tx := analyseMOBI(printPagesBook(t), meta, ReadOptions{KeepPrintPages: true})
	rep := mobiManuscriptReport(tx)
	if !rep.Buildable || !hasFinding(rep.Findings, CodeMOBITitlePagesKept) || !hasFinding(rep.Findings, CodeMOBICopyrightPagesKept) ||
		hasFinding(rep.Findings, CodeMOBITitlePages) || hasFinding(rep.Findings, CodeMOBICopyrightPages) {
		t.Fatalf("findings %+v", rep.Findings)
	}
	doc := convertMOBIBook(tx, meta)

	byKind := map[string]*Section{}
	for _, s := range doc.Sections {
		byKind[s.Kind.ID] = s
	}
	lines := func(kind string) []string {
		var out []string
		for _, b := range byKind[kind].Blocks {
			p := b.(*Paragraph)
			text := InlineText(p.Content)
			for _, in := range p.Content {
				if _, ok := in.(*InlineImage); ok {
					text = "[mark]"
				}
				if s, ok := in.(*Styled); ok && (s.Tag == "em" || s.Tag == "i") {
					text = strings.Replace(text, InlineText(s.Content), "<"+s.Tag+">"+InlineText(s.Content)+"</"+s.Tag+">", 1)
				}
			}
			out = append(out, p.Class+": "+text)
		}
		return out
	}

	// The page that says nothing but the title is the half title; its
	// empty lines above stay with it.
	want := map[string][]string{
		"halftitlepage": {"align-center gap-2: Kopshti i të tjerëve"},
		"titlepage": {
			"align-center: Autori",
			"align-center size-xxx-large gap-2: Kopshti i të tjerëve",
			"align-center gap-1: [mark]",
			"align-center: Botuesi",
		},
		// The copyright page is measured against its own text.
		"imprint": {"align-center: Titulli origjinal: <i>Others</i>", "align-center: © Botuesi, 2026"},
		// A heading is set at the size a reading system gives it.
		"colophon": {"align-left size-large: Kolofoni", "align-left: U shtyp në shtypshkronjën e qytetit."},
	}
	for kind, w := range want {
		if byKind[kind] == nil {
			t.Errorf("no %s among %s", kind, strings.Join(sectionTitles(doc), "|"))
			continue
		}
		if got := lines(kind); strings.Join(got, "\n") != strings.Join(w, "\n") {
			t.Errorf("%s:\n%s\nwant\n%s", kind, strings.Join(got, "\n"), strings.Join(w, "\n"))
		}
	}
	// A heading on a kept page is a line, bold as it was set.
	if s, ok := byKind["colophon"].Blocks[0].(*Paragraph).Content[0].(*Styled); !ok || s.Tag != "strong" {
		t.Errorf("the colophon's heading lost its weight: %#v", byKind["colophon"].Blocks[0])
	}

	// The book makes no title page or copyright page of its own beside
	// them, and the colophon closes it, after the notes.
	if _, err := Assemble(doc, AssembleOptions{}); err != nil {
		t.Fatal(err)
	}
	var spine []string
	for _, s := range spineOrder(doc) {
		spine = append(spine, s.Kind.ID)
	}
	if got := strings.Join(spine, " "); got != "halftitlepage titlepage imprint chapter chapter colophon" {
		t.Errorf("spine %s", got)
	}
}

// Left to the default, the same pages are left out, and the book makes its
// own.
func TestKindlePrintPagesLeftOutByDefault(t *testing.T) {
	meta := kindleMeta()
	tx := analyseMOBI(printPagesBook(t), meta, ReadOptions{})
	rep := mobiManuscriptReport(tx)
	if !hasFinding(rep.Findings, CodeMOBITitlePages) || hasFinding(rep.Findings, CodeMOBITitlePagesKept) {
		t.Fatalf("findings %+v", rep.Findings)
	}
	doc := convertMOBIBook(tx, meta)
	if _, err := Assemble(doc, AssembleOptions{}); err != nil {
		t.Fatal(err)
	}
	var spine []string
	for _, s := range spineOrder(doc) {
		spine = append(spine, s.Kind.ID)
	}
	if got := strings.Join(spine, " "); got != "titlepage imprint chapter chapter" {
		t.Errorf("spine %s", got)
	}
}

// The generated pages take their place in the printed order among the
// manuscript's own: a half title first, the copyright page after the title
// page, the dedication after them all.
func TestOpeningPagesInPrintedOrder(t *testing.T) {
	sec := func(kind string) *Section { return &Section{Kind: SectionKindByID(kind)} }
	kinds := func(ss []*Section) string {
		var out []string
		for _, s := range ss {
			out = append(out, s.Kind.ID)
		}
		return strings.Join(out, " ")
	}
	cases := []struct {
		front, own []*Section
		want       string
	}{
		{[]*Section{sec("titlepage"), sec("imprint"), sec("dedication")}, []*Section{sec("halftitlepage"), sec("chapter")},
			"halftitlepage titlepage imprint dedication chapter"},
		{[]*Section{sec("titlepage"), sec("dedication")}, []*Section{sec("imprint"), sec("chapter")},
			"titlepage imprint dedication chapter"},
		{[]*Section{sec("imprint")}, []*Section{sec("chapter"), sec("titlepage"), sec("chapter")},
			"titlepage imprint chapter chapter"},
		{[]*Section{sec("titlepage"), sec("imprint")}, []*Section{sec("opening"), sec("chapter")},
			"titlepage imprint opening chapter"},
	}
	for _, c := range cases {
		if got := kinds(withOpeningPages(c.front, c.own)); got != c.want {
			t.Errorf("%s + %s = %s, want %s", kinds(c.front), kinds(c.own), got, c.want)
		}
	}
}

func TestPrintSettingClass(t *testing.T) {
	cases := []struct {
		s    printSetting
		want string
	}{
		{printSetting{align: "center", scale: 1}, "align-center"},
		{printSetting{align: "justify", scale: 1.3}, "align-left size-large"},
		{printSetting{align: "right", scale: 3.2, gap: 2}, "align-right size-xxx-large gap-2"},
		{printSetting{scale: 0.79, gap: 9}, "align-left size-x-small gap-4"},
		{printSetting{align: "center"}, "align-center"},
	}
	for _, c := range cases {
		if got := c.s.class(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.s, got, c.want)
		}
	}
}

func TestKeptKinds(t *testing.T) {
	cases := []struct {
		pages []keptPage
		want  string
	}{
		// A series page before the title page.
		{[]keptPage{{reason: "title"}, {reason: "title"}, {reason: "copyright"}}, "halftitlepage titlepage imprint"},
		// A half title after the front matter, before the text.
		{[]keptPage{{reason: "title"}, {reason: "copyright"}, {reason: "title", titleOnly: true}}, "titlepage imprint halftitlepage"},
		{[]keptPage{{reason: "title"}, {reason: "copyright", afterText: true}}, "titlepage colophon"},
	}
	for _, c := range cases {
		if got := strings.Join(keptKinds(c.pages), " "); got != c.want {
			t.Errorf("%+v: %s, want %s", c.pages, got, c.want)
		}
	}
}

// A print PDF's kept pages are divisions of their kind, each line a
// paragraph that keeps the page's own line breaks; the text around a kept
// page goes on as if it were not there.
func TestPDFKeptPagesArePlaced(t *testing.T) {
	run := func(s string) []pdfread.Run { return []pdfread.Run{{Text: s}} }
	book := &pdfread.Book{
		Blocks: []pdfread.Block{
			{Kind: pdfread.KindPrintLine, Page: 1, Lines: [][]pdfread.Run{run("Kopshti i të tjerëve")}, Align: "center", Scale: 2.4, Gap: 6},
			{Kind: pdfread.KindPrintLine, Page: 2, Lines: [][]pdfread.Run{run("ISBN 978-9928-183-77-4"), run("© Botuesi, 2026")}, Align: "left", Scale: 1},
			{Kind: pdfread.KindHeading, Level: 1, Runs: run("Kreu i parë"), Page: 3},
			{Kind: pdfread.KindParagraph, Runs: run("Para."), Page: 3},
			{Kind: pdfread.KindPrintLine, Page: 4, Lines: [][]pdfread.Run{run("U shtyp në Tiranë.")}, Align: "center", Scale: 0.8},
			{Kind: pdfread.KindParagraph, Runs: run("Pas."), Page: 5},
		},
		Report: pdfread.Report{TextStart: 3, Kept: []pdfread.ExcludedPage{
			{Page: 1, Reason: pdfread.ExcludedTitle, Text: "Kopshti i të tjerëve"},
			{Page: 2, Reason: pdfread.ExcludedCopyright},
			{Page: 4, Reason: pdfread.ExcludedCopyright},
		}},
	}
	doc := convertPDFBook(book, Metadata{Title: "Libri", Languages: []string{"sq"}})
	var got []string
	for _, s := range doc.Sections {
		var lines []string
		for _, b := range s.Blocks {
			p := b.(*Paragraph)
			var text strings.Builder
			for _, in := range p.Content {
				if _, ok := in.(*LineBreak); ok {
					text.WriteString(" / ")
				} else {
					text.WriteString(InlineText([]Inline{in}))
				}
			}
			lines = append(lines, strings.TrimSpace(p.Class+" "+text.String()))
		}
		got = append(got, s.Kind.ID+"["+strings.Join(lines, "; ")+"]")
	}
	// The page that is only "Kopshti i të tjerëve" is not this book's
	// title, so it is its title page.
	want := "titlepage[align-center size-xx-large gap-4 Kopshti i të tjerëve]" +
		" imprint[align-left ISBN 978-9928-183-77-4 / © Botuesi, 2026]" +
		" chapter[Para.; Pas.]" +
		" colophon[align-center size-x-small U shtyp në Tiranë.]"
	if strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
}
