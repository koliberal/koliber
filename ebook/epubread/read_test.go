package epubread

import (
	"archive/zip"
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/koliberal/koliber/ebook/mobiread"

	"golang.org/x/net/html"
)

// pack makes an EPUB of the files given, the mimetype first as the format
// asks.
func pack(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	add("mimetype", "application/epub+zip")
	for name, body := range files {
		add(name, body)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const container = `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
	<rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`

// png is the smallest file that is a PNG by its first bytes.
const png = "\x89PNG\r\n\x1a\n0000"

func xhtml(body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops">
	<head><title/><link href="css/book.css" rel="stylesheet" type="text/css"/></head>
	<body>` + body + `</body>
</html>`
}

func render(t *testing.T, n *html.Node) string {
	t.Helper()
	var b strings.Builder
	if err := html.Render(&b, n); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// layoutExport is an EPUB 2 book the way a layout program exports one: one
// document, a cover page out of the reading order, and a contents of one
// line that names the document.
func layoutExport() map[string]string {
	return map[string]string{
		"META-INF/container.xml": container,
		"META-INF/encryption.xml": `<encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container" xmlns:enc="http://www.w3.org/2001/04/xmlenc#">
			<enc:EncryptedData><enc:EncryptionMethod Algorithm="http://www.idpf.org/2008/embedding"/>
			<enc:CipherData><enc:CipherReference URI="OEBPS/font/a.otf"/></enc:CipherData></enc:EncryptedData></encryption>`,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package version="2.0" xmlns="http://www.idpf.org/2007/opf" unique-identifier="bookid">
	<metadata xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:opf="http://www.idpf.org/2007/opf">
		<meta name="cover" content="x1.png"/>
		<dc:title>Libri  i
			provës</dc:title>
		<dc:creator></dc:creator>
		<dc:creator opf:role="aut">Autori Një</dc:creator>
		<dc:creator opf:role="trl">Përkthyesja</dc:creator>
		<dc:language>sq</dc:language>
		<dc:identifier id="bookid">urn:uuid:0</dc:identifier>
		<dc:identifier opf:scheme="ISBN">978-9928-0-0000-0</dc:identifier>
	</metadata>
	<manifest>
		<item id="cover" href="cover.xhtml" media-type="application/xhtml+xml"/>
		<item id="text" href="libri.xhtml" media-type="application/xhtml+xml"/>
		<item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>
		<item id="css" href="css/book.css" media-type="text/css"/>
		<item id="x1.png" href="image/1.png" media-type="image/png"/>
		<item id="logo" href="image/logo%20i%20vog%C3%ABl.png" media-type="image/png"/>
	</manifest>
	<spine toc="ncx"><itemref idref="cover" linear="no"/><itemref idref="text"/></spine>
	<guide><reference type="cover" href="cover.xhtml" title="Cover"/></guide>
</package>`,
		"OEBPS/toc.ncx": `<?xml version="1.0"?>
<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1">
	<navMap><navPoint id="n1" playOrder="1"><navLabel><text>Libri i provës</text></navLabel><content src="libri.xhtml"/></navPoint></navMap>
</ncx>`,
		"OEBPS/cover.xhtml":            xhtml(`<div><img src="image/1.png" alt="1.png"/></div>`),
		"OEBPS/css/book.css":           "\xef\xbb\xbfp.titulli { font-size: 1.4em; }",
		"OEBPS/image/1.png":            png,
		"OEBPS/font/a.otf":             "scrambled",
		"OEBPS/image/logo i vogël.png": png,
		"OEBPS/libri.xhtml": xhtml(`
			<p class="titulli" id="kreu">Kreu</p>
			<p>Fjala e parë<a id="shenja"/> dhe e dyta, me <a href="#kreu">kthim</a>, <a href="libri.xhtml#shenja">shenjë</a>,
			<a href="https://koliber.al">jashtë</a> dhe <a href="mungon.xhtml">askund</a>.</p>
			<p><img src="image/logo%20i%20vog%C3%ABl.png" alt=""/> <img src="image/mungon.png" alt=""/></p>`),
	}
}

func TestReadLayoutExport(t *testing.T) {
	book, err := ReadBytes(pack(t, layoutExport()))
	if err != nil {
		t.Fatal(err)
	}
	if book.Format != Format {
		t.Errorf("format = %q", book.Format)
	}
	if got := book.Meta.Title; got != "Libri i provës" {
		t.Errorf("title = %q", got)
	}
	if got := strings.Join(book.Meta.Authors, "|"); got != "Autori Një" {
		t.Errorf("authors = %q", got)
	}
	if got := strings.Join(book.Meta.Contributors, "|"); got != "Përkthyesja" {
		t.Errorf("contributors = %q", got)
	}
	if book.Meta.ISBN != "978-9928-0-0000-0" || book.Meta.Language != "sq" {
		t.Errorf("isbn = %q, language = %q", book.Meta.ISBN, book.Meta.Language)
	}

	// The cover page is out of the reading order and nothing links to it.
	if len(book.Parts) != 1 {
		t.Fatalf("parts = %d, want the text alone", len(book.Parts))
	}
	// A contents of one line naming the document lists nothing.
	if len(book.TOC) != 0 {
		t.Errorf("contents = %+v, want none", book.TOC)
	}
	if book.Cover == nil || book.Cover.Name != "1.png" || book.Cover.MediaType != "image/png" {
		t.Errorf("cover = %+v", book.Cover)
	}
	if len(book.Styles) != 1 || book.Styles[0] != "p.titulli { font-size: 1.4em; }" {
		t.Errorf("styles = %q", book.Styles)
	}

	doc := render(t, book.Parts[0].Doc)
	for _, want := range []string{
		`<p class="titulli" id="p0-kreu">Kreu</p>`,
		// The empty anchor closed where it was written, and the text after
		// it stayed where it was.
		`Fjala e parë<a id="p0-shenja"></a> dhe e dyta`,
		`<a href="#p0-kreu">kthim</a>`,
		`<a href="#p0-shenja">shenjë</a>`,
		`<a href="https://koliber.al">jashtë</a>`,
		`<a>askund</a>`,
		`<img src="logo-i-vog-l.png" alt=""/> <img alt=""/>`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("text lacks %s\n%s", want, doc)
		}
	}
	if strings.Contains(doc, `id="doc-0"`) {
		t.Errorf("an anchor stands at the top of a document nothing points at:\n%s", doc)
	}
	if book.Report.UnresolvedLinks != 1 || book.Report.MissingImages != 1 {
		t.Errorf("unresolved links = %d, missing images = %d", book.Report.UnresolvedLinks, book.Report.MissingImages)
	}
	if book.Resources["logo-i-vog-l.png"] == nil {
		t.Errorf("resources = %v", book.Resources)
	}
	// The guide's cover page was not read, so it points nowhere.
	if len(book.Guide) != 1 || book.Guide[0].Type != "cover" || book.Guide[0].Target != "" {
		t.Errorf("guide = %+v", book.Guide)
	}
}

