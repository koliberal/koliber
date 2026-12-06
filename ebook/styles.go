// Package ebook turns a structured Word manuscript into a finished Kolibër
// edition: a Standard Ebooks shaped EPUB 3.
//
// The package owns every decision that determines the quality of the output.
// External tooling is used only for mechanical work that is well solved
// elsewhere: pandoc reads the OOXML, EPUBCheck validates the result. Neither
// of them decides what the book means or how it is assembled.
//
// This file is the style contract: the single source of truth mapping Word
// style names onto EPUB semantics. The Word template a publisher writes on is
// generated from this same table (see template.go), so the two cannot drift,
// and a test asserts that the publisher-facing authoring guide names every
// style in it.
package ebook

import "strings"

// Matter is an EPUB 3 major structural division. Every section belongs to
// exactly one, and the spine is ordered front, body, back.
type Matter string

const (
	MatterFront Matter = "frontmatter"
	MatterBody  Matter = "bodymatter"
	MatterBack  Matter = "backmatter"
)

// Order returns the spine rank of a matter division.
func (m Matter) Order() int {
	switch m {
	case MatterFront:
		return 0
	case MatterBody:
		return 1
	case MatterBack:
		return 2
	}
	return 1
}

// SectionKind is a division of the book that becomes its own XHTML document
// in the spine, its own entry in the table of contents, and its own page in
// any reading system that paginates.
type SectionKind struct {
	// ID is the stable internal key. It never reaches the EPUB.
	ID string
	// EPUBType is the epub:type attribute placed on the <section> element.
	// Empty means the section carries no structural semantics, which is
	// correct for divisions the vocabulary does not cover.
	EPUBType string
	// Matter decides where the section sorts in the spine.
	Matter Matter
	// Slug is the filename base, so "foreword" becomes text/foreword.xhtml.
	// Sections that can repeat get a numeric suffix.
	Slug string
	// Repeatable marks divisions a book may legitimately contain more than
	// one of. Chapters and appendices repeat; a foreword does not.
	Repeatable bool
	// Display marks a division whose styled paragraph is the page's content,
	// not its heading. A dedication reads "For those who read", and that is
	// the page, not a title for it; making it the heading would put the whole
	// sentence in the table of contents. These pages carry no visible
	// heading and are listed under their generic name.
	Display bool
	// Names are the Word style names that select this section, Albanian
	// first. Matching is normalized, see normalizeStyleName.
	Names []string
	// Titles are the headings that name this division by themselves: a
	// chapter heading that reads "Hyrje" or "Epilogu" is the book's
	// introduction or epilogue, whatever style carried it. A print PDF has
	// no styles at all, so for it this is the only way the division is
	// known.
	Titles []string
	// Landmark is the epub:type used in the nav landmarks list, empty when
	// the section does not belong there.
	Landmark string
	// Article marks a work that stands on its own inside a collection, a
	// poem, which Standard Ebooks wraps in <article> rather than <section>.
	Article bool
}

