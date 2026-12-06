package ebook

import (
	"fmt"
	"mime"
	"path"
	"sort"
	"strings"
	"time"
)

// The assembler.
//
// It takes a document, adds the pages the publisher does not write, decides
// filenames and identifiers, and produces the finished container. Every
// decision that used to be made by rewriting somebody else's EPUB is made
// here, before anything is written.

// Cover is the image the publisher supplied for the front of the book.
type Cover struct {
	Data      []byte
	MediaType string
	// Filename is the original name, used only to pick an extension.
	Filename string
}

// AssembleOptions carries everything that is not in the document itself.
type AssembleOptions struct {
	Cover *Cover
	// Now is the build time, stamped into dcterms:modified. Injectable so a
	// test can assert a byte-identical build.
	Now time.Time
	// Typography enables the Albanian typographic pass over text nodes.
	Typography bool
}

// Assemble turns a document into the files of a finished EPUB.
func Assemble(d *Document, opts AssembleOptions) ([]containerFile, error) {
	if d == nil {
		return nil, fmt.Errorf("nil document")
	}
	L := newLocale(d.Meta.Language())

	if opts.Now.IsZero() {
		opts.Now = time.Now().UTC()
	}
	d.Meta.Modified = opts.Now.UTC().Format("2006-01-02T15:04:05Z")

	// The manuscript's headings first: numbers apart from names, then
	// capitals set as sentences. Both read the raw text, before the
	// typographic pass adds anything to it.
	splitDivisionLabels(d)
	recaseDisplayCapitals(d)

	if opts.Typography {
		typesetMetadata(&d.Meta)
		applyTypography(d)
	}
	for _, s := range d.AllSections() {
		s.TitleText = divisionNavText(s)
	}
	if s := soleText(d.Sections); s != nil {
		s.TitleText = d.Meta.Title
	}

	// The generated pages are built from the details, which are already
	// typeset, and are typeset as pages themselves so they carry the same
	// line-breaking rules as the text around them.
	front, back := generatedSections(d, L)
	if opts.Typography {
		for _, s := range append(append([]*Section{}, front...), back...) {
			typesetBlocks(s.Blocks)
		}
	}
	// A colophon closes the book, after the notes.
	var text, colophons []*Section
	for _, s := range d.Sections {
		if s.Kind.ID == "colophon" {
			colophons = append(colophons, s)
		} else {
			text = append(text, s)
		}
	}
	d.Sections = append(append(withOpeningPages(front, text), back...), colophons...)

	assignDepth(d)
	assignSectionIdentity(d)
	wireNotes(d)
	resolveAnchors(d)
	linkListOfIllustrations(d)

	if err := d.Validate(); err != nil {
		return nil, err
	}

	files := []containerFile{
		{Path: "META-INF/container.xml", Data: []byte(containerXML)},
		// Apple Books substitutes its own typography unless the book says
		// its fonts are deliberate. Without this the embedded Newsreader
		// and everything set on it are only advisory there.
		{Path: "META-INF/com.apple.ibooks.display-options.xml", Data: []byte(appleDisplayOptions)},
	}

	var items []manifestItem
	var spine []spineItem

	// The cover image. Following Standard Ebooks, the book carries no
	// cover.xhtml: the image is declared with the cover-image property and
	// every current reading system renders it from there. A cover page in
	// the spine would show the reader the cover twice, once as the reading
	// system's own thumbnail and once as page one.
	if opts.Cover != nil && len(opts.Cover.Data) > 0 {
		name := "cover" + coverExtension(opts.Cover)
		files = append(files, containerFile{
			Path: "EPUB/images/" + name,
			Data: opts.Cover.Data,
		})
		items = append(items, manifestItem{
			ID:         "cover-image",
			Href:       "images/" + name,
			MediaType:  opts.Cover.MediaType,
			Properties: "cover-image",
		})
	}

	// Stylesheets and fonts, embedded in the binary and identical in every
	// Kolibër edition.
	for _, a := range styleAssets() {
		files = append(files, containerFile{Path: "EPUB/" + a.Href, Data: a.Data})
		items = append(items, manifestItem{ID: a.ID, Href: a.Href, MediaType: a.MediaType})
	}

	// Images out of the manuscript.
	for _, m := range d.Media {
		files = append(files, containerFile{Path: "EPUB/images/" + m.Filename, Data: m.Data})
		items = append(items, manifestItem{
			ID:        "img-" + sanitizeID(m.Filename),
			Href:      "images/" + m.Filename,
			MediaType: m.MediaType,
		})
	}

	// Content documents, in spine order.
	ordered := spineOrder(d)
	for _, s := range ordered {
		doc := renderSectionDocument(s, d.Meta.Language(), d.Meta.Title, L)
		files = append(files, containerFile{Path: "EPUB/text/" + s.Filename, Data: []byte(doc)})
		items = append(items, manifestItem{
			ID:        "text-" + s.ID,
			Href:      "text/" + s.Filename,
			MediaType: "application/xhtml+xml",
		})
		spine = append(spine, spineItem{IDRef: "text-" + s.ID, Linear: true})
	}

	// The navigation document.
	nav := buildNav(d, tocEntries(d), landmarksFor(d), L)
	files = append(files, containerFile{Path: "EPUB/nav.xhtml", Data: []byte(nav)})
	items = append(items, manifestItem{
		ID:         "nav",
		Href:       "nav.xhtml",
		MediaType:  "application/xhtml+xml",
		Properties: "nav",
	})

	// The package document, last, because it describes everything above.
	opf := buildOPF(d, items, spine, L)
	files = append(files, containerFile{Path: "EPUB/content.opf", Data: []byte(opf)})

	return files, nil
}

