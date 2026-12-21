package ebook

import (
	"encoding/json"
	"fmt"
	"strings"
)

// The intermediate representation.
//
// Everything the converter understands about a manuscript ends up here, and
// everything the assembler writes comes from here. Keeping a real tree in the
// middle, rather than passing HTML strings from stage to stage, is what lets
// the assembler emit correct EPUB instead of patching incorrect EPUB: by the
// time we write a file we know what every element means, so we never have to
// ask a regular expression to guess it back.

// Inline is a run of content inside a block.
type Inline interface{ inline() }

// Text is a literal run. The value is unescaped; escaping happens on write.
type Text struct{ Value string }

// Styled wraps content in an element carrying semantics: emphasis, a foreign
// language span, an abbreviation, a personal name.
type Styled struct {
	Tag      string // em, strong, i, b, span, abbr, sub, sup, code
	EPUBType string
	Lang     string
	Title    string // abbr expansions, when the manuscript supplies one
	// Class is a styling hook for a mark the EPUB vocabulary has no term
	// for: small capitals, which Word applies as a font effect.
	Class   string
	Content []Inline
}

// Link is a hyperlink. Internal links keep their fragment; external links
// keep their scheme.
type Link struct {
	Href    string
	Content []Inline
}

// NoteRef is a reference to a note collected into the endnotes page.
type NoteRef struct {
	// Number is the note's position in the book, one based.
	Number int
}

// LineBreak is a hard break inside a block.
type LineBreak struct{}

// InlineImage is an image that sits inside a run of text rather than in a
// figure of its own.
type InlineImage struct {
	// Source is the media key, resolved to a path at assembly time.
	Source string
	Alt    string
}

// Anchor is a place an internal link can point at: the target of an index
// entry or a cross-reference in a book that arrived as finished HTML. Its id
// is unique across the book; links name it as "#id", and the assembler
// points them at the document it ends up in.
type Anchor struct{ ID string }

func (*Text) inline()        {}
func (*Styled) inline()      {}
func (*Link) inline()        {}
func (*NoteRef) inline()     {}
func (*LineBreak) inline()   {}
func (*InlineImage) inline() {}
func (*Anchor) inline()      {}

// Block is a paragraph-level element.
type Block interface{ block() }

// Paragraph is a run of inline content. Render decides the element and any
// semantics; most paragraphs are RenderParagraph and become a bare <p>.
type Paragraph struct {
	Render BlockRender
	// Class is a styling hook for lines the EPUB vocabulary has no term for,
	// such as the publisher's name on a title page.
	Class string
	// Lang is the paragraph's language when it is not the book's: one half
	// of a dedication set in both languages.
	Lang    string
	Content []Inline
}

// Heading is a section heading below the section's own title, meaning a Word
// Heading 2 or deeper. Level is the Word outline level, 2 through 6.
type Heading struct {
	Level   int
	Content []Inline
	// Subtitle is the line set under the heading, kept with it in an
	// <hgroup>. Empty for most headings.
	Subtitle []Inline
	// ID is the fragment identifier, assigned during assembly.
	ID string
}

// Quote is a block quotation. EPUBType carries epigraph or z3998:letter when
// the manuscript asked for one.
type Quote struct {
	EPUBType string
	Blocks   []Block
}

// Verse is poetry: stanzas of lines, rendered the Standard Ebooks way as a
// blockquote of paragraphs whose lines are spans separated by breaks.
type Verse struct {
	Stanzas [][]VerseLine
	// Standalone verse is the text of a poem, not verse quoted in prose. The
	// poem's division already says what it is, so the stanzas are written
	// without the blockquote around them.
	Standalone bool
}

// VerseLine is one line of poetry. Indent is the number of leading levels the
// manuscript indented it by, preserved because it is meaningful in verse.
type VerseLine struct {
	Indent  int
	Content []Inline
}

// List is a bulleted or numbered list. Items hold blocks so a list item can
// contain more than a paragraph.
type List struct {
	Ordered bool
	Start   int
	Items   [][]Block
}

