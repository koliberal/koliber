package ebook

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A one-pixel PNG, so tests carry a real image without a fixture file.
var tinyPNG = []byte{
	0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D,
	0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xDE, 0x00, 0x00, 0x00,
	0x0C, 0x49, 0x44, 0x41, 0x54, 0x08, 0xD7, 0x63, 0x60, 0x60, 0x60, 0x00,
	0x00, 0x00, 0x04, 0x00, 0x01, 0x27, 0x34, 0x27, 0x0A, 0x00, 0x00, 0x00,
	0x00, 0x49, 0x45, 0x4E, 0x44, 0xAE, 0x42, 0x60, 0x82,
}

// richDocument builds a book that exercises every construct the contract can
// produce, so one EPUBCheck run covers the whole surface.
func richDocument() *Document {
	chapter := SectionKindByID("chapter")
	foreword := SectionKindByID("foreword")
	part := SectionKindByID("part")
	poem := SectionKindByID("poem")
	appendix := SectionKindByID("appendix")

	d := &Document{
		Meta: Metadata{
			Identifier: "0f8fad5b-d9cb-469f-a165-70867728950e",
			ISBN:       "978-3-16-148410-0",
			Title:      "Prova e Kolibrit",
			Subtitle:   "Një libër për të provuar çdo pjesë",
			Languages:  []string{"sq", "en"},
			Contributors: []Contributor{
				{Name: "Ismail Kadare", Role: RoleAuthor, FileAs: "Kadare, Ismail"},
				{Name: "Robert Elsie", Role: RoleTranslator},
				{Name: "Një Redaktore", Role: RoleEditor},
				{Name: "Një Ilustruese", Role: RoleIllustrator},
				{Name: "Një Piktor", Role: RoleCoverArtist},
			},
			Publisher:       "Botime Kolibër",
			PublicationDate: "2026-09-10",
			Description:     "Një libër prove me çdo strukturë që mjeti di të prodhojë.",
			Rights:          "Të gjitha të drejtat e rezervuara.",
			Subjects:        []string{"Letërsi shqipe", "Roman"},
			CopyrightHolder: "Botime Kolibër",
			CopyrightYear:   "2026",
			Dedication:      "Për ata që lexojnë.\nDhe për ata që presin.",
		},
		Notes: []*Note{
			{Number: 1, Blocks: []Block{para("Shënimi i parë, në fund të librit.")}},
			{Number: 2, Blocks: []Block{para("Shënimi i dytë.")}},
		},
		Media: []*Media{
			{Key: "img1", Filename: "figura-1.png", MediaType: "image/png", Data: tinyPNG},
		},
	}

	d.Sections = []*Section{
		{
			Kind:      foreword,
			Title:     text("Parathënie"),
			TitleText: "Parathënie",
			Blocks: []Block{
				&Paragraph{Content: []Inline{
					&Text{Value: "Një parathënie me një fjalë "},
					&Styled{Tag: "i", Lang: "la", Content: text("ad hoc")},
					&Text{Value: " dhe një shkurtim "},
					&Styled{Tag: "abbr", Content: text("p.sh.")},
					&Text{Value: ", plus një shënim"},
					&NoteRef{Number: 1},
					&Text{Value: "."},
				}},
				&Quote{EPUBType: "epigraph", Blocks: []Block{
					para("Një epigraf në krye të ndarjes."),
				}},
			},
		},
		{
			Kind:      part,
			Title:     text("Pjesa e parë"),
			TitleText: "Pjesa e parë",
			Children: []*Section{
				{
					Kind:      chapter,
					Title:     text("Kapitulli i parë"),
					TitleText: "Kapitulli i parë",
					Blocks: []Block{
						para("Paragrafi i parë i kapitullit."),
						&Rule{EPUBType: "transition"},
						para("Pas ndarjes së skenës."),
						&Heading{Level: 2, Content: text("Një nënndarje")},
						&Verse{Stanzas: [][]VerseLine{
							{
								{Content: text("O malet e Shqipërisë e ju o lisat' e gjata")},
								{Content: text("Fushat e gjera me lule, ju bregore t'pakta")},
							},
							{
								{Content: text("Strofa e dytë fillon këtu")},
								{Indent: 1, Content: text("me një varg të zhvendosur")},
							},
						}},
						&List{Items: [][]Block{
							{para("Pika e parë")},
							{para("Pika e dytë")},
						}},
						&List{Ordered: true, Start: 1, Items: [][]Block{
							{para("Hapi një")},
							{para("Hapi dy")},
						}},
						&Table{
							Caption: text("Një tabelë e vogël"),
							Head: []TableRow{{Cells: []TableCell{
								{Blocks: []Block{para("Kolona A")}},
								{Blocks: []Block{para("Kolona B")}},
							}}},
							Body: []TableRow{{Cells: []TableCell{
								{Blocks: []Block{para("1")}},
								{Blocks: []Block{para("2")}},
							}}},
						},
						&Figure{
							Source:  "figura-1.png",
							Alt:     "Një figurë prove me përshkrim të vërtetë",
							Caption: text("Legjenda e figurës"),
						},
					},
				},
				{
					Kind:      chapter,
					Title:     text("Kapitulli i dytë"),
					TitleText: "Kapitulli i dytë",
					Blocks: []Block{
						&Paragraph{Content: []Inline{
							&Text{Value: "Kapitulli i dytë me një shënim tjetër"},
							&NoteRef{Number: 2},
							&Text{Value: "."},
						}},
						&Quote{EPUBType: "z3998:letter", Blocks: []Block{
							para("I dashur mik,"),
							&Paragraph{Render: RenderSignature, Content: text("Yti, N.")},
						}},
						&Paragraph{Render: RenderPersona, Content: text("HAMLETI")},
						&Paragraph{Render: RenderStageDirection, Content: text("Hyn nga e majta.")},
					},
				},
				poemWithTranslation(poem),
			},
		},
		{
			Kind:      appendix,
			Title:     text("Shtojca A"),
			TitleText: "Shtojca A",
			Blocks:    []Block{para("Përmbajtja e shtojcës.")},
		},
	}
	return d
}

