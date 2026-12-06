package ebook

import (
	"archive/zip"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

// The manuscript check.
//
// This runs on upload, before any build, and it is the most useful report in
// the tool. A publisher whose Word file has no heading styles does not need a
// quality score afterwards; they need to be told, before they press anything,
// that the tool cannot find their chapters and what to do about it.
//
// It reads the DOCX directly rather than going through the converter, because
// the interesting defects are the ones that disappear during conversion: a
// heading faked with bold 20pt text converts perfectly well into a bold
// paragraph, and the book silently loses its chapters.
//
// Findings carry a code, not a sentence. The wording belongs to whatever
// shows the finding to a person, in that person's language, so this package
// never ships untranslated prose to a user.

// Severity ranks a finding.
type Severity string

const (
	// SeverityBlocking means a build would produce a broken or misleading
	// book. The build is refused.
	SeverityBlocking Severity = "blocking"
	// SeverityWarning means the book will build, but something in it is
	// worse than it needs to be.
	SeverityWarning Severity = "warning"
	// SeverityInfo is worth knowing and needs no action.
	SeverityInfo Severity = "info"
)

// Finding codes. The frontend maps each to a sentence and a fix; keep the two
// lists in step.
const (
	CodeNotADocx          = "not_a_docx"
	CodeTrackedChanges    = "tracked_changes"
	CodeNoHeadings        = "no_headings"
	CodeFakeHeadings      = "fake_headings"
	CodeImageWithoutAlt   = "image_without_alt"
	CodeComments          = "comments"
	CodeEmptyParagraphs   = "empty_paragraphs"
	CodeTabIndentation    = "tab_indentation"
	CodeMultipleSpaces    = "multiple_spaces"
	CodeTextBoxes         = "text_boxes"
	CodeMergedCells       = "merged_cells"
	CodeManualListMarkers = "manual_list_markers"
	CodeFakeSuperscript   = "fake_superscript"
	CodeUnknownStyles     = "unknown_styles"
	CodeNoLanguage        = "no_language"
	CodeHeadingLevelSkip  = "heading_level_skip"
)

// Occurrence is one place a finding was met: which division of the book, and
// the offending text where quoting it helps.
//
// "18 images have no description" is a fact. "18 images have no description,
// the first three in Kreu i katërt" is something a publisher
// can act on without reading the whole manuscript again.
type Occurrence struct {
	// Where is the division it happened in, named by its heading. Empty when
	// it happened before the first heading.
	Where string `json:"where,omitempty"`
	// Text is the offending text, when quoting it helps.
	Text string `json:"text,omitempty"`
	// Page is the page of a print PDF it was met on, one based. A Word file
	// has no pages, so its occurrences name the division instead.
	Page int `json:"page,omitempty"`
}

// Finding is one thing worth telling the publisher.
type Finding struct {
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	// Count is how many times it occurs, so "18 images" is one row and not
	// eighteen.
	Count int `json:"count"`
	// Occurrences are the first few places it was met.
	Occurrences []Occurrence `json:"occurrences,omitempty"`
}

// ManuscriptStats is what the file contains, as the checker counted it.
type ManuscriptStats struct {
	Paragraphs int `json:"paragraphs"`
	Words      int `json:"words"`
	Headings   int `json:"headings"`
	Images     int `json:"images"`
	Tables     int `json:"tables"`
	Notes      int `json:"notes"`
	Lists      int `json:"lists"`
}

// ManuscriptReport is the whole check.
type ManuscriptReport struct {
	// Format is the manuscript's format, docx or pdf, so the report can be
	// read in the right terms: a Word file has styles, a PDF has type.
	Format string `json:"format"`
	// Buildable is false when any finding is blocking.
	Buildable bool            `json:"buildable"`
	Findings  []Finding       `json:"findings"`
	Stats     ManuscriptStats `json:"stats"`
	// Styles are the Word styles the manuscript uses, with counts, so a
	// publisher can see what the tool saw.
	Styles []StyleUsage `json:"styles"`
	// TypeStyles are the faces and sizes a print PDF uses and what each was
	// read as.
	TypeStyles []TypeStyle `json:"type_styles,omitempty"`
}

// MarshalJSON writes the findings and the styles as lists even when there are
// none: a clean manuscript, or a PDF, which has no Word styles. A reader of
// the report expects arrays.
func (r ManuscriptReport) MarshalJSON() ([]byte, error) {
	type plain ManuscriptReport
	p := plain(r)
	if p.Findings == nil {
		p.Findings = []Finding{}
	}
	if p.Styles == nil {
		p.Styles = []StyleUsage{}
	}
	return json.Marshal(p)
}

// StyleUsage is one Word style and how often it appears.
type StyleUsage struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
	// Known is whether the contract has an opinion about it.
	Known bool `json:"known"`
}

