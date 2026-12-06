package ebook

import (
	"fmt"
	"strings"
)

// The package document.
//
// This is the half of an EPUB that machines read: retailers, libraries,
// catalogue importers and reading systems all take the book's identity from
// here, not from the title page. Everything the publisher entered on the
// details form arrives here, which is the difference between metadata that
// exists and metadata that counts.

// manifestItem is one file in the package manifest.
type manifestItem struct {
	ID         string
	Href       string
	MediaType  string
	Properties string
}

// spineItem is one document in the reading order.
type spineItem struct {
	IDRef  string
	Linear bool
}

// buildOPF writes the package document.
func buildOPF(d *Document, items []manifestItem, spine []spineItem, L *localeStrings) string {
	m := d.Meta
	var b strings.Builder

	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	// No prefix attribute is needed. Every vocabulary the package metadata
	// uses (dcterms, marc, schema) is a reserved prefix in EPUB 3, already
	// known to every reading system. Declaring reserved prefixes is allowed
	// but pointless, and a package declaration would not reach the content
	// documents anyway; those declare z3998 on their own root.
	fmt.Fprintf(&b, `<package xmlns="http://www.idpf.org/2007/opf" dir="ltr" unique-identifier="uid" version="3.0" xml:lang="%s">`+"\n", escapeAttr(m.Language()))

	// Metadata.
	b.WriteString("\t" + `<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">` + "\n")

	// Identity. The UUID is the book's permanent identity and never changes
	// across builds or editions. An ISBN, when the book has one, is a second
	// identifier rather than the primary one, because Kolibër's own editions
	// frequently have no ISBN and an identifier that is sometimes absent
	// cannot be the one a reading system keys its storage on.
	fmt.Fprintf(&b, "\t\t"+`<dc:identifier id="uid">urn:uuid:%s</dc:identifier>`+"\n", escapeText(m.Identifier))
	if isbn := NormalizeISBN(m.ISBN); isbn != "" {
		fmt.Fprintf(&b, "\t\t"+`<dc:identifier>urn:isbn:%s</dc:identifier>`+"\n", escapeText(isbn))
	}

	// Title, and the subtitle as a proper second title rather than as text
	// glued onto the first.
	fmt.Fprintf(&b, "\t\t"+`<dc:title id="title">%s</dc:title>`+"\n", escapeText(m.Title))
	b.WriteString("\t\t" + `<meta refines="#title" property="title-type">main</meta>` + "\n")
	if st := strings.TrimSpace(m.Subtitle); st != "" {
		fmt.Fprintf(&b, "\t\t"+`<dc:title id="subtitle">%s</dc:title>`+"\n", escapeText(st))
		b.WriteString("\t\t" + `<meta refines="#subtitle" property="title-type">subtitle</meta>` + "\n")
	}

	// Every language the book is in, its own first: reading systems take
	// the first as the book's language.
	for _, lang := range m.Languages {
		if lang = strings.TrimSpace(lang); lang != "" {
			fmt.Fprintf(&b, "\t\t"+`<dc:language>%s</dc:language>`+"\n", escapeText(lang))
		}
	}

	// Contributors. Authors are creators; everyone else is a contributor,
	// and all of them carry the MARC relator code that says what they did.
	// Without the relator a translator and an illustrator are the same
	// anonymous name to every catalogue that reads the file.
	ci := 0
	for _, c := range m.Contributors {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		ci++
		id := fmt.Sprintf("contrib-%d", ci)
		tag := "dc:contributor"
		if c.Role == RoleAuthor {
			tag = "dc:creator"
		}
		fmt.Fprintf(&b, "\t\t"+`<%s id="%s">%s</%s>`+"\n", tag, id, escapeText(name), tag)
		fmt.Fprintf(&b, "\t\t"+`<meta refines="#%s" property="role" scheme="marc:relators">%s</meta>`+"\n", id, escapeText(c.Role))
		if fa := strings.TrimSpace(c.FileAs); fa != "" {
			fmt.Fprintf(&b, "\t\t"+`<meta refines="#%s" property="file-as">%s</meta>`+"\n", id, escapeText(fa))
		}
	}

	if p := strings.TrimSpace(m.Publisher); p != "" {
		fmt.Fprintf(&b, "\t\t"+`<dc:publisher>%s</dc:publisher>`+"\n", escapeText(p))
	}
	if dt := strings.TrimSpace(m.PublicationDate); dt != "" {
		fmt.Fprintf(&b, "\t\t"+`<dc:date>%s</dc:date>`+"\n", escapeText(dt))
	}
	if ds := strings.TrimSpace(m.Description); ds != "" {
		fmt.Fprintf(&b, "\t\t"+`<dc:description>%s</dc:description>`+"\n", escapeText(ds))
	}
	if r := strings.TrimSpace(m.Rights); r != "" {
		fmt.Fprintf(&b, "\t\t"+`<dc:rights>%s</dc:rights>`+"\n", escapeText(r))
	}
	for _, s := range m.Subjects {
		if s = strings.TrimSpace(s); s != "" {
			fmt.Fprintf(&b, "\t\t"+`<dc:subject>%s</dc:subject>`+"\n", escapeText(s))
		}
	}

	fmt.Fprintf(&b, "\t\t"+`<meta property="dcterms:modified">%s</meta>`+"\n", escapeText(m.Modified))

	// Accessibility metadata.
	//
	// Every claim below is one the assembler can actually stand behind,
	// because the assembler produced the file being described. What is
	// deliberately absent is a conformance claim: dcterms:conformsTo and
	// a11y:certifiedBy assert that someone verified this edition against
	// WCAG, and nothing in an automated build verifies that. Stamping it
	// anyway is the kind of claim that is worse than saying nothing.
	writeAccessibilityMetadata(&b, d, L)

	// Cover, declared the legacy way as well, because EPUB 2 era reading
	// systems still look for this and it costs one line.
	for _, it := range items {
		if strings.Contains(it.Properties, "cover-image") {
			fmt.Fprintf(&b, "\t\t"+`<meta name="cover" content="%s"/>`+"\n", escapeAttr(it.ID))
			break
		}
	}

	b.WriteString("\t</metadata>\n")

	// Manifest.
	b.WriteString("\t<manifest>\n")
	for _, it := range items {
		a := map[string]string{
			"id":         it.ID,
			"href":       it.Href,
			"media-type": it.MediaType,
			"properties": it.Properties,
		}
		fmt.Fprintf(&b, "\t\t<item%s/>\n", attrs(a))
	}
	b.WriteString("\t</manifest>\n")

	// Spine.
	b.WriteString("\t<spine>\n")
	for _, s := range spine {
		a := map[string]string{"idref": s.IDRef}
		if !s.Linear {
			a["linear"] = "no"
		}
		fmt.Fprintf(&b, "\t\t<itemref%s/>\n", attrs(a))
	}
	b.WriteString("\t</spine>\n")

	b.WriteString("</package>\n")
	return b.String()
}