// poemWithTranslation is a poem of a bilingual edition, its translation set
// after it.
func poemWithTranslation(poem *SectionKind) *Section {
	s := &Section{
		Kind:      poem,
		Title:     text("Të kam pritur"),
		TitleText: "Të kam pritur",
		Blocks: []Block{
			&Verse{Standalone: true, Stanzas: [][]VerseLine{{
				{Content: text("Të kam pritur")},
				{Content: text("edhe atje")},
			}}},
		},
	}
	s.Children = []*Section{{
		Kind:          poem,
		Title:         text("I have looked for you"),
		TitleText:     "I have looked for you",
		TranslationOf: s,
		Lang:          "en",
		Blocks: []Block{
			&Verse{Standalone: true, Stanzas: [][]VerseLine{{
				{Content: text("I have looked for you")},
				{Content: text("even there")},
			}}},
		},
	}}
	return s
}

func assembleToTemp(t *testing.T, d *Document, opts AssembleOptions) string {
	t.Helper()
	files, err := Assemble(d, opts)
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	path := filepath.Join(t.TempDir(), "book.epub")
	if err := writeEPUBFile(path, files); err != nil {
		t.Fatalf("writeEPUBFile: %v", err)
	}
	return path
}

// TestAssembleValidatesWithEPUBCheck is the test that matters. A book this
// package produces has to be valid EPUB 3 according to the same tool the
// build gate uses, with no errors and no warnings.
func TestAssembleValidatesWithEPUBCheck(t *testing.T) {
	bin := epubcheckBinary()
	if bin == "" {
		t.Skip("epubcheck not installed; set EPUBCHECK_CMD or install epubcheck")
	}

	path := assembleToTemp(t, richDocument(), AssembleOptions{
		Cover:      &Cover{Data: tinyPNG, MediaType: "image/png", Filename: "cover.png"},
		Now:        time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC),
		Typography: true,
	})

	msgs := runEPUBCheck(t, bin, path)
	var bad []epubcheckMessage
	for _, m := range msgs {
		switch strings.ToUpper(m.Severity) {
		case "ERROR", "FATAL", "WARNING":
			bad = append(bad, m)
		}
	}
	if len(bad) > 0 {
		for _, m := range bad {
			loc := ""
			if len(m.Locations) > 0 {
				loc = m.Locations[0].Path
			}
			t.Errorf("EPUBCheck %s %s: %s (%s)", m.Severity, m.ID, m.Message, loc)
		}
	}
}

