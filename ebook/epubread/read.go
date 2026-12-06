// Package epubread opens a reflowable EPUB and gives back what the converter
// reads: the book's own documents, its pictures, its style sheets and its
// table of contents.
//
// A publisher's layout program exports an EPUB the way it exports a Kindle
// book: every paragraph a <p> with a generated class, the titles told apart
// only by their type. What such a file means is worked out by the same
// reading a Kindle book gets, so this package hands over the same thing
// mobiread does, a mobiread.Book, and nothing here guesses at structure.
//
// A fixed-layout EPUB is refused: its text is words placed on a page, not
// paragraphs, and the program that made it exports a reflowable one from the
// same document. A protected EPUB is refused, never opened.
package epubread

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/koliberal/koliber/ebook/mobiread"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Format is the mobiread.Book.Format of a book read here.
const Format = "epub"

var (
	// ErrNotEPUB means the file is not an EPUB that can be read: not a zip,
	// or without the container and package files an EPUB has.
	ErrNotEPUB = errors.New("epubread: the file is not a readable EPUB")
	// ErrEncrypted means the book carries DRM.
	ErrEncrypted = errors.New("epubread: the book is encrypted")
	// ErrFixedLayout means the book is laid out page by page.
	ErrFixedLayout = errors.New("epubread: the book is fixed layout")
)

func notEPUB(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrNotEPUB, fmt.Sprintf(format, args...))
}

// maxFileBytes bounds the file read into memory.
const maxFileBytes = 512 << 20

// maxUnpackedBytes bounds what is unpacked from the file in all.
const maxUnpackedBytes = 768 << 20

// Read reads an EPUB.
func Read(filename string) (*mobiread.Book, error) {
	f, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileBytes {
		return nil, fmt.Errorf("epubread: the file is larger than %d MB", maxFileBytes>>20)
	}
	return ReadBytes(data)
}

// ReadBytes reads an EPUB held in memory.
func ReadBytes(data []byte) (*mobiread.Book, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, notEPUB("not a zip archive: %v", err)
	}
	r := &reader{
		files:     map[string]*zip.File{},
		folded:    map[string]*zip.File{},
		budget:    maxUnpackedBytes,
		book:      &mobiread.Book{Format: Format, Resources: map[string]*mobiread.Resource{}},
		docIndex:  map[string]int{},
		topAnchor: map[int]bool{},
		pictures:  map[string]*mobiread.Resource{},
		sheetSeen: map[string]bool{},
	}
	for _, f := range zr.File {
		name := path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))
		r.files[name] = f
		r.folded[strings.ToLower(name)] = f
	}
	if err := r.read(); err != nil {
		return nil, err
	}
	return r.book, nil
}

// reader is one reading of one file.
type reader struct {
	files  map[string]*zip.File
	folded map[string]*zip.File
	budget int64
	book   *mobiread.Book

	pkg      *opfPackage
	opfDir   string
	manifest map[string]*opfItem // by id
	byPath   map[string]*opfItem // by path in the archive

	// docs are the documents read, in reading order; docIndex finds one by
	// its path in the archive.
	docs     []*document
	docIndex map[string]int
	// topAnchor records the documents something points at as a whole.
	topAnchor map[int]bool

	pictures  map[string]*mobiread.Resource // by path in the archive
	sheetSeen map[string]bool
}

// document is one content document of the spine.
type document struct {
	path string
	doc  *html.Node
}

// file reads one file of the archive, by its path in it.
func (r *reader) file(name string) ([]byte, bool, error) {
	f := r.files[name]
	if f == nil {
		f = r.folded[strings.ToLower(name)]
	}
	if f == nil {
		return nil, false, nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil, true, notEPUB("%s cannot be opened: %v", name, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, r.budget+1))
	if err != nil {
		return nil, true, notEPUB("%s cannot be read: %v", name, err)
	}
	r.budget -= int64(len(data))
	if r.budget < 0 {
		return nil, true, fmt.Errorf("epubread: the book unpacks to more than %d MB", maxUnpackedBytes>>20)
	}
	return data, true, nil
}