// writeAccessibilityMetadata emits only claims the build can support.
func writeAccessibilityMetadata(b *strings.Builder, d *Document, L *localeStrings) {
	hasImages := false
	allImagesDescribed := true
	for _, s := range d.AllSections() {
		ForEachBlock(s.Blocks, func(blk Block) {
			if f, ok := blk.(*Figure); ok {
				hasImages = true
				if strings.TrimSpace(f.Alt) == "" {
					allImagesDescribed = false
				}
			}
		})
	}

	// Access modes. Text always; visual only when the book actually carries
	// images.
	b.WriteString("\t\t" + `<meta property="schema:accessMode">textual</meta>` + "\n")
	if hasImages {
		b.WriteString("\t\t" + `<meta property="schema:accessMode">visual</meta>` + "\n")
	}

	// Sufficient access modes. Text alone is sufficient when every image
	// carries a description, because then nothing is lost by not seeing
	// them. When an image is undescribed that is no longer true, and
	// claiming otherwise would be false.
	if !hasImages || allImagesDescribed {
		b.WriteString("\t\t" + `<meta property="schema:accessModeSufficient">textual</meta>` + "\n")
	}

	// Features the assembler knows it produced. displayTransformability
	// holds because nothing in the stylesheet fixes a size, a colour or a
	// face the reader cannot override.
	features := []string{"structuralNavigation", "tableOfContents", "readingOrder", "displayTransformability"}
	if hasImages && allImagesDescribed {
		features = append(features, "alternativeText")
	}
	if len(d.Notes) > 0 {
		features = append(features, "footnotes")
	}
	for _, f := range features {
		fmt.Fprintf(b, "\t\t"+`<meta property="schema:accessibilityFeature">%s</meta>`+"\n", f)
	}

	// Hazards. The assembler never produces motion, sound or flashing, so
	// this is a claim it can make honestly.
	for _, h := range []string{"noFlashingHazard", "noSoundHazard", "noMotionSimulationHazard"} {
		fmt.Fprintf(b, "\t\t"+`<meta property="schema:accessibilityHazard">%s</meta>`+"\n", h)
	}

	summary := L.AccessibilitySummary
	fmt.Fprintf(b, "\t\t"+`<meta property="schema:accessibilitySummary">%s</meta>`+"\n", escapeText(summary))
}

