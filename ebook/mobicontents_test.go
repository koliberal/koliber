package ebook

import (
	"strings"
	"testing"

	"golang.org/x/net/html/atom"
)

// layoutSheet is the stylesheet of a book exported from a layout program:
// the titles are paragraphs like any other, told apart by their type.
const layoutSheet = `
p.c { text-align: center; }
p.t { text-align: justify; }
p.part { text-align: center; font-size: 1.9em; }
p.title { text-align: center; font-size: 1.3em; }
span.big { font-size: 1.3em; }
span.it { font-style: italic; }
p.brk { page-break-after: always; }
`

// A layout program's export carries the printed contents page and no table
// of contents: the links on the page's lines lead nowhere, and the page
// follows the copyright page with no break between them. The lines are read
// as the contents they are: the ones set larger name the parts, a piece
// named among the parts stands on its own, and the page goes.
func TestPrintedContentsWithoutLinks(t *testing.T) {
	book := kindleBook(t, []string{
		`<div class="frame">` +
			`<p class="c brk">Kopshti i të tjerëve</p>` +
			`<p class="c">© Botuesi, 2026</p><p class="c">www.botuesi.al</p>` +
			`<p class="c"><span class="big">Përmbajtja</span></p>` +
			`<p class="t"><span class="big it">Copëz</span>&#9;7</p>` +
			`<p class="t"><a><span class="big">Libri i parë</span>&#9;</a></p>` +
			`<p class="t"><a>Arkivi&#9;</a></p>` +
			`<p class="t"><a>Ditari .......... 31</a></p>` +
			`<p class="t"><a><span class="big">Libri i dytë</span>&#9;</a></p>` +
			`<p class="t"><a>Çelësi &#9;</a></p>` +
			`<p class="t"><a>47&#9;Dera</a></p>` +
			`<p class="t"><a>Shtëpia</a></p>` +
			`<p class="t brk"><span class="big it">Copëz, pasthënie</span>&#9;</p>` +
			`<p class="c"><span class="big it">Copëz</span></p><p class="t">Në fillim ishim një.</p><p class="t">` + long("fillim") + `</p>` +
			`<p class="part">Libri i parë</p>` +
			`<p class="title">Arkivi</p><p class="t">` + long("arkiv") + `</p>` +
			`<p class="title">Ditari</p><p class="t">Arkivi</p><p class="t">` + long("ditar") + `</p>` +
			`<p class="part">Libri i dytë</p>` +
			`<p class="title">Çelësi</p><p class="t">` + long("çelës") + `</p>` +
			`<p class="title">Dera</p><p class="t">` + long("derë") + `</p>` +
			`<p class="title">Shtëpia</p><p class="t">` + long("shtëpi") + `</p>` +
			`<p class="c"><span class="big it">Copëz, pasthënie</span></p><p class="t">U kujtova.</p>` +
			`</div>`,
	}, nil)
	book.Styles = []string{layoutSheet}
	book.Report.UnresolvedLinks = 7
	tx, doc := convertKindle(t, book)

	want := "chapter:Copëz|part:Libri i parë|chapter:Arkivi|chapter:Ditari|part:Libri i dytë|chapter:Çelësi|chapter:Dera|chapter:Shtëpia|chapter:Copëz, pasthënie"
	if got := strings.Join(sectionTitles(doc), "|"); got != want {
		t.Fatalf("sections\n%s\nwant\n%s", got, want)
	}
	// The pieces named among the parts stand beside them, not in them.
	var top []string
	for _, s := range doc.Sections {
		top = append(top, s.TitleText)
	}
	if got := strings.Join(top, "|"); got != "Copëz|Libri i parë|Libri i dytë|Copëz, pasthënie" {
		t.Errorf("top level %s", got)
	}
	// A line of the text that reads as a title does is still text.
	ditari := doc.Sections[1].Children[1]
	if first := InlineText(ditari.Blocks[0].(*Paragraph).Content); first != "Arkivi" {
		t.Errorf("the chapter opens with %q", first)
	}

	reasons := map[string]int{}
	for _, e := range tx.report.excluded {
		reasons[e.reason]++
	}
	if reasons[mobiExcludedContents] != 1 || reasons[mobiExcludedCopyright] != 1 || reasons[mobiExcludedTitle] != 1 {
		t.Errorf("left out %v", reasons)
	}
	for _, e := range tx.report.excluded {
		if e.reason == mobiExcludedCopyright && strings.Contains(e.text, "Përmbajtja") {
			t.Errorf("the copyright page took the contents with it: %q", e.text)
		}
	}
	rep := mobiManuscriptReport(tx)
	// The file still has no table of contents of its own, and the links
	// that went with the page are not the book's broken links.
	if !hasFinding(rep.Findings, CodeMOBIContentsPages) || !hasFinding(rep.Findings, CodeMOBIContentsMissing) {
		t.Errorf("findings %+v", rep.Findings)
	}
	if hasFinding(rep.Findings, CodeMOBIBrokenLinks) {
		t.Errorf("the contents page's links are reported as the book's: %+v", rep.Findings)
	}
}