const maxExamples = 5

// maxDocxPartBytes bounds how many decompressed bytes any single DOCX part may
// yield. A crafted "zip bomb" DOCX (tiny compressed, gigabytes expanded) would
// otherwise exhaust memory during the studio manuscript check.
const maxDocxPartBytes = 100 << 20 // 100 MiB

// cappedReader errors once more than max bytes have been read, so a
// streaming XML decode over a decompressing zip entry cannot run away.
type cappedReader struct {
	r   io.Reader
	n   int64
	max int64
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.n > c.max {
		return 0, fmt.Errorf("manuscript: DOCX part exceeds %d bytes (possible zip bomb)", c.max)
	}
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.n > c.max {
		return n, fmt.Errorf("manuscript: DOCX part exceeds %d bytes (possible zip bomb)", c.max)
	}
	return n, err
}

// newLimitedXMLDecoder decodes an XML part with a hard cap on decompressed size.
func newLimitedXMLDecoder(r io.Reader) *xml.Decoder {
	return xml.NewDecoder(&cappedReader{r: r, max: maxDocxPartBytes})
}

// CheckManuscript inspects a DOCX and reports what a publisher needs to fix.
func CheckManuscript(path string) (*ManuscriptReport, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return &ManuscriptReport{
			Format:    FormatDOCX,
			Buildable: false,
			Findings:  []Finding{{Code: CodeNotADocx, Severity: SeverityBlocking, Count: 1}},
		}, nil
	}
	defer zr.Close()

	parts := map[string]*zip.File{}
	for _, f := range zr.File {
		parts[f.Name] = f
	}
	if parts["word/document.xml"] == nil {
		return &ManuscriptReport{
			Format:    FormatDOCX,
			Buildable: false,
			Findings:  []Finding{{Code: CodeNotADocx, Severity: SeverityBlocking, Count: 1}},
		}, nil
	}

	styles, err := readStyleNames(parts["word/styles.xml"])
	if err != nil {
		return nil, err
	}

	m := &manuscriptScan{styleNames: styles, styleUse: map[string]int{}}
	if err := m.scanDocument(parts["word/document.xml"]); err != nil {
		return nil, err
	}
	m.hasComments = parts["word/comments.xml"] != nil
	if f := parts["word/footnotes.xml"]; f != nil {
		m.stats.Notes = countRealNotes(f)
	}

	return m.report(), nil
}

// readStyleNames maps Word's internal style ids onto the names the author
// sees, which are what the contract matches on.
func readStyleNames(f *zip.File) (map[string]string, error) {
	out := map[string]string{}
	if f == nil {
		return out, nil
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	dec := newLimitedXMLDecoder(rc)
	var currentID string
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, nil // a malformed styles part is not worth failing over
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "style":
			currentID = attrValue(se, "styleId")
		case "name":
			if currentID != "" {
				if v := attrValue(se, "val"); v != "" {
					out[currentID] = v
				}
				currentID = ""
			}
		}
	}
	return out, nil
}

