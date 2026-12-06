package ebook

import (
	"fmt"
	"strings"
)

// The output check.
//
// EPUBCheck says whether the file is valid EPUB. It does not say whether the
// book is good. These checks cover the second question, and they are worth
// having precisely because this package produced the file: we know what every
// element means, so we can ask questions about the book rather than about the
// markup.
//
// They run against the tree, not against the finished zip. Re-parsing our own
// output to ask what we just wrote would be the same mistake the old pipeline
// made with regular expressions.

// Output finding codes. As with the manuscript check, the wording lives in
// the frontend catalogue.
const (
	CodeOutImageNoAlt      = "out_image_without_alt"
	CodeOutTableNoHeader   = "out_table_without_header"
	CodeOutTableStacked    = "out_table_cells_stacked"
	CodeOutHeadingSkip     = "out_heading_level_skip"
	CodeOutEmptySection    = "out_empty_section"
	CodeOutEmptyLink       = "out_empty_link"
	CodeOutBrokenNoteRef   = "out_broken_note_reference"
	CodeOutOrphanNote      = "out_orphan_note"
	CodeOutMissingImage    = "out_missing_image"
	CodeOutUntitledSection = "out_untitled_section"
	CodeOutNoISBN          = "out_no_isbn"
	CodeOutNoDescription   = "out_no_description"
	CodeOutNoSubjects      = "out_no_subjects"
)

// CheckOutput inspects an assembled document.
func CheckOutput(d *Document) []Finding {
	counts := map[string]int{}
	occ := map[string][]Occurrence{}

	// note records one occurrence, naming the division it was found in so a
	// publisher knows where to look rather than being told only how many.
	note := func(code string, where *Section, text string) {
		counts[code]++
		if len(occ[code]) < maxExamples {
			label := ""
			if where != nil {
				label = sectionLabel(where)
			}
			occ[code] = append(occ[code], Occurrence{Where: label, Text: text})
		}
	}

	haveMedia := map[string]bool{}
	for _, m := range d.Media {
		haveMedia[m.Key] = true
	}

	noteRefs := map[int]bool{}
	noteRefSection := map[int]*Section{}

	for _, s := range d.AllSections() {
		section := s

		// A division with nothing in it reads as a blank page. A heading
		// counts as content: a half title or a title page is a heading and
		// nothing else, and that is exactly what it is meant to be.
		if len(s.Blocks) == 0 && len(s.Children) == 0 && len(s.Title) == 0 {
			note(CodeOutEmptySection, section, "")
		}
		// A division with no title is listed in the contents by its first
		// sentence. One with no text either cannot appear there usefully.
		if s.TitleText == "" && len(s.Title) == 0 && s.Kind.Repeatable {
			note(CodeOutUntitledSection, section, s.ID)
		}

		levels := []int{2}
		ForEachBlock(s.Blocks, func(b Block) {
			switch v := b.(type) {
			case *Figure:
				if strings.TrimSpace(v.Alt) == "" {
					note(CodeOutImageNoAlt, section, figureLabel(v))
				}
				if v.Source != "" && !haveMedia[v.Source] {
					note(CodeOutMissingImage, section, v.Source)
				}
			case *Table:
				if len(v.Head) == 0 {
					note(CodeOutTableNoHeader, section, InlineText(v.Caption))
				}
				// A cell holding a stack of paragraphs means the table was
				// typed as columns rather than rows. It looks right on the
				// page and is unreadable to anything that reads cell by cell.
				if tableCellsAreStacked(v) {
					note(CodeOutTableStacked, section, InlineText(v.Caption))
				}
			case *Heading:
				levels = append(levels, v.Level)
			}
		})
		for i := 0; i < countHeadingSkips(levels); i++ {
			note(CodeOutHeadingSkip, section, "")
		}

		forEachSectionInline(s, func(in Inline) {
			switch v := in.(type) {
			case *Link:
				if InlineText(v.Content) == "" {
					note(CodeOutEmptyLink, section, v.Href)
				}
			case *NoteRef:
				noteRefs[v.Number] = true
				if noteRefSection[v.Number] == nil {
					noteRefSection[v.Number] = section
				}
			case *InlineImage:
				if strings.TrimSpace(v.Alt) == "" {
					note(CodeOutImageNoAlt, section, v.Source)
				}
				if v.Source != "" && !haveMedia[v.Source] {
					note(CodeOutMissingImage, section, v.Source)
				}
			}
		})
	}

	// Notes must point somewhere and be pointed at.
	haveNote := map[int]bool{}
	for _, n := range d.Notes {
		haveNote[n.Number] = true
	}
	for num := range noteRefs {
		if !haveNote[num] {
			note(CodeOutBrokenNoteRef, noteRefSection[num], fmt.Sprintf("%d", num))
		}
	}
	for _, n := range d.Notes {
		if !noteRefs[n.Number] {
			note(CodeOutOrphanNote, nil, fmt.Sprintf("%d", n.Number))
		}
	}

	// Metadata a retailer will want and this book does not have. These are
	// not defects, so they are information, not warnings.
	if NormalizeISBN(d.Meta.ISBN) == "" {
		counts[CodeOutNoISBN]++
	}
	if strings.TrimSpace(d.Meta.Description) == "" {
		counts[CodeOutNoDescription]++
	}
	if len(d.Meta.Subjects) == 0 {
		counts[CodeOutNoSubjects]++
	}

	order := []struct {
		code     string
		severity Severity
	}{
		{CodeOutMissingImage, SeverityBlocking},
		{CodeOutBrokenNoteRef, SeverityBlocking},

		{CodeOutImageNoAlt, SeverityWarning},
		{CodeOutTableNoHeader, SeverityWarning},
		{CodeOutTableStacked, SeverityWarning},
		{CodeOutHeadingSkip, SeverityWarning},
		{CodeOutEmptySection, SeverityWarning},
		{CodeOutUntitledSection, SeverityWarning},
		{CodeOutEmptyLink, SeverityWarning},
		{CodeOutOrphanNote, SeverityWarning},

		{CodeOutNoISBN, SeverityInfo},
		{CodeOutNoDescription, SeverityInfo},
		{CodeOutNoSubjects, SeverityInfo},
	}

	var findings []Finding
	for _, e := range order {
		if counts[e.code] == 0 {
			continue
		}
		findings = append(findings, Finding{
			Code:        e.code,
			Severity:    e.severity,
			Count:       counts[e.code],
			Occurrences: occ[e.code],
		})
	}
	return findings
}

func sectionLabel(s *Section) string {
	if s.TitleText != "" {
		return s.TitleText
	}
	return s.ID
}

// figureLabel names an image by its caption, or failing that by its file.
// It never falls back to the division, which the finding already carries.
func figureLabel(f *Figure) string {
	if c := InlineText(f.Caption); c != "" {
		return c
	}
	return f.Source
}

// tableCellsAreStacked reports whether a table's body cells each hold several
// paragraphs, which is what a table typed as columns looks like.
func tableCellsAreStacked(t *Table) bool {
	const manyLines = 3
	for _, row := range t.Body {
		for _, cell := range row.Cells {
			if len(cell.Blocks) >= manyLines {
				return true
			}
		}
	}
	return false
}
