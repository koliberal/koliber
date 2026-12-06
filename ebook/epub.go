package ebook

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/koliberal/koliber/ebook/epubread"
)

// An EPUB as a manuscript.
//
// A publisher whose book is set in a layout program can export it as an
// EPUB, and that export is no more a finished Kolibër edition than the same
// program's Kindle export is: every paragraph a <p> with a generated class,
// no contents, the titles told apart only by their type. It is the same
// markup in a different container, so epubread opens the container and the
// reading a Kindle book gets does the rest. The check's findings are the
// Kindle check's, because what is found is the same.
//
// Only the build reads one for now: SourceFormat, which decides what an
// upload may be, still names a Word file, a print PDF or a Kindle book.

// Finding codes for an EPUB that cannot be read.
const (
	CodeEPUBUnreadable  = "epub_unreadable"
	CodeEPUBEncrypted   = "epub_encrypted"
	CodeEPUBFixedLayout = "epub_fixed_layout"
)

// buildFormat names the format a build reads a manuscript as: one of
// SourceFormat's, or an EPUB.
func buildFormat(path string) string {
	if strings.EqualFold(filepath.Ext(path), ".epub") {
		return FormatEPUB
	}
	return SourceFormat(path)
}

// readEPUB reads an EPUB and understands it.
func readEPUB(path string, meta Metadata, reading ReadOptions) (*mobiText, error) {
	src, err := epubread.Read(path)
	if err != nil {
		return nil, err
	}
	return analyseMOBI(src, meta, reading), nil
}

// epubManuscriptReport turns the reading into the check.
func epubManuscriptReport(t *mobiText) *ManuscriptReport {
	report := mobiManuscriptReport(t)
	report.Format = FormatEPUB
	return report
}

// epubReadError turns a reading failure into the check's finding.
func epubReadError(err error) *ManuscriptReport {
	code := CodeEPUBUnreadable
	switch {
	case errors.Is(err, epubread.ErrEncrypted):
		code = CodeEPUBEncrypted
	case errors.Is(err, epubread.ErrFixedLayout):
		code = CodeEPUBFixedLayout
	}
	return &ManuscriptReport{
		Format:    FormatEPUB,
		Buildable: false,
		Findings:  []Finding{{Code: code, Severity: SeverityBlocking, Count: 1}},
	}
}
