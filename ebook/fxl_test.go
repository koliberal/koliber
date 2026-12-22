package ebook

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormalizeLayout(t *testing.T) {
	cases := map[string]string{
		"":              LayoutReflowable,
		"reflowable":    LayoutReflowable,
		"REFLOWABLE":    LayoutReflowable,
		"fixed":         LayoutFixed,
		"FXL":           LayoutFixed,
		"fixed-layout":  LayoutFixed,
		"pre-paginated": LayoutFixed,
		"invalid":       "",
	}
	for in, want := range cases {
		if got := NormalizeLayout(in); got != want {
			t.Errorf("NormalizeLayout(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParsePDFBox(t *testing.T) {
	dict := `25 0 obj <</MediaBox[0 0 560.74 569.244]/TrimBox[29.5039 29.5039 539.74 539.74]>>`
	mb, ok := parsePDFBox(dict, reMediaBox)
	if !ok || mb.x0 != 0 || mb.x1 != 560.74 || mb.y1 != 569.244 {
		t.Fatalf("MediaBox parsed as %+v, ok=%v", mb, ok)
	}
	tb, ok := parsePDFBox(dict, reTrimBox)
	if !ok || tb.x0 != 29.5039 || tb.y1 != 539.74 {
		t.Fatalf("TrimBox parsed as %+v, ok=%v", tb, ok)
	}
}

// writeMinimalTestPDF builds a valid 2-page PDF (page 1 with TrimBox + text,
// page 2 blank/no text) without external tools so FXL tests run anywhere
// mutool is installed.
func writeMinimalTestPDF(t *testing.T, includeText bool) string {
	t.Helper()
	var buf bytes.Buffer
	var offsets []int
	writeObj := func(id int, body string) {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", id, body)
	}

	buf.WriteString("%PDF-1.4\n")
	writeObj(1, `<</Type/Catalog/Pages 2 0 R>>`)
	writeObj(2, `<</Type/Pages/Kids[3 0 R 4 0 R]/Count 2>>`)
	// Page 1: MediaBox 0 0 440 640, TrimBox 20 20 420 620 (400x600 trim!)
	writeObj(3, `<</Type/Page/Parent 2 0 R/MediaBox[0 0 440 640]/TrimBox[20 20 420 620]/Resources<</Font<</F1 5 0 R>>>>/Contents 6 0 R>>`)
	// Page 2: Landscape spread (800x500), no text
	writeObj(4, `<</Type/Page/Parent 2 0 R/MediaBox[0 0 800 500]/Resources<<>>/Contents 7 0 R>>`)
	writeObj(5, `<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>`)
	stream1 := "0.9 0.95 1 rg 20 20 400 600 re f\n"
	if includeText {
		stream1 += "0 0 0 rg BT /F1 18 Tf 70 520 Td (Pershendetje Koliber) Tj 0 -24 Td (Rreshti i dyte) Tj ET\n"
	}
	writeObj(6, fmt.Sprintf("<</Length %d>>\nstream\n%sendstream", len(stream1), stream1))
	stream2 := "0.2 0.4 0.7 rg 0 0 800 500 re f\n"
	writeObj(7, fmt.Sprintf("<</Length %d>>\nstream\n%sendstream", len(stream2), stream2))

	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)

	path := filepath.Join(t.TempDir(), "sample.pdf")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write test pdf: %v", err)
	}
	return path
}

func TestBuildPDFFixedLayoutEndToEnd(t *testing.T) {
	if _, err := exec.LookPath(mutoolCommand("")); err != nil {
		t.Skip("mutool not installed")
	}
	bin := epubcheckBinary()
	if bin == "" {
		t.Skip("epubcheck not installed")
	}

	pdfPath := writeMinimalTestPDF(t, true)
	meta := Metadata{
		Identifier:      "11111111-2222-4333-8444-555555555555",
		Title:           "Libër me Faqosje Fikse",
		Languages:       []string{"sq"},
		Publisher:       "Albas",
		PublicationDate: "2025",
		Contributors:    []Contributor{{Name: "Rita Petro", Role: RoleAuthor}},
	}

	// CheckSource in fixed mode should succeed and report 2 pages + words.
	ms, err := CheckSource(context.Background(), pdfPath, meta, "", ReadOptions{Layout: LayoutFixed})
	if err != nil {
		t.Fatalf("CheckSource(fixed): %v", err)
	}
	if !ms.Buildable || ms.Stats.Images != 2 || ms.Stats.Words < 2 {
		t.Fatalf("CheckSource(fixed) unexpected report: %+v", ms)
	}

	outPath := filepath.Join(t.TempDir(), "fxl.epub")
	res, err := Build(context.Background(), BuildRequest{
		SourcePath: pdfPath,
		Meta:       meta,
		OutputPath: outPath,
		WorkDir:    t.TempDir(),
		Reading:    ReadOptions{Layout: LayoutFixed, FXLDPI: 100},
		Now:        time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Build(fixed): %v", err)
	}
	if !res.OK {
		t.Fatalf("Build(fixed) not OK: stage=%s err=%s spec=%+v output=%+v", res.FailedStage, res.Error, res.Spec, res.Output)
	}
	for _, s := range res.Spec {
		if strings.EqualFold(s.Severity, "ERROR") || strings.EqualFold(s.Severity, "FATAL") || strings.EqualFold(s.Severity, "WARNING") {
			t.Errorf("EPUBCheck %s %s: %s (%s)", s.Severity, s.Code, s.Message, s.File)
		}
	}

	// Inspect generated EPUB contents.
	zr, err := zip.OpenReader(outPath)
	if err != nil {
		t.Fatalf("open fxl epub: %v", err)
	}
	defer zr.Close()

	readZip := func(name string) string {
		t.Helper()
		for _, f := range zr.File {
			if f.Name == name {
				rc, err := f.Open()
				if err != nil {
					t.Fatalf("open %s: %v", name, err)
				}
				defer rc.Close()
				var b bytes.Buffer
				_, _ = b.ReadFrom(rc)
				return b.String()
			}
		}
		t.Fatalf("missing zip entry %s", name)
		return ""
	}

	opf := readZip("EPUB/content.opf")
	for _, want := range []string{
		`<meta property="rendition:layout">pre-paginated</meta>`,
		`<meta property="rendition:spread">auto</meta>`,
		`properties="cover-image"`,
		`properties="page-spread-right"`,
		`properties="rendition:page-spread-center"`,
	} {
		if !strings.Contains(opf, want) {
			t.Errorf("content.opf missing %s\n%s", want, opf)
		}
	}
	if strings.Contains(opf, `properties="svg"`) {
		t.Errorf("HTML FXL pages should not declare properties=\"svg\":\n%s", opf)
	}

	p1 := readZip("EPUB/text/page-0001.xhtml")
	for _, want := range []string{
		`class="page-img"`,
		`src="../images/page-0001.jpg"`,
		`aria-hidden="true"`,
		`class="text-layer"`,
		`<p><span style="`,
		`Pershendetje Koliber`,
		`Rreshti i dyte`,
	} {
		if !strings.Contains(p1, want) {
			t.Errorf("page 1 missing %q:\n%s", want, p1)
		}
	}
	if strings.Contains(p1, "<svg") {
		t.Errorf("page 1 should use HTML overlay instead of SVG:\n%s", p1)
	}

	p2 := readZip("EPUB/text/page-0002.xhtml")
	if strings.Contains(p2, `class="text-layer"`) {
		t.Errorf("blank image page 2 should not have text-layer:\n%s", p2)
	}
	if strings.Contains(p2, `aria-hidden="true"`) {
		t.Errorf("image-only page 2 should expose alt text instead of aria-hidden:\n%s", p2)
	}

	nav := readZip("EPUB/nav.xhtml")
	if !strings.Contains(nav, `epub:type="page-list"`) {
		t.Errorf("nav.xhtml missing page-list:\n%s", nav)
	}
}

func TestCheckPDFFixedLayoutImageOnlyIsBuildable(t *testing.T) {
	if _, err := exec.LookPath(mutoolCommand("")); err != nil {
		t.Skip("mutool not installed")
	}
	pdfPath := writeMinimalTestPDF(t, false)
	ms, err := CheckSource(context.Background(), pdfPath, Metadata{Title: "Skanuar"}, "", ReadOptions{Layout: LayoutFixed})
	if err != nil {
		t.Fatalf("CheckSource(fixed image-only): %v", err)
	}
	if !ms.Buildable {
		t.Fatalf("image-only PDF must be buildable in fixed layout: %+v", ms)
	}
	foundInfo := false
	for _, f := range ms.Findings {
		if f.Code == CodePDFFixedLayoutNoText && f.Severity == SeverityInfo {
			foundInfo = true
		}
	}
	if !foundInfo {
		t.Errorf("expected info finding %s, got %+v", CodePDFFixedLayoutNoText, ms.Findings)
	}
}