// manuscriptScan walks word/document.xml once, gathering everything.
type manuscriptScan struct {
	styleNames map[string]string
	styleUse   map[string]int

	stats ManuscriptStats

	// counts and occurrences are keyed by finding code. Keeping both means a
	// finding can report 142 occurrences while quoting only the first few.
	counts      map[string]int
	occurrences map[string][]Occurrence

	// currentHeading is the division being read, so every finding can say
	// where it was met.
	currentHeading string

	hasComments   bool
	headingLevels []int
	documentLang  string
	unknownStyles map[string]int
}

// record notes one occurrence of a finding, with the division it was met in.
func (m *manuscriptScan) record(code, text string) {
	if m.counts == nil {
		m.counts = map[string]int{}
		m.occurrences = map[string][]Occurrence{}
	}
	m.counts[code]++
	if len(m.occurrences[code]) < maxExamples {
		m.occurrences[code] = append(m.occurrences[code],
			Occurrence{Where: m.currentHeading, Text: firstN(strings.TrimSpace(text), 90)})
	}
}

// quoteAround quotes a window of text centred on an offending position, so a
// finding met in the middle of a long paragraph is still legible on its own.
func quoteAround(s string, at, span int) string {
	r := []rune(s)
	at = len([]rune(s[:at]))
	lo, hi := at-span, at+span
	prefix, suffix := "…", "…"
	if lo <= 0 {
		lo, prefix = 0, ""
	}
	if hi >= len(r) {
		hi, suffix = len(r), ""
	}
	return prefix + strings.TrimSpace(string(r[lo:hi])) + suffix
}

// paragraph is the state gathered while inside one w:p.
type paragraph struct {
	styleID     string
	outlineLvl  int
	hasOutline  bool
	text        strings.Builder
	runs        int
	boldRuns    int
	maxSize     int
	inNumbering bool
	jcCenter    bool
	leadingTab  bool
	seenText    bool
}

func (m *manuscriptScan) scanDocument(f *zip.File) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	m.unknownStyles = map[string]int{}

	dec := newLimitedXMLDecoder(rc)
	var p *paragraph
	depthInPr := 0
	consecutiveEmpty := 0
	var runBold bool
	var runSize int
	var inRunPr bool
	var inTextBox int

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			// A manuscript we cannot parse is a manuscript we cannot build.
			return fmt.Errorf("read manuscript: %w", err)
		}

		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {

			case "p":
				if inTextBox == 0 {
					p = &paragraph{}
				}

			case "pPr":
				depthInPr++

			case "pStyle":
				if p != nil {
					p.styleID = attrValue(t, "val")
				}

			case "outlineLvl":
				if p != nil {
					p.hasOutline = true
					p.outlineLvl, _ = strconv.Atoi(attrValue(t, "val"))
				}

			case "numPr":
				if p != nil && depthInPr > 0 {
					p.inNumbering = true
				}

			case "jc":
				if p != nil && depthInPr > 0 && attrValue(t, "val") == "center" {
					p.jcCenter = true
				}

			case "rPr":
				inRunPr = true
				runBold = false
				runSize = 0

			case "b":
				if inRunPr && attrValue(t, "val") != "0" && attrValue(t, "val") != "false" {
					runBold = true
				}

			case "sz":
				if inRunPr {
					runSize, _ = strconv.Atoi(attrValue(t, "val"))
				}

			case "position":
				// A raised run with no real superscript is a faked one.
				if inRunPr {
					if v, err := strconv.Atoi(attrValue(t, "val")); err == nil && v > 0 {
						m.record(CodeFakeSuperscript, "")
					}
				}

			case "r":
				if p != nil {
					p.runs++
					if runBold {
						p.boldRuns++
					}
					if runSize > p.maxSize {
						p.maxSize = runSize
					}
				}

			case "tab":
				if p != nil && !p.seenText && inTextBox == 0 {
					p.leadingTab = true
				}

			case "t":
				if p == nil {
					continue
				}
				var s string
				if err := dec.DecodeElement(&s, &t); err == nil {
					if strings.TrimSpace(s) != "" {
						p.seenText = true
					}
					p.text.WriteString(s)
					if i := strings.Index(s, "  "); i >= 0 {
						// Quote from the whole paragraph so far, not from
						// this run, which may begin in the middle of a word.
						full := p.text.String()
						m.record(CodeMultipleSpaces, quoteAround(full, len(full)-len(s)+i, 40))
					}
				}

			case "ins", "del":
				m.record(CodeTrackedChanges, "")

			case "tbl":
				m.stats.Tables++

			case "vMerge", "gridSpan":
				m.record(CodeMergedCells, "")

			case "txbxContent", "textbox":
				inTextBox++
				m.record(CodeTextBoxes, "")

			case "docPr":
				// Word's alt text lives in the drawing's description.
				m.stats.Images++
				descr := strings.TrimSpace(attrValue(t, "descr"))
				title := strings.TrimSpace(attrValue(t, "title"))
				if descr == "" && title == "" {
					name := attrValue(t, "name")
					if name == "" {
						name = fmt.Sprintf("#%d", m.stats.Images)
					}
					m.record(CodeImageWithoutAlt, name)
				}

			case "lang":
				if v := attrValue(t, "val"); v != "" && m.documentLang == "" {
					m.documentLang = v
				}
			}

		case xml.EndElement:
			switch t.Name.Local {
			case "pPr":
				depthInPr--
			case "rPr":
				inRunPr = false
			case "txbxContent", "textbox":
				if inTextBox > 0 {
					inTextBox--
				}
			case "p":
				if p != nil && inTextBox == 0 {
					m.finishParagraph(p, &consecutiveEmpty)
					p = nil
				}
			}
		}
	}
	return nil
}

