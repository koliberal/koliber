package ebook

import (
	"archive/zip"
	"fmt"
	"io"
	"strings"
)

// The Word template.
//
// This is the product, as much as the converter is: "a well structured Word
// file" is not a hope, it is a contract, and the template is how a publisher
// installs it.
//
// It is generated from the same tables the converter reads, so the two cannot
// drift. A style that exists in the template always means something, and a
// style that means something is always in the template.
//
// Two details matter and are easy to get wrong:
//
//   - Section styles set w:outlineLvl directly and are NOT based on a built-in
//     Heading style. A style that inherits from Heading 1 is flattened during
//     conversion and its name is lost, which would make the division
//     indistinguishable from a chapter. Setting the outline level without the
//     inheritance keeps the name and still shows the division in Word's
//     navigation pane.
//   - Chapters use Word's own Heading 1. That is what every author already
//     knows, and what Word's outline view, navigation pane and
//     cross-references are built around. The Kolibër styles exist only for the
//     divisions Word has no idea about.

// WriteWordTemplate writes a .dotx carrying every style in the contract.
func WriteWordTemplate(w io.Writer) error {
	zw := zip.NewWriter(w)

	files := []struct {
		name string
		body string
	}{
		{"[Content_Types].xml", templateContentTypes},
		{"_rels/.rels", templateRels},
		{"word/_rels/document.xml.rels", templateDocumentRels},
		{"word/document.xml", buildTemplateDocument()},
		{"word/styles.xml", buildTemplateStyles()},
		{"docProps/core.xml", templateCoreProps},
		{"docProps/app.xml", templateAppProps},
	}

	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: epubEpoch}
		fw, err := zw.CreateHeader(h)
		if err != nil {
			return fmt.Errorf("template: create %s: %w", f.name, err)
		}
		if _, err := io.WriteString(fw, f.body); err != nil {
			return fmt.Errorf("template: write %s: %w", f.name, err)
		}
	}
	return zw.Close()
}

