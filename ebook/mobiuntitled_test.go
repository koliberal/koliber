package ebook

import (
	"strings"
	"testing"
)

// A book laid out for print and sent to Kindle with no titles at all: each
// section opens low on a new page, and before most a sentence is set apart
// in italic, across pages. One break before such a sentence was lost in the
// export, one page break falls inside a section. It opens with the author's
// other books, the copyright page and a dedication, and closes with the
// author's thanks and a page that does carry a title.
func untitledKindleBook(t *testing.T) *mobiTextBook {
	t.Helper()
	brk := `<div data-amznpagebreak="always"></div>`
	sink := strings.Repeat(`<p class="t"><br/></p>`, 7)
	book := kindleBook(t, []string{
		sink + `<p class="c">Nga e njëjta autore:</p><p class="t"><br/></p><p class="c">Treni i natës</p>` + brk +
			`<p class="c">© Autorja, 2017</p><p class="c">© për botimin shqip, Botuesi, 2023</p>` + brk +
			sink + `<p class="c">Faleminderit, A. L.</p>` + brk +
			sink + `<p class="t0">Në bregun e lumit kërcasin dërrasat. Lumi ` + long("lumi") + `</p>` + brk +
			sink + `<p class="i">Mjeku më tha të vërtetën,</p>` + brk +
			sink + `<p class="i">kur mbusha dhjetë vjeç. Dhe përfundoi kështu.</p>` + brk +
			sink + `<p class="t0">Si para, ashtu edhe pas luftës. Mbrëmje ` + long("mbrëmje") + `</p>` + brk +
			`<p class="t">` + long("vazhdim") + `</p>` +
			sink + `<p class="i">Nëna ime më mësoi të notoja.</p>` + brk +
			sink + `<p class="i">Nuk më vjen turp.</p>` + brk +
			sink + `<p class="t0">Duke dëgjuar radion. Radio ` + long("radio") + `</p>` + brk +
			sink + `<p class="l">Faleminderit për</p><p class="l">Besa Gjini dhe Agron Lika</p>` + brk +
			`<p class="c">Biografia e përkthyesit</p><p class="t"><br/></p><p class="t"><br/></p>` +
			`<p class="t0">Përkthyesi ka lindur në Tiranë. ` + long("përkthyes") + `</p>`,
	}, nil)
	book.Styles = []string{`
p.c { text-align: center; }
p.t { text-align: justify; text-indent: 1.5em; }
p.t0 { text-align: justify; text-indent: 0; }
p.i { text-align: left; font-style: italic; }
p.l { text-align: left; }
`}
	tx := analyseMOBI(book, kindleMeta(), ReadOptions{})
	return &mobiTextBook{tx: tx, doc: convertMOBIBook(tx, kindleMeta())}
}

// leadWords is the first n words of s.
func leadWords(s string, n int) string {
	w := strings.Fields(s)
	return strings.Join(w[:min(n, len(w))], " ")
}

type mobiTextBook struct {
	tx  *mobiText
	doc *Document
}