// A book in several files with a navigation document: the contents nest,
// links cross files, and a document out of the reading order is read
// because the text leads to it.
func TestReadNavigationAndAsides(t *testing.T) {
	files := map[string]string{
		"META-INF/container.xml": container,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package version="3.0" xmlns="http://www.idpf.org/2007/opf" unique-identifier="id">
	<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
		<dc:title>Libri</dc:title><dc:language>sq</dc:language><dc:identifier id="id">x</dc:identifier>
		<dc:creator id="c1">Përkthyesi</dc:creator>
		<meta refines="#c1" property="role" scheme="marc:relators">trl</meta>
	</metadata>
	<manifest>
		<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>
		<item id="c1" href="text/kreu-1.xhtml" media-type="application/xhtml+xml"/>
		<item id="c2" href="text/kreu-2.xhtml" media-type="application/xhtml+xml"/>
		<item id="notes" href="text/shenime.xhtml" media-type="application/xhtml+xml"/>
		<item id="unused" href="text/reklama.xhtml" media-type="application/xhtml+xml"/>
		<item id="cov" href="img/kopertina.jpg" media-type="image/jpeg" properties="cover-image"/>
	</manifest>
	<spine>
		<itemref idref="c1"/><itemref idref="notes" linear="no"/><itemref idref="unused" linear="no"/><itemref idref="c2"/>
	</spine>
</package>`,
		"OEBPS/nav.xhtml": xhtml(`
			<nav epub:type="toc"><ol>
				<li><a href="text/kreu-1.xhtml">Pjesa e parë</a><ol>
					<li><a href="text/kreu-1.xhtml#a">Kreu 1</a></li>
				</ol></li>
				<li><a href="text/kreu-2.xhtml">Kreu 2</a></li>
			</ol></nav>
			<nav epub:type="landmarks"><ol><li><a epub:type="bodymatter" href="text/kreu-1.xhtml#a">Teksti</a></li></ol></nav>`),
		"OEBPS/text/kreu-1.xhtml":  xhtml(`<h2 id="a">Kreu 1</h2><p>Tekst<a href="shenime.xhtml#n1">1</a>, shih <a href="kreu-2.xhtml">kreun 2</a>.</p>`),
		"OEBPS/text/kreu-2.xhtml":  xhtml(`<h2 id="a">Kreu 2</h2><p>Tekst.</p>`),
		"OEBPS/text/shenime.xhtml": xhtml(`<p id="n1">Shënimi.</p>`),
		"OEBPS/text/reklama.xhtml": xhtml(`<p>Reklamë.</p>`),
		"OEBPS/img/kopertina.jpg":  "\xff\xd8\xff\xe0",
	}
	book, err := ReadBytes(pack(t, files))
	if err != nil {
		t.Fatal(err)
	}
	if len(book.Parts) != 3 {
		t.Fatalf("parts = %d, want two chapters and the notes", len(book.Parts))
	}
	if got := strings.Join(book.Meta.Contributors, "|"); got != "Përkthyesi" || len(book.Meta.Authors) != 0 {
		t.Errorf("authors = %q, contributors = %q", book.Meta.Authors, got)
	}
	want := []mobiread.TOCEntry{
		{Title: "Pjesa e parë", Depth: 0, Parent: -1, Target: "doc-0"},
		{Title: "Kreu 1", Depth: 1, Parent: 0, Target: "p0-a"},
		{Title: "Kreu 2", Depth: 0, Parent: -1, Target: "doc-1"},
	}
	if len(book.TOC) != len(want) {
		t.Fatalf("contents = %+v", book.TOC)
	}
	for i, e := range want {
		if book.TOC[i] != e {
			t.Errorf("contents[%d] = %+v, want %+v", i, book.TOC[i], e)
		}
	}
	if len(book.Guide) != 1 || book.Guide[0].Type != "text" || book.Guide[0].Target != "p0-a" {
		t.Errorf("guide = %+v", book.Guide)
	}
	first, second, notes := render(t, book.Parts[0].Doc), render(t, book.Parts[1].Doc), render(t, book.Parts[2].Doc)
	for _, want := range []string{`<body><span id="doc-0"></span>`, `<a href="#p2-n1">1</a>`, `<a href="#doc-1">kreun 2</a>`} {
		if !strings.Contains(first, want) {
			t.Errorf("first chapter lacks %s\n%s", want, first)
		}
	}
	if !strings.Contains(second, `<body><span id="doc-1"></span><h2 id="p1-a">`) {
		t.Errorf("second chapter:\n%s", second)
	}
	if !strings.Contains(notes, `<p id="p2-n1">`) {
		t.Errorf("notes:\n%s", notes)
	}
	if book.Cover == nil || book.Cover.Name != "kopertina.jpg" {
		t.Errorf("cover = %+v", book.Cover)
	}
}

func TestReadRefusals(t *testing.T) {
	protected := layoutExport()
	protected["META-INF/encryption.xml"] = `<encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container" xmlns:enc="http://www.w3.org/2001/04/xmlenc#">
		<enc:EncryptedData><enc:EncryptionMethod Algorithm="http://www.w3.org/2001/04/xmlenc#aes256-cbc"/>
		<enc:CipherData><enc:CipherReference URI="OEBPS/libri.xhtml"/></enc:CipherData></enc:EncryptedData></encryption>`

	fixed := layoutExport()
	fixed["OEBPS/content.opf"] = strings.Replace(fixed["OEBPS/content.opf"], `<meta name="cover" content="x1.png"/>`,
		`<meta property="rendition:layout">pre-paginated</meta>`, 1)

	fixedOld := layoutExport()
	fixedOld["META-INF/com.apple.ibooks.display-options.xml"] = `<display_options><platform name="*"><option name="fixed-layout">true</option></platform></display_options>`

	noText := layoutExport()
	delete(noText, "OEBPS/libri.xhtml")

	noPackage := layoutExport()
	delete(noPackage, "OEBPS/content.opf")

	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"protected":            {pack(t, protected), ErrEncrypted},
		"fixed layout":         {pack(t, fixed), ErrFixedLayout},
		"fixed layout, iBooks": {pack(t, fixedOld), ErrFixedLayout},
		"no text":              {pack(t, noText), ErrNotEPUB},
		"no package":           {pack(t, noPackage), ErrNotEPUB},
		"not a zip":            {[]byte("%PDF-1.7"), ErrNotEPUB},
	} {
		if _, err := ReadBytes(c.data); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", name, err, c.want)
		}
	}
}

// A document that is not well-formed XML is read as HTML, the way a browser
// shows it.
func TestParseDocumentFallsBackToHTML(t *testing.T) {
	doc, err := parseDocument([]byte(`<html><body><p>Një<br>dy &nbsp; <b>tre</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	if got := render(t, doc); !strings.Contains(got, "<p>Një<br/>dy   <b>tre</b></p>") {
		t.Errorf("document = %s", got)
	}
}

func TestParseDocumentKeepsSemantics(t *testing.T) {
	doc, err := parseDocument([]byte(xhtml(`<section epub:type="dedication" xml:lang="fr"><p>&nbsp;À M.</p></section>`)))
	if err != nil {
		t.Fatal(err)
	}
	got := render(t, doc)
	if !strings.Contains(got, `<section epub:type="dedication" xml:lang="fr" lang="fr"><p>`+" "+`À M.</p></section>`) {
		t.Errorf("document = %s", got)
	}
}