// wordStyleID turns a style name into the identifier Word stores.
func wordStyleID(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r == ' ' || r == '-' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// templateStyle is one entry as the template defines it.
type templateStyle struct {
	Name       string
	Kind       string // "paragraph" or "character"
	OutlineLvl int    // -1 for none
	Italic     bool
	Bold       bool
	SmallCaps  bool
	Centered   bool
	SpaceAbove bool
	Indent     bool
	Note       string
}

// templateStyles is the ordered list the template ships, one per instruction.
// The Albanian name is the canonical one; the English aliases are accepted on
// input but not defined here, so a publisher sees one name per meaning.
func templateStyles() []templateStyle {
	var out []templateStyle

	// Section styles, in spine order, each starting a division.
	sectionOrder := []string{
		"halftitlepage", "dedication", "epigraph", "foreword", "preface",
		"introduction", "dramatis-personae", "part", "poem", "prologue", "epilogue",
		"conclusion", "afterword", "appendix", "glossary", "bibliography",
		"index", "acknowledgments", "note-on-the-text",
	}
	for _, id := range sectionOrder {
		kind := SectionKindByID(id)
		if kind == nil || len(kind.Names) == 0 {
			continue
		}
		out = append(out, templateStyle{
			Name: kind.Names[0],
			Kind: "paragraph",
			// Level 0 is Word's outline level 1, so the division shows in the
			// navigation pane beside the chapters.
			OutlineLvl: 0,
			Bold:       true,
			SmallCaps:  true,
			Centered:   true,
			SpaceAbove: true,
			Note:       "Ndarje e librit. Stilin vendoseni te titulli i ndarjes.",
		})
	}

	// Paragraph styles.
	blockLooks := map[string]templateStyle{
		"subtitle":   {Italic: true, Note: "Nëntitulli i një kapitulli a ndarjeje. Vendoseni menjëherë pas titullit."},
		"verse":      {Indent: true, Note: "Çdo paragraf është një strofë. Për varg të ri shtypni Shift+Enter."},
		"blockquote": {Indent: true, Note: "Citim i veçuar nga teksti. Paragrafët radhazi me këtë stil bëhen një citim i vetëm."},
		"cite":       {Indent: true, Italic: true, Note: "Burimi i një citimi a epigrafi. Vendoseni menjëherë pas tij."},
		"salutation": {Indent: true, Note: "Përshëndetja në krye të një letre. Me të nis një letër e re."},
		"letter":     {Indent: true, Italic: true, Note: "Trupi i një letre. Paragrafët radhazi me këtë stil bëhen një letër e vetme."},
		"dateline":   {Indent: true, Italic: true, Note: "Vendi dhe data e një letre a parathënieje, p.sh. Tiranë, mars 2016."},
		"signature":  {Indent: true, Italic: true, Note: "Nënshkrimi në fund të një letre a parathënieje."},
		"postscript": {Indent: true, Italic: true, Note: "Passhkrimi i një letre, pas nënshkrimit."},

		"persona":         {Bold: true, Note: "Në dramë, emri i personazhit që flet."},
		"stage-direction": {Italic: true, Note: "Didaskali skene."},
		"transition":      {Centered: true, Note: "Ndarje skene. Në libër del si vijë ndarëse."},
		"figcaption":      {Italic: true, Centered: true, Note: "Legjenda e figurës. Vendoseni menjëherë pas saj."},
	}
	// Ordered the way a publisher meets them: the everyday ones, then the
	// parts of a letter together, then drama, then the rest.
	blockOrder := []string{
		"subtitle", "verse", "blockquote", "cite",
		"dateline", "salutation", "letter", "signature", "postscript",
		"persona", "stage-direction", "transition", "figcaption",
	}
	for _, id := range blockOrder {
		kind := blockByID[id]
		if kind == nil || len(kind.Names) == 0 {
			continue
		}
		look := blockLooks[id]
		look.Name = kind.Names[0]
		look.Kind = "paragraph"
		look.OutlineLvl = -1
		out = append(out, look)
	}

	// Character styles: the marks no converter could infer from bare text.
	inlineOrder := []string{
		"personal-name", "publication-name", "abbreviation",
		"lang-la", "lang-it", "lang-el", "lang-fr", "lang-en",
		"lang-de", "lang-tr", "lang-ota", "lang-sr", "lang-mk",
		"lang-ru", "lang-es",
	}
	for _, id := range inlineOrder {
		kind := inlineByID[id]
		if kind == nil || len(kind.Names) == 0 {
			continue
		}
		note := "Shenjë brenda tekstit."
		if kind.Lang != "" {
			note = "Fjalë a shprehje në gjuhë të huaj (" + kind.Lang + ")."
		} else if kind.Tag == "abbr" {
			note = "Shkurtim, p.sh. p.sh. ose etj."
		}
		out = append(out, templateStyle{
			Name:       kind.Names[0],
			Kind:       "character",
			OutlineLvl: -1,
			Italic:     kind.Tag == "i",
			Note:       note,
		})
	}

	return out
}

func buildTemplateStyles() string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString(`<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">`)

	// Document defaults and the built-in styles a manuscript relies on.
	b.WriteString(`<w:docDefaults><w:rPrDefault><w:rPr>` +
		`<w:rFonts w:ascii="Calibri" w:hAnsi="Calibri"/><w:sz w:val="24"/>` +
		`</w:rPr></w:rPrDefault></w:docDefaults>`)

	b.WriteString(`<w:style w:type="paragraph" w:default="1" w:styleId="Normal">` +
		`<w:name w:val="Normal"/><w:qFormat/></w:style>`)

	// Heading 1 through 3, which is what chapters and their sections use.
	for lvl := 1; lvl <= 3; lvl++ {
		size := 36 - (lvl-1)*6
		fmt.Fprintf(&b,
			`<w:style w:type="paragraph" w:styleId="Heading%d"><w:name w:val="heading %d"/>`+
				`<w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:qFormat/>`+
				`<w:pPr><w:keepNext/><w:spacing w:before="360" w:after="180"/><w:outlineLvl w:val="%d"/></w:pPr>`+
				`<w:rPr><w:b/><w:sz w:val="%d"/></w:rPr></w:style>`,
			lvl, lvl, lvl-1, size)
	}

	for _, s := range templateStyles() {
		id := wordStyleID(s.Name)
		fmt.Fprintf(&b, `<w:style w:type="%s" w:customStyle="1" w:styleId="%s">`, s.Kind, id)
		fmt.Fprintf(&b, `<w:name w:val="%s"/>`, xmlEscape(s.Name))
		b.WriteString(`<w:qFormat/>`)

		if s.Kind == "paragraph" {
			// Deliberately based on Normal, never on a Heading style.
			b.WriteString(`<w:basedOn w:val="Normal"/><w:next w:val="Normal"/>`)
			b.WriteString(`<w:pPr>`)
			if s.OutlineLvl >= 0 {
				b.WriteString(`<w:keepNext/>`)
				fmt.Fprintf(&b, `<w:outlineLvl w:val="%d"/>`, s.OutlineLvl)
			}
			if s.SpaceAbove {
				b.WriteString(`<w:spacing w:before="360" w:after="180"/>`)
			}
			if s.Indent {
				b.WriteString(`<w:ind w:left="567"/>`)
			}
			if s.Centered {
				b.WriteString(`<w:jc w:val="center"/>`)
			}
			b.WriteString(`</w:pPr>`)
		}

		b.WriteString(`<w:rPr>`)
		if s.Bold {
			b.WriteString(`<w:b/>`)
		}
		if s.Italic {
			b.WriteString(`<w:i/>`)
		}
		if s.SmallCaps {
			b.WriteString(`<w:smallCaps/>`)
		}
		b.WriteString(`</w:rPr>`)

		b.WriteString(`</w:style>`)
	}

	b.WriteString(`</w:styles>`)
	return b.String()
}

