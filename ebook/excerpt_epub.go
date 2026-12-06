package ebook

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
)

// Where the text of an EPUB begins.
//
// An EPUB opens with pages that are not its text: the cover, the title page,
// the rights page, the contents, a dedication. The excerpt wants the text, so
// those are passed over, by what the EPUB says they are. It says so in three
// places, all read: the landmarks in its navigation document, the guide in
// its package document (EPUB 2, and many EPUB 3 files still carry one), and
// the epub:type or DPUB-ARIA role on each document's body and first
// division. Only a document that says nothing at all is judged by its file
// name.

// furnitureTypes are the pages before the text that are not the text.
var furnitureTypes = map[string]bool{
	"cover":           true,
	"titlepage":       true,
	"title-page":      true,
	"halftitlepage":   true,
	"fulltitlepage":   true,
	"copyright-page":  true,
	"copyright":       true,
	"imprint":         true,
	"imprimatur":      true,
	"colophon":        true,
	"toc":             true,
	"landmarks":       true,
	"loi":             true,
	"lot":             true,
	"lov":             true,
	"dedication":      true,
	"epigraph":        true,
	"frontispiece":    true,
	"seriespage":      true,
	"other-credits":   true,
	"contributors":    true,
	"errata":          true,
	"acknowledgments": true,
}

// textTypes are what a document before the declared start of the text must
// say it is to count as text: a preface is the book's, a page nobody marked
// is not.
var textTypes = map[string]bool{
	"preface":      true,
	"foreword":     true,
	"introduction": true,
	"prologue":     true,
	"preamble":     true,
	"bodymatter":   true,
	"text":         true,
	"chapter":      true,
	"part":         true,
	"division":     true,
	"volume":       true,
}

// startTypes declare where the text begins.
var startTypes = map[string]bool{
	"bodymatter": true,
	"text":       true,
	"start":      true,
}

// furnitureName is the last resort, for a document that carries no
// semantics and that neither the landmarks nor the guide mention.
var furnitureName = regexp.MustCompile(`(?i)(cover|kopertin|title|titull|copyright|imprint|colophon|kolofon|toc|contents|permbajtj|dedica|dedikim|^nav)`)

const opsNamespace = "http://www.idpf.org/2007/ops"

type epubItem struct {
	ID         string
	Href       string
	Path       string // in the archive
	MediaType  string
	Properties string
}

type epubSpineRef struct {
	IDRef  string
	Linear bool
}

type epubPackage struct {
	files   map[string]*zip.File
	opfPath string
	version string
	title   string
	// languages are the book's languages, its own first.
	languages []string
	items     []*epubItem
	byID      map[string]*epubItem
	spine     []epubSpineRef
	// declared maps a document to the types the landmarks and the guide
	// give it.
	declared map[string][]string
	navPath  string
	// encrypted lists the documents META-INF/encryption.xml says are
	// encrypted with something other than font obfuscation.
	encrypted map[string]bool
}

type opfDocument struct {
	Version  string `xml:"version,attr"`
	Metadata struct {
		Titles    []string `xml:"title"`
		Languages []string `xml:"language"`
	} `xml:"metadata"`
	Items []struct {
		ID         string `xml:"id,attr"`
		Href       string `xml:"href,attr"`
		MediaType  string `xml:"media-type,attr"`
		Properties string `xml:"properties,attr"`
	} `xml:"manifest>item"`
	Itemrefs []struct {
		IDRef  string `xml:"idref,attr"`
		Linear string `xml:"linear,attr"`
	} `xml:"spine>itemref"`
	Guide []struct {
		Type string `xml:"type,attr"`
		Href string `xml:"href,attr"`
	} `xml:"guide>reference"`
}