// Table is tabular data. A table without a header row is still a table, but
// the output check reports it, because a data table without headers is not
// navigable by screen reader.
type Table struct {
	Caption []Inline
	Head    []TableRow
	Body    []TableRow
}

// TableRow is one row.
type TableRow struct{ Cells []TableCell }

// TableCell is one cell. Header cells become <th scope=...>.
type TableCell struct {
	Header  bool
	Scope   string
	ColSpan int
	RowSpan int
	// Align is "center" or "right" when the manuscript aligned the cell,
	// empty for the default. Figures in a column are right aligned for a
	// reason, and the reason survives.
	Align  string
	Blocks []Block
}

// Figure is a block-level image with an optional caption.
type Figure struct {
	Source  string
	Alt     string
	Caption []Inline
	// ID is the fragment identifier, assigned during assembly so the list of
	// illustrations can link to it.
	ID string
}

// Cite is the attribution under a quotation, an epigraph or a letter: the
// "— Author, Work" line. It is a block of its own rather than a styled
// paragraph because <cite> is what it is, and a reading system that offers to
// list a book's sources looks for exactly that element.
type Cite struct{ Content []Inline }

// Rule is a horizontal rule. EPUBType carries "transition" for a scene break.
type Rule struct{ EPUBType string }

func (*Paragraph) block() {}
func (*Heading) block()   {}
func (*Quote) block()     {}
func (*Verse) block()     {}
func (*List) block()      {}
func (*Table) block()     {}
func (*Figure) block()    {}
func (*Cite) block()      {}
func (*Rule) block()      {}

// Section is one division of the book, and one XHTML document in the spine.
type Section struct {
	Kind *SectionKind
	// Title is the heading content. Empty for divisions that carry no
	// visible heading, such as a dedication set as a bare line.
	Title []Inline
	// Label and Ordinal are the "Kapitulli" and "i parë" of a numbered
	// division, split out of its heading so a reading system can tell the
	// number from the name. Both are empty for a division with no number.
	// When they are set, Title holds only the name, and may be empty.
	Label   []Inline
	Ordinal []Inline
	// OrdinalRoman marks an ordinal written in roman numerals.
	OrdinalRoman bool
	// Subtitle is the line set under the title, kept with it in an
	// <hgroup>.
	Subtitle []Inline
	// TitleText is the plain-text form of Title, used for the table of
	// contents and the document <title>.
	TitleText string
	// TitleLevel is the heading level the title renders at. Zero means the
	// default, 2, which is the Standard Ebooks convention: the only h1 in a
	// book is the full title on the title page.
	TitleLevel int
	// TitleType is the epub:type on the heading. Empty means "title".
	TitleType string
	// Number is the ordinal for repeatable divisions, so the second chapter
	// is 2. Zero for divisions that do not repeat.
	Number int
	// ID is the section's fragment identifier and the base of its filename.
	ID string
	// Filename is the document's path relative to the text directory,
	// assigned during assembly.
	Filename string
	Blocks   []Block
	// Children are nested divisions: the chapters of a part, or the
	// translation of a piece in a bilingual edition.
	Children []*Section
	// TranslationOf is set on a division that is the translation of its
	// parent, set after it in a book in two languages: a poem and the same
	// poem in the language that faced it in print. Lang is that language.
	// It is a document of its own, so it begins on a new page the way it
	// faced the text in print, and it stays out of the contents, where the
	// text it translates already stands.
	TranslationOf *Section
	Lang          string
	// Continues is set on the rest of a division whose opening page stands
	// alone: the lines a book without titles sets apart before a chapter's
	// text. The text begins on the next page, so it is a document of its
	// own, and it stays out of the contents, where the division stands.
	Continues *Section
	// Anchors are link targets that stand at the very start of the
	// division, before its title: a link to one of them opens the
	// division's document at the top.
	Anchors []string

	// depth is how many divisions enclose this one: 1 for a chapter inside
	// a part. Its headings render that many levels deeper, because Standard
	// Ebooks numbers headings by their level in the book, not in the file.
	depth int
}

