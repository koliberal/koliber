package ebook

import (
	"strings"
	"testing"
	"time"

	"github.com/koliberal/koliber/ebook/mobiread"

	"golang.org/x/net/html"
)

// The Kindle path is tested from HTML, the way mobiread hands a book over:
// documents in reading order with unique ids, the table of contents
// pointing at them. mobiread's own tests cover getting there from a file.

func kindleBook(t *testing.T, docs []string, toc []mobiread.TOCEntry) *mobiread.Book {
	t.Helper()
	b := &mobiread.Book{Format: mobiread.FormatKF8, TOC: toc, Resources: map[string]*mobiread.Resource{}}
	for _, d := range docs {
		doc, err := html.Parse(strings.NewReader("<html><body>" + d + "</body></html>"))
		if err != nil {
			t.Fatal(err)
		}
		b.Parts = append(b.Parts, &mobiread.Part{Doc: doc})
	}
	return b
}

func toc(entries ...string) []mobiread.TOCEntry {
	var out []mobiread.TOCEntry
	for i := 0; i+1 < len(entries); i += 2 {
		out = append(out, mobiread.TOCEntry{Title: entries[i], Target: entries[i+1], Parent: -1})
	}
	return out
}

func kindleMeta() Metadata {
	return Metadata{Identifier: "urn:uuid:9a4c2f8e-1d3b-4c6a-8f0e-2b7d5e1a9c34", Title: "Kopshti i të tjerëve", Languages: []string{"sq"}}
}

func convertKindle(t *testing.T, book *mobiread.Book) (*mobiText, *Document) {
	t.Helper()
	meta := kindleMeta()
	tx := analyseMOBI(book, meta, ReadOptions{})
	return tx, convertMOBIBook(tx, meta)
}

func sectionTitles(d *Document) []string {
	var out []string
	for _, s := range d.AllSections() {
		out = append(out, s.Kind.ID+":"+s.TitleText)
	}
	return out
}

func long(word string) string { return strings.Repeat(word+" ", 400) }

func TestKindleNotesWithBacklinks(t *testing.T) {
	book := kindleBook(t, []string{
		`<h1 id="c1">Kapitulli i parë</h1><p>Tekst<sup><a id="r1" href="#n1">1</a></sup> më tej, dhe<a id="r2" href="#n2">2</a> përsëri.</p>`,
		`<section role="doc-endnotes"><h1 id="sh">Shënime</h1>` +
			`<p id="n1"><a href="#r1">1</a>. Shënimi i parë.</p>` +
			`<p id="n2"><a href="#r2">2</a>. Shënimi i dytë.</p></section>`,
	}, toc("Kapitulli i parë", "c1", "Shënime", "sh"))
	_, doc := convertKindle(t, book)

	if len(doc.Notes) != 2 {
		t.Fatalf("%d notes, want 2", len(doc.Notes))
	}
	if got := InlineText(doc.Notes[0].Blocks[0].(*Paragraph).Content); got != "Shënimi i parë." {
		t.Errorf("first note reads %q", got)
	}
	if got := strings.Join(sectionTitles(doc), "|"); got != "chapter:Kapitulli i parë" {
		t.Errorf("sections %s: the emptied notes division must go", got)
	}
	var refs []int
	forEachSectionInline(doc.Sections[0], func(in Inline) {
		if r, ok := in.(*NoteRef); ok {
			refs = append(refs, r.Number)
		}
		if s, ok := in.(*Styled); ok && s.Tag == "sup" {
			t.Errorf("a reference kept its superscript wrapper")
		}
	})
	if len(refs) != 2 || refs[0] != 1 || refs[1] != 2 {
		t.Errorf("references %v", refs)
	}
}

func TestKindleNotesByNumber(t *testing.T) {
	book := kindleBook(t, []string{
		`<h1 id="c1">Kreu</h1><p>Fjala<a href="#fn2">[2]</a> dhe një <a href="#c2">lidhje</a>.</p><h1 id="c2">Kreu tjetër</h1><p>Tekst.</p>`,
		`<div class="notes"><p id="fn2">[2] Shënim pa lidhje kthimi.</p></div>`,
	}, toc("Kreu", "c1", "Kreu tjetër", "c2"))
	_, doc := convertKindle(t, book)
	if len(doc.Notes) != 1 {
		t.Fatalf("%d notes, want 1: a numbered passage is a note, a worded link is not", len(doc.Notes))
	}
	if got := InlineText(doc.Notes[0].Blocks[0].(*Paragraph).Content); got != "Shënim pa lidhje kthimi." {
		t.Errorf("note reads %q", got)
	}
}