func readEPUBPackage(zr *zip.Reader) (*epubPackage, error) {
	p := &epubPackage{
		files:     map[string]*zip.File{},
		byID:      map[string]*epubItem{},
		declared:  map[string][]string{},
		encrypted: map[string]bool{},
	}
	for _, f := range zr.File {
		p.files[f.Name] = f
	}

	var container struct {
		Rootfiles []struct {
			FullPath string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if err := p.decode("META-INF/container.xml", &container); err != nil {
		return nil, err
	}
	if len(container.Rootfiles) == 0 || container.Rootfiles[0].FullPath == "" {
		return nil, fmt.Errorf("container.xml names no package document")
	}
	p.opfPath = container.Rootfiles[0].FullPath

	var opf opfDocument
	if err := p.decode(p.opfPath, &opf); err != nil {
		return nil, err
	}
	p.version = opf.Version
	if len(opf.Metadata.Titles) > 0 {
		p.title = strings.TrimSpace(opf.Metadata.Titles[0])
	}
	for _, lang := range opf.Metadata.Languages {
		if lang = strings.TrimSpace(lang); lang != "" {
			p.languages = append(p.languages, lang)
		}
	}
	opfDir := path.Dir(p.opfPath)
	for _, it := range opf.Items {
		item := &epubItem{
			ID: it.ID, Href: it.Href, MediaType: it.MediaType, Properties: it.Properties,
			Path: resolveHref(opfDir, it.Href),
		}
		p.items = append(p.items, item)
		p.byID[it.ID] = item
		if hasToken(it.Properties, "nav") {
			p.navPath = item.Path
		}
	}
	for _, ref := range opf.Itemrefs {
		p.spine = append(p.spine, epubSpineRef{IDRef: ref.IDRef, Linear: !strings.EqualFold(strings.TrimSpace(ref.Linear), "no")})
	}
	for _, ref := range opf.Guide {
		if target := resolveHref(opfDir, ref.Href); target != "" {
			kind := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(ref.Type), " ", "-"))
			p.declared[target] = append(p.declared[target], kind)
		}
	}
	if p.navPath != "" {
		p.readLandmarks()
	}
	p.readEncryption()
	return p, nil
}

func (p *epubPackage) open(name string) (io.ReadCloser, error) {
	f := p.files[name]
	if f == nil {
		return nil, fmt.Errorf("%s is missing", name)
	}
	return f.Open()
}