// sectionKinds is the section half of the contract.
//
// Chapters are the one entry not driven by a Kolibër style: a manuscript uses
// Word's built-in Heading 1, because that is what every author already knows
// and what Word's own navigation pane, outline view and cross-references are
// built around. The Kolibër styles exist for the divisions Word has no idea
// about.
//
// Kolibër section styles must set outlineLvl directly and must NOT be based on
// a built-in Heading style. Pandoc flattens any style that inherits from
// Heading 1 into a bare <h1> and discards the style name, which would make the
// division indistinguishable from a chapter. Setting outlineLvl without the
// inheritance keeps the style name intact and still shows the division in
// Word's navigation pane. This is verified by
// TestTemplateSectionStylesKeepTheirNames.
var sectionKinds = []SectionKind{
	// Front matter.
	{
		ID: "halftitlepage", EPUBType: "halftitlepage", Matter: MatterFront,
		Slug: "halftitlepage", Display: true,
		Names: []string{"Kolibër Gjysmëtitulli", "Kolibër Half Title", "Half Title"},
	},
	{
		ID: "dedication", EPUBType: "dedication", Matter: MatterFront,
		Slug: "dedication", Display: true,
		Names:    []string{"Kolibër Dedikim", "Kolibër Dedication", "Dedication"},
		Landmark: "dedication",
	},
	{
		ID: "epigraph", EPUBType: "epigraph", Matter: MatterFront,
		Slug: "epigraph", Display: true,
		Names:    []string{"Kolibër Epigraf", "Kolibër Epigraph", "Epigraph"},
		Landmark: "epigraph",
	},
	{
		ID: "foreword", EPUBType: "foreword", Matter: MatterFront,
		Slug:   "foreword",
		Names:  []string{"Kolibër Parathënie", "Kolibër Foreword", "Foreword"},
		Titles: []string{"Parathënie", "Parathënia", "Foreword"},
	},
	{
		ID: "preface", EPUBType: "preface", Matter: MatterFront,
		Slug:     "preface",
		Names:    []string{"Kolibër Parathënie e autorit", "Kolibër Preface", "Preface"},
		Titles:   []string{"Parathënie e autorit", "Parathënia e autorit", "Dy fjalë", "Dy fjalë lexuesit", "Dy fjalë për lexuesin", "Preface"},
		Landmark: "preface",
	},
	{
		ID: "introduction", EPUBType: "introduction", Matter: MatterFront,
		Slug:   "introduction",
		Names:  []string{"Kolibër Hyrje", "Kolibër Introduction", "Introduction"},
		Titles: []string{"Hyrje", "Hyrja", "Introduction"},
	},
	{
		ID: "dramatis-personae", EPUBType: "z3998:dramatis-personae", Matter: MatterFront,
		Slug:  "dramatis-personae",
		Names: []string{"Kolibër Personazhet", "Kolibër Dramatis Personae", "Dramatis Personae"},
	},

	// Body matter.
	{
		ID: "part", EPUBType: "part", Matter: MatterBody,
		Slug: "part", Repeatable: true,
		Names: []string{"Kolibër Pjesë", "Kolibër Part", "Part"},
	},
	{
		// A poem in a collection of poems. A print PDF shows a title to be a
		// poem's when everything under it is verse.
		ID: "poem", EPUBType: "z3998:poem", Matter: MatterBody,
		Slug: "poem", Repeatable: true, Article: true,
		Names: []string{"Kolibër Poezi", "Kolibër Poem", "Poem"},
	},
	{
		ID: "prologue", EPUBType: "prologue", Matter: MatterBody,
		Slug:   "prologue",
		Names:  []string{"Kolibër Prolog", "Kolibër Prologue", "Prologue"},
		Titles: []string{"Prolog", "Prologu", "Prologue"},
	},
	{
		ID: "chapter", EPUBType: "chapter", Matter: MatterBody,
		Slug: "chapter", Repeatable: true,
		// Selected by built-in Heading 1, not by a Kolibër style.
		Names:    nil,
		Landmark: "bodymatter",
	},
	{
		ID: "epilogue", EPUBType: "epilogue", Matter: MatterBody,
		Slug:   "epilogue",
		Names:  []string{"Kolibër Epilog", "Kolibër Epilogue", "Epilogue"},
		Titles: []string{"Epilog", "Epilogu", "Epilogue"},
	},
	{
		ID: "conclusion", EPUBType: "conclusion", Matter: MatterBody,
		Slug:   "conclusion",
		Names:  []string{"Kolibër Përfundim", "Kolibër Conclusion", "Conclusion"},
		Titles: []string{"Përfundim", "Përfundimi", "Përfundime", "Conclusion"},
	},

	// Back matter.
	{
		ID: "afterword", EPUBType: "afterword", Matter: MatterBack,
		Slug:  "afterword",
		Names: []string{"Kolibër Pasthënie", "Kolibër Afterword", "Afterword"},
		// The author's note a book closes with is the author's closing
		// statement. Set before the text it is a chapter, as any division
		// named for the back is there.
		Titles: []string{
			"Pasthënie", "Pasthënia", "Afterword",
			"Shënim i autorit", "Shënim i autores", "Shënimi i autorit", "Shënimi i autores",
			"Njoftim i autorit", "Njoftim i autores",
			"Author's Note", "Author’s Note", "A Note from the Author",
		},
	},
	{
		ID: "appendix", EPUBType: "appendix", Matter: MatterBack,
		Slug: "appendix", Repeatable: true,
		Names:  []string{"Kolibër Shtojcë", "Kolibër Appendix", "Appendix"},
		Titles: []string{"Shtojcë", "Shtojca", "Shtojcat", "Appendix"},
	},
	{
		ID: "glossary", EPUBType: "glossary", Matter: MatterBack,
		Slug:   "glossary",
		Names:  []string{"Kolibër Fjalorth", "Kolibër Glossary", "Glossary"},
		Titles: []string{"Fjalorth", "Fjalorthi", "Glossary"},
	},
	{
		ID: "bibliography", EPUBType: "bibliography", Matter: MatterBack,
		Slug:   "bibliography",
		Names:  []string{"Kolibër Bibliografi", "Kolibër Bibliography", "Bibliography"},
		Titles: []string{"Bibliografi", "Bibliografia", "Bibliography"},
	},
	{
		ID: "index", EPUBType: "index", Matter: MatterBack,
		Slug:  "index",
		Names: []string{"Kolibër Tregues", "Kolibër Index", "Index"},
	},
	{
		ID: "acknowledgments", EPUBType: "acknowledgments", Matter: MatterBack,
		Slug: "acknowledgments",
		// The EPUB vocabulary spells this the American way. Both spellings
		// are accepted from the manuscript; only the spec value is emitted.
		Names:  []string{"Kolibër Falënderime", "Kolibër Acknowledgments", "Kolibër Acknowledgements", "Acknowledgments", "Acknowledgements"},
		Titles: []string{"Falënderime", "Falënderimet", "Mirënjohje", "Acknowledgments", "Acknowledgements"},
	},
	{
		// A note on one of the book's people, the author or the translator,
		// set after the text: "Biografia e përkthyeses Venera Domi". The
		// heading names the person after the role, so it is matched by how
		// it begins (titlePrefixes). DPUB-ARIA has no role for it.
		ID: "biographical-note", EPUBType: "z3998:biographical-note", Matter: MatterBack,
		Slug: "biographical-note", Repeatable: true,
		Titles: []string{
			"Rreth autorit", "Rreth autores", "Rreth përkthyesit", "Rreth përkthyeses",
			"Për autorin", "Për autoren", "Për përkthyesin", "Për përkthyesen",
			"About the Author", "About the Translator", "About the Illustrator",
		},
	},
	{
		// "A note on the text" has no precise vocabulary value. division is
		// the honest choice: a major structural division with no more
		// specific meaning. local.css already styles it.
		ID: "note-on-the-text", EPUBType: "division", Matter: MatterBack,
		Slug:  "note-on-the-text",
		Names: []string{"Kolibër Shënim mbi tekstin", "Kolibër Note on the Text", "Note on the Text"},
	},

	// Generated divisions. No Word style selects these; the assembler
	// produces them. They are listed here so the spine order, the slugs and
	// the landmarks live in one table.
	// Whatever a manuscript puts before its first heading: usually its own
	// title block, sometimes an epigraph. It carries no structural semantics
	// because we do not know what it is, and it stays out of the contents
	// because it has no name.
	{ID: "opening", Matter: MatterFront, Slug: "opening", Display: true},
	// A page listing the author's other books before the text: "Nga e
	// njëjta autore", read off a Kindle book's page by its first line
	// (alsoByLine). It is the page itself, and stays out of the contents.
	{ID: "published-works", EPUBType: "z3998:published-works", Matter: MatterFront, Slug: "published-works", Display: true},
	// Whatever a book sets after its last piece with no title of its own,
	// such as a note on the author after the last poem. As with the opening,
	// it is not named, so it carries no semantics and stays out of the
	// contents.
	{ID: "closing", Matter: MatterBack, Slug: "closing"},
	{ID: "cover", EPUBType: "cover", Matter: MatterFront, Slug: "cover", Landmark: "cover"},
	{ID: "titlepage", EPUBType: "titlepage", Matter: MatterFront, Slug: "titlepage", Landmark: "titlepage"},
	{ID: "imprint", EPUBType: "imprint", Matter: MatterFront, Slug: "imprint", Landmark: "imprint"},
	// A print edition's copyright page set after its text, kept where it
	// stood: the colophon closing the book.
	{ID: "colophon", EPUBType: "colophon", Matter: MatterBack, Slug: "colophon"},
	{ID: "endnotes", EPUBType: "endnotes", Matter: MatterBack, Slug: "endnotes", Landmark: "endnotes"},
	{ID: "loi", EPUBType: "loi", Matter: MatterBack, Slug: "loi", Landmark: "loi"},
}