func TestKindleLeavesOutPrintPages(t *testing.T) {
	book := kindleBook(t, []string{
		`<p>Kopshti i të tjerëve</p><p>Arta Kodra</p>` +
			`<hr data-pagebreak=""/>` +
			`<p>© 2024 Botuesi. ISBN 978-9928-0-0000-0. Të gjitha të drejtat të rezervuara.</p>` +
			`<hr data-pagebreak=""/>` +
			`<p>Përmbajtja</p><p><a href="#k1">Kapitulli 1</a></p><p><a href="#k2">Kapitulli 2</a></p><p><a href="#k3">Kapitulli 3</a></p>` +
			`<hr data-pagebreak=""/>` +
			`<h2 id="k1">Kapitulli 1</h2><p>` + long("fjalë") + `</p>` +
			`<hr data-pagebreak=""/>` +
			`<h2 id="k2">Kapitulli 2</h2><p>` + long("tekst") + `</p>` +
			`<hr data-pagebreak=""/>` +
			`<h2 id="k3">Kapitulli 3</h2><p>` + long("libër") + `</p>`,
	}, toc("Kapitulli 1", "k1", "Kapitulli 2", "k2", "Kapitulli 3", "k3"))
	tx, doc := convertKindle(t, book)

	reasons := map[string]int{}
	for _, e := range tx.report.excluded {
		reasons[e.reason]++
	}
	if reasons[mobiExcludedTitle] != 1 || reasons[mobiExcludedCopyright] != 1 || reasons[mobiExcludedContents] != 1 {
		t.Errorf("left out %v", reasons)
	}
	if got := strings.Join(sectionTitles(doc), "|"); got != "chapter:Kapitulli 1|chapter:Kapitulli 2|chapter:Kapitulli 3" {
		t.Errorf("sections %s", got)
	}
	rep := mobiManuscriptReport(tx)
	if !rep.Buildable {
		t.Errorf("not buildable: %+v", rep.Findings)
	}
	for _, code := range []string{CodeMOBITitlePages, CodeMOBICopyrightPages, CodeMOBIContentsPages} {
		if !hasFinding(rep.Findings, code) {
			t.Errorf("no %s finding", code)
		}
	}
}

func hasFinding(fs []Finding, code string) bool {
	for _, f := range fs {
		if f.Code == code {
			return true
		}
	}
	return false
}

// A Mobipocket book made by Calibre has no headings: its chapter titles are
// paragraphs set large, and only the table of contents says what they are.
func TestKindleDivisionsFromTheContents(t *testing.T) {
	book := kindleBook(t, []string{
		`<span id="a1"></span><p align="center"><font size="7">KAPITULLI I</font><br/><br/><font size="7">Nisja</font></p><p>` + long("tekst") + `</p>` +
			`<hr data-pagebreak=""/>` +
			`<span id="a2"></span><p align="center"><font size="7">KAPITULLI II</font></p><p>` + long("fjalë") + `</p>` +
			`<hr data-pagebreak=""/>` +
			`<span id="a3"></span><p>` + long("pa titull") + `</p>`,
	}, toc("KAPITULLI I. Nisja", "a1", "KAPITULLI II", "a2", "Pasthënie", "a3"))
	tx, doc := convertKindle(t, book)
	got := sectionTitles(doc)
	want := []string{"chapter:KAPITULLI I Nisja", "chapter:KAPITULLI II", "afterword:Pasthënie"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("sections %q, want %q", got, want)
	}
	if len(tx.report.fromContents) != 1 || tx.report.fromContents[0] != "Pasthënie" {
		t.Errorf("titles from the contents %q", tx.report.fromContents)
	}
}

func TestKindlePartsAndChapters(t *testing.T) {
	book := kindleBook(t, []string{
		`<section role="doc-dedication"><span id="d"></span><p>Për ata që lexojnë.</p></section>`,
		`<h2 id="p1">Pjesa e parë</h2>`,
		`<h3 id="c1">Kapitulli 1</h3><p>` + long("fjalë") + `</p><h4>Një nënndarje</h4><p>Tekst.</p>`,
		`<h3 id="c2">Kapitulli 2</h3><p>` + long("fjalë") + `</p>`,
		`<h2 id="p2">Pjesa e dytë</h2>`,
		`<h3 id="c3">Kapitulli 3</h3><p>` + long("fjalë") + `</p>`,
		`<h2 id="ps">Pasthënie</h2><p>` + long("fund") + `</p>`,
	}, toc("Dedikimi", "d", "Pjesa e parë", "p1", "Kapitulli 1", "c1", "Kapitulli 2", "c2", "Pjesa e dytë", "p2", "Kapitulli 3", "c3", "Pasthënie", "ps"))
	_, doc := convertKindle(t, book)

	var top []string
	for _, s := range doc.Sections {
		top = append(top, s.Kind.ID+":"+s.TitleText)
	}
	want := "dedication:|part:Pjesa e parë|part:Pjesa e dytë|afterword:Pasthënie"
	if got := strings.Join(top, "|"); got != want {
		t.Fatalf("top level %s, want %s", got, want)
	}
	if n := len(doc.Sections[1].Children); n != 2 {
		t.Errorf("the first part holds %d chapters, want 2", n)
	}
	var headings []string
	ForEachBlock(doc.Sections[1].Children[0].Blocks, func(b Block) {
		if h, ok := b.(*Heading); ok {
			headings = append(headings, InlineText(h.Content))
		}
	})
	if len(headings) != 1 || headings[0] != "Një nënndarje" {
		t.Errorf("headings inside the chapter %q", headings)
	}
}