func (p *epubPackage) decode(name string, v any) error {
	r, err := p.open(name)
	if err != nil {
		return err
	}
	defer r.Close()
	d := xml.NewDecoder(r)
	d.Strict = false
	d.Entity = xml.HTMLEntity
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// readLandmarks reads the landmarks list of the navigation document.
func (p *epubPackage) readLandmarks() {
	r, err := p.open(p.navPath)
	if err != nil {
		return
	}
	defer r.Close()
	d := newLenientDecoder(r)
	navDir := path.Dir(p.navPath)
	depth, inLandmarks := 0, 0
	for {
		tok, err := d.Token()
		if err != nil {
			return
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if t.Name.Local == "nav" && hasToken(semanticAttr(t), "landmarks") {
				inLandmarks = depth
			}
			if inLandmarks > 0 && t.Name.Local == "a" {
				target := resolveHref(navDir, attrValue(t, "href"))
				if target != "" {
					p.declared[target] = append(p.declared[target], strings.Fields(strings.ToLower(semanticAttr(t)))...)
				}
			}
		case xml.EndElement:
			if depth == inLandmarks {
				inLandmarks = 0
			}
			depth--
		}
	}
}

// readEncryption notes the documents a DRM scheme has encrypted. Font
// obfuscation is not encryption of the text and is left alone.
func (p *epubPackage) readEncryption() {
	if p.files["META-INF/encryption.xml"] == nil {
		return
	}
	var enc struct {
		Data []struct {
			Method struct {
				Algorithm string `xml:"Algorithm,attr"`
			} `xml:"EncryptionMethod"`
			Cipher struct {
				Ref struct {
					URI string `xml:"URI,attr"`
				} `xml:"CipherReference"`
			} `xml:"CipherData"`
		} `xml:"EncryptedData"`
	}
	if err := p.decode("META-INF/encryption.xml", &enc); err != nil {
		return
	}
	for _, d := range enc.Data {
		switch d.Method.Algorithm {
		case "http://www.idpf.org/2008/embedding", "http://ns.adobe.com/pdf/enc#RC":
			continue
		}
		if target := resolveHref("", d.Cipher.Ref.URI); target != "" {
			p.encrypted[target] = true
		}
	}
}

// documentTypes are the types a document gives itself on its body and its
// first division, before any text.
func (p *epubPackage) documentTypes(item *epubItem) []string {
	r, err := p.open(item.Path)
	if err != nil {
		return nil
	}
	defer r.Close()
	d := newLenientDecoder(r)
	var types []string
	inBody := false
	for {
		tok, err := d.Token()
		if err != nil {
			return types
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "body" {
				inBody = true
				types = append(types, strings.Fields(strings.ToLower(semanticAttr(t)))...)
				continue
			}
			if !inBody {
				continue
			}
			if v := semanticAttr(t); v != "" {
				return append(types, strings.Fields(strings.ToLower(v))...)
			}
		case xml.CharData:
			if inBody && strings.TrimSpace(string(t)) != "" {
				return types
			}
		}
	}
}

// textStart is the index in the spine where the text begins, or -1.
func (p *epubPackage) textStart() int {
	type doc struct {
		item     *epubItem
		types    []string
		declared bool
	}
	var docs []doc
	declaredStart := -1
	for i, ref := range p.spine {
		item := p.byID[ref.IDRef]
		d := doc{item: item}
		if item != nil && ref.Linear && item.Path != p.navPath {
			declared := p.declared[item.Path]
			d.declared = len(declared) > 0
			d.types = append(append([]string{}, declared...), p.documentTypes(item)...)
			if declaredStart < 0 && anyOf(declared, startTypes) {
				declaredStart = i
			}
		}
		docs = append(docs, d)
	}

	for i, d := range docs {
		if d.item == nil || !p.spine[i].Linear || d.item.Path == p.navPath {
			continue
		}
		// A document that is text says so, whatever else points at it: a
		// book in one file has its title page, its contents and its first
		// chapter all in the same document.
		isText := anyOf(d.types, textTypes)
		if anyOf(d.types, furnitureTypes) && !isText {
			continue
		}
		if declaredStart >= 0 && i < declaredStart && !isText {
			continue
		}
		if len(d.types) == 0 && furnitureName.MatchString(path.Base(d.item.Path)) {
			continue
		}
		return i
	}
	return -1
}

// DeclaredLanguages are the languages an EPUB's package document declares,
// the book's own first.
func DeclaredLanguages(path string) ([]string, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	pkg, err := readEPUBPackage(&zr.Reader)
	if err != nil {
		return nil, err
	}
	return pkg.languages, nil
}

// writeTextEPUB copies an EPUB whose reading order starts where the text
// does. Every file is copied as it is; only the package document is new, so
// the text keeps its own stylesheets, fonts and pictures.
func writeTextEPUB(src, dst string) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return &ExcerptError{Code: CodeExcerptUnreadable, Err: err}
	}
	defer zr.Close()

	pkg, err := readEPUBPackage(&zr.Reader)
	if err != nil {
		return &ExcerptError{Code: CodeExcerptUnreadable, Err: err}
	}
	start := pkg.textStart()
	if start < 0 {
		return &ExcerptError{Code: CodeExcerptNoText}
	}
	var spine []epubSpineRef
	for _, ref := range pkg.spine[start:] {
		item := pkg.byID[ref.IDRef]
		if item == nil || !ref.Linear || item.Path == pkg.navPath {
			continue
		}
		if pkg.encrypted[item.Path] {
			return &ExcerptError{Code: CodeExcerptProtected}
		}
		spine = append(spine, ref)
	}

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	zw := zip.NewWriter(out)

	opfPath := path.Join(path.Dir(pkg.opfPath), "isbn-excerpt.opf")
	// The mimetype entry leads, stored, as the container format requires.
	if f := pkg.files["mimetype"]; f != nil {
		if err := zw.Copy(f); err != nil {
			return err
		}
	}
	for _, f := range zr.File {
		switch f.Name {
		case "mimetype", "META-INF/container.xml", opfPath:
			continue
		}
		if err := zw.Copy(f); err != nil {
			return err
		}
	}
	container, err := zw.Create("META-INF/container.xml")
	if err != nil {
		return err
	}
	fmt.Fprintf(container, `<?xml version="1.0" encoding="utf-8"?>
<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container" version="1.0"><rootfiles><rootfile full-path="%s" media-type="application/oebps-package+xml"/></rootfiles></container>
`, xmlEscape(opfPath))

	opf, err := zw.Create(opfPath)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(opf, pkg.textPackageDocument(spine)); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return out.Close()
}