// BlockRender is what a styled paragraph becomes in the output.
type BlockRender int

const (
	// RenderParagraph is an ordinary paragraph.
	RenderParagraph BlockRender = iota
	// RenderBlockquote is a quotation set off from the body.
	RenderBlockquote
	// RenderVerse is a line of poetry. Consecutive verse paragraphs form a
	// stanza; a blank paragraph starts a new one.
	RenderVerse
	// RenderLetter is correspondence quoted in the text.
	RenderLetter
	// RenderSignature is the name at the foot of a letter or a preface.
	RenderSignature
	// RenderPersona is a speaker label in drama.
	RenderPersona
	// RenderStageDirection is a stage direction in drama.
	RenderStageDirection
	// RenderTransition is a scene break, which becomes a horizontal rule.
	RenderTransition
	// RenderFigcaption is the caption belonging to the preceding figure.
	RenderFigcaption
	// RenderEpigraph is a quotation opening a chapter.
	RenderEpigraph
	// RenderSalutation is the greeting that opens a letter.
	RenderSalutation
	// RenderPostscript is a postscript, after the signature.
	RenderPostscript
	// RenderCite is the attribution under a quotation or an epigraph.
	RenderCite
	// RenderTitleSubtitle is the subtitle line on the title page.
	RenderTitleSubtitle
	// RenderTitleAuthor is an author line on the title page.
	RenderTitleAuthor
	// RenderSubtitle is the line under a chapter's or a section's title. It
	// joins that title in an <hgroup> rather than standing as a paragraph.
	RenderSubtitle
	// RenderDateline is the place and date a letter or a preface carries:
	// "Tiranë, mars 2016". At the head of a letter it goes in the letter's
	// header; at the foot of a division, in its footer with the signature.
	RenderDateline
)

