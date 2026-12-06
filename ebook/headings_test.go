package ebook

import (
	"strings"
	"testing"
	"time"
)

func TestSplitLabelOrdinal(t *testing.T) {
	cases := []struct {
		in             string
		label, ordinal string
		name           string
		roman          bool
		ok             bool
	}{
		{"Kapitulli i parë", "Kapitulli", "i parë", "", false, true},
		{"Kreu II. Fillimi i Komitetit", "Kreu", "II", "Fillimi i Komitetit", true, true},
		{"Pjesa e dytë", "Pjesa", "e dytë", "", false, true},
		{"Libri I", "Libri", "I", "", true, true},
		{"Chapter 3", "Chapter", "3", "", false, true},
		{"Kapitulli i tretë: Si nisi", "Kapitulli", "i tretë", "Si nisi", false, true},
		{"Kapitulli 12 – Lufta", "Kapitulli", "12", "Lufta", false, true},
		{"Kreu II Fillimi", "Kreu", "II", "Fillimi", true, true},
		{"KREU II FILLIMI", "KREU", "II", "FILLIMI", true, true},
		{"KAPITULLI I PARË.", "KAPITULLI", "I PARË", "", false, true},
		// A name with a number's shape is still a name.
		{"Pjesa e parë e librit", "", "", "", false, false},
		{"PJESA E PARË E LIBRIT", "", "", "", false, false},
		{"Dita e parë", "", "", "", false, false},
		{"Libri i Jobit", "", "", "", false, false},
		{"Kapitujt e mjerimit", "", "", "", false, false},
		{"Hyrje", "", "", "", false, false},
	}
	for _, tc := range cases {
		sp, ok := splitLabelOrdinal(tc.in, isAllCaps(tc.in))
		if ok != tc.ok {
			t.Errorf("%q: split %v, want %v", tc.in, ok, tc.ok)
			continue
		}
		if !ok {
			continue
		}
		name := tc.in[sp.rest:]
		if sp.label != tc.label || sp.ordinal != tc.ordinal || name != tc.name || sp.roman != tc.roman {
			t.Errorf("%q: got %q / %q / %q (roman %v), want %q / %q / %q (roman %v)",
				tc.in, sp.label, sp.ordinal, name, sp.roman, tc.label, tc.ordinal, tc.name, tc.roman)
		}
	}
}

// TestNumberOnlyHeadingsFold asserts the two ways a manuscript writes a
// numbered chapter both end as one title: a number heading over a name
// heading inside the chapter, and two chapter headings in a row.
func TestNumberOnlyHeadingsFold(t *testing.T) {
	chapter := SectionKindByID("chapter")
	d := &Document{
		Meta: Metadata{Identifier: "x", Title: "T", Languages: []string{"sq"}},
		Sections: []*Section{
			{Kind: chapter, Title: text("Kapitulli i parë"), Blocks: []Block{
				&Heading{Level: 3, Content: text("Fillimi")},
				para("Teksti i parë."),
			}},
			{Kind: chapter, Title: text("KREU II")},
			{Kind: chapter, Title: text("Lufta"), Blocks: []Block{para("Teksti i dytë.")}},
		},
	}
	splitDivisionLabels(d)

	if len(d.Sections) != 2 {
		t.Fatalf("got %d chapters, want 2", len(d.Sections))
	}
	first, second := d.Sections[0], d.Sections[1]
	if InlineText(first.Title) != "Fillimi" || InlineText(first.Ordinal) != "i parë" || len(first.Blocks) != 1 {
		t.Errorf("first chapter: title %q, ordinal %q, %d blocks", InlineText(first.Title), InlineText(first.Ordinal), len(first.Blocks))
	}
	if InlineText(second.Title) != "Lufta" || InlineText(second.Label) != "KREU" || !second.OrdinalRoman {
		t.Errorf("second chapter: title %q, label %q", InlineText(second.Title), InlineText(second.Label))
	}
	if got := divisionNavText(first); got != "Kapitulli i parë: Fillimi" {
		t.Errorf("nav text: %q", got)
	}
}

// TestRenderedHeadingsFollowTheClassics builds a book and reads the markup a
// reader's system will see: hgroups, label and ordinal, headers, footers,
// letters, verse dashes, figure and table classes, a part on its own page.
func TestRenderedHeadingsFollowTheClassics(t *testing.T) {
	files, err := Assemble(classicsDocument(), AssembleOptions{Now: time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC), Typography: true})
	if err != nil {
		t.Fatal(err)
	}
	checkClassicsMarkup(t, files)
}

