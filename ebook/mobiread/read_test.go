package mobiread

import (
	"bytes"
	"errors"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func render(t *testing.T, n *html.Node) string {
	t.Helper()
	var b bytes.Buffer
	if err := html.Render(&b, n); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func metaEntries() []exthEntry {
	return []exthEntry{
		{exthTitle, []byte("Kopshti i të tjerëve")},
		{exthAuthor, []byte("Arta Kodra")},
		{exthLanguage, []byte("sq")},
		{exthPublisher, []byte("Kolibër")},
		{exthCoverOffset, u32(0)},
	}
}

// kf7Book is a Mobipocket book: one HTML stream with a link given as a byte
// position, a page break and a picture given by its record.
func kf7Book(t *testing.T, encryption uint16) []byte {
	t.Helper()
	before := `<html><head><guide><reference type="toc" title="Përmbajtja" filepos=0000000000 /></guide></head><body><p>Hyrje <a filepos=`
	after := `>më tej</a></p><mbp:pagebreak/>`
	target := `<p>Kapitulli</p><img recindex="00001"/></body></html>`
	// The link's position is written with ten digits, so the length of the
	// stream before the target is known before the number is.
	pos := len(before) + 10 + len(after)
	text := before + leftPad(pos) + after + target
	toc, at := ctocRecord("Kapitulli")
	ncx := testIndex([]testTag{{1, 1, 1}, {3, 1, 2}, {4, 1, 4}}, []testEntry{
		{name: "0", values: map[int][]int{1: {pos}, 3: {at[0]}, 4: {0}}},
	}, toc)
	spec := headerSpec{
		version: 6, textLength: len(text), textRecords: 1, encryption: encryption,
		firstResource: 2, ncx: 3, fdst: noIndex, skel: noIndex, frag: noIndex, guide: noIndex,
		title: "Libri", exth: metaEntries(),
	}
	records := [][]byte{mobiHeader(spec), []byte(text), testPNG}
	records = append(records, ncx...)
	return palmFile("Libri", records)
}

func leftPad(n int) string {
	s := strconv.Itoa(n)
	return strings.Repeat("0", 10-len(s)) + s
}

func TestReadKF7(t *testing.T) {
	book, err := ReadBytes(kf7Book(t, 0))
	if err != nil {
		t.Fatal(err)
	}
	if book.Format != FormatKF7 || book.Combined {
		t.Fatalf("format %s combined %v", book.Format, book.Combined)
	}
	m := book.Meta
	if m.Title != "Kopshti i të tjerëve" || len(m.Authors) != 1 || m.Authors[0] != "Arta Kodra" || m.Language != "sq" || m.Publisher != "Kolibër" {
		t.Fatalf("metadata %+v", m)
	}
	if len(book.Parts) != 1 {
		t.Fatalf("%d parts", len(book.Parts))
	}
	doc := render(t, book.Parts[0].Doc)
	if !strings.Contains(doc, `<a href="#filepos-`) {
		t.Errorf("the link was not made a fragment: %s", doc)
	}
	if !strings.Contains(doc, `<span id="filepos-`) || strings.Index(doc, `<span id="filepos-`) > strings.Index(doc, "Kapitulli") {
		t.Errorf("no anchor before the target: %s", doc)
	}
	if !strings.Contains(doc, `<hr `+PageBreakAttr+`=""/>`) {
		t.Errorf("the page break is not a marked rule: %s", doc)
	}
	if !strings.Contains(doc, `src="image00001.png"`) || book.Resources["image00001.png"] == nil {
		t.Errorf("the picture was not found: %s", doc)
	}
	if strings.Contains(doc, "reference") || strings.Contains(doc, "guide") {
		t.Errorf("the guide stayed in the text: %s", doc)
	}
	if len(book.Guide) != 1 || book.Guide[0].Type != "toc" {
		t.Errorf("guide %+v", book.Guide)
	}
	if len(book.TOC) != 1 || book.TOC[0].Title != "Kapitulli" || !strings.HasPrefix(book.TOC[0].Target, "filepos-") {
		t.Errorf("toc %+v", book.TOC)
	}
	if book.Cover == nil || book.Cover.MediaType != "image/png" {
		t.Errorf("cover %+v", book.Cover)
	}
	if book.Report.UnresolvedLinks != 0 || book.Report.MissingImages != 0 {
		t.Errorf("report %+v", book.Report)
	}
}

func TestReadRefusesEncryptedBook(t *testing.T) {
	if _, err := ReadBytes(kf7Book(t, 2)); !errors.Is(err, ErrEncrypted) {
		t.Fatalf("got %v, want ErrEncrypted", err)
	}
}

func TestReadRefusesOtherFiles(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty":        nil,
		"zip":          append([]byte("PK\x03\x04"), make([]byte, 100)...),
		"palmdoc text": palmText("TEXtREAd"),
	} {
		if _, err := ReadBytes(data); !errors.Is(err, ErrNotMOBI) {
			t.Errorf("%s: got %v, want ErrNotMOBI", name, err)
		}
	}
}

func palmText(ident string) []byte {
	f := palmFile("x", [][]byte{make([]byte, 16), []byte("text")})
	copy(f[60:], ident)
	return f
}

func TestReadRefusesRecordsOutsideTheFile(t *testing.T) {
	f := kf7Book(t, 0)
	// Point the second record past the end.
	copy(f[palmHeaderLen+8:], u32(uint32(len(f)+10)))
	if _, err := ReadBytes(f); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("got %v, want ErrCorrupt", err)
	}
}