// letterParts are the renderings that belong inside a letter. They join the
// letter already open rather than standing beside it.
func (r BlockRender) letterPart() bool {
	switch r {
	case RenderLetter, RenderSalutation, RenderSignature, RenderPostscript, RenderDateline:
		return true
	}
	return false
}

// opensContainer reports whether a rendering starts a block that later
// paragraphs can join.
func (r BlockRender) opensContainer() bool {
	switch r {
	case RenderBlockquote, RenderEpigraph, RenderLetter, RenderSalutation:
		return true
	}
	return false
}

// BlockKind is a paragraph-level style.
type BlockKind struct {
	ID     string
	Render BlockRender
	Names  []string
}

// blockKinds is the paragraph half of the contract.
//
// Both Word's built-in names and pandoc's reference-document names appear,
// because a manuscript may arrive from either. "Normal", "Body Text" and
// "First Paragraph" all mean the same thing and all mean nothing: they are
// body text, which needs no instruction.
var blockKinds = []BlockKind{
	{
		// Word's own Subtitle style is accepted too, because it is the one
		// an author reaches for first.
		ID: "subtitle", Render: RenderSubtitle,
		Names: []string{"Kolibër Nëntitull", "Kolibër Subtitle", "Subtitle"},
	},
	{
		ID: "verse", Render: RenderVerse,
		Names: []string{"Kolibër Varg", "Kolibër Verse", "Verse"},
	},
	{
		ID: "blockquote", Render: RenderBlockquote,
		Names: []string{"Kolibër Citim", "Kolibër Quote", "Quote", "Block Text", "Intense Quote", "Block Quote", "Blockquote"},
	},
	{
		ID: "epigraph-block", Render: RenderEpigraph,
		// The same style name as the book-level epigraph section. Position
		// decides which one it is: before the first chapter it opens the
		// book, inside a division it opens that division. This is how books
		// actually work, so it needs no second style name.
		Names: []string{"Kolibër Epigraf", "Kolibër Epigraph", "Epigraph"},
	},
	{
		ID: "letter", Render: RenderLetter,
		Names: []string{"Kolibër Letër", "Kolibër Letter", "Letter"},
	},
	{
		ID: "salutation", Render: RenderSalutation,
		Names: []string{"Kolibër Përshëndetje", "Kolibër Salutation", "Salutation"},
	},
	{
		ID: "signature", Render: RenderSignature,
		Names: []string{"Kolibër Nënshkrim", "Kolibër Signature", "Signature"},
	},
	{
		ID: "dateline", Render: RenderDateline,
		Names: []string{"Kolibër Data", "Kolibër Dateline", "Dateline"},
	},
	{
		ID: "postscript", Render: RenderPostscript,
		Names: []string{"Kolibër Passhkrim", "Kolibër Postscript", "Postscript"},
	},
	{
		// The "— Author, Work" line under an epigraph or a quotation. An
		// epigraph without its source is half an epigraph, and this is by
		// some distance the most common thing a book needs that plain
		// paragraphs cannot express.
		ID: "cite", Render: RenderCite,
		Names: []string{"Kolibër Burimi", "Kolibër Citation", "Citation", "Attribution"},
	},
	{
		ID: "persona", Render: RenderPersona,
		Names: []string{"Kolibër Personazh", "Kolibër Persona", "Persona", "Speaker"},
	},
	{
		ID: "stage-direction", Render: RenderStageDirection,
		Names: []string{"Kolibër Didaskali", "Kolibër Stage Direction", "Stage Direction"},
	},
	{
		ID: "transition", Render: RenderTransition,
		Names: []string{"Kolibër Ndarje", "Kolibër Transition", "Transition", "Scene Break"},
	},
	{
		ID: "figcaption", Render: RenderFigcaption,
		Names: []string{"Kolibër Legjendë", "Kolibër Caption", "Caption", "Image Caption", "Figure Caption"},
	},
}

