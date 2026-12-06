package ebook

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/koliberal/koliber/ebook/epubread"
	"github.com/koliberal/koliber/ebook/mobiread"
)

// writeEPUB packs the files given into an EPUB on disk.
func writeEPUB(t *testing.T, files map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "libri.epub")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for _, name := range append([]string{"mimetype"}, sortedKeys(files)...) {
		body := files[name]
		if name == "mimetype" {
			body = "application/epub+zip"
		}
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func sortedKeys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	// Order does not matter to a reader; a fixed one keeps the test's file
	// the same from run to run.
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func layoutEPUB(spineDocs string, extraMeta string) map[string]string {
	return map[string]string{
		"META-INF/container.xml": `<?xml version="1.0"?><container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">` +
			`<rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`,
		"OEBPS/content.opf": `<?xml version="1.0"?><package version="2.0" xmlns="http://www.idpf.org/2007/opf" unique-identifier="id">` +
			`<metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Kopshti i të tjerëve</dc:title><dc:language>en-GB</dc:language>` +
			`<dc:identifier id="id">x</dc:identifier>` + extraMeta + `</metadata>` +
			`<manifest><item id="t" href="libri.xhtml" media-type="application/xhtml+xml"/>` +
			`<item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/><item id="css" href="css/s.css" media-type="text/css"/></manifest>` +
			`<spine toc="ncx"><itemref idref="t"/></spine></package>`,
		"OEBPS/toc.ncx": `<?xml version="1.0"?><ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1"><navMap>` +
			`<navPoint id="n" playOrder="1"><navLabel><text>Kopshti i të tjerëve</text></navLabel><content src="libri.xhtml"/></navPoint></navMap></ncx>`,
		"OEBPS/css/s.css": layoutSheet,
		"OEBPS/libri.xhtml": `<?xml version="1.0" encoding="UTF-8"?><html xmlns="http://www.w3.org/1999/xhtml"><head><title/>` +
			`<link href="css/s.css" rel="stylesheet" type="text/css"/></head><body xml:lang="en-GB"><div class="frame">` + spineDocs + `</div></body></html>`,
	}
}

// An EPUB exported from a layout program is read as its Kindle export is:
// titles from the type they are set in, the same check, the same book.
func TestEPUBFromALayoutProgram(t *testing.T) {
	path := writeEPUB(t, layoutEPUB(
		`<p class="title">Kreu i parë</p><p class="t">`+long("tekst")+`</p>`+
			`<p class="title">Kreu i dytë</p><p class="t">Fjala e <span class="it">pjerrët</span><a id="x"/> vijon. `+long("fjalë")+`</p>`, ""))

	rep, err := CheckSource(context.Background(), path, kindleMeta(), "", ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Buildable || rep.Format != FormatEPUB {
		t.Fatalf("report %+v", rep)
	}
	if !hasFinding(rep.Findings, CodeMOBITitlesFromLayout) || !hasFinding(rep.Findings, CodeMOBIContentsMissing) {
		t.Errorf("findings %+v", rep.Findings)
	}

	tx, err := readEPUB(path, kindleMeta(), ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	doc := convertMOBIBook(tx, kindleMeta())
	if got := strings.Join(sectionTitles(doc), "|"); got != "chapter:Kreu i parë|chapter:Kreu i dytë" {
		t.Fatalf("sections %s", got)
	}
	second := doc.Sections[1].Blocks[0].(*Paragraph)
	if _, ok := second.Content[1].(*Styled); !ok || !strings.HasPrefix(InlineText(second.Content), "Fjala e pjerrët vijon.") {
		t.Errorf("the paragraph reads %q, %#v", firstN(InlineText(second.Content), 40), second.Content[1])
	}
}

func TestEPUBReadErrors(t *testing.T) {
	cases := map[error]string{
		epubread.ErrEncrypted:   CodeEPUBEncrypted,
		epubread.ErrFixedLayout: CodeEPUBFixedLayout,
		epubread.ErrNotEPUB:     CodeEPUBUnreadable,
	}
	for err, code := range cases {
		rep := epubReadError(err)
		if rep.Buildable || rep.Format != FormatEPUB || rep.Findings[0].Code != code {
			t.Errorf("%v: %+v", err, rep)
		}
	}

	fixed := writeEPUB(t, layoutEPUB(`<p>Tekst.</p>`, `<meta property="rendition:layout">pre-paginated</meta>`))
	rep, err := CheckSource(context.Background(), fixed, kindleMeta(), "", ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Buildable || !hasFinding(rep.Findings, CodeEPUBFixedLayout) {
		t.Errorf("a fixed-layout book: %+v", rep)
	}
}

// An upload does not take an EPUB; the build reads one.
func TestEPUBIsABuildFormatOnly(t *testing.T) {
	if got := SourceFormat("libri.epub"); got != "" {
		t.Errorf("SourceFormat = %q", got)
	}
	for name, want := range map[string]string{"libri.epub": FormatEPUB, "Libri.EPUB": FormatEPUB, "libri.mobi": FormatMOBI, "libri.docx": FormatDOCX, "libri.txt": ""} {
		if got := buildFormat(name); got != want {
			t.Errorf("%s: buildFormat = %q, want %q", name, got, want)
		}
	}
}

// The cover a file carries is left out when the publisher says it is not
// the book's.
func TestNoFileCover(t *testing.T) {
	book := kindleBook(t, []string{`<h2 id="a">Kreu</h2><p>` + long("tekst") + `</p><h2>Kreu tjetër</h2><p>` + long("fjalë") + `</p>`}, nil)
	book.Cover = &mobiread.Resource{Name: "1.png", MediaType: "image/png", Data: []byte("\x89PNG\r\n\x1a\n")}
	tx := analyseMOBI(book, kindleMeta(), ReadOptions{})
	if mobiCover(tx) == nil || !hasFinding(mobiManuscriptReport(tx).Findings, CodeMOBICoverFromFile) {
		t.Error("the file's cover is not offered")
	}
	tx.reading.NoFileCover = true
	if mobiCover(tx) != nil || hasFinding(mobiManuscriptReport(tx).Findings, CodeMOBICoverFromFile) {
		t.Error("the file's cover is kept against the publisher's word")
	}
}
