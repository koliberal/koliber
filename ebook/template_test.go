package ebook

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTemplateStylesAreAllRecognised is the guarantee that the Word template
// and the converter cannot drift: every style a publisher can apply from the
// template means something to the converter.
func TestTemplateStylesAreAllRecognised(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteWordTemplate(&buf); err != nil {
		t.Fatalf("WriteWordTemplate: %v", err)
	}
	styles := readTemplatePart(t, buf.Bytes(), "word/styles.xml")

	names := ContractStyleNames()
	if len(names) == 0 {
		t.Fatal("the contract lists no styles")
	}

	for _, name := range names {
		if !strings.Contains(styles, `w:val="`+xmlEscape(name)+`"`) {
			t.Errorf("%q is in the contract but the template does not define it", name)
		}
		if !IsKnownStyle(name) {
			t.Errorf("the template defines %q but the converter does not recognise it", name)
		}
	}
}

// TestEverySemanticIsReachableFromTheTemplate asserts the contract offers a
// style for every division and every block rendering the converter can
// produce. A semantic with no style is a semantic no publisher can ever ask
// for.
func TestEverySemanticIsReachableFromTheTemplate(t *testing.T) {
	offered := map[string]bool{}
	for _, name := range ContractStyleNames() {
		if k, ok := SectionKindForStyle(name); ok {
			offered["section:"+k.ID] = true
		}
		if k, ok := BlockKindForStyle(name); ok {
			offered["block:"+k.ID] = true
		}
		if k, ok := InlineKindForStyle(name); ok {
			offered["inline:"+k.ID] = true
		}
	}

	// Chapters come from Word's own Heading 1, the generated divisions are
	// written by the assembler, "opening" is where text that preceded the
	// first heading is put, "closing" is an untitled text a print PDF sets
	// after its last piece, and "colophon" is a print edition's copyright
	// page kept where it closes the book. None of them needs a template
	// style.
	generated := map[string]bool{
		"chapter": true, "cover": true, "titlepage": true,
		"imprint": true, "endnotes": true, "loi": true, "opening": true,
		"closing": true, "colophon": true,
		// A note on the author or the translator is named by its heading's
		// words under Word's own Heading 1, as a chapter is, and a list of
		// the author's books is read off a Kindle book's page.
		"biographical-note": true, "published-works": true,
	}
	for i := range sectionKinds {
		id := sectionKinds[i].ID
		if generated[id] {
			continue
		}
		if !offered["section:"+id] {
			t.Errorf("no template style produces the %s division", id)
		}
	}

	for i := range blockKinds {
		id := blockKinds[i].ID
		// The chapter epigraph shares the epigraph style; position decides.
		if id == "epigraph-block" {
			continue
		}
		if !offered["block:"+id] {
			t.Errorf("no template style produces the %s block", id)
		}
	}
}

// TestTemplateSectionStylesKeepTheirNames guards the one constraint the whole
// contract rests on: a section style must set its outline level directly and
// must not inherit from a Heading style, or pandoc flattens it and the
// division becomes indistinguishable from a chapter.
func TestTemplateSectionStylesKeepTheirNames(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteWordTemplate(&buf); err != nil {
		t.Fatalf("WriteWordTemplate: %v", err)
	}
	styles := readTemplatePart(t, buf.Bytes(), "word/styles.xml")

	for _, block := range strings.Split(styles, "<w:style ") {
		if !strings.Contains(block, `<w:outlineLvl`) {
			continue
		}
		if strings.Contains(block, `w:name w:val="heading `) {
			continue // Word's own headings, which are meant to inherit.
		}
		if strings.Contains(block, `<w:basedOn w:val="Heading`) {
			name := between(block, `<w:name w:val="`, `"`)
			t.Errorf("section style %q is based on a Heading style; its name would be lost on conversion", name)
		}
	}
}

// TestTemplateRoundTripsThroughTheConverter is the end-to-end guarantee: a
// document written on the template, converted, produces the semantics the
// contract promises.
func TestTemplateRoundTripsThroughTheConverter(t *testing.T) {
	requirePandoc(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "template.dotx")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteWordTemplate(f); err != nil {
		t.Fatal(err)
	}
	f.Close()

	// Pandoc reads a .dotx as it reads a .docx: it is the same format.
	docx := filepath.Join(dir, "template.docx")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(docx, data, 0o644); err != nil {
		t.Fatal(err)
	}

	doc, err := ConvertDOCX(context.Background(), docx, Metadata{
		Identifier: "0f8fad5b-d9cb-469f-a165-70867728950e",
		Title:      "Shablloni",
		Languages:  []string{"sq"},
	}, ConvertOptions{WorkDir: filepath.Join(dir, "work")})
	if err != nil {
		t.Fatalf("ConvertDOCX: %v", err)
	}

	// Nothing in the template may come back as an unrecognised style: the
	// template defines only styles the contract knows.
	for _, u := range doc.Report.Unknown {
		t.Errorf("the template uses %q, which the converter does not recognise", u.Name)
	}

	// The section styles must have produced real divisions.
	kinds := map[string]bool{}
	for _, s := range doc.AllSections() {
		kinds[s.Kind.ID] = true
	}
	for _, want := range []string{"foreword", "appendix", "glossary", "epilogue", "dedication"} {
		if !kinds[want] {
			t.Errorf("the template's %s style did not produce a %s division", want, want)
		}
	}
}

func readTemplatePart(t *testing.T, data []byte, name string) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("template is not a valid zip: %v", err)
	}
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		var buf bytes.Buffer
		if _, err := buf.ReadFrom(rc); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	t.Fatalf("the template has no %s", name)
	return ""
}

func between(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	s = s[i+len(start):]
	j := strings.Index(s, end)
	if j < 0 {
		return s
	}
	return s[:j]
}