// finishParagraph records everything one paragraph tells us.
func (m *manuscriptScan) finishParagraph(p *paragraph, consecutiveEmpty *int) {
	text := strings.TrimSpace(collapseSpaces(p.text.String()))
	styleName := m.styleNames[p.styleID]
	if styleName == "" {
		styleName = p.styleID
	}

	if text == "" && p.runs == 0 {
		*consecutiveEmpty++
		if *consecutiveEmpty == 2 {
			// Only the run is counted, not every paragraph in it.
			m.record(CodeEmptyParagraphs, "")
		}
		return
	}
	*consecutiveEmpty = 0

	m.stats.Paragraphs++
	m.stats.Words += len(strings.Fields(text))
	if styleName != "" {
		m.styleUse[styleName]++
	}
	if p.inNumbering {
		m.stats.Lists++
	}
	if p.leadingTab {
		m.record(CodeTabIndentation, text)
	}

	// Is this a real heading? If so it also names everything that follows.
	if lvl := headingLevelOf(styleName, p); lvl > 0 {
		m.stats.Headings++
		m.headingLevels = append(m.headingLevels, lvl)
		m.currentHeading = text
		return
	}

	// A Kolibër section style is a heading too, even though Word does not
	// think so.
	if _, ok := SectionKindForStyle(styleName); ok {
		m.stats.Headings++
		m.headingLevels = append(m.headingLevels, 1)
		m.currentHeading = text
		return
	}

	if styleName != "" && !IsKnownStyle(styleName) && !isWordBuiltinStyle(styleName) {
		m.unknownStyles[styleName]++
	}

	// A heading faked with formatting. This is the single most common real
	// defect: short, emphasised, often centred, standing alone. It converts
	// into a bold paragraph and the book quietly loses its chapters.
	if looksLikeFakeHeading(text, p) {
		m.record(CodeFakeHeadings, text)
	}

	// A list typed by hand rather than made with Word's list tool.
	if !p.inNumbering && looksLikeManualListMarker(text) {
		m.record(CodeManualListMarkers, text)
	}
}