// A page headed like a contents page whose lines name nothing further on is
// not one: a poem called "Përmbajtja", a list of anything.
func TestPrintedContentsNeedTitlesInTheText(t *testing.T) {
	book := kindleBook(t, []string{
		`<p class="title">Fillimi</p><p class="t">` + long("fillim") + `</p>` +
			`<p class="title">Përmbajtja</p><p class="t">Një rresht</p><p class="t">Një tjetër</p><p class="t">I treti</p><p class="t">` + long("fund") + `</p>` +
			`<p class="title">Mbyllje</p><p class="t">` + long("mbyllje") + `</p>`,
	}, nil)
	book.Styles = []string{layoutSheet}
	tx, doc := convertKindle(t, book)
	if got := strings.Join(sectionTitles(doc), "|"); got != "chapter:Fillimi|chapter:Përmbajtja|chapter:Mbyllje" {
		t.Errorf("sections %s", got)
	}
	if len(tx.report.excluded) != 0 || tx.report.contentsFromPage {
		t.Errorf("left out %+v", tx.report.excluded)
	}
}

// A book whose file gives a table of contents is read by it.
func TestPrintedContentsYieldToTheFilesOwn(t *testing.T) {
	book := kindleBook(t, []string{
		`<p>Përmbajtja</p><p>Kreu 1</p><p>Kreu 2</p><p>Kreu 3</p><hr data-pagebreak=""/>` +
			`<h2 id="k1">Kreu 1</h2><p>` + long("një") + `</p><h2 id="k2">Kreu 2</h2><p>` + long("dy") + `</p><h2 id="k3">Kreu 3</h2><p>` + long("tre") + `</p>`,
	}, toc("Kreu 1", "k1", "Kreu 2", "k2", "Kreu 3", "k3"))
	tx, _ := convertKindle(t, book)
	if tx.report.contentsFromPage {
		t.Error("the printed contents were read over the file's own")
	}
}

func TestContentsLineText(t *testing.T) {
	for in, want := range map[string]string{
		"<p>Arkivisti </p>":                 "Arkivisti",
		"<p>Arkivisti 11</p>":               "Arkivisti 11",
		"<p>Ditari ............ 31</p>":     "Ditari",
		"<p>Viti 1984 … xii</p>":            "Viti 1984 … xii",
		"<p>Viti 1984…… xii</p>":            "Viti 1984",
		"<p>  Rojtari   i pyllit&nbsp;</p>": "Rojtari i pyllit",
	} {
		book := kindleBook(t, []string{in}, nil)
		tx := newMobiText(book)
		if got := contentsLineText(findElement(tx.bodies[0], atom.P)); got != want {
			t.Errorf("%s: got %q, want %q", in, got, want)
		}
	}
	if !namesTitle("ditari 31", "ditari") || !namesTitle("31 ditari", "ditari") || namesTitle("ditari i ri", "ditari") ||
		!namesTitle("viti 1984", "viti 1984") || namesTitle("31", "") {
		t.Error("a line names a title by the same words, with or without its page number")
	}
}

// A page that numbers the volumes of a series lists the author's books: it
// names this one among them and is not its title page.
func TestSeriesListIsNotATitlePage(t *testing.T) {
	brk := `<div data-amznpagebreak="always"></div>`
	book := kindleBook(t, []string{
		`<div><p class="c">Arta Kodra</p><p class="c">Kopshti i të tjerëve</p></div>` + brk +
			`<div><p class="c">Saga e kopshteve</p><p class="c">Vëllimi i parë: Kopshti i të tjerëve</p>` +
			`<p class="c">Vëllimi i dytë: Libri tjetër</p></div>` + brk +
			`<div><p class="c">© Botuesi, 2026</p></div>` + brk +
			`<div><p class="title" id="c1">Kreu i parë</p><p class="t">` + long("tekst") + `</p></div>` + brk +
			`<div><p class="title" id="c2">Kreu i dytë</p><p class="t">` + long("fjalë") + `</p></div>`,
	}, toc("Kreu i parë", "c1", "Kreu i dytë", "c2"))
	book.Styles = []string{layoutSheet}
	tx, doc := convertKindle(t, book)
	if got := strings.Join(sectionTitles(doc), "|"); got != "published-works:|chapter:Kreu i parë|chapter:Kreu i dytë" {
		t.Fatalf("sections %s", got)
	}
	titles := 0
	for _, e := range tx.report.excluded {
		if e.reason == mobiExcludedTitle {
			titles++
		}
	}
	if titles != 1 {
		t.Errorf("%d title pages left out, want the one", titles)
	}
	if !seriesList([]string{"Book One: A", "Book Two: B"}) || seriesList([]string{"Vëllimi i parë", "Libri im i parë"}) {
		t.Error("a series is listed by two volumes numbered")
	}
}

// Parts named after the book are parts: only an entry that holds all the
// others wraps the book.
func TestPartNamedAfterTheBookIsAPart(t *testing.T) {
	book := kindleBook(t, []string{
		`<h2 id="p1">Kopshti</h2>`,
		`<h3 id="c1">Kreu 1</h3><p>` + long("një") + `</p>`,
		`<h2 id="p2">Të tjerët</h2>`,
		`<h3 id="c2">Kreu 2</h3><p>` + long("dy") + `</p>`,
	}, nil)
	book.TOC = toc("Kopshti i të tjerëve", "p1", "Kreu 1", "c1", "Të tjerët", "p2", "Kreu 2", "c2")
	book.TOC[1].Depth, book.TOC[1].Parent = 1, 0
	book.TOC[3].Depth, book.TOC[3].Parent = 1, 2
	_, doc := convertKindle(t, book)
	if got := strings.Join(sectionTitles(doc), "|"); got != "part:Kopshti|chapter:Kreu 1|part:Të tjerët|chapter:Kreu 2" {
		t.Errorf("sections %s", got)
	}
}