func TestKindleChaptersWithoutTitles(t *testing.T) {
	b := untitledKindleBook(t)
	rep := mobiManuscriptReport(b.tx)
	if !rep.Buildable || hasFinding(rep.Findings, CodeNoHeadings) {
		t.Fatalf("findings %+v", rep.Findings)
	}
	for _, f := range rep.Findings {
		if f.Code == CodeMOBIUntitledChapters && f.Count != 3 {
			t.Errorf("%d untitled chapters, want 3", f.Count)
		}
	}
	if !hasFinding(rep.Findings, CodeMOBIUntitledChapters) {
		t.Errorf("no %s among %+v", CodeMOBIUntitledChapters, rep.Findings)
	}
	if len(b.tx.report.titlesFromLayout) != 1 || b.tx.report.titlesFromLayout[0] != "Biografia e përkthyesit" {
		t.Errorf("titles from layout %q", b.tx.report.titlesFromLayout)
	}

	// Each division and its lines: a short page's lines keep how they are
	// set, the pages of one sentence join, and the text after them is the
	// rest of the chapter, on a page of its own.
	var got []string
	for _, s := range b.doc.AllSections() {
		var lines []string
		for _, blk := range s.Blocks {
			p, ok := blk.(*Paragraph)
			if !ok {
				continue
			}
			text := leadWords(InlineText(p.Content), 3)
			if len(p.Content) == 1 {
				if st, ok := p.Content[0].(*Styled); ok {
					text = "<" + st.Tag + ">" + text + "</" + st.Tag + ">"
				}
			}
			if p.Class != "" {
				text = p.Class + ": " + text
			}
			lines = append(lines, text)
		}
		kind := s.Kind.ID
		if s.Continues != nil {
			kind = "  rest"
		}
		got = append(got, kind+" "+InlineText(s.Title)+" ["+strings.Join(lines, " | ")+"]")
	}
	want := []string{
		"published-works  [align-center gap-4: Nga e njëjta | align-center gap-1: Treni i natës]",
		"dedication  [align-center gap-4: Faleminderit, A. L.]",
		"chapter  [Në bregun e]",
		"chapter  [align-left gap-4: <i>Mjeku më tha</i> | align-left: <i>kur mbusha dhjetë</i>]",
		"  rest  [Si para, ashtu | vazhdim vazhdim vazhdim]",
		"chapter  [align-left gap-4: <i>Nëna ime më</i> | align-left: <i>Nuk më vjen</i>]",
		"  rest  [Duke dëgjuar radion.]",
		"acknowledgments  [align-left gap-4: Faleminderit për | align-left: Besa Gjini dhe]",
		"biographical-note Biografia e përkthyesit [Përkthyesi ka lindur]",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("divisions:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// The contents lists each chapter by its first sentence, read across
	// the lines set apart; the list of the author's books and the rest of a
	// chapter are not listed. The rest begins a new document.
	if _, err := Assemble(b.doc, AssembleOptions{}); err != nil {
		t.Fatal(err)
	}
	var contents []string
	for _, e := range tocEntries(b.doc) {
		contents = append(contents, e.Href+" "+e.Text)
	}
	wantContents := []string{
		"text/titlepage.xhtml Faqja e titullit",
		"text/imprint.xhtml Të dhënat e botimit",
		"text/dedication.xhtml Dedikimi",
		"text/chapter-1.xhtml Në bregun e lumit kërcasin dërrasat",
		"text/chapter-2.xhtml Mjeku më tha të vërtetën, kur mbusha dhjetë vjeç",
		"text/chapter-3.xhtml Nëna ime më mësoi të notoja",
		"text/acknowledgments.xhtml Falënderime",
		"text/biographical-note-1.xhtml Biografia e përkthyesit",
	}
	if strings.Join(contents, "\n") != strings.Join(wantContents, "\n") {
		t.Errorf("contents:\n%s\nwant\n%s", strings.Join(contents, "\n"), strings.Join(wantContents, "\n"))
	}
	var spine []string
	for _, s := range spineOrder(b.doc) {
		spine = append(spine, s.ID)
	}
	if got := strings.Join(spine, " "); got != "titlepage imprint published-works dedication chapter-1 chapter-2 chapter-2-text chapter-3 chapter-3-text acknowledgments biographical-note-1" {
		t.Errorf("spine %s", got)
	}
}

// One page of text without a title, beside a single line placed as one, is
// not a book divided into chapters.
func TestKindleOneUntitledPageIsNotChapters(t *testing.T) {
	book := kindleBook(t, []string{
		`<p>` + long("fjalë") + `</p><p>` + long("tekst") + `</p>`,
	}, nil)
	tx := analyseMOBI(book, kindleMeta(), ReadOptions{})
	if len(tx.divisions) != 0 || len(tx.report.untitled) != 0 {
		t.Fatalf("%d divisions, untitled %q", len(tx.divisions), tx.report.untitled)
	}
	if rep := mobiManuscriptReport(tx); rep.Buildable || !hasFinding(rep.Findings, CodeNoHeadings) {
		t.Errorf("findings %+v", rep.Findings)
	}
}

func TestOpeningSentence(t *testing.T) {
	para := func(s string) Block { return &Paragraph{Content: []Inline{&Text{Value: s}}} }
	cases := []struct {
		blocks []Block
		want   string
	}{
		{[]Block{para("Kur erdha ishte kohë dimri. Kur ika ishte verë.")}, "Kur erdha ishte kohë dimri."},
		// Read across the lines of a page set apart.
		{[]Block{para("Mjeku më tha të vërtetën,"), para("kur mbusha dhjetë vjeç. Dhe përfundoi kështu.")},
			"Mjeku më tha të vërtetën, kur mbusha dhjetë vjeç."},
		// An initial and an abbreviation end nothing.
		{[]Block{para("Z. Hoxha erdhi në mbrëmje. Pastaj iku.")}, "Z. Hoxha erdhi në mbrëmje."},
		{[]Block{para("Kafshët, p.sh. delet, kullosin. Pastaj.")}, "Kafshët, p.sh. delet, kullosin."},
		// A question keeps its mark and its closing quotation mark.
		{[]Block{para("“Ku je?” pyeti ajo. Askush.")}, "“Ku je?” pyeti ajo."},
		{[]Block{para("“Ku je?” Askush nuk u përgjigj.")}, "“Ku je?”"},
		// A long one is cut at a word.
		{[]Block{para("Në bregun e ulët gjelbërues të një lumi të gjerë kërcasin dërrasat e një kasolle peshkatarësh.")},
			"Në bregun e ulët gjelbërues të një lumi të gjerë kërcasin…"},
		// A poem by its first line; a figure before the text is passed.
		{[]Block{&Verse{Stanzas: [][]VerseLine{{{Content: []Inline{&Text{Value: "Moj e bukura More,"}}}}}}}, "Moj e bukura More"},
		{[]Block{&Figure{Source: "a.jpg"}, para("Pas figurës. Më tej.")}, "Pas figurës."},
	}
	for _, c := range cases {
		if got := openingSentence(c.blocks); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	// The full stop closing it stays out of the contents, as a title's does.
	s := &Section{Kind: SectionKindByID("chapter"), Blocks: []Block{para("Kur erdha ishte kohë dimri. Më tej.")}}
	if got := divisionNavText(s); got != "Kur erdha ishte kohë dimri" {
		t.Errorf("contents entry %q", got)
	}
	rest := &Section{Kind: s.Kind, Continues: s, Blocks: []Block{para("Tjetër gjë.")}}
	if got := divisionNavText(rest); got != "Kur erdha ishte kohë dimri" {
		t.Errorf("the rest of a chapter goes by %q", got)
	}
}