// TestClassicsMarkupValidates runs the same book through EPUBCheck: every
// structure above has to be valid EPUB 3, with no errors and no warnings.
func TestClassicsMarkupValidates(t *testing.T) {
	bin := epubcheckBinary()
	if bin == "" {
		t.Skip("epubcheck not installed")
	}
	path := assembleToTemp(t, classicsDocument(), AssembleOptions{
		Now: time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC), Typography: true,
	})
	for _, m := range runEPUBCheck(t, bin, path) {
		switch strings.ToUpper(m.Severity) {
		case "ERROR", "FATAL", "WARNING":
			loc := ""
			if len(m.Locations) > 0 {
				loc = m.Locations[0].Path
			}
			t.Errorf("EPUBCheck %s %s: %s (%s)", m.Severity, m.ID, m.Message, loc)
		}
	}
}

func classicsDocument() *Document {
	chapter := SectionKindByID("chapter")
	part := SectionKindByID("part")
	preface := SectionKindByID("preface")
	d := &Document{
		Meta: Metadata{Identifier: "0f8fad5b-d9cb-469f-a165-70867728950e", Title: "Prova", Languages: []string{"sq"}},
		Media: []*Media{
			{Key: "img1", Filename: "figura-1.png", MediaType: "image/png", Data: tinyPNG},
		},
	}
	d.Sections = []*Section{
		{Kind: preface, Title: text("Parathënie"), Blocks: []Block{
			para("Teksti i parathënies."),
			&Paragraph{Render: RenderDateline, Content: text("Tiranë, mars 2016")},
			&Paragraph{Render: RenderSignature, Content: text("Autori")},
		}},
		{Kind: part, Title: text("PJESA E PARË"), Children: []*Section{
			{Kind: chapter, Title: text("Kreu II. Fillimi i Komitetit"), Subtitle: text("Një nëntitull"), Blocks: []Block{
				&Quote{EPUBType: "epigraph", Blocks: []Block{para("Një epigraf."), &Cite{Content: text("Autori")}}},
				para("Teksti i kapitullit, me Komitetin."),
				&Heading{Level: 3, Content: text("Një nënndarje")},
				&Verse{Stanzas: [][]VerseLine{{
					{Content: text("— Ku shkon?")},
					{Indent: 1, Content: text("pyeti ai")},
				}}},
				&Quote{EPUBType: "z3998:letter", Blocks: []Block{
					&Paragraph{Render: RenderDateline, Content: text("Korçë, 1906")},
					&Paragraph{Render: RenderSalutation, Content: text("I dashur mik,")},
					para("Trupi i letrës."),
					&Paragraph{Render: RenderSignature, Content: text("Yti")},
					&Paragraph{Render: RenderPostscript, Content: text("P.S. Të fala.")},
				}},
				&Paragraph{Content: []Inline{&Styled{Tag: "span", Class: "smallcaps", Content: text("Kapitale")}}},
				&Table{
					Head: []TableRow{{Cells: []TableCell{{Blocks: []Block{para("Viti")}}, {Align: "right", Blocks: []Block{para("Shuma")}}}}},
					Body: []TableRow{{Cells: []TableCell{{Blocks: []Block{para("1967")}}, {Align: "right", Blocks: []Block{para("738 000")}}}}},
				},
				&Figure{Source: "figura-1.png", Alt: "Një figurë", Caption: text("Legjenda")},
			}},
		}},
	}
	return d
}

