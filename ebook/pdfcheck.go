package ebook

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/koliberal/koliber/ebook/pdfread"
)

// The manuscript check for a print PDF.
//
// A Word file is checked for what its author can fix in Word. A print PDF is
// finished type, and nobody edits it; what the publisher needs from its check
// is to see what was read off the pages and where the reading was unsure, so
// they can judge the book before anything is built. Every guess the reader
// made that changes the text, a hyphen dropped or a page left out, is listed.
//
// As with the Word check, findings carry codes and evidence, never sentences.

// Source formats.
const (
	FormatDOCX = "docx"
	FormatPDF  = "pdf"
	// FormatMOBI is a Kindle book: Mobipocket or KF8, or both in one file.
	FormatMOBI = "mobi"
)

// SourceFormat names a manuscript's format from its file name, or returns ""
// for a file the converter cannot read.
//
// A Kindle book is accepted as .mobi, .azw3 or .prc: those are the names
// KindleGen, Kindle Previewer, Calibre and the old Mobipocket tools give the
// files they make. Not .azw, which is what Amazon's store delivers to its
// readers: such a file is protected or in Amazon's newer KFX container, and
// either way it cannot be read.
func SourceFormat(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".docx":
		return FormatDOCX
	case ".pdf":
		return FormatPDF
	case ".mobi", ".azw3", ".prc":
		return FormatMOBI
	}
	return ""
}

// Finding codes for a print PDF. The frontend maps each to a sentence; keep
// the two lists in step.
const (
	CodePDFUnreadable        = "pdf_unreadable"
	CodePDFNoText            = "pdf_no_text"
	CodePDFUnmappedText      = "pdf_unmapped_text"
	CodePDFImagePages        = "pdf_image_pages"
	CodePDFTitlePages        = "pdf_title_pages"
	CodePDFCopyrightPages    = "pdf_copyright_pages"
	CodePDFContentsPages     = "pdf_contents_pages"
	CodePDFRunningHeads      = "pdf_running_heads"
	CodePDFUncertainHyphens  = "pdf_uncertain_hyphens"
	CodePDFUnmatchedNoteRefs = "pdf_unmatched_note_refs"
	CodePDFUnreferencedNotes = "pdf_unreferenced_notes"
	CodePDFTables            = "pdf_tables"
	CodePDFImagesWithoutAlt  = "pdf_images_without_alt"
	CodePDFDecorativeImages  = "pdf_decorative_images"
	CodePDFParallelText      = "pdf_parallel_text"
	CodePDFUnpairedPieces    = "pdf_unpaired_pieces"
	// CodePDFOneText is a book that sets no line apart as a title and opens
	// no chapter on a page of its own: it is read as one text.
	CodePDFOneText = "pdf_one_text"
	// CodePDFUntitledChapters are the chapters of a book that sets no
	// titles, found where its text opens low on a new page.
	CodePDFUntitledChapters = "pdf_untitled_chapters"
	// The print pages the publisher keeps.
	CodePDFTitlePagesKept     = "pdf_title_pages_kept"
	CodePDFCopyrightPagesKept = "pdf_copyright_pages_kept"
	// Fixed-layout PDF findings.
	CodePDFNoPages           = "pdf_no_pages"
	CodePDFFixedLayoutNoText = "pdf_fxl_no_text"
)

// TypeStyle is a face and size found in a print PDF and what it was read as,
// so the publisher can see, for instance, that 20 pt Book Antiqua was taken
// for the chapter titles.
type TypeStyle struct {
	Font string  `json:"font"`
	Size float64 `json:"size"`
	Bold bool    `json:"bold,omitempty"`
	// Role is body, part, chapter, heading-2, heading-3 or empty when the
	// style was read as nothing in particular.
	Role  string `json:"role,omitempty"`
	Chars int    `json:"chars"`
}

// CheckSource checks a manuscript in any format the converter reads.
func CheckSource(ctx context.Context, path string, meta Metadata, mutoolPath string, reading ReadOptions) (*ManuscriptReport, error) {
	switch buildFormat(path) {
	case FormatPDF:
		if NormalizeLayout(reading.Layout) == LayoutFixed {
			return checkPDFFixedLayout(ctx, path, mutoolPath)
		}
		book, err := readPDF(ctx, path, meta, mutoolPath, reading, true)
		if err != nil {
			return unreadablePDF(), nil
		}
		return pdfManuscriptReport(book), nil
	case FormatMOBI:
		t, err := readMOBI(path, meta, reading)
		if err != nil {
			return mobiReadError(err), nil
		}
		return mobiManuscriptReport(t), nil
	case FormatEPUB:
		t, err := readEPUB(path, meta, reading)
		if err != nil {
			return epubReadError(err), nil
		}
		return epubManuscriptReport(t), nil
	default:
		return CheckManuscript(path)
	}
}

func unreadablePDF() *ManuscriptReport {
	return &ManuscriptReport{
		Format:    FormatPDF,
		Buildable: false,
		Findings:  []Finding{{Code: CodePDFUnreadable, Severity: SeverityBlocking, Count: 1}},
	}
}