func TestKindleHeadingGroups(t *testing.T) {
	book := kindleBook(t, []string{
		`<section role="doc-chapter"><hgroup><h2 id="c1">I</h2><p>Në hanin e Admiralit</p></hgroup><p>` + long("tekst") + `</p></section>`,
		`<section role="doc-chapter"><hgroup><h2 id="c2">II</h2><p>Qeni i Zi</p></hgroup><p>` + long("tekst") + `</p></section>`,
	}, toc("I", "c1", "II", "c2"))
	_, doc := convertKindle(t, book)
	s := doc.Sections[0]
	if s.TitleText != "I" || InlineText(s.Subtitle) != "Në hanin e Admiralit" {
		t.Fatalf("title %q subtitle %q", s.TitleText, InlineText(s.Subtitle))
	}
	if len(s.Blocks) != 1 {
		t.Errorf("the subtitle was placed again as text: %d blocks", len(s.Blocks))
	}
}

func TestKindleVerse(t *testing.T) {
	book := kindleBook(t, []string{
		// Marked as a poem.
		`<h2 id="v1">Kënga</h2><div class="poem"><div class="stanza"><span class="i0">Rreshti i parë<br/></span><span class="i2">rreshti i dytë</span></div>` +
			`<div class="stanza"><span class="i0">Strofa e dytë<br/></span><span class="i0">mbaron këtu</span></div></div>`,
		// No markup left, only the shape.
		`<h2 id="v2">Pa shenja</h2><p><span>Një rresht i shkurtër</span><br/><span>dhe një tjetër</span></p><p><span>Strofa tjetër</span><br/><span>me dy rreshta</span></p>`,
		// Prose with one line break stays prose.
		`<h2 id="v3">Prozë</h2><p>Tiranë, mars 2016<br/>` + long("tekst") + `</p><p>` + long("fjalë") + `</p>`,
	}, toc("Kënga", "v1", "Pa shenja", "v2", "Prozë", "v3"))
	_, doc := convertKindle(t, book)
	kinds := sectionTitles(doc)
	if strings.Join(kinds, "|") != "poem:Kënga|poem:Pa shenja|chapter:Prozë" {
		t.Fatalf("sections %q", kinds)
	}
	v := doc.Sections[0].Blocks[0].(*Verse)
	if len(v.Stanzas) != 2 || len(v.Stanzas[0]) != 2 || v.Stanzas[0][1].Indent != 1 {
		t.Errorf("poem %+v", v.Stanzas)
	}
	if got := InlineText(v.Stanzas[0][1].Content); got != "rreshti i dytë" {
		t.Errorf("second line %q", got)
	}
}

func TestKindlePreformattedKeepsItsLinesAndNotes(t *testing.T) {
	book := kindleBook(t, []string{
		`<h2 id="c">Mbishkrimi</h2><pre>     Atë që dhamë, e kemi;
     atë që lamë, e humbëm. <a id="r" href="#n">1</a>
</pre><p>` + long("tekst") + `</p><p id="n"><a href="#r">1</a>. Mbi një varr.</p>`,
	}, toc("Mbishkrimi", "c"))
	_, doc := convertKindle(t, book)
	if len(doc.Notes) != 1 {
		t.Fatalf("%d notes", len(doc.Notes))
	}
	p := doc.Sections[0].Blocks[0].(*Paragraph)
	breaks, refs := 0, 0
	for _, in := range p.Content {
		switch in.(type) {
		case *LineBreak:
			breaks++
		case *NoteRef:
			refs++
		}
	}
	if breaks != 1 || refs != 1 {
		t.Errorf("%d breaks and %d references in %q", breaks, refs, InlineText(p.Content))
	}
	if strings.Contains(InlineText(p.Content), "     ") {
		t.Errorf("the layout spaces stayed: %q", InlineText(p.Content))
	}
}