type epubcheckMessage struct {
	ID        string `json:"ID"`
	Severity  string `json:"severity"`
	Message   string `json:"message"`
	Locations []struct {
		Path string `json:"path"`
		Line int    `json:"line"`
	} `json:"locations"`
}

func epubcheckBinary() string {
	if c := strings.TrimSpace(os.Getenv("EPUBCHECK_CMD")); c != "" {
		return c
	}
	if p, err := exec.LookPath("epubcheck"); err == nil {
		return p
	}
	return ""
}

func runEPUBCheck(t *testing.T, bin, epubPath string) []epubcheckMessage {
	t.Helper()
	out := filepath.Join(t.TempDir(), "report.json")
	cmd := exec.Command(bin, epubPath, "--json", out, "--quiet")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	_ = cmd.Run() // a non-zero exit just means findings; the report is the truth

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("epubcheck produced no report: %v (stderr: %s)", err, stderr.String())
	}
	var report struct {
		Messages []epubcheckMessage `json:"messages"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatalf("parse epubcheck report: %v", err)
	}
	return report.Messages
}

// TestAssembleIsDeterministic asserts that the same input produces the same
// bytes. Determinism is what makes it possible to tell whether a rebuild
// actually changed the book.
func TestAssembleIsDeterministic(t *testing.T) {
	now := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	var first []byte
	for i := 0; i < 2; i++ {
		files, err := Assemble(richDocument(), AssembleOptions{Now: now, Typography: true})
		if err != nil {
			t.Fatalf("Assemble: %v", err)
		}
		var buf bytes.Buffer
		if err := writeContainer(&buf, files); err != nil {
			t.Fatalf("writeContainer: %v", err)
		}
		if i == 0 {
			first = buf.Bytes()
			continue
		}
		if !bytes.Equal(first, buf.Bytes()) {
			t.Fatalf("two builds of the same document differ: %d vs %d bytes", len(first), buf.Len())
		}
	}
}

// TestMimetypeIsFirstAndStored guards the OCF rule that is easiest to break
// and hardest to diagnose.
func TestMimetypeIsFirstAndStored(t *testing.T) {
	files, err := Assemble(richDocument(), AssembleOptions{})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	var buf bytes.Buffer
	if err := writeContainer(&buf, files); err != nil {
		t.Fatalf("writeContainer: %v", err)
	}
	raw := buf.Bytes()

	// The mimetype entry must sit at offset 0 with its content at 38, stored
	// uncompressed, with no extra field.
	if got := string(raw[30:38]); got != "mimetype" {
		t.Fatalf("first entry is %q, want mimetype", got)
	}
	if got := string(raw[38 : 38+len(mimetypeEPUB)]); got != mimetypeEPUB {
		t.Fatalf("mimetype content is %q", got)
	}
	if method := uint16(raw[8]) | uint16(raw[9])<<8; method != 0 {
		t.Fatalf("mimetype compression method is %d, want 0 (stored)", method)
	}
	if extraLen := uint16(raw[28]) | uint16(raw[29])<<8; extraLen != 0 {
		t.Fatalf("mimetype entry has a %d byte extra field, want none", extraLen)
	}
}

// documentFor returns one assembled content document by filename.
func documentFor(t *testing.T, files []containerFile, name string) string {
	t.Helper()
	for _, f := range files {
		if f.Path == "EPUB/text/"+name {
			return string(f.Data)
		}
	}
	t.Fatalf("the book has no %s", name)
	return ""
}

func fullyCreditedDocument() *Document {
	d := richDocument()
	d.Meta.Publisher = "Botime Kolibër"
	d.Meta.PublicationDate = "2026-03-01"
	d.Meta.CopyrightHolder = "Ylli Molla"
	d.Meta.CopyrightYear = "2026"
	d.Meta.Rights = "Të gjitha të drejtat e rezervuara."
	return d
}

// TestEndnoteBacklinkDrawsAsText asserts the return arrow asks for its text
// form: bare, iOS draws ↩ as a colour emoji when the book's font lacks it.
func TestEndnoteBacklinkDrawsAsText(t *testing.T) {
	files, err := Assemble(richDocument(), AssembleOptions{})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	page := documentFor(t, files, "endnotes.xhtml")
	if strings.Count(page, `role="doc-backlink"`) == 0 {
		t.Fatalf("the endnotes have no backlink\n%s", page)
	}
	if strings.Count(page, "↩&#xFE0E;</a>") != strings.Count(page, `role="doc-backlink"`) {
		t.Errorf("a backlink arrow lacks the text presentation selector\n%s", page)
	}
}

// TestTitlePageIsComposed asserts the title page reads the way a printed one
// does, and that its semantics sit on the paragraphs rather than on spans
// inside them, which is what lets the stylesheet space them.
func TestTitlePageIsComposed(t *testing.T) {
	files, err := Assemble(fullyCreditedDocument(), AssembleOptions{})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	page := documentFor(t, files, "titlepage.xhtml")

	for _, want := range []string{
		`<h1 epub:type="fulltitle">Prova e Kolibrit</h1>`,
		`<p epub:type="subtitle">`,
		`<p epub:type="z3998:author">Ismail Kadare</p>`,
		`<p class="contributor">Përkthyer nga `,
		`<p class="publisher">Botime Kolibër</p>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the title page is missing %q\n%s", want, page)
		}
	}
}