// pdfManuscriptReport turns the reading into the check.
func pdfManuscriptReport(book *pdfread.Book) *ManuscriptReport {
	rep := book.Report
	var findings []Finding
	add := func(code string, sev Severity, count int, occ []Occurrence) {
		if count == 0 {
			return
		}
		if len(occ) > maxExamples {
			occ = occ[:maxExamples]
		}
		findings = append(findings, Finding{Code: code, Severity: sev, Count: count, Occurrences: occ})
	}
	pageOcc := func(pages []int) []Occurrence {
		var out []Occurrence
		for _, p := range pages {
			out = append(out, Occurrence{Page: p})
		}
		return out
	}
	textOcc := func(texts []string) []Occurrence {
		var out []Occurrence
		for _, t := range texts {
			out = append(out, Occurrence{Text: t})
		}
		return out
	}

	if rep.TextPages == 0 || rep.Glyphs == 0 {
		add(CodePDFNoText, SeverityBlocking, 1, nil)
	}
	if rep.Unmapped > 0 {
		// A few glyphs without a character are a font's oddity; more than
		// one in a hundred means the text cannot be trusted.
		sev := SeverityWarning
		if rep.Unmapped*100 > rep.Glyphs {
			sev = SeverityBlocking
		}
		add(CodePDFUnmappedText, sev, rep.Unmapped, nil)
	}
	add(CodePDFImagePages, SeverityWarning, len(rep.ImageOnlyPages), pageOcc(rep.ImageOnlyPages))

	byReason := map[string][]Occurrence{}
	for _, e := range rep.Excluded {
		byReason[e.Reason] = append(byReason[e.Reason], Occurrence{Page: e.Page, Text: e.Text})
	}
	add(CodePDFTitlePages, SeverityInfo, len(byReason[pdfread.ExcludedTitle]), byReason[pdfread.ExcludedTitle])
	add(CodePDFCopyrightPages, SeverityInfo, len(byReason[pdfread.ExcludedCopyright]), byReason[pdfread.ExcludedCopyright])
	add(CodePDFContentsPages, SeverityInfo, len(byReason[pdfread.ExcludedContents]), byReason[pdfread.ExcludedContents])
	kept := map[string][]Occurrence{}
	for _, e := range rep.Kept {
		kept[e.Reason] = append(kept[e.Reason], Occurrence{Page: e.Page, Text: e.Text})
	}
	add(CodePDFTitlePagesKept, SeverityInfo, len(kept[pdfread.ExcludedTitle]), kept[pdfread.ExcludedTitle])
	add(CodePDFCopyrightPagesKept, SeverityInfo, len(kept[pdfread.ExcludedCopyright]), kept[pdfread.ExcludedCopyright])
	add(CodePDFRunningHeads, SeverityInfo, len(rep.RunningHeads), textOcc(rep.RunningHeads))
	add(CodePDFUncertainHyphens, SeverityWarning, len(rep.UncertainHyphens), textOcc(rep.UncertainHyphens))
	add(CodePDFUnmatchedNoteRefs, SeverityWarning, len(rep.UnmatchedNoteRefs), textOcc(rep.UnmatchedNoteRefs))
	add(CodePDFUnreferencedNotes, SeverityWarning, len(rep.UnreferencedNotes), textOcc(rep.UnreferencedNotes))
	add(CodePDFParallelText, SeverityInfo, rep.ParallelPages, nil)
	add(CodePDFUnpairedPieces, SeverityWarning, len(rep.UnpairedPages), pageOcc(rep.UnpairedPages))

	stats := ManuscriptStats{Notes: len(book.Notes)}
	var tablePages, figurePages []int
	for _, b := range book.Blocks {
		switch b.Kind {
		case pdfread.KindParagraph, pdfread.KindQuote, pdfread.KindLines:
			stats.Paragraphs++
			stats.Words += len(strings.Fields(b.Text()))
		case pdfread.KindListItem:
			stats.Words += len(strings.Fields(b.Text()))
		case pdfread.KindHeading:
			if b.Level <= 1 {
				stats.Headings++
			}
		case pdfread.KindFigure:
			stats.Images++
			figurePages = append(figurePages, b.Page)
		case pdfread.KindTable:
			stats.Tables++
			tablePages = append(tablePages, b.Page)
		}
	}
	add(CodePDFTables, SeverityWarning, len(tablePages), pageOcc(tablePages))
	add(CodePDFImagesWithoutAlt, SeverityWarning, len(figurePages), pageOcc(figurePages))
	add(CodePDFDecorativeImages, SeverityInfo, rep.DecorativeImages, nil)
	// A print PDF shows its titles in its type. A book whose type sets no
	// line apart as one has chapters without titles, each opening low on a
	// new page, or none: a novel told in one breath, its scenes parted by
	// space. Nothing in a PDF can be marked, so this is not something the
	// publisher could fix, only something to know.
	if stats.Headings == 0 && rep.TextPages > 0 {
		if len(rep.UntitledChapters) > 1 {
			add(CodePDFUntitledChapters, SeverityInfo, len(rep.UntitledChapters), pageOcc(rep.UntitledChapters))
		} else {
			add(CodePDFOneText, SeverityInfo, 1, nil)
		}
	}

	var styles []TypeStyle
	for _, s := range rep.Styles {
		styles = append(styles, TypeStyle{Font: s.Font, Size: s.Size, Bold: s.Bold, Role: s.Role, Chars: s.Chars})
	}

	buildable := true
	for _, f := range findings {
		if f.Severity == SeverityBlocking {
			buildable = false
		}
	}
	return &ManuscriptReport{
		Format:     FormatPDF,
		Buildable:  buildable,
		Findings:   findings,
		Stats:      stats,
		TypeStyles: styles,
	}
}
