package ebook

import (
	"fmt"
	"strings"
)

// Generated pages.
//
// The publisher never writes these in Word. They are built from the book's
// details, in the book's language, and they are the reason the details form
// exists at all: every field on it either lands in the package document or
// lands on one of these pages.
//
// They are ordinary sections, so they go through the same renderer as the
// manuscript's own divisions. There is one way to write a content document in
// this package, not two.

func text(s string) []Inline { return []Inline{&Text{Value: s}} }

func para(s string) *Paragraph { return &Paragraph{Content: text(s)} }

// buildTitlePage is the only page in the book carrying an h1.
//
// It reads the way a printed title page does, top to bottom: the title, the
// subtitle and the kind of work under it, who wrote it, who else made it, and
// the publisher at the foot with the place and year of publication, which is
// where a cataloguer looks for them.
//
// The semantics sit on the paragraphs themselves rather than on a span
// inside them, because a subtitle is what the whole line is, and because
// spacing cannot be applied to an inline element.
func buildTitlePage(m Metadata, L *localeStrings) *Section {
	s := &Section{
		Kind:       SectionKindByID("titlepage"),
		ID:         "titlepage",
		Title:      text(m.Title),
		TitleText:  L.TitlePage,
		TitleLevel: 1,
		TitleType:  "fulltitle",
	}

	if st := strings.TrimSpace(m.Subtitle); st != "" {
		s.Blocks = append(s.Blocks, &Paragraph{
			Render:  RenderTitleSubtitle,
			Content: text(st),
		})
	}
	if form := strings.TrimSpace(m.WorkForm); form != "" {
		s.Blocks = append(s.Blocks, &Paragraph{Class: "work-form", Content: text(form)})
	}

	for _, a := range m.Authors() {
		s.Blocks = append(s.Blocks, &Paragraph{
			Render:  RenderTitleAuthor,
			Content: text(a.Name),
		})
	}

	// Everyone else who made the book, each on their own line.
	for _, credit := range secondaryCredits(m, L) {
		s.Blocks = append(s.Blocks, &Paragraph{
			Class: "contributor",
			Content: []Inline{
				&Text{Value: credit.label + " "},
				&Styled{Tag: "span", EPUBType: "z3998:personal-name", Content: text(credit.names)},
			},
		})
	}

	if p := strings.TrimSpace(m.Publisher); p != "" {
		s.Blocks = append(s.Blocks, &Paragraph{Class: "publisher", Content: text(p)})
	}
	if where := placeAndYear(m); where != "" {
		s.Blocks = append(s.Blocks, &Paragraph{Class: "place", Content: text(where)})
	}

	return s
}

// placeAndYear is "Tiranë, 2026", with whichever half is known.
func placeAndYear(m Metadata) string {
	var parts []string
	if place := strings.TrimSpace(m.PublicationPlace); place != "" {
		parts = append(parts, place)
	}
	if year := displayYear(m.PublicationDate); year != "" {
		parts = append(parts, year)
	}
	return strings.Join(parts, ", ")
}

// credit is one line of "role: people" on a title or rights page.
type credit struct {
	label string
	names string
}

// secondaryCredits lists everyone but the authors, in the order a book
// credits them.
func secondaryCredits(m Metadata, L *localeStrings) []credit {
	var out []credit
	for _, pair := range []struct {
		role  string
		label string
	}{
		{RoleTranslator, L.TranslatedBy},
		{RoleEditor, L.EditedBy},
		{RoleIllustrator, L.IllustratedBy},
	} {
		people := m.byRole(pair.role)
		if len(people) == 0 {
			continue
		}
		names := make([]string, 0, len(people))
		for _, p := range people {
			names = append(names, p.Name)
		}
		out = append(out, credit{label: pair.label, names: joinNames(names, L)})
	}
	return out
}

// buildImprint is the rights page.
//
// It carries what a printed copyright page carries, in that order: the book
// and who made it, the edition, who published it and when, who published it
// first when someone else did, the copyright notice, the rights statement,
// and the ISBN. Every line is omitted when the
// publisher supplied nothing for it, so the page is never padded with blanks.
//
// Kolibër is not mentioned. This is the publisher's page, not ours.
func buildImprint(m Metadata, L *localeStrings) *Section {
	// Like a printed copyright page it carries no heading. Its name is in
	// the contents and the document's title.
	s := &Section{
		Kind:      SectionKindByID("imprint"),
		ID:        "imprint",
		TitleText: L.Imprint,
	}

	add := func(p *Paragraph) {
		if p != nil {
			s.Blocks = append(s.Blocks, p)
		}
	}

	// The book, so the page stands on its own if it is read in isolation.
	add(&Paragraph{
		Class: "work",
		Content: []Inline{
			&Styled{Tag: "i", EPUBType: "z3998:publication-name", Content: text(m.Title)},
		},
	})
	if names := m.AuthorNames(); len(names) > 0 {
		add(&Paragraph{
			Class: "work",
			Content: []Inline{
				&Styled{Tag: "span", EPUBType: "z3998:author", Content: text(joinNames(names, L))},
			},
		})
	}

	for _, c := range secondaryCredits(m, L) {
		add(&Paragraph{Class: "credit", Content: text(c.label + " " + c.names)})
	}
	if cover := m.byRole(RoleCoverArtist); len(cover) > 0 {
		names := make([]string, 0, len(cover))
		for _, c := range cover {
			names = append(names, c.Name)
		}
		add(&Paragraph{Class: "credit", Content: text(L.CoverBy + ": " + joinNames(names, L))})
	}

	// The edition, then who published it and when.
	add(&Paragraph{Class: "edition", Content: text(L.DigitalEdition)})
	if line := publicationLine(m, L); line != "" {
		add(para(line))
	}
	for _, line := range priorEditionLines(m, L) {
		add(&Paragraph{Class: "prior-edition", Content: text(line)})
	}

	// The rights, as a group of their own.
	var rights []string
	if notice := copyrightNotice(m, L); notice != "" {
		rights = append(rights, notice)
	}
	if r := strings.TrimSpace(m.Rights); r != "" {
		rights = append(rights, r)
	} else if copyrightNotice(m, L) != "" {
		rights = append(rights, L.AllRights)
	}
	for i, r := range rights {
		p := para(r)
		if i == 0 {
			p.Class = "rights"
		}
		add(p)
	}

	if isbn := NormalizeISBN(m.ISBN); isbn != "" {
		add(&Paragraph{Class: "isbn", Content: text(L.ISBNLabel + " " + isbn)})
	}

	return s
}