// headingLevelOf reports the outline level of a paragraph, or zero.
func headingLevelOf(styleName string, p *paragraph) int {
	n := strings.ToLower(strings.ReplaceAll(styleName, " ", ""))
	if strings.HasPrefix(n, "heading") {
		if lvl, err := strconv.Atoi(strings.TrimPrefix(n, "heading")); err == nil && lvl >= 1 && lvl <= 9 {
			return lvl
		}
	}
	if p.hasOutline && p.outlineLvl >= 0 && p.outlineLvl <= 8 {
		return p.outlineLvl + 1
	}
	return 0
}

// looksLikeFakeHeading is deliberately conservative: it wants a short line,
// standing on its own, that has been made to look important.
func looksLikeFakeHeading(text string, p *paragraph) bool {
	if text == "" {
		return false
	}
	// A line that is only digits or roman numerals is a page number or a
	// folio carried over from a print layout, not a heading somebody forgot
	// to style. Reporting those as headings would bury the real ones.
	if isNumericLabel(text) {
		return false
	}
	words := len(strings.Fields(text))
	if words == 0 || words > 12 {
		return false
	}
	if strings.HasSuffix(text, ".") || strings.HasSuffix(text, ",") ||
		strings.HasSuffix(text, ";") || strings.HasSuffix(text, ":") {
		return false
	}
	allBold := p.runs > 0 && p.boldRuns == p.runs
	// Word stores font size in half-points, so 24 is 12pt. Body text is
	// usually 20 to 24; anything at 28 or more is display sizing.
	large := p.maxSize >= 28
	return allBold || large || (p.jcCenter && words <= 8)
}

// isNumericLabel reports whether a line carries nothing but a number.
func isNumericLabel(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	digits := true
	for _, r := range trimmed {
		if r < '0' || r > '9' {
			digits = false
			break
		}
	}
	if digits {
		return true
	}
	// Roman numerals, upper or lower case, as print folios are often set.
	lower := strings.ToLower(trimmed)
	for _, r := range lower {
		if !strings.ContainsRune("ivxlcdm", r) {
			return false
		}
	}
	return true
}

// looksLikeManualListMarker spots a list the author typed by hand.
//
// It has to count multi-character markers too: a list that runs past item
// nine is exactly the kind a publisher types out, and reporting "9" when the
// manuscript holds 40 makes the whole report look careless.
func looksLikeManualListMarker(text string) bool {
	if text == "" {
		return false
	}
	for _, bullet := range []string{"-", "*", "\u2022", "\u25e6", "\u25aa", "\u2013", "\u2014"} {
		if strings.HasPrefix(text, bullet+" ") {
			return true
		}
	}

	r := []rune(text)
	// A run of up to three digits, or one letter, then "." or ")" then a space.
	i := 0
	for i < len(r) && i < 3 && r[i] >= '0' && r[i] <= '9' {
		i++
	}
	if i == 0 {
		if len(r) > 0 && ((r[0] >= 'a' && r[0] <= 'z') || (r[0] >= 'A' && r[0] <= 'Z')) {
			i = 1
		} else {
			return false
		}
	}
	return len(r) > i+1 && (r[i] == '.' || r[i] == ')') && r[i+1] == ' '
}

// isWordBuiltinStyle keeps the report quiet about Word's own furniture, which
// a publisher cannot be expected to remove and which carries no meaning we
// need.
func isWordBuiltinStyle(name string) bool {
	n := strings.ToLower(strings.ReplaceAll(name, " ", ""))
	for _, prefix := range []string{
		"heading", "toc", "header", "footer", "footnote", "endnote",
		"caption", "title", "subtitle", "listparagraph", "hyperlink",
		"normal", "defaultparagraphfont", "notable", "nolist", "tablegrid",
		"balloontext", "commenttext", "commentreference", "annotation",
		"bodytext", "firstparagraph", "compact", "author", "date", "abstract",
	} {
		if strings.HasPrefix(n, prefix) {
			return true
		}
	}
	return false
}