func TestReadKF8(t *testing.T) {
	k := kf8Book(1 + uint32(len(kf8Book(0).records)))
	spec := k.spec
	spec.exth = metaEntries()
	records := append([][]byte{mobiHeader(spec)}, k.records...)
	records = append(records, testPNG)
	book, err := ReadBytes(palmFile("Libri", records))
	if err != nil {
		t.Fatal(err)
	}
	checkKF8(t, book)
	if book.Combined {
		t.Error("a KF8 book read as combined")
	}
}

func checkKF8(t *testing.T, book *Book) {
	t.Helper()
	if book.Format != FormatKF8 {
		t.Fatalf("format %s", book.Format)
	}
	if len(book.Parts) != 2 {
		t.Fatalf("%d parts", len(book.Parts))
	}
	one, two := render(t, book.Parts[0].Doc), render(t, book.Parts[1].Doc)
	if !strings.Contains(one, `<h1 id="p0-one">One</h1>`) {
		t.Errorf("the first file was not rebuilt with its ids made unique: %s", one)
	}
	if !strings.Contains(one, `<a href="#pos-1-`) {
		t.Errorf("the link was not made a fragment: %s", one)
	}
	at := strings.Index(two, `<span id="pos-1-`)
	if at < 0 || at > strings.Index(two, "<h1>Two</h1>") {
		t.Errorf("no anchor before the target: %s", two)
	}
	if !strings.Contains(two, `src="image00001.png"`) || !strings.Contains(two, `alt="A picture"`) {
		t.Errorf("the picture was not found: %s", two)
	}
	if len(book.Styles) != 1 || !strings.Contains(book.Styles[0], "margin") {
		t.Errorf("styles %q", book.Styles)
	}
	if len(book.TOC) != 2 || book.TOC[0].Title != "One" || book.TOC[1].Title != "Two" || book.TOC[1].Target == "" {
		t.Errorf("toc %+v", book.TOC)
	}
	if book.Report.UnresolvedLinks != 0 || book.Report.MissingImages != 0 {
		t.Errorf("report %+v", book.Report)
	}
}

// TestReadCombined reads a file that carries a Mobipocket text and a KF8
// text, as KindleGen writes them: the KF8 text is read, and its pictures
// are the ones the first half carries.
func TestReadCombined(t *testing.T) {
	kf7Text := `<html><body><p>The old text.</p><img recindex="00001"/></body></html>`
	k := kf8Book(noIndex)
	// Records: 0 KF7 header, 1 KF7 text, 2 picture, 3 boundary, 4 KF8
	// header, then the KF8 records.
	kf7 := headerSpec{
		version: 6, textLength: len(kf7Text), textRecords: 1, firstResource: 2,
		ncx: noIndex, fdst: noIndex, skel: noIndex, frag: noIndex, guide: noIndex,
		title: "Libri", exth: append(metaEntries(), exthEntry{exthKF8Boundary, u32(4)}),
	}
	records := [][]byte{mobiHeader(kf7), []byte(kf7Text), testPNG, []byte("BOUNDARY"), mobiHeader(k.spec)}
	records = append(records, k.records...)
	book, err := ReadBytes(palmFile("Libri", records))
	if err != nil {
		t.Fatal(err)
	}
	if !book.Combined {
		t.Fatal("not read as combined")
	}
	checkKF8(t, book)
	if book.Meta.Title != "Kopshti i të tjerëve" {
		t.Errorf("the metadata of the first header was not read: %+v", book.Meta)
	}
}

func TestReadCombinedRefusesEncryptedKF8(t *testing.T) {
	k := kf8Book(noIndex)
	spec := k.spec
	spec.encryption = 2
	kf7 := headerSpec{version: 6, textLength: 4, textRecords: 1, firstResource: 2,
		ncx: noIndex, fdst: noIndex, skel: noIndex, frag: noIndex, guide: noIndex}
	records := [][]byte{mobiHeader(kf7), []byte("text"), testPNG, []byte("BOUNDARY"), mobiHeader(spec)}
	records = append(records, k.records...)
	if _, err := ReadBytes(palmFile("Libri", records)); !errors.Is(err, ErrEncrypted) {
		t.Fatalf("got %v, want ErrEncrypted", err)
	}
}

func TestInsertAnchorsKeepsMarkupWhole(t *testing.T) {
	raw := []byte(`<p class="x">Tekst</p>`)
	// Position 4 is inside the tag; the anchor goes before it.
	got := string(insertAnchors(raw, map[int]string{4: "a", 13: "b"}, true))
	want := `<span ` + anchorAttr + `="a"></span><p class="x"><span ` + anchorAttr + `="b"></span>Tekst</p>`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	// Inside a two-byte character, the anchor goes before the character.
	raw = []byte("ëë")
	got = string(insertAnchors(raw, map[int]string{1: "c"}, true))
	if got != `<span `+anchorAttr+`="c"></span>ëë` {
		t.Fatalf("got %s", got)
	}
}