// TestRightsPageCarriesThePublicationFacts asserts the rights page holds what
// a printed copyright page holds.
func TestRightsPageCarriesThePublicationFacts(t *testing.T) {
	files, err := Assemble(fullyCreditedDocument(), AssembleOptions{})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	page := documentFor(t, files, "imprint.xhtml")

	for _, want := range []string{
		`z3998:publication-name">Prova e Kolibrit`,
		`z3998:author">Ismail Kadare`,
		"Përkthyer nga Robert Elsie",
		"Kopertina: Një Piktor",
		"Botim digjital",
		"Botuar nga Botime Kolibër, 2026.",
		"© 2026 Ylli Molla",
		"Të gjitha të drejtat e rezervuara.",
		"ISBN 9783161484100",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the rights page is missing %q\n%s", want, page)
		}
	}
}

// TestRightsPageOmitsWhatIsNotSupplied asserts the page is never padded with
// blank or half-filled lines.
func TestRightsPageOmitsWhatIsNotSupplied(t *testing.T) {
	d := richDocument()
	d.Meta = Metadata{
		Identifier: d.Meta.Identifier,
		Title:      "Vetëm titulli",
		Languages:  []string{"sq"},
	}
	files, err := Assemble(d, AssembleOptions{})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	page := documentFor(t, files, "imprint.xhtml")

	for _, unwanted := range []string{"©", "ISBN", "Botuar nga", "Përkthyer"} {
		if strings.Contains(page, unwanted) {
			t.Errorf("the rights page shows %q with nothing to say\n%s", unwanted, page)
		}
	}
	if !strings.Contains(page, "Botim digjital") {
		t.Error("the rights page should still state the edition")
	}
}