// countRealNotes counts footnotes, skipping Word's two built-in separator
// entries, which are not notes.
func countRealNotes(f *zip.File) int {
	rc, err := f.Open()
	if err != nil {
		return 0
	}
	defer rc.Close()

	dec := newLimitedXMLDecoder(rc)
	n := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "footnote" {
			continue
		}
		switch attrValue(se, "type") {
		case "separator", "continuationSeparator", "continuationNotice":
			continue
		}
		n++
	}
	return n
}

// report turns the scan into findings.
func (m *manuscriptScan) report() *ManuscriptReport {
	r := &ManuscriptReport{Format: FormatDOCX, Stats: m.stats}

	// Every code that was recorded during the scan, with its severity and the
	// order a publisher should read them in.
	severities := []struct {
		code     string
		severity Severity
	}{
		{CodeTrackedChanges, SeverityBlocking},

		{CodeFakeHeadings, SeverityWarning},
		{CodeImageWithoutAlt, SeverityWarning},
		{CodeTextBoxes, SeverityWarning},
		{CodeMergedCells, SeverityWarning},
		{CodeManualListMarkers, SeverityWarning},
		{CodeFakeSuperscript, SeverityWarning},
		{CodeEmptyParagraphs, SeverityWarning},
		{CodeTabIndentation, SeverityWarning},
		{CodeMultipleSpaces, SeverityWarning},
	}

	add := func(code string, sev Severity, count int, occ []Occurrence) {
		if count == 0 {
			return
		}
		if len(occ) > maxExamples {
			occ = occ[:maxExamples]
		}
		r.Findings = append(r.Findings, Finding{
			Code: code, Severity: sev, Count: count, Occurrences: occ,
		})
	}

	if m.stats.Headings == 0 {
		add(CodeNoHeadings, SeverityBlocking, 1, nil)
	}
	for _, e := range severities {
		add(e.code, e.severity, m.counts[e.code], m.occurrences[e.code])
	}
	if m.hasComments {
		add(CodeComments, SeverityWarning, 1, nil)
	}

	if skips := countHeadingSkips(m.headingLevels); skips > 0 {
		add(CodeHeadingLevelSkip, SeverityWarning, skips, nil)
	}

	if len(m.unknownStyles) > 0 {
		var names []string
		total := 0
		for name, n := range m.unknownStyles {
			names = append(names, name)
			total += n
		}
		sort.Strings(names)
		occ := make([]Occurrence, 0, len(names))
		for _, name := range names {
			occ = append(occ, Occurrence{Text: name})
		}
		add(CodeUnknownStyles, SeverityInfo, total, occ)
	}

	if m.documentLang == "" {
		add(CodeNoLanguage, SeverityInfo, 1, nil)
	}

	// Style census, most used first.
	for name, n := range m.styleUse {
		r.Styles = append(r.Styles, StyleUsage{Name: name, Count: n, Known: IsKnownStyle(name)})
	}
	sort.Slice(r.Styles, func(i, j int) bool {
		if r.Styles[i].Count != r.Styles[j].Count {
			return r.Styles[i].Count > r.Styles[j].Count
		}
		return r.Styles[i].Name < r.Styles[j].Name
	})

	r.Buildable = true
	for _, f := range r.Findings {
		if f.Severity == SeverityBlocking {
			r.Buildable = false
		}
	}
	return r
}

// countHeadingSkips counts places where the outline jumps a level, which
// breaks navigation for anyone reading by structure.
func countHeadingSkips(levels []int) int {
	skips := 0
	prev := 0
	for _, lvl := range levels {
		if prev > 0 && lvl > prev+1 {
			skips++
		}
		prev = lvl
	}
	return skips
}

func attrValue(se xml.StartElement, local string) string {
	for _, a := range se.Attr {
		if a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}