func (r *reader) read() error {
	if err := r.checkEncryption(); err != nil {
		return err
	}
	if err := r.readPackage(); err != nil {
		return err
	}
	if r.fixedLayout() {
		return ErrFixedLayout
	}
	r.book.Meta = r.pkg.metadata()

	if err := r.readSpine(); err != nil {
		return err
	}
	if len(r.docs) == 0 {
		return notEPUB("the book has no text")
	}
	r.readTOC()
	r.readGuide()
	r.readCover()
	r.finishDocuments()
	mobiread.FinishLinks(r.book)
	return nil
}

// ---------------------------------------------------------------------------
// Protection and layout
// ---------------------------------------------------------------------------

// Font obfuscation is not protection of the book: the text is open, and
// only the embedded fonts are scrambled against lifting them out. The fonts
// are not read here at all.
var fontObfuscation = map[string]bool{
	"http://www.idpf.org/2008/embedding": true,
	"http://ns.adobe.com/pdf/enc#RC":     true,
}

// checkEncryption refuses a book any of whose files is encrypted.
func (r *reader) checkEncryption() error {
	data, ok, err := r.file("META-INF/encryption.xml")
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	var enc struct {
		Data []struct {
			Method struct {
				Algorithm string `xml:"Algorithm,attr"`
			} `xml:"EncryptionMethod"`
		} `xml:"EncryptedData"`
	}
	if err := xml.Unmarshal(data, &enc); err != nil {
		// A file that says something is encrypted and cannot be read to
		// say what is treated as protected: nothing is opened on a guess.
		return ErrEncrypted
	}
	for _, d := range enc.Data {
		if !fontObfuscation[strings.TrimSpace(d.Method.Algorithm)] {
			return ErrEncrypted
		}
	}
	return nil
}

