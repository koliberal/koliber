package ebook

// The manuscript check for a Kindle book.
//
// Like a print PDF, a Kindle book is finished: nobody edits it, and what the
// publisher needs from its check is to see what was read and what was left
// out, before anything is built. The print pages the file's own edition
// carries are listed, as are the divisions whose titles only its table of
// contents gave, and every place the file is short of what an EPUB needs.
//
// As with the other checks, findings carry codes and evidence, never
// sentences.

// Finding codes for a Kindle book. The frontend maps each to a sentence;
// keep the two lists in step.
const (
	CodeMOBIUnreadable        = "mobi_unreadable"
	CodeMOBIEncrypted         = "mobi_encrypted"
	CodeMOBIPrintReplica      = "mobi_print_replica"
	CodeMOBICoverPage         = "mobi_cover_page"
	CodeMOBITitlePages        = "mobi_title_pages"
	CodeMOBICopyrightPages    = "mobi_copyright_pages"
	CodeMOBIContentsPages     = "mobi_contents_pages"
	CodeMOBITitlesFromTOC     = "mobi_titles_from_contents"
	CodeMOBIContentsMissing   = "mobi_no_contents"
	CodeMOBIContentsDamaged   = "mobi_contents_unreadable"
	CodeMOBIImagesWithoutAlt  = "mobi_images_without_alt"
	CodeMOBIMissingImages     = "mobi_missing_images"
	CodeMOBIUnsupportedImages = "mobi_unsupported_images"
	CodeMOBIDrawings          = "mobi_drawings"
	CodeMOBIBrokenLinks       = "mobi_broken_links"
	CodeMOBICoverFromFile     = "mobi_cover_from_file"
	CodeMOBITitlesFromLayout  = "mobi_titles_from_layout"
	// The book gives its chapters no titles; they are read from where its
	// text begins on a new page.
	CodeMOBIUntitledChapters = "mobi_untitled_chapters"
	// The print pages the publisher keeps.
	CodeMOBITitlePagesKept     = "mobi_title_pages_kept"
	CodeMOBICopyrightPagesKept = "mobi_copyright_pages_kept"
)

// mobiManuscriptReport turns the reading into the check.
func mobiManuscriptReport(t *mobiText) *ManuscriptReport {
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
	textOcc := func(texts []string) []Occurrence {
		var out []Occurrence
		for _, s := range texts {
			out = append(out, Occurrence{Text: s})
		}
		return out
	}

	rep, src := t.report, t.src.Report
	byReason := map[string][]string{}
	for _, e := range rep.excluded {
		byReason[e.reason] = append(byReason[e.reason], e.text)
	}
	add(CodeMOBICoverPage, SeverityInfo, len(byReason[mobiExcludedCover]), nil)
	add(CodeMOBITitlePages, SeverityInfo, len(byReason[mobiExcludedTitle]), textOcc(byReason[mobiExcludedTitle]))
	add(CodeMOBICopyrightPages, SeverityInfo, len(byReason[mobiExcludedCopyright]), textOcc(byReason[mobiExcludedCopyright]))
	add(CodeMOBIContentsPages, SeverityInfo, len(byReason[mobiExcludedContents]), textOcc(byReason[mobiExcludedContents]))
	kept := map[string][]string{}
	for _, e := range rep.kept {
		kept[e.reason] = append(kept[e.reason], e.text)
	}
	add(CodeMOBITitlePagesKept, SeverityInfo, len(kept[mobiExcludedTitle]), textOcc(kept[mobiExcludedTitle]))
	add(CodeMOBICopyrightPagesKept, SeverityInfo, len(kept[mobiExcludedCopyright]), textOcc(kept[mobiExcludedCopyright]))

	if src.TOCUnreadable {
		add(CodeMOBIContentsDamaged, SeverityWarning, 1, nil)
	} else if len(t.src.TOC) == 0 || rep.contentsFromPage {
		add(CodeMOBIContentsMissing, SeverityInfo, 1, nil)
	}
	add(CodeMOBITitlesFromTOC, SeverityInfo, len(rep.fromContents), textOcc(rep.fromContents))
	add(CodeMOBITitlesFromLayout, SeverityInfo, len(rep.titlesFromLayout), textOcc(rep.titlesFromLayout))
	add(CodeMOBIUntitledChapters, SeverityInfo, len(rep.untitled), textOcc(rep.untitled))

	add(CodeMOBIImagesWithoutAlt, SeverityWarning, len(rep.imagesWithoutAlt), rep.imagesWithoutAlt)
	add(CodeMOBIMissingImages, SeverityWarning, src.MissingImages, nil)
	add(CodeMOBIUnsupportedImages, SeverityWarning, len(src.UnsupportedImages), textOcc(src.UnsupportedImages))
	add(CodeMOBIDrawings, SeverityWarning, rep.svgDrawings+src.SVGFlows, nil)
	add(CodeMOBIBrokenLinks, SeverityWarning, src.UnresolvedLinks, nil)
	if mobiCover(t) != nil {
		add(CodeMOBICoverFromFile, SeverityInfo, 1, nil)
	}
	if rep.stats.Headings == 0 && len(rep.untitled) == 0 {
		add(CodeNoHeadings, SeverityBlocking, 1, nil)
	}

	buildable := true
	for _, f := range findings {
		if f.Severity == SeverityBlocking {
			buildable = false
		}
	}
	return &ManuscriptReport{
		Format:    FormatMOBI,
		Buildable: buildable,
		Findings:  findings,
		Stats:     rep.stats,
	}
}

// mobiCover is the cover the file carries, for a book whose details give
// none.
func mobiCover(t *mobiText) *Cover {
	c := t.src.Cover
	if c == nil || c.MediaType == "image/bmp" || t.reading.NoFileCover {
		return nil
	}
	return &Cover{Data: c.Data, MediaType: c.MediaType, Filename: c.Name}
}