// bodyTextStyles are paragraph styles that carry no instruction. They are
// recognized so the mapping report does not flag them as unknown.
var bodyTextStyles = []string{
	"Normal", "Body Text", "BodyText", "First Paragraph", "FirstParagraph",
	"Default", "Standard", "Text Body", "Plain Text", "Compact",
	"Kolibër Trup", "Kolibër Body",
}

// InlineKind is a character-level style.
//
// These are the marks that cannot be inferred from the text and can only come
// from an editor's explicit decision. A converter looking at "ad hoc" has no
// way to know it is Latin; an editor applying the Latin character style has
// told us, and that instruction survives all the way into the EPUB. The same
// applies to abbreviations, personal names and publication titles.
type InlineKind struct {
	ID string
	// Tag is the XHTML element emitted.
	Tag string
	// EPUBType, when set, is placed on the element.
	EPUBType string
	// Lang, when set, becomes xml:lang and lang on the element.
	Lang  string
	Names []string
}

var inlineKinds = []InlineKind{
	{
		ID: "emphasis", Tag: "em",
		Names: []string{"Kolibër Theks", "Emphasis", "Italic", "Kolibër Emphasis"},
	},
	{
		ID: "strong", Tag: "strong",
		Names: []string{"Kolibër Fort", "Strong", "Bold", "Kolibër Strong"},
	},
	{
		ID: "personal-name", Tag: "span", EPUBType: "z3998:personal-name",
		Names: []string{"Kolibër Emër", "Kolibër Personal Name", "Personal Name"},
	},
	{
		ID: "publication-name", Tag: "i", EPUBType: "z3998:publication-name",
		Names: []string{"Kolibër Titull vepre", "Kolibër Publication Name", "Publication Name", "Work Title"},
	},
	{
		ID: "abbreviation", Tag: "abbr",
		Names: []string{"Kolibër Shkurtim", "Kolibër Abbreviation", "Abbreviation"},
	},

	// Foreign-language spans. One style per language, because the language
	// tag has to come from somewhere and an editor is the only reliable
	// source. Each emits an italic span carrying xml:lang, which is what a
	// screen reader needs to switch pronunciation.
	{ID: "lang-la", Tag: "i", Lang: "la", Names: []string{"Kolibër Latinisht", "Kolibër Latin", "Latin"}},
	{ID: "lang-it", Tag: "i", Lang: "it", Names: []string{"Kolibër Italisht", "Kolibër Italian", "Italian"}},
	{ID: "lang-el", Tag: "i", Lang: "el", Names: []string{"Kolibër Greqisht", "Kolibër Greek", "Greek"}},
	{ID: "lang-fr", Tag: "i", Lang: "fr", Names: []string{"Kolibër Frëngjisht", "Kolibër French", "French"}},
	{ID: "lang-en", Tag: "i", Lang: "en", Names: []string{"Kolibër Anglisht", "Kolibër English", "English"}},
	{ID: "lang-de", Tag: "i", Lang: "de", Names: []string{"Kolibër Gjermanisht", "Kolibër German", "German"}},
	{ID: "lang-tr", Tag: "i", Lang: "tr", Names: []string{"Kolibër Turqisht", "Kolibër Turkish", "Turkish"}},
	{ID: "lang-ota", Tag: "i", Lang: "ota", Names: []string{"Kolibër Osmanisht", "Kolibër Ottoman Turkish", "Ottoman Turkish"}},
	{ID: "lang-sr", Tag: "i", Lang: "sr", Names: []string{"Kolibër Serbisht", "Kolibër Serbian", "Serbian"}},
	{ID: "lang-mk", Tag: "i", Lang: "mk", Names: []string{"Kolibër Maqedonisht", "Kolibër Macedonian", "Macedonian"}},
	{ID: "lang-ru", Tag: "i", Lang: "ru", Names: []string{"Kolibër Rusisht", "Kolibër Russian", "Russian"}},
	{ID: "lang-es", Tag: "i", Lang: "es", Names: []string{"Kolibër Spanjisht", "Kolibër Spanish", "Spanish"}},
}