// generatedSections builds the pages the publisher does not write, for the
// front and the back of the book.
//
// A generated page is skipped when the manuscript already carries one of the
// same kind. A publisher who typed their own dedication into Word gets
// theirs, not ours, and one who kept a print edition's title page or
// copyright page gets that one: nothing is duplicated.
func generatedSections(d *Document, L *localeStrings) (front, back []*Section) {
	present := map[string]bool{}
	for _, s := range d.Sections {
		if s.Kind != nil {
			present[s.Kind.ID] = true
		}
	}

	if !present["titlepage"] {
		front = append(front, buildTitlePage(d.Meta, L))
	}
	if !present["imprint"] {
		if p := buildImprint(d.Meta, L); p != nil {
			front = append(front, p)
		}
	}
	if !present["dedication"] {
		if p := buildDedication(d.Meta, L); p != nil {
			front = append(front, p)
		}
	}

	if p := buildEndnotes(d.Notes, L); p != nil {
		back = append(back, p)
	}
	if p := buildListOfIllustrations(collectFigures(d), L); p != nil {
		back = append(back, p)
	}
	return front, back
}

// openingOrder is where a book's opening pages stand in a printed book: the
// half title, then the title page, then the copyright page.
var openingOrder = map[string]int{"halftitlepage": 1, "titlepage": 2, "imprint": 3}

// withOpeningPages puts the generated front pages before the manuscript's
// own sections. The manuscript's own opening pages, a half title or a print
// edition's title page or copyright page, keep their place in the printed
// order among the generated ones; the other generated pages, such as the
// dedication, follow them. The opening pages are the manuscript's front
// matter up to its first other front page: the spine sets front matter
// first, so a title page after a publisher's notice still opens the book.
func withOpeningPages(front, sections []*Section) []*Section {
	var own []*Section
	taken := map[*Section]bool{}
	for _, s := range sections {
		if s.Kind.Matter != MatterFront {
			continue
		}
		if openingOrder[s.Kind.ID] == 0 {
			break
		}
		own = append(own, s)
		taken[s] = true
	}
	var opening, rest []*Section
	for _, s := range front {
		if openingOrder[s.Kind.ID] > 0 {
			opening = append(opening, s)
		} else {
			rest = append(rest, s)
		}
	}
	out := make([]*Section, 0, len(front)+len(sections))
	for len(own) > 0 || len(opening) > 0 {
		if len(opening) == 0 || (len(own) > 0 && openingOrder[own[0].Kind.ID] <= openingOrder[opening[0].Kind.ID]) {
			out, own = append(out, own[0]), own[1:]
		} else {
			out, opening = append(out, opening[0]), opening[1:]
		}
	}
	out = append(out, rest...)
	for _, s := range sections {
		if !taken[s] {
			out = append(out, s)
		}
	}
	return out
}