// textPackageDocument is the package document of the copy: the same
// manifest, a reading order that starts at the text.
func (p *epubPackage) textPackageDocument(spine []epubSpineRef) string {
	version := p.version
	if version == "" {
		version = "3.0"
	}
	langs := p.languages
	if len(langs) == 0 {
		langs = []string{"und"}
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	fmt.Fprintf(&b, `<package xmlns="http://www.idpf.org/2007/opf" version="%s" unique-identifier="uid">`, xmlEscape(version))
	b.WriteString(`<metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:identifier id="uid">isbn-excerpt</dc:identifier>`)
	fmt.Fprintf(&b, `<dc:title>%s</dc:title>`, xmlEscape(p.title))
	for _, lang := range langs {
		fmt.Fprintf(&b, `<dc:language>%s</dc:language>`, xmlEscape(lang))
	}
	b.WriteString(`</metadata><manifest>`)
	for _, it := range p.items {
		fmt.Fprintf(&b, `<item id="%s" href="%s" media-type="%s"`, xmlEscape(it.ID), xmlEscape(it.Href), xmlEscape(it.MediaType))
		if it.Properties != "" {
			fmt.Fprintf(&b, ` properties="%s"`, xmlEscape(it.Properties))
		}
		b.WriteString("/>")
	}
	b.WriteString("</manifest><spine>")
	for _, ref := range spine {
		fmt.Fprintf(&b, `<itemref idref="%s"/>`, xmlEscape(ref.IDRef))
	}
	b.WriteString("</spine></package>\n")
	return b.String()
}

func newLenientDecoder(r io.Reader) *xml.Decoder {
	d := xml.NewDecoder(r)
	d.Strict = false
	d.AutoClose = xml.HTMLAutoClose
	d.Entity = xml.HTMLEntity
	return d
}

// semanticAttr is an element's epub:type, or failing that its DPUB-ARIA
// role with the doc- prefix taken off, which names the same things.
func semanticAttr(t xml.StartElement) string {
	for _, a := range t.Attr {
		if a.Name.Local == "type" && (a.Name.Space == opsNamespace || a.Name.Space == "epub") {
			return a.Value
		}
	}
	var roles []string
	for _, r := range strings.Fields(attrValue(t, "role")) {
		if strings.HasPrefix(r, "doc-") {
			roles = append(roles, strings.TrimPrefix(r, "doc-"))
		}
	}
	return strings.Join(roles, " ")
}

// resolveHref turns an href relative to a directory in the archive into the
// archive path it names, without its fragment.
func resolveHref(dir, href string) string {
	href = strings.TrimSpace(href)
	if i := strings.IndexByte(href, '#'); i >= 0 {
		href = href[:i]
	}
	if href == "" {
		return ""
	}
	if u, err := url.PathUnescape(href); err == nil {
		href = u
	}
	return strings.TrimPrefix(path.Clean(path.Join(dir, href)), "/")
}

func hasToken(list, token string) bool {
	for _, t := range strings.Fields(list) {
		if t == token {
			return true
		}
	}
	return false
}

func anyOf(tokens []string, set map[string]bool) bool {
	for _, t := range tokens {
		if set[t] {
			return true
		}
	}
	return false
}