// inlineIgnoredStyles are character styles produced by Word or by pandoc's
// own reference document that carry no meaning we need. They are recognized so
// the mapping report stays quiet about them.
var inlineIgnoredStyles = []string{
	"Default Paragraph Font", "Hyperlink", "FollowedHyperlink",
	"Footnote Reference", "FootnoteReference", "Endnote Reference", "EndnoteReference",
	"Footnote Text", "FootnoteText", "Endnote Text", "EndnoteText",
	"Line Number", "Page Number", "Annotation Reference", "Unresolved Mention",
	"Intense Emphasis", "Intense Reference", "Subtle Emphasis", "Subtle Reference",
	"Book Title", "Placeholder Text", "Normal Table", "No List", "Table",
	"Captioned Figure", "Table Caption", "Figure", "Source Text", "Verbatim Char",
}

// Lookup indexes, built once.
var (
	sectionByStyle = map[string]*SectionKind{}
	sectionByTitle = map[string]*SectionKind{}
	sectionByID    = map[string]*SectionKind{}
	blockByStyle   = map[string]*BlockKind{}
	blockByID      = map[string]*BlockKind{}
	inlineByStyle  = map[string]*InlineKind{}
	inlineByID     = map[string]*InlineKind{}
	ignoredStyle   = map[string]bool{}
)

func init() {
	for i := range sectionKinds {
		k := &sectionKinds[i]
		sectionByID[k.ID] = k
		for _, n := range k.Names {
			sectionByStyle[normalizeStyleName(n)] = k
		}
		for _, t := range k.Titles {
			sectionByTitle[normalizeStyleName(t)] = k
		}
	}
	for i := range blockKinds {
		k := &blockKinds[i]
		blockByID[k.ID] = k
		for _, n := range k.Names {
			key := normalizeStyleName(n)
			// First definition wins within the block table. A name that is
			// also a section style stays in both tables on purpose:
			// "Kolibër Epigraf" opens a section before the first chapter and
			// renders as a blockquote inside one, and the parser decides
			// which by position.
			if _, taken := blockByStyle[key]; !taken {
				blockByStyle[key] = k
			}
		}
	}
	for i := range inlineKinds {
		k := &inlineKinds[i]
		inlineByID[k.ID] = k
		for _, n := range k.Names {
			inlineByStyle[normalizeStyleName(n)] = k
		}
	}
	for _, n := range bodyTextStyles {
		ignoredStyle[normalizeStyleName(n)] = true
	}
	for _, n := range inlineIgnoredStyles {
		ignoredStyle[normalizeStyleName(n)] = true
	}
}

// normalizeStyleName folds a Word style name to its matching key.
//
// Word stores style names as the author typed them, and the same style
// reaches us spelled several ways: with or without the Albanian diacritics,
// with different capitalisation, with a stray double space, or with the
// spaces stripped entirely because Word's own styleId form removes them. All
// of those are the same instruction, so all of them fold together.
func normalizeStyleName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case 'ë', 'é', 'è', 'ê':
			b.WriteRune('e')
		case 'ç':
			b.WriteRune('c')
		case ' ', '\t', '\n', '-', '_', '.':
			// Dropped entirely rather than collapsed, so "Kolibër Varg",
			// "kolibervarg" and "Koliber-Varg" all agree.
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SectionKindForStyle returns the section a Word paragraph style opens, if any.
func SectionKindForStyle(style string) (*SectionKind, bool) {
	k, ok := sectionByStyle[normalizeStyleName(style)]
	return k, ok
}