// linkListOfIllustrations points the list of illustrations at the figures.
// The list is decided before filenames and fragment identifiers exist, so
// its links are only written once they do.
func linkListOfIllustrations(d *Document) {
	for _, s := range d.Sections {
		if s.Kind == nil || s.Kind.ID != "loi" {
			continue
		}
		for _, b := range s.Blocks {
			if nl, ok := b.(*navList); ok {
				nl.Entries = collectFigures(d)
			}
		}
	}
}

// assignDepth records how deep each division sits, which is how much deeper
// its headings render.
func assignDepth(d *Document) {
	var walk func([]*Section, int)
	walk = func(ss []*Section, depth int) {
		for _, s := range ss {
			s.depth = depth
			// The rest of a division is as deep as the division.
			if s.Continues != nil {
				s.depth = s.Continues.depth
			}
			walk(s.Children, depth+1)
		}
	}
	walk(d.Sections, 0)
}

// appleDisplayOptions tells Apple Books the book's fonts are deliberate.
const appleDisplayOptions = `<?xml version="1.0" encoding="utf-8"?>
<display_options>
	<platform name="*">
		<option name="specified-fonts">true</option>
	</platform>
</display_options>
`

// spineOrder flattens the section tree into reading order.
//
// Front matter first, then body, then back matter, each keeping the order the
// manuscript put them in. A part and the chapters inside it stay together,
// which is why this walks the tree rather than sorting a flat list.
func spineOrder(d *Document) []*Section {
	buckets := map[Matter][]*Section{}
	for _, s := range d.Sections {
		buckets[s.Kind.Matter] = append(buckets[s.Kind.Matter], s)
	}
	var out []*Section
	var walk func([]*Section)
	walk = func(ss []*Section) {
		for _, s := range ss {
			out = append(out, s)
			walk(s.Children)
		}
	}
	for _, m := range []Matter{MatterFront, MatterBody, MatterBack} {
		walk(buckets[m])
	}
	return out
}