func checkClassicsMarkup(t *testing.T, files []containerFile) {
	t.Helper()
	partDoc := fileText(t, files, "EPUB/text/part-1.xhtml")
	if strings.Contains(partDoc, "Fillimi i Komitetit") {
		t.Error("the part's document repeats its chapters")
	}
	if !strings.Contains(partDoc, `<h2 epub:type="title"><span epub:type="se:label">Pjesa</span> <span epub:type="z3998:ordinal">e parë</span></h2>`) {
		t.Errorf("the part's title is not a label and an ordinal:\n%s", partDoc)
	}
	if !strings.Contains(partDoc, `se: https://standardebooks.org/vocab/1.0`) {
		t.Error("the se: prefix is not declared where it is used")
	}

	ch := fileText(t, files, "EPUB/text/chapter-1.xhtml")
	for _, want := range []string{
		"<header>\n\t\t\t\t<hgroup>",
		`<h3><span epub:type="se:label">Kreu</span> <span epub:type="z3998:ordinal z3998:roman">II</span></h3>`,
		`<p epub:type="title">Fillimi i Komitetit</p>`,
		`<p epub:type="subtitle">Një nëntitull</p>`,
		`<blockquote epub:type="epigraph" role="doc-epigraph">`,
		"</header>",
		`<h4 id="h-nje-nenndarje">Një nënndarje</h4>`,
		`<span><span class="dash">— </span>Ku shkon?</span>`,
		`<span class="i1">pyeti ai</span>`,
		`<header role="presentation">`,
		`<p epub:type="se:letter.dateline">Korçë, 1906</p>`,
		`<p epub:type="z3998:salutation">I dashur mik,</p>`,
		`<footer role="presentation">`,
		`<p epub:type="z3998:sender z3998:signature">Yti</p>`,
		"</footer>\n\t\t\t\t<p epub:type=\"z3998:postscript\">",
		`<span class="smallcaps">Kapitale</span>`,
		`<th class="align-right" scope="col">Shuma</th>`,
		`<td class="align-right">738`,
		`<figure id="fig-nje-figure" class="illustration">`,
	} {
		if !strings.Contains(ch, want) {
			t.Errorf("chapter is missing %q", want)
		}
	}
	if t.Failed() {
		t.Log(ch)
	}

	pref := fileText(t, files, "EPUB/text/preface.xhtml")
	if !strings.Contains(pref, "<footer>\n\t\t\t\t<p>Tiranë, mars 2016</p>\n\t\t\t\t<p epub:type=\"z3998:signature\">Autori</p>\n\t\t\t</footer>") {
		t.Errorf("the preface does not sign off in a footer:\n%s", pref)
	}

	nav := fileText(t, files, "EPUB/nav.xhtml")
	for _, want := range []string{
		`<a href="text/part-1.xhtml">Pjesa e parë</a>`,
		`<li><a href="text/chapter-1.xhtml">Kreu II: Fillimi i Komitetit</a></li>`,
		`epub:type="preface"`,
		"<h2>Pikat e referimit</h2>",
	} {
		if !strings.Contains(nav, want) {
			t.Errorf("nav is missing %q:\n%s", want, nav)
		}
	}
	if strings.Contains(nav, "#h-nje-nenndarje") {
		t.Error("a chapter inside a part lists its sections, a third level Apple Books flattens")
	}

	loi := fileText(t, files, "EPUB/text/loi.xhtml")
	if !strings.Contains(loi, `href="chapter-1.xhtml#fig-nje-figure"`) {
		t.Errorf("the list of illustrations does not link the figure:\n%s", loi)
	}

	if opts := fileText(t, files, "META-INF/com.apple.ibooks.display-options.xml"); !strings.Contains(opts, `<option name="specified-fonts">true</option>`) {
		t.Error("Apple Books is not told the fonts are deliberate")
	}
}

// TestContentsListSectionsOfABookWithoutParts asserts the second level of the
// contents is the chapter's sections when there are no parts.
func TestContentsListSectionsOfABookWithoutParts(t *testing.T) {
	chapter := SectionKindByID("chapter")
	d := &Document{
		Meta: Metadata{Identifier: "x", Title: "T", Languages: []string{"sq"}},
		Sections: []*Section{{Kind: chapter, Title: text("HYRJE"), Blocks: []Block{
			para("Teksti."),
			&Heading{Level: 3, Content: text("KRONOLOGJI.")},
			para("Më shumë tekst."),
			&Heading{Level: 4, Content: text("Më thellë")},
		}}},
	}
	files, err := Assemble(d, AssembleOptions{Typography: true})
	if err != nil {
		t.Fatal(err)
	}
	nav := fileText(t, files, "EPUB/nav.xhtml")
	if !strings.Contains(nav, `<a href="text/chapter-1.xhtml">Hyrje</a>`) {
		t.Errorf("the capitals of the chapter title were not set as a sentence:\n%s", nav)
	}
	if !strings.Contains(nav, `<li><a href="text/chapter-1.xhtml#h-kronologji">Kronologji</a></li>`) {
		t.Errorf("the chapter's section is not listed under it:\n%s", nav)
	}
	if strings.Contains(nav, "Më thellë") {
		t.Error("a third level of headings reached the contents")
	}
}

func TestPartsByLabel(t *testing.T) {
	for _, c := range []struct {
		titles []string
		want   bool
	}{
		{[]string{"Parathënie", "Pjesa e parë", "Përdhjerja", "Pjesa e dytë"}, true},
		{[]string{"LIBRI I", "KREU I"}, true},
		// A story in parts numbers sections of a chapter.
		{[]string{"Zemra që padit", "Putra e Majmunit", "Pjesa II", "Pjesa III"}, false},
		{[]string{"Pjesa e dytë", "Kreu"}, false},
		{[]string{"Dita e parë", "Dita e dytë"}, false},
	} {
		if got := partsByLabel(c.titles); got != c.want {
			t.Errorf("partsByLabel(%q) = %v, want %v", c.titles, got, c.want)
		}
	}
}