// TestGeneratedPagesDoNotCreditKolibër is a deliberate guard. The book is the
// publisher's, and nothing the assembler writes advertises the tool that made
// it.
func TestGeneratedPagesDoNotCreditKolibër(t *testing.T) {
	d := fullyCreditedDocument()
	// Neutral details, so the only thing that could trip this is the
	// assembler crediting itself. A book or publisher genuinely named
	// Kolibër is a legitimate mention and would make the guard useless.
	d.Meta.Title = "Një libër"
	d.Meta.Publisher = "Botime Tjetër"
	d.Meta.CopyrightHolder = "Dikush"
	files, err := Assemble(d, AssembleOptions{})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	for _, f := range files {
		if !strings.HasPrefix(f.Path, "EPUB/text/") && f.Path != "EPUB/content.opf" && f.Path != "EPUB/nav.xhtml" {
			continue
		}
		for _, banned := range []string{"Kolibër", "Kolibri", "Koliber"} {
			if strings.Contains(string(f.Data), banned) {
				t.Errorf("%s mentions %q; the generated pages must not credit the tool", f.Path, banned)
			}
		}
	}
}

// TestPoemAndItsTranslation asserts the shape of a poem in a bilingual
// collection: an <article> that is the poem, its stanzas with no blockquote
// around them, and its translation a document of its own right after it, in
// its own language, titled one level down and left out of the contents.
func TestPoemAndItsTranslation(t *testing.T) {
	files, err := Assemble(richDocument(), AssembleOptions{Now: time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	doc := documentFor(t, files, "poem-1.xhtml")
	for _, want := range []string{
		`<article id="poem-1" epub:type="z3998:poem">`,
		`<h3 epub:type="title">Të kam pritur</h3>`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("poem document lacks %s:\n%s", want, doc)
		}
	}
	if strings.Contains(doc, "<blockquote") || strings.Contains(doc, "I have looked for you") {
		t.Errorf("the poem's document holds a quotation or its translation:\n%s", doc)
	}
	tr := documentFor(t, files, "poem-1-en.xhtml")
	for _, want := range []string{
		`xml:lang="en" lang="en"`,
		`<article id="poem-1-en" epub:type="z3998:poem">`,
		`<h4 epub:type="title">I have looked for you</h4>`,
	} {
		if !strings.Contains(tr, want) {
			t.Errorf("translation document lacks %s:\n%s", want, tr)
		}
	}
	var opf, nav string
	for _, f := range files {
		switch {
		case strings.HasSuffix(f.Path, "content.opf"):
			opf = string(f.Data)
		case strings.HasSuffix(f.Path, "nav.xhtml"):
			nav = string(f.Data)
		}
	}
	if i, j := strings.Index(opf, `idref="text-poem-1"`), strings.Index(opf, `idref="text-poem-1-en"`); i < 0 || j < i {
		t.Errorf("the translation does not follow its poem in the spine:\n%s", opf)
	}
	if strings.Contains(nav, "poem-1-en.xhtml") {
		t.Errorf("the translation is listed in the contents:\n%s", nav)
	}
	if !strings.Contains(opf, "<dc:language>sq</dc:language>") || !strings.Contains(opf, "<dc:language>en</dc:language>") {
		t.Errorf("the package names one language of two:\n%s", opf)
	}
}

// The catalogue takes a built book's languages from its package document,
// in order, the book's own first.
func TestDeclaredLanguagesReadsEveryLanguageInOrder(t *testing.T) {
	path := assembleToTemp(t, richDocument(), AssembleOptions{})
	got, err := DeclaredLanguages(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "sq,en" {
		t.Fatalf("declared languages = %v, want sq, en", got)
	}
}