// assignSectionIdentity gives every section a unique id and filename.
func assignSectionIdentity(d *Document) {
	used := map[string]bool{}
	counters := map[string]int{}

	for _, s := range d.AllSections() {
		if s.Kind == nil {
			continue
		}
		base := s.ID
		if base == "" && s.Continues != nil {
			// Named after the division it goes on with, and not counted.
			base = s.Continues.ID + "-text"
		}
		if base == "" && s.TranslationOf != nil {
			// Named after the text it translates, which comes first, and
			// not counted among the book's poems or chapters.
			base = s.TranslationOf.ID + "-" + s.Lang
		}
		if base == "" {
			base = s.Kind.Slug
			if s.Kind.Repeatable {
				counters[s.Kind.ID]++
				s.Number = counters[s.Kind.ID]
				base = fmt.Sprintf("%s-%d", s.Kind.Slug, s.Number)
			}
		}
		id := base
		for n := 2; used[id]; n++ {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		used[id] = true
		s.ID = id
		s.Filename = id + ".xhtml"
	}

	// Heading and figure fragment identifiers, unique across the whole book
	// so a link never lands on the wrong one.
	for _, s := range d.AllSections() {
		ForEachBlock(s.Blocks, func(b Block) {
			switch v := b.(type) {
			case *Heading:
				if v.ID == "" {
					v.ID = uniqueID(used, "h-"+slugify(InlineText(v.Content)))
				}
			case *Figure:
				if v.ID == "" {
					v.ID = uniqueID(used, "fig-"+slugify(v.Alt))
				}
			}
		})
	}
}

func uniqueID(used map[string]bool, base string) string {
	if base == "" || base == "h-" || base == "fig-" {
		base += "x"
	}
	id := base
	for n := 2; used[id]; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	used[id] = true
	return id
}

// wireNotes records, for each note, which document holds the reference that
// points at it, so the endnote's backlink has somewhere real to go.
func wireNotes(d *Document) {
	byNumber := map[int]*Note{}
	for _, n := range d.Notes {
		byNumber[n.Number] = n
	}
	for _, s := range d.AllSections() {
		file := s.Filename
		forEachSectionInline(s, func(in Inline) {
			if ref, ok := in.(*NoteRef); ok {
				if n := byNumber[ref.Number]; n != nil && n.RefFile == "" {
					n.RefFile = file
				}
			}
		})
	}
}

// resolveAnchors points internal links at the document their target ended
// up in. A link is written against an anchor's id alone, "#ref-12", because
// filenames do not exist until the book is assembled; once they do, the link
// becomes "chapter-4.xhtml#ref-12", or the document itself for an anchor that
// opens a division. A note's anchors are on the endnotes page. A fragment
// that names no anchor is left as it is.
func resolveAnchors(d *Document) {
	where := map[string]string{}
	var endnotes string
	for _, s := range d.AllSections() {
		if s.Kind != nil && s.Kind.ID == "endnotes" {
			endnotes = s.Filename
		}
		for _, id := range s.Anchors {
			where[id] = s.Filename
		}
		file := s.Filename
		forEachSectionInline(s, func(in Inline) {
			if a, ok := in.(*Anchor); ok {
				where[a.ID] = file + "#" + a.ID
			}
		})
	}
	for _, n := range d.Notes {
		forEachInline(n.Blocks, func(in Inline) {
			if a, ok := in.(*Anchor); ok && endnotes != "" {
				where[a.ID] = endnotes + "#" + a.ID
			}
		})
	}
	if len(where) == 0 {
		return
	}
	point := func(in Inline) {
		if l, ok := in.(*Link); ok && strings.HasPrefix(l.Href, "#") {
			if to, ok := where[l.Href[1:]]; ok {
				l.Href = to
			}
		}
	}
	for _, s := range d.AllSections() {
		forEachSectionInline(s, point)
	}
	for _, n := range d.Notes {
		forEachInline(n.Blocks, point)
	}
}

// collectFigures gathers every captioned figure for the list of illustrations.
func collectFigures(d *Document) []figureRef {
	var out []figureRef
	for _, s := range d.AllSections() {
		file := s.Filename
		ForEachBlock(s.Blocks, func(b Block) {
			f, ok := b.(*Figure)
			if !ok {
				return
			}
			label := InlineText(f.Caption)
			if label == "" {
				label = strings.TrimSpace(f.Alt)
			}
			if label == "" {
				// An illustration with neither caption nor description has
				// nothing to list under, and inventing a label would be
				// worse than leaving it out of the list.
				return
			}
			out = append(out, figureRef{File: file, ID: f.ID, Text: label})
		})
	}
	return out
}

// tocEntries builds the table of contents.
func tocEntries(d *Document) []navEntry {
	var build func([]*Section) []navEntry
	build = func(ss []*Section) []navEntry {
		var out []navEntry
		for _, s := range ss {
			// A translation is reached from the text it translates, and the
			// rest of a division from the division.
			if s.TranslationOf != nil || s.Continues != nil {
				continue
			}
			title := s.TitleText
			if title == "" {
				title = InlineText(s.Title)
			}
			if title == "" {
				title = newLocale(d.Meta.Language()).sectionTitle(s.Kind.ID)
			}
			if title == "" {
				continue
			}
			children := build(s.Children)
			if len(children) == 0 {
				children = subheadingEntries(s)
			}
			out = append(out, navEntry{
				Href:     "text/" + s.Filename,
				Text:     title,
				Children: children,
			})
		}
		return out
	}

	buckets := map[Matter][]*Section{}
	for _, s := range d.Sections {
		buckets[s.Kind.Matter] = append(buckets[s.Kind.Matter], s)
	}
	var out []navEntry
	for _, m := range []Matter{MatterFront, MatterBody, MatterBack} {
		out = append(out, build(buckets[m])...)
	}
	return out
}

// subheadingEntries lists a division's first level of headings under it in
// the contents. Two levels are the most Apple Books draws, a third flattens
// the first into the second, so a book with parts lists part and chapter,
// and a book without lists chapter and section.
func subheadingEntries(s *Section) []navEntry {
	if s.depth > 0 {
		return nil
	}
	top := 0
	for _, b := range s.Blocks {
		if h, ok := b.(*Heading); ok && (top == 0 || h.Level < top) {
			top = h.Level
		}
	}
	var out []navEntry
	for _, b := range s.Blocks {
		h, ok := b.(*Heading)
		if !ok || h.Level != top || h.ID == "" {
			continue
		}
		text := strings.TrimRight(InlineText(h.Content), ".")
		if text == "" {
			continue
		}
		out = append(out, navEntry{Href: "text/" + s.Filename + "#" + h.ID, Text: text})
	}
	return out
}

// landmarksFor builds the landmarks navigation a reading system uses to jump
// to the start of the book, the notes and the front matter.
func landmarksFor(d *Document) []landmark {
	L := newLocale(d.Meta.Language())
	var out []landmark
	seen := map[string]bool{}
	bodyStarted := false

	for _, s := range spineOrder(d) {
		if s.Kind == nil {
			continue
		}
		// The first body-matter division is where reading starts.
		if !bodyStarted && s.Kind.Matter == MatterBody {
			bodyStarted = true
			// A nav anchor with no text is an EPUBCheck error, and the first
			// division of a book is often untitled.
			text := s.TitleText
			if text == "" {
				text = L.sectionTitle(s.Kind.ID)
			}
			out = append(out, landmark{
				Href: "text/" + s.Filename,
				Type: "bodymatter",
				Text: text,
			})
		}
		lm := s.Kind.Landmark
		if lm == "" || lm == "bodymatter" || seen[lm] {
			continue
		}
		seen[lm] = true
		title := s.TitleText
		if title == "" {
			title = L.sectionTitle(s.Kind.ID)
		}
		if title == "" {
			continue
		}
		out = append(out, landmark{Href: "text/" + s.Filename, Type: lm, Text: title})
	}

	sort.SliceStable(out, func(i, j int) bool {
		rank := func(t string) int {
			switch t {
			case "cover":
				return 0
			case "titlepage":
				return 1
			case "imprint":
				return 2
			case "toc":
				return 3
			case "bodymatter":
				return 4
			}
			return 5
		}
		return rank(out[i].Type) < rank(out[j].Type)
	})
	return out
}

// coverExtension picks the file extension for the cover from its media type,
// falling back to the supplied filename.
func coverExtension(c *Cover) string {
	switch c.MediaType {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/svg+xml":
		return ".svg"
	case "image/webp":
		return ".webp"
	}
	if ext := strings.ToLower(path.Ext(c.Filename)); ext != "" {
		return ext
	}
	return ".jpg"
}

// MediaTypeForFilename returns the IANA type for an image the manuscript
// carried, or "" when the format has no place in an EPUB.
func MediaTypeForFilename(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".svg":
		return "image/svg+xml"
	case ".webp":
		return "image/webp"
	}
	if t := mime.TypeByExtension(path.Ext(name)); strings.HasPrefix(t, "image/") {
		return t
	}
	return ""
}

// slugify reduces a title to a filename-safe fragment.
func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == 'ë':
			b.WriteRune('e')
			lastDash = false
		case r == 'ç':
			b.WriteRune('c')
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteRune('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 48 {
		out = strings.Trim(out[:48], "-")
	}
	return out
}

// sanitizeID makes an XML identifier out of a filename.
func sanitizeID(s string) string {
	s = slugify(s)
	if s == "" {
		return "x"
	}
	if s[0] >= '0' && s[0] <= '9' {
		s = "i" + s
	}
	return s
}