func TestKindleFigures(t *testing.T) {
	book := kindleBook(t, []string{
		`<h2 id="c">Kapitulli</h2><p>Tekst.</p>` +
			`<div class="figcenter"><img src="image00001.png" alt="Harta e Shqipërisë"/><div class="caption"><p>Harta</p><p>1913</p></div></div>` +
			`<h2 id="d">Tjetri<img src="image00002.png" alt=""/></h2><p>Tekst.</p>`,
	}, toc("Kapitulli", "c", "Tjetri", "d"))
	book.Resources["image00001.png"] = &mobiread.Resource{Name: "image00001.png", MediaType: "image/png", Data: []byte("\x89PNG\r\n\x1a\n")}
	book.Resources["image00002.png"] = &mobiread.Resource{Name: "image00002.png", MediaType: "image/png", Data: []byte("\x89PNG\r\n\x1a\n")}
	_, doc := convertKindle(t, book)
	fig, ok := doc.Sections[0].Blocks[1].(*Figure)
	if !ok {
		t.Fatalf("block %T, want a figure", doc.Sections[0].Blocks[1])
	}
	if fig.Alt != "Harta e Shqipërisë" || InlineText(fig.Caption) != "Harta 1913" {
		t.Errorf("figure alt %q caption %q", fig.Alt, InlineText(fig.Caption))
	}
	second := doc.Sections[1]
	if second.TitleText != "Tjetri" {
		t.Errorf("the picture stayed in the title: %q", second.TitleText)
	}
	if _, ok := second.Blocks[0].(*Figure); !ok {
		t.Errorf("the title's picture is not under it: %T", second.Blocks[0])
	}
	if len(doc.Media) != 2 {
		t.Errorf("%d pictures carried, want 2", len(doc.Media))
	}
}

func TestKindleInternalLinksAreResolved(t *testing.T) {
	book := kindleBook(t, []string{
		`<h2 id="c1">Kapitulli 1</h2><p>Shihni <a href="#ref">më poshtë</a> dhe <a href="#gone">atje</a>.</p>`,
		`<h2 id="c2">Kapitulli 2</h2><p>Tekst.</p><p id="ref">Këtu.</p>`,
	}, toc("Kapitulli 1", "c1", "Kapitulli 2", "c2"))
	_, doc := convertKindle(t, book)
	files, err := Assemble(doc, AssembleOptions{Now: time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	var one, two string
	for _, f := range files {
		switch {
		case strings.HasSuffix(f.Path, "chapter-1.xhtml"):
			one = string(f.Data)
		case strings.HasSuffix(f.Path, "chapter-2.xhtml"):
			two = string(f.Data)
		}
	}
	if !strings.Contains(one, `<a href="chapter-2.xhtml#ref-1">më poshtë</a>`) {
		t.Errorf("the link does not point into the other document:\n%s", one)
	}
	if strings.Contains(one, `href="#`) || !strings.Contains(one, "dhe atje.") {
		t.Errorf("a link to nowhere was kept:\n%s", one)
	}
	if !strings.Contains(two, `<p><span id="ref-1"></span>Këtu.</p>`) {
		t.Errorf("the target has no anchor:\n%s", two)
	}
}

func TestKindleNoHeadingsIsBlocking(t *testing.T) {
	book := kindleBook(t, []string{`<p>` + long("tekst") + `</p>`}, nil)
	rep := mobiManuscriptReport(analyseMOBI(book, kindleMeta(), ReadOptions{}))
	if rep.Buildable || !hasFinding(rep.Findings, CodeNoHeadings) || !hasFinding(rep.Findings, CodeMOBIContentsMissing) {
		t.Fatalf("report %+v", rep)
	}
}

func TestKindleReadErrors(t *testing.T) {
	cases := map[error]string{
		mobiread.ErrEncrypted:    CodeMOBIEncrypted,
		mobiread.ErrPrintReplica: CodeMOBIPrintReplica,
		mobiread.ErrNotMOBI:      CodeMOBIUnreadable,
	}
	for err, code := range cases {
		rep := mobiReadError(err)
		if rep.Buildable || rep.Format != FormatMOBI || rep.Findings[0].Code != code {
			t.Errorf("%v: %+v", err, rep)
		}
	}
}

func TestSourceFormatKindle(t *testing.T) {
	for name, want := range map[string]string{
		"libri.mobi": FormatMOBI, "Libri.AZW3": FormatMOBI, "libri.prc": FormatMOBI,
		"libri.azw": "", "libri.kfx": "", "libri.docx": FormatDOCX, "libri.pdf": FormatPDF,
	} {
		if got := SourceFormat(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}