// buildNav writes the navigation document: the table of contents a reader
// navigates by, and the landmarks a reading system uses to find the start of
// the book, the cover and the notes.
func buildNav(d *Document, entries []navEntry, landmarks []landmark, L *localeStrings) string {
	dd := &docBuilder{indent: 2}

	dd.line(`<nav epub:type="toc" role="doc-toc" id="toc">`)
	dd.indent++
	dd.line("<h2>%s</h2>", escapeText(L.Contents))
	writeNavList(dd, entries)
	dd.indent--
	dd.line("</nav>")

	if len(landmarks) > 0 {
		dd.line(`<nav epub:type="landmarks" id="landmarks" hidden="hidden">`)
		dd.indent++
		dd.line("<h2>%s</h2>", escapeText(L.Landmarks))
		dd.line("<ol>")
		dd.indent++
		for _, lm := range landmarks {
			dd.line(`<li><a href="%s" epub:type="%s">%s</a></li>`,
				escapeAttr(lm.Href), escapeAttr(lm.Type), escapeText(lm.Text))
		}
		dd.indent--
		dd.line("</ol>")
		dd.indent--
		dd.line("</nav>")
	}

	return wrapNavDocument(dd, L.Contents, d.Meta.Language())
}

// navEntry is one line in the table of contents, possibly with children.
type navEntry struct {
	Href     string
	Text     string
	Children []navEntry
}

type landmark struct {
	Href string
	Type string
	Text string
}

func writeNavList(d *docBuilder, entries []navEntry) {
	if len(entries) == 0 {
		return
	}
	d.line("<ol>")
	d.indent++
	for _, e := range entries {
		if len(e.Children) == 0 {
			d.line(`<li><a href="%s">%s</a></li>`, escapeAttr(e.Href), escapeText(e.Text))
			continue
		}
		d.line("<li>")
		d.indent++
		d.line(`<a href="%s">%s</a>`, escapeAttr(e.Href), escapeText(e.Text))
		writeNavList(d, e.Children)
		d.indent--
		d.line("</li>")
	}
	d.indent--
	d.line("</ol>")
}

// wrapNavDocument is the shell for nav.xhtml. It differs from a content
// document only in that the navigation document sits beside the text
// directory rather than inside it, so its stylesheet hrefs are relative to a
// different place.
func wrapNavDocument(d *docBuilder, title, lang string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	rootAttrs := map[string]string{
		"xmlns":      xhtmlNS,
		"xmlns:epub": epubNS,
		"xml:lang":   lang,
		"lang":       lang,
	}
	if p := d.prefixes(); p != "" {
		rootAttrs["epub:prefix"] = p
	}
	fmt.Fprintf(&b, "<html%s>\n", attrs(rootAttrs))
	b.WriteString("\t<head>\n")
	fmt.Fprintf(&b, "\t\t<title>%s</title>\n", escapeText(title))
	b.WriteString("\t\t<link href=\"css/core.css\" rel=\"stylesheet\" type=\"text/css\"/>\n")
	b.WriteString("\t\t<link href=\"css/local.css\" rel=\"stylesheet\" type=\"text/css\"/>\n")
	b.WriteString("\t</head>\n")
	b.WriteString("\t<body>\n")
	b.WriteString(d.b.String())
	b.WriteString("\t</body>\n")
	b.WriteString("</html>\n")
	return b.String()
}

// NormalizeISBN validates and normalizes an ISBN, returning "" when the value
// is not a real ISBN. A malformed identifier in the package document is worse
// than no identifier, because a retailer will import it and match the wrong
// book.
func NormalizeISBN(raw string) string {
	var digits []rune
	for _, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			digits = append(digits, r)
		case r == 'X' || r == 'x':
			digits = append(digits, 'X')
		case r == '-' || r == ' ':
		default:
			return ""
		}
	}
	s := string(digits)
	switch len(s) {
	case 10:
		sum := 0
		for i, r := range s {
			v := 0
			if r == 'X' {
				if i != 9 {
					return ""
				}
				v = 10
			} else {
				v = int(r - '0')
			}
			sum += v * (10 - i)
		}
		if sum%11 != 0 {
			return ""
		}
		return s
	case 13:
		if strings.ContainsRune(s, 'X') {
			return ""
		}
		sum := 0
		for i, r := range s {
			v := int(r - '0')
			if i%2 == 1 {
				v *= 3
			}
			sum += v
		}
		if sum%10 != 0 {
			return ""
		}
		return s
	}
	return ""
}