// Note is a note collected out of the manuscript into the endnotes page.
type Note struct {
	Number int
	Blocks []Block
	// RefFile is the document holding the reference that points here,
	// relative to the text directory. The endnote's backlink needs it: the
	// reference lives in a chapter, not on the endnotes page, so a bare
	// fragment would point at nothing.
	RefFile string
}

// Media is a binary the book carries: an image from the manuscript, or the
// cover.
type Media struct {
	// Key is how blocks refer to it.
	Key string
	// Filename is the name inside the EPUB, assigned during assembly.
	Filename string
	// MediaType is the IANA type.
	MediaType string
	Data      []byte
}

// Document is a whole book, ready to assemble.
type Document struct {
	Meta     Metadata
	Sections []*Section
	Notes    []*Note
	Media    []*Media
	// Report is what the converter understood, surfaced to the publisher.
	Report MappingReport
}

// Contributor is one person credited on the book, with the MARC relator code
// that says what they did.
//
// The JSON names are a contract: Kolibër's Studio stores this type and sends
// it to its pages, so the tags are not decoration.
type Contributor struct {
	Name string `json:"name"`
	// Role is a MARC relator code: aut, edt, trl, ill, cov.
	Role string `json:"role"`
	// FileAs is the sorting form, "Kadare, Ismail". Optional; when absent
	// no file-as refinement is emitted, because a wrong sort key is worse
	// than none and Albanian names do not survive a naive heuristic.
	FileAs string `json:"file_as,omitempty"`
}

// MARC relator codes used by the assembler.
const (
	RoleAuthor      = "aut"
	RoleEditor      = "edt"
	RoleTranslator  = "trl"
	RoleIllustrator = "ill"
	RoleCoverArtist = "cov"
)

// PriorEdition names an earlier edition of the book, credited on the rights
// page in order (first, second, third…).
type PriorEdition struct {
	Publisher string `json:"publisher"`
	Year      string `json:"year,omitempty"`
}

// Metadata is everything the publisher told us about the book. Every field
// here reaches either the package document or a generated page. Nothing is
// collected that does not.
type Metadata struct {
	// Identifier is the book's permanent identity, a UUID minted once when
	// the book is created and never changed. It is the OPF unique-identifier.
	//
	// The ISBN is deliberately not used for this. Kolibër's own editions
	// often have no ISBN at all, and an identifier that sometimes exists
	// cannot be the one a reading system uses to tell two books apart or to
	// match a book against its own storage.
	Identifier string
	// ISBN is emitted as a secondary dc:identifier when present. Validated
	// as ISBN-10 or ISBN-13 before it is written.
	ISBN string

	Title    string
	Subtitle string
	// WorkForm is the kind of work, as a title page names it under the
	// title: roman, tregime, poezi.
	WorkForm string
	// Languages are the book's languages, its own first: poems in Albanian
	// with their English counterpart on the facing page are sq, en. The
	// book's own language is the one the pages Kolibri writes are in.
	Languages []string

	Contributors []Contributor

	Publisher string
	// PublicationPlace is the city the book is published in, named beside
	// the year at the foot of the title page and on the rights page.
	PublicationPlace string
	PublicationDate  string // ISO 8601 date, or empty
	// PriorEditions name earlier editions of the book, in order (first,
	// second, third…), as its rights page credits them.
	PriorEditions []PriorEdition
	Description   string
	Rights        string
	Subjects      []string

	CopyrightHolder string
	CopyrightYear   string
	Dedication      string

	// Modified is the EPUB's dcterms:modified stamp.
	Modified string
}

// Language is the book's own language, the first of its languages.
func (m Metadata) Language() string {
	if len(m.Languages) == 0 {
		return ""
	}
	return strings.TrimSpace(m.Languages[0])
}