// publicationLine is "Published by X, Tiranë, 2026", with whichever parts are
// known.
func publicationLine(m Metadata, L *localeStrings) string {
	publisher := strings.TrimSpace(m.Publisher)
	where := placeAndYear(m)
	switch {
	case publisher != "" && where != "":
		return L.PublishedBy + " " + publisher + ", " + where + "."
	case publisher != "":
		return L.PublishedBy + " " + publisher + "."
	case strings.TrimSpace(m.PublicationPlace) != "":
		return where + "."
	case where != "":
		return L.FirstPublished + " " + where + "."
	}
	return ""
}

// priorEditionLines lists earlier editions in order: "First published by X,
// 2022.", "Second edition by Y, 2024.", and so on. Entries without a publisher
// are skipped.
func priorEditionLines(m Metadata, L *localeStrings) []string {
	var out []string
	for _, ed := range m.PriorEditions {
		publisher := strings.TrimSpace(ed.Publisher)
		if publisher == "" {
			continue
		}
		prefix := L.priorEditionPrefix(len(out) + 1)
		if year := strings.TrimSpace(ed.Year); year != "" {
			out = append(out, prefix+" "+publisher+", "+year+".")
		} else {
			out = append(out, prefix+" "+publisher+".")
		}
	}
	return out
}

// buildDedication renders the dedication the publisher typed into the form.
// A dedication written in the manuscript itself is a section like any other
// and does not come through here; the assembler skips this page when the
// manuscript already carries one.
func buildDedication(m Metadata, L *localeStrings) *Section {
	body := strings.TrimSpace(m.Dedication)
	if body == "" {
		return nil
	}
	s := &Section{
		Kind:      SectionKindByID("dedication"),
		ID:        "dedication",
		TitleText: L.Dedication,
	}
	for _, p := range splitParagraphs(body) {
		s.Blocks = append(s.Blocks, para(p))
	}
	return s
}

// buildEndnotes collects the manuscript's notes into one back-matter page,
// each with a link back to where it was referenced.
func buildEndnotes(notes []*Note, L *localeStrings) *Section {
	if len(notes) == 0 {
		return nil
	}
	s := &Section{
		Kind:      SectionKindByID("endnotes"),
		ID:        "endnotes",
		Title:     text(L.Endnotes),
		TitleText: L.Endnotes,
	}
	s.Blocks = append(s.Blocks, &endnoteList{Notes: notes, Label: L.BackToText})
	return s
}

// buildListOfIllustrations links every captioned figure in the book.
func buildListOfIllustrations(figures []figureRef, L *localeStrings) *Section {
	if len(figures) == 0 {
		return nil
	}
	s := &Section{
		Kind:      SectionKindByID("loi"),
		ID:        "loi",
		Title:     text(L.Illustrations),
		TitleText: L.Illustrations,
	}
	s.Blocks = append(s.Blocks, &navList{EPUBType: "loi", Entries: figures})
	return s
}

// endnoteList and navList are the two blocks that only generated pages use.
// They exist as their own block types rather than as raw markup so the
// renderer stays the single place that writes XHTML.

type endnoteList struct {
	Notes []*Note
	Label string
}

func (*endnoteList) block() {}

type figureRef struct {
	// File is the document the figure lives in, relative to text/.
	File string
	ID   string
	Text string
}

type navList struct {
	EPUBType string
	Entries  []figureRef
}

func (*navList) block() {}

// copyrightNotice assembles the © line from whichever parts are present.
func copyrightNotice(m Metadata, L *localeStrings) string {
	holder := strings.TrimSpace(m.CopyrightHolder)
	year := strings.TrimSpace(m.CopyrightYear)
	if holder == "" && year == "" {
		return ""
	}
	switch {
	case holder != "" && year != "":
		return fmt.Sprintf("© %s %s", year, holder)
	case holder != "":
		return "© " + holder
	default:
		return "© " + year
	}
}

// displayYear pulls the year out of an ISO date for display.
func displayYear(iso string) string {
	iso = strings.TrimSpace(iso)
	if len(iso) >= 4 {
		return iso[:4]
	}
	return ""
}

// joinNames joins a list of people the way the book's language does.
func joinNames(names []string, L *localeStrings) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	and := " dhe "
	if L.code != "sq" {
		and = " and "
	}
	return strings.Join(names[:len(names)-1], ", ") + and + names[len(names)-1]
}

// splitParagraphs breaks user-entered multi-line text into paragraphs.
func splitParagraphs(s string) []string {
	var out []string
	for _, part := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}