// fixedLayout reports whether the book is laid out page by page: by the
// package's rendition:layout, or by the display options older books carry.
func (r *reader) fixedLayout() bool {
	for _, m := range r.pkg.Metadata.Metas {
		if strings.TrimSpace(m.Property) == "rendition:layout" && strings.TrimSpace(m.Value) == "pre-paginated" {
			return true
		}
	}
	data, ok, err := r.file("META-INF/com.apple.ibooks.display-options.xml")
	if err != nil || !ok {
		return false
	}
	var opts struct {
		Platforms []struct {
			Options []struct {
				Name  string `xml:"name,attr"`
				Value string `xml:",chardata"`
			} `xml:"option"`
		} `xml:"platform"`
	}
	if xml.Unmarshal(data, &opts) != nil {
		return false
	}
	for _, p := range opts.Platforms {
		for _, o := range p.Options {
			if o.Name == "fixed-layout" && strings.EqualFold(strings.TrimSpace(o.Value), "true") {
				return true
			}
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// The package document
// ---------------------------------------------------------------------------

type opfPackage struct {
	Metadata struct {
		Titles       []string     `xml:"title"`
		Creators     []opfPerson  `xml:"creator"`
		Contributors []opfPerson  `xml:"contributor"`
		Publishers   []string     `xml:"publisher"`
		Descriptions []string     `xml:"description"`
		Languages    []string     `xml:"language"`
		Dates        []string     `xml:"date"`
		Rights       []string     `xml:"rights"`
		Subjects     []string     `xml:"subject"`
		Identifiers  []opfIdent   `xml:"identifier"`
		Metas        []opfMeta    `xml:"meta"`
		DCMetadata   *opfDCNested `xml:"dc-metadata"`
	} `xml:"metadata"`
	Manifest struct {
		Items []*opfItem `xml:"item"`
	} `xml:"manifest"`
	Spine struct {
		TOC   string `xml:"toc,attr"`
		Items []struct {
			IDRef  string `xml:"idref,attr"`
			Linear string `xml:"linear,attr"`
		} `xml:"itemref"`
	} `xml:"spine"`
	Guide struct {
		References []struct {
			Type  string `xml:"type,attr"`
			Title string `xml:"title,attr"`
			Href  string `xml:"href,attr"`
		} `xml:"reference"`
	} `xml:"guide"`
}

// opfDCNested is the old OEB form, the Dublin Core elements one level down.
type opfDCNested struct {
	Titles     []string    `xml:"title"`
	Creators   []opfPerson `xml:"creator"`
	Publishers []string    `xml:"publisher"`
	Languages  []string    `xml:"language"`
}

type opfPerson struct {
	ID   string `xml:"id,attr"`
	Role string `xml:"role,attr"`
	Name string `xml:",chardata"`
}

type opfIdent struct {
	Scheme string `xml:"scheme,attr"`
	Value  string `xml:",chardata"`
}

type opfMeta struct {
	Name     string `xml:"name,attr"`
	Content  string `xml:"content,attr"`
	Property string `xml:"property,attr"`
	Refines  string `xml:"refines,attr"`
	Value    string `xml:",chardata"`
}

type opfItem struct {
	ID         string `xml:"id,attr"`
	Href       string `xml:"href,attr"`
	MediaType  string `xml:"media-type,attr"`
	Properties string `xml:"properties,attr"`

	path string
}

func (i *opfItem) has(property string) bool {
	for _, p := range strings.Fields(i.Properties) {
		if p == property {
			return true
		}
	}
	return false
}

func (r *reader) readPackage() error {
	data, ok, err := r.file("META-INF/container.xml")
	if err != nil {
		return err
	}
	if !ok {
		return notEPUB("it has no container")
	}
	var container struct {
		Rootfiles []struct {
			Path      string `xml:"full-path,attr"`
			MediaType string `xml:"media-type,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	if err := decodeXML(data, &container); err != nil {
		return notEPUB("its container cannot be read: %v", err)
	}
	opfPath := ""
	for _, rf := range container.Rootfiles {
		if rf.MediaType == "application/oebps-package+xml" || opfPath == "" {
			opfPath = rf.Path
			if rf.MediaType == "application/oebps-package+xml" {
				break
			}
		}
	}
	if opfPath == "" {
		return notEPUB("its container names no package")
	}
	opfPath = path.Clean(opfPath)
	data, ok, err = r.file(opfPath)
	if err != nil {
		return err
	}
	if !ok {
		return notEPUB("its package %s is missing", opfPath)
	}
	pkg := &opfPackage{}
	if err := decodeXML(data, pkg); err != nil {
		return notEPUB("its package cannot be read: %v", err)
	}
	if nested := pkg.Metadata.DCMetadata; nested != nil {
		pkg.Metadata.Titles = append(pkg.Metadata.Titles, nested.Titles...)
		pkg.Metadata.Creators = append(pkg.Metadata.Creators, nested.Creators...)
		pkg.Metadata.Publishers = append(pkg.Metadata.Publishers, nested.Publishers...)
		pkg.Metadata.Languages = append(pkg.Metadata.Languages, nested.Languages...)
	}
	r.pkg = pkg
	r.opfDir = path.Dir(opfPath)
	r.manifest = map[string]*opfItem{}
	r.byPath = map[string]*opfItem{}
	for _, it := range pkg.Manifest.Items {
		p, _, ok := r.resolve(r.opfDir, it.Href)
		if !ok {
			continue
		}
		it.path = p
		it.MediaType = strings.ToLower(strings.TrimSpace(it.MediaType))
		if _, dup := r.manifest[it.ID]; !dup {
			r.manifest[it.ID] = it
		}
		if _, dup := r.byPath[p]; !dup {
			r.byPath[p] = it
		}
	}
	return nil
}

// decodeXML reads a package or container file. They are XML, and some are
// written with the entities of HTML.
func decodeXML(data []byte, v any) error {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = charsetReader
	return d.Decode(v)
}

// resolve turns a reference written in a file of directory dir into a path
// in the archive and a fragment. ok is false for a reference out of the
// book.
func (r *reader) resolve(dir, ref string) (p, fragment string, ok bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" || isExternal(ref) {
		return "", "", false
	}
	if i := strings.IndexByte(ref, '#'); i >= 0 {
		ref, fragment = ref[:i], ref[i+1:]
	}
	if i := strings.IndexByte(ref, '?'); i >= 0 {
		ref = ref[:i]
	}
	if un, err := url.PathUnescape(ref); err == nil {
		ref = un
	}
	if un, err := url.PathUnescape(fragment); err == nil {
		fragment = un
	}
	if ref == "" {
		return "", fragment, true
	}
	if strings.HasPrefix(ref, "/") {
		p = path.Clean(strings.TrimPrefix(ref, "/"))
	} else {
		p = path.Clean(path.Join(dir, ref))
	}
	if p == "." || strings.HasPrefix(p, "../") {
		return "", "", false
	}
	return p, fragment, true
}

func isExternal(ref string) bool {
	lower := strings.ToLower(ref)
	for _, scheme := range []string{"http:", "https:", "mailto:", "ftp:", "tel:", "data:", "javascript:"} {
		if strings.HasPrefix(lower, scheme) {
			return true
		}
	}
	return false
}

// metadata is what the package says about the book.
func (p *opfPackage) metadata() mobiread.Metadata {
	first := func(list []string) string {
		for _, s := range list {
			if s = clean(s); s != "" {
				return s
			}
		}
		return ""
	}
	// A role is written on the name in an EPUB 2 package and in a meta
	// that refines it in an EPUB 3 one.
	roles := map[string]string{}
	for _, m := range p.Metadata.Metas {
		if strings.TrimSpace(m.Property) == "role" && strings.HasPrefix(m.Refines, "#") {
			roles[m.Refines[1:]] = strings.ToLower(clean(m.Value))
		}
	}
	md := mobiread.Metadata{
		Title:       first(p.Metadata.Titles),
		Publisher:   first(p.Metadata.Publishers),
		Description: first(p.Metadata.Descriptions),
		Language:    first(p.Metadata.Languages),
		Date:        first(p.Metadata.Dates),
		Rights:      first(p.Metadata.Rights),
	}
	for _, c := range p.Metadata.Creators {
		name := clean(c.Name)
		if name == "" {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(c.Role))
		if role == "" {
			role = roles[c.ID]
		}
		if role == "" || role == "aut" {
			md.Authors = append(md.Authors, name)
		} else {
			md.Contributors = append(md.Contributors, name)
		}
	}
	for _, c := range p.Metadata.Contributors {
		if name := clean(c.Name); name != "" {
			md.Contributors = append(md.Contributors, name)
		}
	}
	for _, s := range p.Metadata.Subjects {
		if s = clean(s); s != "" {
			md.Subjects = append(md.Subjects, s)
		}
	}
	for _, id := range p.Metadata.Identifiers {
		v := clean(id.Value)
		lower := strings.ToLower(v)
		switch {
		case strings.HasPrefix(lower, "urn:isbn:"):
			md.ISBN = v[len("urn:isbn:"):]
		case strings.EqualFold(strings.TrimSpace(id.Scheme), "isbn"):
			md.ISBN = v
		}
		if md.ISBN != "" {
			break
		}
	}
	return md
}

// clean is a value of the package without the white space around it and
// inside it.
func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

// ---------------------------------------------------------------------------
// The text
// ---------------------------------------------------------------------------

func isContentDocument(it *opfItem) bool {
	switch it.MediaType {
	case "application/xhtml+xml", "text/html", "application/x-dtbook+xml", "text/x-oeb1-document":
		return true
	}
	return false
}

// readSpine reads the book's documents in reading order.
//
// A document the spine marks as out of the reading order, linear="no", is
// one a reader reaches only by a link: the notes of a book that keeps them
// apart, or the page a cover picture is wrapped in. It is read when the text
// links to it and placed after the text, and left out otherwise.
func (r *reader) readSpine() error {
	var aside []*opfItem
	seen := map[string]bool{}
	for _, ref := range r.pkg.Spine.Items {
		it := r.manifest[ref.IDRef]
		if it == nil || !isContentDocument(it) || seen[it.path] {
			continue
		}
		seen[it.path] = true
		if strings.EqualFold(strings.TrimSpace(ref.Linear), "no") {
			aside = append(aside, it)
			continue
		}
		if err := r.readDocument(it); err != nil {
			return err
		}
	}
	// The documents out of the reading order that the text leads to, and
	// the ones those lead to in turn.
	for {
		linked := r.linkedPaths()
		added := false
		for i, it := range aside {
			if it == nil || !linked[it.path] {
				continue
			}
			if err := r.readDocument(it); err != nil {
				return err
			}
			aside[i] = nil
			added = true
		}
		if !added {
			return nil
		}
	}
}

func (r *reader) readDocument(it *opfItem) error {
	data, ok, err := r.file(it.path)
	if err != nil {
		return err
	}
	if !ok {
		// A spine that names a file the archive does not carry is short
		// of that file, and the rest of the book is still a book.
		return nil
	}
	doc, err := parseDocument(data)
	if err != nil {
		return notEPUB("%s cannot be parsed: %v", it.path, err)
	}
	r.book.Report.TextBytes += len(data)
	r.docIndex[it.path] = len(r.docs)
	r.docs = append(r.docs, &document{path: it.path, doc: doc})
	return nil
}

// linkedPaths are the files the documents read so far link to.
func (r *reader) linkedPaths() map[string]bool {
	out := map[string]bool{}
	for _, d := range r.docs {
		walk(d.doc, func(n *html.Node) bool {
			if n.DataAtom != atom.A && n.DataAtom != atom.Area {
				return true
			}
			if p, _, ok := r.resolve(path.Dir(d.path), attr(n, "href")); ok && p != "" {
				out[p] = true
			}
			return true
		})
	}
	return out
}

// docID is the book-wide id of an id document k gave.
func docID(k int, id string) string { return fmt.Sprintf("p%d-%s", k, id) }

// topID is the id of the anchor at the top of document k, for what points
// at the document as a whole.
func topID(k int) string { return fmt.Sprintf("doc-%d", k) }

// target is the id a reference from a file of directory dir leads to, when
// it leads into the text. self is the document the reference stands in, -1
// for a reference from outside the text.
func (r *reader) target(dir, ref string, self int) (string, bool) {
	p, fragment, ok := r.resolve(dir, ref)
	if !ok {
		return "", false
	}
	k := self
	if p != "" {
		var found bool
		if k, found = r.docIndex[p]; !found {
			return "", false
		}
	}
	if k < 0 {
		return "", false
	}
	if fragment != "" {
		return docID(k, fragment), true
	}
	r.topAnchor[k] = true
	return topID(k), true
}

// finishDocuments gives every id its book-wide form, points every link and
// picture at what it means, gathers the style sheets, and hands the
// documents to the book.
func (r *reader) finishDocuments() {
	for k, d := range r.docs {
		dir := path.Dir(d.path)
		walk(d.doc, func(n *html.Node) bool {
			if id := attr(n, "id"); id != "" {
				setAttr(n, "id", docID(k, id))
			}
			// The old name attribute is an id by another name.
			if name, ok := takeAttr(n, "name"); ok && n.DataAtom == atom.A && attr(n, "id") == "" {
				setAttr(n, "id", docID(k, name))
			}
			switch n.DataAtom {
			case atom.A, atom.Area:
				href := strings.TrimSpace(attr(n, "href"))
				if href == "" || isExternal(href) {
					break
				}
				if id, ok := r.target(dir, href, k); ok {
					setAttr(n, "href", "#"+id)
				} else {
					// Not a place in the text; the link is counted and
					// dropped when the links are finished.
					setAttr(n, "href", "#")
				}
			case atom.Img:
				if res := r.picture(dir, attr(n, "src")); res != nil {
					setAttr(n, "src", res.Name)
				} else {
					r.book.Report.MissingImages++
					removeAttr(n, "src")
				}
			case atom.Link:
				if hasToken(attr(n, "rel"), "stylesheet") {
					r.addSheet(dir, attr(n, "href"))
				}
			case atom.Style:
				if css := strings.TrimSpace(textOf(n)); css != "" {
					r.book.Styles = append(r.book.Styles, css)
				}
			}
			return true
		})
	}
	for k, d := range r.docs {
		if r.topAnchor[k] {
			if body := find(d.doc, atom.Body); body != nil {
				anchor := &html.Node{Type: html.ElementNode, Data: "span", DataAtom: atom.Span,
					Attr: []html.Attribute{{Key: "id", Val: topID(k)}}}
				body.InsertBefore(anchor, body.FirstChild)
			}
		}
		r.book.Parts = append(r.book.Parts, &mobiread.Part{Doc: d.doc})
	}
}

func (r *reader) addSheet(dir, href string) {
	p, _, ok := r.resolve(dir, href)
	if !ok || p == "" || r.sheetSeen[p] {
		return
	}
	r.sheetSeen[p] = true
	data, ok, err := r.file(p)
	if err != nil || !ok {
		return
	}
	r.book.Styles = append(r.book.Styles, decodeText(data))
}

// ---------------------------------------------------------------------------
// Pictures
// ---------------------------------------------------------------------------

// picture returns the picture a reference names, adding it to the book, or
// nil when the archive does not carry it.
func (r *reader) picture(dir, ref string) *mobiread.Resource {
	p, _, ok := r.resolve(dir, ref)
	if !ok || p == "" {
		return nil
	}
	return r.pictureAt(p)
}

func (r *reader) pictureAt(p string) *mobiread.Resource {
	if res, ok := r.pictures[p]; ok {
		return res
	}
	data, ok, err := r.file(p)
	if err != nil || !ok || len(data) == 0 {
		r.pictures[p] = nil
		return nil
	}
	mediaType := ""
	if it := r.byPath[p]; it != nil && strings.HasPrefix(it.MediaType, "image/") {
		mediaType = it.MediaType
	}
	if sniffed := sniffImage(data); sniffed != "" {
		// What the file is outranks what the package calls it.
		mediaType = sniffed
	}
	if mediaType == "" {
		r.pictures[p] = nil
		return nil
	}
	res := &mobiread.Resource{Name: r.pictureName(p, mediaType), MediaType: mediaType, Data: data}
	r.pictures[p] = res
	r.book.Resources[res.Name] = res
	if !carried[mediaType] {
		r.book.Report.UnsupportedImages = append(r.book.Report.UnsupportedImages, res.Name)
	}
	return res
}

// carried are the picture formats an EPUB carries.
var carried = map[string]bool{
	"image/jpeg": true, "image/png": true, "image/gif": true, "image/svg+xml": true, "image/webp": true,
}

var imageExtensions = map[string]string{
	"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/svg+xml": ".svg",
	"image/webp": ".webp", "image/bmp": ".bmp", "image/tiff": ".tif",
}

// pictureName is the name the book knows a picture by: its file name, made
// plain, with the extension of what it is, and told apart from another
// picture of the same name in another folder.
func (r *reader) pictureName(p, mediaType string) string {
	base := path.Base(p)
	stem := strings.TrimSuffix(base, path.Ext(base))
	var b strings.Builder
	for _, c := range stem {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
			b.WriteRune(c)
		default:
			b.WriteByte('-')
		}
	}
	stem = strings.Trim(b.String(), "-")
	if stem == "" {
		stem = "image"
	}
	ext := imageExtensions[mediaType]
	if ext == "" {
		ext = strings.ToLower(path.Ext(base))
	}
	name := stem + ext
	for n := 2; r.book.Resources[name] != nil; n++ {
		name = fmt.Sprintf("%s-%d%s", stem, n, ext)
	}
	return name
}

func sniffImage(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}):
		return "image/jpeg"
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "image/gif"
	case len(b) > 12 && bytes.HasPrefix(b, []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")):
		return "image/webp"
	case bytes.HasPrefix(b, []byte("BM")) && len(b) > 14:
		return "image/bmp"
	case bytes.HasPrefix(b, []byte("II*\x00")), bytes.HasPrefix(b, []byte("MM\x00*")):
		return "image/tiff"
	}
	return ""
}

// readCover finds the cover picture the package names: the item an EPUB 3
// package marks as the cover image, or the one an EPUB 2 package's cover
// meta names.
func (r *reader) readCover() {
	var item *opfItem
	for _, it := range r.pkg.Manifest.Items {
		if it.path != "" && it.has("cover-image") {
			item = it
			break
		}
	}
	if item == nil {
		for _, m := range r.pkg.Metadata.Metas {
			if strings.EqualFold(strings.TrimSpace(m.Name), "cover") {
				if it := r.manifest[strings.TrimSpace(m.Content)]; it != nil && it.path != "" {
					item = it
					break
				}
			}
		}
	}
	if item == nil {
		return
	}
	if res := r.pictureAt(item.path); res != nil && res.MediaType != "image/svg+xml" {
		r.book.Cover = res
	}
}

// ---------------------------------------------------------------------------
// The table of contents and the guide
// ---------------------------------------------------------------------------

// readTOC reads the table of contents: the navigation document of an EPUB 3
// book, or the NCX of an EPUB 2 one.
func (r *reader) readTOC() {
	var nav, ncx *opfItem
	for _, it := range r.pkg.Manifest.Items {
		if it.path == "" {
			continue
		}
		if nav == nil && it.has("nav") {
			nav = it
		}
		if ncx == nil && it.MediaType == "application/x-dtbncx+xml" {
			ncx = it
		}
	}
	if it := r.manifest[strings.TrimSpace(r.pkg.Spine.TOC)]; it != nil && it.path != "" {
		ncx = it
	}

	var entries []mobiread.TOCEntry
	var ok bool
	if nav != nil {
		entries, ok = r.readNav(nav)
	}
	if len(entries) == 0 && ncx != nil {
		entries, ok = r.readNCX(ncx)
	}
	if (nav != nil || ncx != nil) && !ok {
		r.book.Report.TOCUnreadable = true
		return
	}
	// A layout program asked for no table of contents still writes one
	// line, the document's own name pointing at its first page. That lists
	// nothing, and a book whose titles are told only by their type must be
	// read as one that has no contents.
	if len(entries) == 1 && entries[0].Target == topID(0) {
		// Nothing else has pointed at the first page yet: the guide and
		// the text's own links are read after this.
		delete(r.topAnchor, 0)
		return
	}
	r.book.TOC = entries
}

// readNCX reads an EPUB 2 table of contents.
func (r *reader) readNCX(it *opfItem) ([]mobiread.TOCEntry, bool) {
	data, ok, err := r.file(it.path)
	if err != nil || !ok {
		return nil, false
	}
	type navPoint struct {
		Label   string `xml:"navLabel>text"`
		Content struct {
			Src string `xml:"src,attr"`
		} `xml:"content"`
		Points []navPoint `xml:"navPoint"`
	}
	var ncx struct {
		Points []navPoint `xml:"navMap>navPoint"`
	}
	if err := decodeXML(data, &ncx); err != nil {
		return nil, false
	}
	dir := path.Dir(it.path)
	var out []mobiread.TOCEntry
	var add func(points []navPoint, depth, parent int)
	add = func(points []navPoint, depth, parent int) {
		for _, p := range points {
			e := mobiread.TOCEntry{Title: clean(p.Label), Depth: depth, Parent: parent}
			if id, ok := r.target(dir, p.Content.Src, -1); ok {
				e.Target = id
			}
			out = append(out, e)
			add(p.Points, depth+1, len(out)-1)
		}
	}
	add(ncx.Points, 0, -1)
	return out, true
}

// readNav reads an EPUB 3 navigation document: its table of contents, and
// its landmarks, which are the guide of such a book.
func (r *reader) readNav(it *opfItem) ([]mobiread.TOCEntry, bool) {
	data, ok, err := r.file(it.path)
	if err != nil || !ok {
		return nil, false
	}
	doc, err := parseDocument(data)
	if err != nil {
		return nil, false
	}
	dir := path.Dir(it.path)
	self := -1
	if k, ok := r.docIndex[it.path]; ok {
		self = k
	}
	var toc, landmarks *html.Node
	walk(doc, func(n *html.Node) bool {
		if n.DataAtom != atom.Nav {
			return true
		}
		switch {
		case hasToken(attr(n, "epub:type"), "toc") && toc == nil:
			toc = n
		case hasToken(attr(n, "epub:type"), "landmarks") && landmarks == nil:
			landmarks = n
		}
		return true
	})
	if toc == nil {
		return nil, false
	}

	var out []mobiread.TOCEntry
	var list func(ol *html.Node, depth, parent int)
	list = func(ol *html.Node, depth, parent int) {
		for li := ol.FirstChild; li != nil; li = li.NextSibling {
			if li.DataAtom != atom.Li {
				continue
			}
			at := parent
			for c := li.FirstChild; c != nil; c = c.NextSibling {
				switch c.DataAtom {
				case atom.A, atom.Span:
					e := mobiread.TOCEntry{Title: clean(textOf(c)), Depth: depth, Parent: parent}
					if id, ok := r.target(dir, attr(c, "href"), self); ok && c.DataAtom == atom.A {
						e.Target = id
					}
					out = append(out, e)
					at = len(out) - 1
				case atom.Ol:
					list(c, depth+1, at)
				}
			}
		}
	}
	if ol := child(toc, atom.Ol); ol != nil {
		list(ol, 0, -1)
	}

	if landmarks != nil {
		walk(landmarks, func(n *html.Node) bool {
			if n.DataAtom != atom.A {
				return true
			}
			typ := guideType(attr(n, "epub:type"))
			if typ == "" {
				return true
			}
			ref := mobiread.GuideRef{Type: typ, Title: clean(textOf(n))}
			if id, ok := r.target(dir, attr(n, "href"), self); ok {
				ref.Target = id
			}
			r.book.Guide = append(r.book.Guide, ref)
			return true
		})
	}
	return out, true
}

// guideType is the guide type a landmark's semantics come to, in the words
// the guide of an EPUB 2 book uses.
func guideType(epubType string) string {
	for _, word := range strings.Fields(epubType) {
		switch word {
		case "bodymatter":
			return "text"
		case "toc":
			return "toc"
		case "cover":
			return "cover"
		case "titlepage":
			return "title-page"
		case "copyright-page", "imprint":
			return "copyright-page"
		}
	}
	return ""
}

// readGuide reads the guide of an EPUB 2 package: where the text starts,
// where the printed contents page is.
func (r *reader) readGuide() {
	for _, ref := range r.pkg.Guide.References {
		g := mobiread.GuideRef{Type: strings.ToLower(strings.TrimSpace(ref.Type)), Title: clean(ref.Title)}
		if id, ok := r.target(r.opfDir, ref.Href, -1); ok {
			g.Target = id
		}
		r.book.Guide = append(r.book.Guide, g)
	}
}