// BlockKindForStyle returns the paragraph rendering a Word style selects.
func BlockKindForStyle(style string) (*BlockKind, bool) {
	k, ok := blockByStyle[normalizeStyleName(style)]
	return k, ok
}

// InlineKindForStyle returns the inline rendering a Word character style selects.
func InlineKindForStyle(style string) (*InlineKind, bool) {
	k, ok := inlineByStyle[normalizeStyleName(style)]
	return k, ok
}

// SectionKindByID looks a section kind up by its stable key.
func SectionKindByID(id string) *SectionKind { return sectionByID[id] }

// sectionKindForTitle returns the division a chapter heading names by its own
// words, or the chapter kind when it names none. The whole heading must be
// the name: "Hyrje" is an introduction, "Hyrje në filozofi" is a chapter.
func sectionKindForTitle(title string) *SectionKind {
	key := normalizeStyleName(strings.TrimRight(strings.TrimSpace(title), ".:"))
	if k, ok := sectionByTitle[key]; ok {
		return k
	}
	words := titleWords(title)
	for _, p := range titlePrefixes {
		if pw := titleWords(p.prefix); words == pw || strings.HasPrefix(words, pw+" ") {
			return sectionByID[p.kind]
		}
	}
	return sectionByID["chapter"]
}

// titlePrefixes are the headings that name a division and then the person it
// is about: "Biografia e përkthyeses Venera Domi". The words after the
// prefix are a name, so the prefix is the whole of what is matched.
var titlePrefixes = []struct{ prefix, kind string }{
	{"Biografia e autorit", "biographical-note"},
	{"Biografia e autores", "biographical-note"},
	{"Biografia e përkthyesit", "biographical-note"},
	{"Biografia e përkthyeses", "biographical-note"},
	{"Biografia e ilustruesit", "biographical-note"},
	{"Biografia e ilustrueses", "biographical-note"},
	{"Biografi e autorit", "biographical-note"},
	{"Biografi e autores", "biographical-note"},
	{"Biografi e përkthyesit", "biographical-note"},
	{"Biografi e përkthyeses", "biographical-note"},
}

// titleWords is a heading's words, lower case and without the Albanian
// diacritics, one space apart: "biografia e perkthyeses venera domi".
func titleWords(s string) string {
	return strings.NewReplacer("ë", "e", "ç", "c").Replace(matchKey(s))
}

// IsBodyTextStyle reports whether a style means "ordinary text, no instruction".
func IsBodyTextStyle(style string) bool {
	return ignoredStyle[normalizeStyleName(style)]
}

// IsKnownStyle reports whether the contract has any opinion about a style.
// Styles it does not know are reported to the publisher rather than dropped
// in silence.
func IsKnownStyle(style string) bool {
	key := normalizeStyleName(style)
	if ignoredStyle[key] {
		return true
	}
	// Word's own furniture, headings above all. A publisher who styled their
	// chapters correctly must not see "heading 1" listed as unrecognised.
	if isWordBuiltinStyle(style) {
		return true
	}
	if _, ok := sectionByStyle[key]; ok {
		return true
	}
	if _, ok := blockByStyle[key]; ok {
		return true
	}
	if _, ok := inlineByStyle[key]; ok {
		return true
	}
	return false
}

// ContractStyleNames returns the styles the Word template defines, one name
// per instruction, in the order the template lists them.
//
// It is derived from the template itself rather than from the lookup tables,
// because those also carry the English aliases and the spelling variants that
// are accepted on input. A publisher should see one name per meaning, not
// four ways of saying the same thing.
//
// Emphasis and strong are deliberately absent: Word's own bold and italic
// buttons already produce them, and a publisher does not need a Kolibër style
// to make a word italic.
func ContractStyleNames() []string {
	styles := templateStyles()
	out := make([]string, 0, len(styles))
	for _, s := range styles {
		out = append(out, s.Name)
	}
	return out
}