// hasLanguage reports whether the book is declared to be in the language.
func (m Metadata) hasLanguage(lang string) bool {
	for _, l := range m.Languages {
		if strings.EqualFold(strings.TrimSpace(l), lang) {
			return true
		}
	}
	return false
}

// Authors returns the contributors credited as authors, in order.
func (m Metadata) Authors() []Contributor { return m.byRole(RoleAuthor) }

func (m Metadata) byRole(role string) []Contributor {
	var out []Contributor
	for _, c := range m.Contributors {
		if c.Role == role {
			out = append(out, c)
		}
	}
	return out
}

// AuthorNames returns author names as plain strings.
func (m Metadata) AuthorNames() []string {
	var out []string
	for _, c := range m.Authors() {
		out = append(out, c.Name)
	}
	return out
}

// MappingReport is what the converter made of the manuscript. It is shown to
// the publisher after a build so they can tell at a glance whether the book
// was understood, and it is the only place an unrecognized style is ever
// mentioned. Nothing is dropped in silence.
type MappingReport struct {
	Sections  []SectionSummary `json:"sections"`
	Counts    MappingCounts    `json:"counts"`
	Unknown   []UnknownStyle   `json:"unknown_styles"`
	Anomalies []MappingAnomaly `json:"anomalies"`
}

// MarshalJSON writes every list as a list, empty when nothing is in it. A
// reader of the report expects arrays, and a null where it expects one is a
// crash, not an empty list.
func (r MappingReport) MarshalJSON() ([]byte, error) {
	type plain MappingReport
	p := plain(r)
	if p.Sections == nil {
		p.Sections = []SectionSummary{}
	}
	if p.Unknown == nil {
		p.Unknown = []UnknownStyle{}
	}
	if p.Anomalies == nil {
		p.Anomalies = []MappingAnomaly{}
	}
	return json.Marshal(p)
}

// SectionSummary is one division as the converter understood it. Kind is
// "translation" for the translation of the division before it.
type SectionSummary struct {
	Kind     string `json:"kind"`
	EPUBType string `json:"epub_type"`
	Title    string `json:"title"`
	Words    int    `json:"words"`
}

// MappingCounts are the tallies a publisher checks against their own
// expectations of the book.
type MappingCounts struct {
	Sections   int `json:"sections"`
	Chapters   int `json:"chapters"`
	Words      int `json:"words"`
	Images     int `json:"images"`
	Notes      int `json:"notes"`
	Tables     int `json:"tables"`
	Lists      int `json:"lists"`
	VerseLines int `json:"verse_lines"`
}

// UnknownStyle is a Word style the contract has no opinion about. The
// paragraphs keep their text, they simply arrive as ordinary body text, and
// this is how the publisher finds out.
type UnknownStyle struct {
	Name    string `json:"name"`
	Count   int    `json:"count"`
	Example string `json:"example"`
}

// MappingAnomaly is something structurally odd that is not an error: text
// before the first heading, a division with no text, an image in a format an
// EPUB cannot carry.
//
// As with every finding, it carries a code and its evidence, never a
// sentence. The wording lives in the frontend catalogue.
type MappingAnomaly struct {
	Code  string `json:"code"`
	Where string `json:"where"`
}

// InlineText flattens inline content to plain text, which is what titles,
// alt attributes and the table of contents need.
func InlineText(content []Inline) string {
	var b strings.Builder
	writeInlineText(&b, content)
	return strings.TrimSpace(collapseSpaces(b.String()))
}

func writeInlineText(b *strings.Builder, content []Inline) {
	for _, in := range content {
		switch v := in.(type) {
		case *Text:
			b.WriteString(v.Value)
		case *Styled:
			writeInlineText(b, v.Content)
		case *Link:
			writeInlineText(b, v.Content)
		case *LineBreak:
			b.WriteString(" ")
		case *InlineImage:
			b.WriteString(v.Alt)
		case *NoteRef:
			// A note reference is not part of the title it sits in.
		}
	}
}

func collapseSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteRune(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// WordCount counts words in a slice of blocks, for the mapping report.
func WordCount(blocks []Block) int {
	n := 0
	forEachInline(blocks, func(in Inline) {
		if t, ok := in.(*Text); ok {
			n += len(strings.Fields(t.Value))
		}
	})
	return n
}

// forEachInline walks every inline node under a set of blocks.
func forEachInline(blocks []Block, fn func(Inline)) {
	var walkInline func([]Inline)
	walkInline = func(content []Inline) {
		for _, in := range content {
			fn(in)
			switch v := in.(type) {
			case *Styled:
				walkInline(v.Content)
			case *Link:
				walkInline(v.Content)
			}
		}
	}
	var walk func([]Block)
	walk = func(bs []Block) {
		for _, b := range bs {
			switch v := b.(type) {
			case *Paragraph:
				walkInline(v.Content)
			case *Heading:
				walkInline(v.Content)
				walkInline(v.Subtitle)
			case *Quote:
				walk(v.Blocks)
			case *Verse:
				for _, st := range v.Stanzas {
					for _, ln := range st {
						walkInline(ln.Content)
					}
				}
			case *List:
				for _, item := range v.Items {
					walk(item)
				}
			case *Table:
				walkInline(v.Caption)
				for _, r := range append(append([]TableRow{}, v.Head...), v.Body...) {
					for _, c := range r.Cells {
						walk(c.Blocks)
					}
				}
			case *Figure:
				walkInline(v.Caption)
			case *Cite:
				walkInline(v.Content)
			}
		}
	}
	walk(blocks)
}

// forEachSectionInline walks every inline node in a section, its heading
// included. A footnote reference in a chapter title is unusual but legal, and
// walking only the body silently loses it.
func forEachSectionInline(s *Section, fn func(Inline)) {
	for _, part := range [][]Inline{s.Label, s.Ordinal, s.Title, s.Subtitle} {
		forEachInline([]Block{&Paragraph{Content: part}}, fn)
	}
	forEachInline(s.Blocks, fn)
}

// ForEachBlock walks every block under a set of blocks, including nested ones.
func ForEachBlock(blocks []Block, fn func(Block)) {
	var walk func([]Block)
	walk = func(bs []Block) {
		for _, b := range bs {
			fn(b)
			switch v := b.(type) {
			case *Quote:
				walk(v.Blocks)
			case *List:
				for _, item := range v.Items {
					walk(item)
				}
			case *Table:
				for _, r := range append(append([]TableRow{}, v.Head...), v.Body...) {
					for _, c := range r.Cells {
						walk(c.Blocks)
					}
				}
			}
		}
	}
	walk(blocks)
}

// AllSections flattens the section tree in spine order.
func (d *Document) AllSections() []*Section {
	var out []*Section
	var walk func([]*Section)
	walk = func(ss []*Section) {
		for _, s := range ss {
			out = append(out, s)
			walk(s.Children)
		}
	}
	walk(d.Sections)
	return out
}

// Validate checks the invariants the assembler relies on, so a malformed
// document fails here with a clear message rather than producing a subtly
// broken book.
func (d *Document) Validate() error {
	if strings.TrimSpace(d.Meta.Identifier) == "" {
		return fmt.Errorf("document has no identifier")
	}
	if strings.TrimSpace(d.Meta.Title) == "" {
		return fmt.Errorf("document has no title")
	}
	if d.Meta.Language() == "" {
		return fmt.Errorf("document has no language")
	}
	if len(d.Sections) == 0 {
		return fmt.Errorf("document has no sections")
	}
	seen := map[string]bool{}
	for _, s := range d.AllSections() {
		if s.Kind == nil {
			return fmt.Errorf("section %q has no kind", s.TitleText)
		}
		if s.ID == "" {
			continue
		}
		if seen[s.ID] {
			return fmt.Errorf("duplicate section id %q", s.ID)
		}
		seen[s.ID] = true
	}
	return nil
}