// buildTemplateDocument writes a short worked example: every style, once,
// with a line saying what it is for. A publisher opening the template sees
// the whole contract laid out and can delete what they do not need.
func buildTemplateDocument() string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)

	para := func(style, text string) {
		b.WriteString(`<w:p>`)
		if style != "" {
			fmt.Fprintf(&b, `<w:pPr><w:pStyle w:val="%s"/></w:pPr>`, style)
		}
		fmt.Fprintf(&b, `<w:r><w:t xml:space="preserve">%s</w:t></w:r>`, xmlEscape(text))
		b.WriteString(`</w:p>`)
	}

	para("Heading1", "Shablloni i Kolibrit")
	para("", "Këtu janë të gjitha stilet që kupton Kolibri. Shkruani librin në këtë dokument dhe fshini çfarë nuk ju duhet.")
	para("", "Titujt e kapitujve marrin stilin Heading 1. Nënndarjet marrin Heading 2. Këto janë stilet e vetë Word-it, jo të Kolibrit.")

	para("Heading1", "Kapitulli i parë")
	para("", "Tekstit të zakonshëm nuk i duhet stil i veçantë. Lëreni me stilin Normal.")

	for _, s := range templateStyles() {
		if s.Kind != "paragraph" {
			continue
		}
		para(wordStyleID(s.Name), s.Name)
		if s.Note != "" {
			para("", s.Note)
		}
	}

	// A paragraph showing the character styles in place, since a character
	// style has to be seen inside a sentence to make sense.
	b.WriteString(`<w:p><w:r><w:t xml:space="preserve">Shenjat brenda tekstit: </w:t></w:r>`)
	for _, s := range templateStyles() {
		if s.Kind != "character" {
			continue
		}
		id := wordStyleID(s.Name)
		fmt.Fprintf(&b,
			`<w:r><w:rPr><w:rStyle w:val="%s"/></w:rPr><w:t xml:space="preserve">%s</w:t></w:r>`+
				`<w:r><w:t xml:space="preserve">, </w:t></w:r>`,
			id, xmlEscape(s.Name))
	}
	b.WriteString(`<w:r><w:t>e kështu me radhë.</w:t></w:r></w:p>`)

	b.WriteString(`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/>` +
		`<w:pgMar w:top="1417" w:right="1417" w:bottom="1417" w:left="1417"/></w:sectPr>`)
	b.WriteString(`</w:body></w:document>`)
	return b.String()
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}

const templateContentTypes = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.template.main+xml"/>
<Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
<Override PartName="/docProps/core.xml" ContentType="application/vnd.openxmlformats-package.core-properties+xml"/>
<Override PartName="/docProps/app.xml" ContentType="application/vnd.openxmlformats-officedocument.extended-properties+xml"/>
</Types>`

const templateRels = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties" Target="docProps/core.xml"/>
<Relationship Id="rId3" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/extended-properties" Target="docProps/app.xml"/>
</Relationships>`

const templateDocumentRels = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
</Relationships>`

const templateCoreProps = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>Shablloni i Kolibrit</dc:title>
<dc:creator>Kolibër</dc:creator>
</cp:coreProperties>`

const templateAppProps = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Properties xmlns="http://schemas.openxmlformats.org/officeDocument/2006/extended-properties">
<Application>Kolibër Studio</Application>
</Properties>`
