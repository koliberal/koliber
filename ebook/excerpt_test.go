package ebook

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/koliberal/koliber/ebook/pdfread"
)

// TestTitlePageNamesTheWorkAndWhere asserts the kind of work sits under the
// title and the place and year under the publisher, which is where a
// cataloguer reads them.
func TestTitlePageNamesTheWorkAndWhere(t *testing.T) {
	d := fullyCreditedDocument()
	d.Meta.WorkForm = "roman"
	d.Meta.PublicationPlace = "Tiranë"
	files, err := Assemble(d, AssembleOptions{})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	title := documentFor(t, files, "titlepage.xhtml")
	for _, want := range []string{
		`<p class="work-form">roman</p>`,
		`<p class="publisher">Botime Kolibër</p>`,
		`<p class="place">Tiranë, 2026</p>`,
	} {
		if !strings.Contains(title, want) {
			t.Errorf("the title page is missing %q\n%s", want, title)
		}
	}
	if !strings.Contains(documentFor(t, files, "imprint.xhtml"), "Botuar nga Botime Kolibër, Tiranë, 2026.") {
		t.Error("the rights page does not name the place of publication")
	}
}

// TestRightsPageNamesPriorEditions asserts a book brought out before lists
// its prior editions in order, under who publishes it now.
func TestRightsPageNamesPriorEditions(t *testing.T) {
	d := fullyCreditedDocument()
	d.Meta.PriorEditions = []PriorEdition{
		{Publisher: "Botimet Shembull", Year: "1978"},
		{Publisher: "Onufri", Year: "2003"},
		{Publisher: "Toena"},
	}
	files, err := Assemble(d, AssembleOptions{})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	page := documentFor(t, files, "imprint.xhtml")
	now := strings.Index(page, "Botuar nga Botime Kolibër, 2026.")
	first := strings.Index(page, "Botuar për herë të parë nga Botimet Shembull, 1978.")
	second := strings.Index(page, "Botimi i dytë nga Onufri, 2003.")
	third := strings.Index(page, "Botimi i tretë nga Toena.")
	if now < 0 || first < 0 || second < 0 || third < 0 || !(now < first && first < second && second < third) {
		t.Errorf("the rights page should name the prior editions in order after the present one\n%s", page)
	}

	// Entries without a publisher are skipped and do not advance the edition number.
	m := Metadata{PriorEditions: []PriorEdition{
		{Publisher: "", Year: "1970"},
		{Publisher: "Botimet Shembull"},
		{Publisher: "Onufri", Year: "2003"},
	}}
	wantSq := []string{
		"Botuar për herë të parë nga Botimet Shembull.",
		"Botimi i dytë nga Onufri, 2003.",
	}
	if got := priorEditionLines(m, newLocale("sq")); !reflect.DeepEqual(got, wantSq) {
		t.Errorf("priorEditionLines(sq) = %q, want %q", got, wantSq)
	}
	wantEn := []string{
		"First published by Botimet Shembull.",
		"Second edition by Onufri, 2003.",
	}
	if got := priorEditionLines(m, newLocale("en")); !reflect.DeepEqual(got, wantEn) {
		t.Errorf("priorEditionLines(en) = %q, want %q", got, wantEn)
	}

	// Higher ordinals in both Albanian and English.
	sq := newLocale("sq")
	for n, want := range map[int]string{
		1:  "Botuar për herë të parë nga",
		2:  "Botimi i dytë nga",
		4:  "Botimi i katërt nga",
		10: "Botimi i dhjetë nga",
		11: "Botimi i 11-të nga",
		14: "Botimi i 14-të nga",
		24: "Botimi i 24-t nga",
	} {
		if got := sq.priorEditionPrefix(n); got != want {
			t.Errorf("sq.priorEditionPrefix(%d) = %q, want %q", n, got, want)
		}
	}
	en := newLocale("en")
	for n, want := range map[int]string{
		1:  "First published by",
		2:  "Second edition by",
		3:  "Third edition by",
		10: "Tenth edition by",
		11: "11th edition by",
		12: "12th edition by",
		13: "13th edition by",
		21: "21st edition by",
		22: "22nd edition by",
		23: "23rd edition by",
		24: "24th edition by",
	} {
		if got := en.priorEditionPrefix(n); got != want {
			t.Errorf("en.priorEditionPrefix(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestPublicationLine(t *testing.T) {
	L := newLocale("sq")
	for _, tc := range []struct {
		publisher, place, date, want string
	}{
		{"Botuesi Tjetër", "Tiranë", "2026-01-01", "Botuar nga Botuesi Tjetër, Tiranë, 2026."},
		{"Botuesi Tjetër", "", "2026-01-01", "Botuar nga Botuesi Tjetër, 2026."},
		{"Botuesi Tjetër", "Tiranë", "", "Botuar nga Botuesi Tjetër, Tiranë."},
		{"Botuesi Tjetër", "", "", "Botuar nga Botuesi Tjetër."},
		{"", "Tiranë", "2026-01-01", "Tiranë, 2026."},
		{"", "", "2026-01-01", "Botuar për herë të parë 2026."},
		{"", "", "", ""},
	} {
		m := Metadata{Publisher: tc.publisher, PublicationPlace: tc.place, PublicationDate: tc.date}
		if got := publicationLine(m, L); got != tc.want {
			t.Errorf("publicationLine(%q, %q, %q) = %q, want %q", tc.publisher, tc.place, tc.date, got, tc.want)
		}
	}
}

// TestPrintTextPages asserts the excerpt of a print PDF starts where the text
// does and passes over the print edition's own pages and the blank ones.
func TestPrintTextPages(t *testing.T) {
	rep := pdfread.Report{
		Pages:      40,
		TextStart:  7,
		Excluded:   []pdfread.ExcludedPage{{Page: 1}, {Page: 3}, {Page: 5}, {Page: 9}},
		BlankPages: []int{2, 4, 8, 12},
	}
	want := []int{7, 10, 11, 13, 14, 15, 16, 17, 18, 19}
	if got := printTextPages(rep, 10); !reflect.DeepEqual(got, want) {
		t.Errorf("printTextPages = %v, want %v", got, want)
	}
	rep.Pages = 11
	if got := printTextPages(rep, 10); !reflect.DeepEqual(got, []int{7, 10, 11}) {
		t.Errorf("a short book gives what it has, got %v", got)
	}
	if got := printTextPages(pdfread.Report{Pages: 20}, 10); got != nil {
		t.Errorf("a PDF with no running text has no excerpt, got %v", got)
	}
}

// testEPUB is a package document and its content documents, by path.
type testEPUB struct {
	opf   string
	files map[string]string
}

func (e testEPUB) zip(t *testing.T) *zip.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	write := func(name, data string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	write("mimetype", "application/epub+zip")
	write("META-INF/container.xml", `<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container" version="1.0"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`)
	write("OEBPS/content.opf", e.opf)
	for name, data := range e.files {
		write(name, data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return zr
}

func xhtmlDoc(bodyAttrs, body string) string {
	return `<?xml version="1.0" encoding="utf-8"?><html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><head><title>x</title></head><body` + bodyAttrs + `>` + body + `</body></html>`
}

func opfWith(version string, names []string, guide string) string {
	var manifest, spine strings.Builder
	for i, n := range names {
		id := "i" + string(rune('a'+i))
		manifest.WriteString(`<item id="` + id + `" href="` + n + `" media-type="application/xhtml+xml"/>`)
		spine.WriteString(`<itemref idref="` + id + `"/>`)
	}
	return `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="` + version + `"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>T</dc:title></metadata><manifest>` +
		manifest.String() + `</manifest><spine>` + spine.String() + `</spine>` + guide + `</package>`
}

func startOf(t *testing.T, e testEPUB) string {
	t.Helper()
	pkg, err := readEPUBPackage(e.zip(t))
	if err != nil {
		t.Fatalf("readEPUBPackage: %v", err)
	}
	i := pkg.textStart()
	if i < 0 {
		return ""
	}
	return path.Base(pkg.byID[pkg.spine[i].IDRef].Path)
}

// TestTextStartOfAnAssembledBook asserts books koliber assembles start at the
// first division after the generated pages.
func TestTextStartOfAnAssembledBook(t *testing.T) {
	d := fullyCreditedDocument()
	d.Meta.Dedication = "Për ata që lexojnë."
	files, err := Assemble(d, AssembleOptions{})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	var buf bytes.Buffer
	if err := writeContainer(&buf, files); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := readEPUBPackage(zr)
	if err != nil {
		t.Fatal(err)
	}
	i := pkg.textStart()
	if i < 0 {
		t.Fatal("no text found in an assembled book")
	}
	// The rich document opens with a foreword, after the title page, the
	// rights page and the dedication.
	if got := path.Base(pkg.byID[pkg.spine[i].IDRef].Path); got != "foreword.xhtml" {
		t.Errorf("the excerpt starts at %s, want foreword.xhtml", got)
	}
}

func TestTextStartBySemantics(t *testing.T) {
	for _, tc := range []struct {
		name string
		epub testEPUB
		want string
	}{
		{
			name: "epub:type on the body and the first section",
			epub: testEPUB{
				opf: opfWith("3.0", []string{"a.xhtml", "b.xhtml", "c.xhtml", "d.xhtml"}, ""),
				files: map[string]string{
					"OEBPS/a.xhtml": xhtmlDoc(` epub:type="cover"`, `<img src="c.jpg" alt=""/>`),
					"OEBPS/b.xhtml": xhtmlDoc(` epub:type="frontmatter"`, `<section epub:type="titlepage"><h1>T</h1></section>`),
					"OEBPS/c.xhtml": xhtmlDoc(``, `<section role="doc-dedication"><p>Për ty.</p></section>`),
					"OEBPS/d.xhtml": xhtmlDoc(` epub:type="bodymatter"`, `<section epub:type="chapter"><p>Fillimi.</p></section>`),
				},
			},
			want: "d.xhtml",
		},
		{
			name: "a preface before the declared start of the text is text",
			epub: testEPUB{
				opf: opfWith("3.0", []string{"a.xhtml", "b.xhtml", "c.xhtml"}, `<guide><reference type="text" href="c.xhtml"/></guide>`),
				files: map[string]string{
					"OEBPS/a.xhtml": xhtmlDoc(``, `<p>Faqja e titullit</p>`),
					"OEBPS/b.xhtml": xhtmlDoc(``, `<section epub:type="preface"><p>Parathënie.</p></section>`),
					"OEBPS/c.xhtml": xhtmlDoc(``, `<p>Kapitulli.</p>`),
				},
			},
			want: "b.xhtml",
		},
		{
			name: "an EPUB 2 guide marks the title page and the start",
			epub: testEPUB{
				opf: opfWith("2.0", []string{"p1.html", "p2.html", "p3.html"}, `<guide><reference type="title-page" href="p1.html"/><reference type="copyright-page" href="p2.html"/><reference type="text" href="p3.html#start"/></guide>`),
				files: map[string]string{
					"OEBPS/p1.html": xhtmlDoc(``, `<p>T</p>`),
					"OEBPS/p2.html": xhtmlDoc(``, `<p>© 2026</p>`),
					"OEBPS/p3.html": xhtmlDoc(``, `<p>Kapitulli.</p>`),
				},
			},
			want: "p3.html",
		},
		{
			name: "no semantics at all: file names",
			epub: testEPUB{
				opf: opfWith("3.0", []string{"cover.xhtml", "titlepage.xhtml", "copyright.xhtml", "ch01.xhtml"}, ""),
				files: map[string]string{
					"OEBPS/cover.xhtml":     xhtmlDoc(``, `<img src="c.jpg" alt=""/>`),
					"OEBPS/titlepage.xhtml": xhtmlDoc(``, `<p>T</p>`),
					"OEBPS/copyright.xhtml": xhtmlDoc(``, `<p>© 2026</p>`),
					"OEBPS/ch01.xhtml":      xhtmlDoc(``, `<p>Kapitulli.</p>`),
				},
			},
			want: "ch01.xhtml",
		},
		{
			name: "landmarks in the navigation document",
			epub: testEPUB{
				opf: `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata/><manifest>` +
					`<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>` +
					`<item id="a" href="text/one.xhtml" media-type="application/xhtml+xml"/>` +
					`<item id="b" href="text/two.xhtml" media-type="application/xhtml+xml"/>` +
					`</manifest><spine><itemref idref="nav"/><itemref idref="a"/><itemref idref="b"/></spine></package>`,
				files: map[string]string{
					"OEBPS/nav.xhtml":      xhtmlDoc(``, `<nav epub:type="toc"><ol><li><a href="text/two.xhtml">2</a></li></ol></nav><nav epub:type="landmarks"><ol><li><a epub:type="copyright-page" href="text/one.xhtml">©</a></li></ol></nav>`),
					"OEBPS/text/one.xhtml": xhtmlDoc(``, `<p>© 2026</p>`),
					"OEBPS/text/two.xhtml": xhtmlDoc(``, `<p>Kapitulli.</p>`),
				},
			},
			want: "two.xhtml",
		},
		{
			name: "a book in one file",
			epub: testEPUB{
				opf: `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata/><manifest>` +
					`<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>` +
					`<item id="a" href="book.xhtml" media-type="application/xhtml+xml"/>` +
					`</manifest><spine><itemref idref="a"/></spine></package>`,
				files: map[string]string{
					"OEBPS/nav.xhtml":  xhtmlDoc(``, `<nav epub:type="landmarks"><ol><li><a epub:type="titlepage" href="book.xhtml#t">T</a></li><li><a epub:type="bodymatter" href="book.xhtml#c1">1</a></li></ol></nav>`),
					"OEBPS/book.xhtml": xhtmlDoc(``, `<section epub:type="titlepage"><h1>T</h1></section><section epub:type="chapter"><p>Kapitulli.</p></section>`),
				},
			},
			want: "book.xhtml",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := startOf(t, tc.epub); got != tc.want {
				t.Errorf("text starts at %q, want %q", got, tc.want)
			}
		})
	}
}

// TestProtectedEPUBIsRefused asserts a book whose text a DRM scheme encrypts
// is reported as such rather than laid out as noise.
func TestProtectedEPUBIsRefused(t *testing.T) {
	e := testEPUB{
		opf: opfWith("3.0", []string{"ch1.xhtml"}, ""),
		files: map[string]string{
			"OEBPS/ch1.xhtml":         "encrypted bytes",
			"META-INF/encryption.xml": `<?xml version="1.0"?><encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container" xmlns:enc="http://www.w3.org/2001/04/xmlenc#"><enc:EncryptedData><enc:EncryptionMethod Algorithm="http://www.w3.org/2001/04/xmlenc#aes256-cbc"/><enc:CipherData><enc:CipherReference URI="OEBPS/ch1.xhtml"/></enc:CipherData></enc:EncryptedData></encryption>`,
		},
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "book.epub")
	zr := e.zip(t)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		if err := zw.Copy(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	err := writeTextEPUB(src, filepath.Join(dir, "text.epub"))
	var ee *ExcerptError
	if !errors.As(err, &ee) || ee.Code != CodeExcerptProtected {
		t.Fatalf("writeTextEPUB = %v, want %s", err, CodeExcerptProtected)
	}
}

// TestBuildExcerpt is the whole excerpt from an assembled book: the title
// page, the rights page and the pages of text, in that order.
func TestBuildExcerpt(t *testing.T) {
	mutool, err := exec.LookPath("mutool")
	if err != nil {
		t.Skip("mutool not installed")
	}
	dir := t.TempDir()
	d := fullyCreditedDocument()
	d.Meta.WorkForm = "roman"
	d.Meta.PublicationPlace = "Tiranë"
	files, err := Assemble(d, AssembleOptions{})
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "book.epub")
	if err := writeEPUBFile(src, files); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "isbn.pdf")
	if err := BuildExcerpt(context.Background(), ExcerptRequest{
		SourcePath: src, Meta: d.Meta, OutputPath: out, WorkDir: filepath.Join(dir, "work"), Typography: true,
	}); err != nil {
		t.Fatalf("BuildExcerpt: %v", err)
	}

	pageText := func(page string) string {
		t.Helper()
		txt, err := exec.Command(mutool, "draw", "-q", "-F", "txt", "-o", "-", out, page).Output()
		if err != nil {
			t.Fatalf("mutool draw %s: %v", page, err)
		}
		return strings.Join(strings.Fields(string(txt)), " ")
	}
	title := pageText("1")
	for _, want := range []string{"Ismail Kadare", "Prova e Kolibrit", "roman", "Botime Kolibër", "Tiranë, 2026"} {
		if !strings.Contains(title, want) {
			t.Errorf("the title page lacks %q: %s", want, title)
		}
	}
	rights := pageText("2")
	for _, want := range []string{"Botim digjital", "Botuar nga Botime Kolibër, Tiranë, 2026.", "© 2026 Ylli Molla"} {
		if !strings.Contains(rights, want) {
			t.Errorf("the rights page lacks %q: %s", want, rights)
		}
	}
	if text := pageText("3"); strings.Contains(text, "Botim digjital") || text == "" {
		t.Errorf("page 3 is not the text: %s", text)
	}
}
