package ebook

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Fixed-layout (pre-paginated) EPUB 3 builder for PDFs.
//
// Each PDF page is cropped to its TrimBox (stripping press crop marks and
// bleed when present), rasterized via MuPDF to a crisp JPEG, and wrapped in
// an EPUB 3 pre-paginated XHTML page that pairs the page image with an
// invisible, selectable HTML text layer (<p> blocks and positioned <span>
// lines) aligned to the PDF's own line coordinates. HTML blocks (rather than
// SVG <text>) ensure native text selection, full-text search, and smooth
// TTS/screen-reader support across Readium, Apple Books, Thorium, and Calibre.

const (
	// LayoutReflowable is the default: structure is read off the PDF pages into
	// a reflowable EPUB.
	LayoutReflowable = "reflowable"
	// LayoutFixed produces a pre-paginated (EPUB-FXL) edition from a PDF.
	LayoutFixed = "fixed"

	defaultFXLDPI   = 150
	minFXLDPI       = 72
	maxFXLDPI       = 300
	maxFXLEdgePx    = 1800
	fxlJPEGQuality  = 85
	fxlRenderBatch  = 16
	fxlBoxShowBatch = 150
)

// NormalizeLayout maps empty or unknown layout values to LayoutReflowable or
// LayoutFixed. Returns "" only if raw is unrecognized (non-empty and neither).
func NormalizeLayout(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", LayoutReflowable:
		return LayoutReflowable
	case LayoutFixed, "fxl", "fixed-layout", "pre-paginated":
		return LayoutFixed
	default:
		return ""
	}
}

func clampFXLDPI(dpi int) int {
	if dpi <= 0 {
		return defaultFXLDPI
	}
	if dpi < minFXLDPI {
		return minFXLDPI
	}
	if dpi > maxFXLDPI {
		return maxFXLDPI
	}
	return dpi
}

const fxlAppleDisplayOptions = `<?xml version="1.0" encoding="UTF-8"?>
<display_options>
	<platform name="*">
		<option name="fixed-layout">true</option>
		<option name="open-to-spread">false</option>
		<option name="specified-fonts">true</option>
	</platform>
</display_options>
`

const fxlCSS = `html, body {
	margin: 0;
	padding: 0;
	overflow: hidden;
	background: #ffffff;
}
.page {
	position: relative;
	overflow: hidden;
	margin: 0;
	padding: 0;
}
.page-img {
	position: absolute;
	top: 0;
	left: 0;
	width: 100%;
	height: 100%;
	display: block;
	pointer-events: none;
	-webkit-user-select: none;
	user-select: none;
	-webkit-user-drag: none;
}
.text-layer {
	position: absolute;
	top: 0;
	left: 0;
	width: 100%;
	height: 100%;
	overflow: hidden;
	-webkit-user-select: text;
	user-select: text;
}
.text-layer p {
	margin: 0;
	padding: 0;
	color: transparent;
	pointer-events: none;
}
.text-layer span {
	position: absolute;
	color: transparent;
	font-family: sans-serif;
	line-height: 1;
	white-space: pre;
	transform-origin: 0 0;
	cursor: text;
	pointer-events: auto;
	-webkit-user-select: text;
	user-select: text;
}
.text-layer ::selection {
	background: rgba(0, 120, 215, 0.28);
	color: transparent;
}
`

type pdfBox struct {
	x0, y0, x1, y1 float64
}

func (b pdfBox) valid() bool {
	return b.x1 > b.x0 && b.y1 > b.y0
}

type fxlPageBox struct {
	dx, dy        float64 // offset from MediaBox top-left to TrimBox top-left in PDF points
	width, height float64 // effective TrimBox/CropBox/MediaBox dimensions in PDF points
}

type fxlTextLine struct {
	text     string
	x0, y0   float64
	x1, y1   float64
	baseline float64
	size     float64
}

type fxlPageText struct {
	number int
	width  float64
	height float64
	blocks [][]fxlTextLine
	words  int
}

func (p fxlPageText) hasText() bool {
	return len(p.blocks) > 0
}

type fxlOutlineItem struct {
	title    string
	page     int
	children []fxlOutlineItem
}

type fxlRenderedPage struct {
	number   int
	width    int
	height   int
	jpegData []byte
	imgHref  string
	docHref  string
	docID    string
	imgID    string
	blocks   [][]fxlTextLine
	pdfW     float64
	pdfH     float64
}

// checkPDFFixedLayout checks a PDF for fixed-layout building. Any readable,
// non-encrypted PDF with at least one page is buildable; scanned or
// image-only PDFs produce an info notice rather than a blocker.
func checkPDFFixedLayout(ctx context.Context, path, mutoolPath string) (*ManuscriptReport, error) {
	mutool := mutoolCommand(mutoolPath)
	boxes, err := readPDFPageBoxes(ctx, path, mutool)
	if err != nil {
		if _, lerr := exec.LookPath(mutool); lerr != nil {
			return nil, fmt.Errorf("mutool not found: %w", lerr)
		}
		return unreadablePDF(), nil
	}
	if len(boxes) == 0 {
		return &ManuscriptReport{
			Format:    FormatPDF,
			Buildable: false,
			Findings:  []Finding{{Code: CodePDFNoPages, Severity: SeverityBlocking, Count: 1}},
		}, nil
	}

	pages, err := readPDFTextLines(ctx, path, mutool, boxes)
	if err != nil {
		return unreadablePDF(), nil
	}
	totalWords := 0
	textPages := 0
	for _, p := range pages {
		totalWords += p.words
		if p.hasText() {
			textPages++
		}
	}

	var findings []Finding
	if textPages == 0 {
		findings = append(findings, Finding{
			Code:     CodePDFFixedLayoutNoText,
			Severity: SeverityInfo,
			Count:    len(boxes),
		})
	}
	return &ManuscriptReport{
		Format:    FormatPDF,
		Buildable: true,
		Findings:  findings,
		Stats: ManuscriptStats{
			Images: len(boxes),
			Words:  totalWords,
		},
	}, nil
}

// buildPDFFixedLayout builds a pre-paginated EPUB 3 from a PDF with rendered
// TrimBox-cropped page JPEGs and an aligned invisible selectable text layer.
func buildPDFFixedLayout(ctx context.Context, req BuildRequest, res *BuildResult) (*BuildResult, error) {
	mutool := mutoolCommand(req.MutoolPath)

	// Stage 1: inspect pages & text.
	t0 := time.Now()
	boxes, err := readPDFPageBoxes(ctx, req.SourcePath, mutool)
	if err != nil {
		res.Timings.CheckMs = time.Since(t0).Milliseconds()
		if _, lerr := exec.LookPath(mutool); lerr != nil {
			res.FailedStage = StageChecking
			res.Error = err.Error()
			return res, nil
		}
		res.Manuscript = unreadablePDF()
		res.FailedStage = StageChecking
		return res, nil
	}
	if len(boxes) == 0 {
		res.Timings.CheckMs = time.Since(t0).Milliseconds()
		res.Manuscript = &ManuscriptReport{
			Format:    FormatPDF,
			Buildable: false,
			Findings:  []Finding{{Code: CodePDFNoPages, Severity: SeverityBlocking, Count: 1}},
		}
		res.FailedStage = StageChecking
		return res, nil
	}

	pageTexts, err := readPDFTextLines(ctx, req.SourcePath, mutool, boxes)
	res.Timings.CheckMs = time.Since(t0).Milliseconds()
	if err != nil {
		res.Manuscript = unreadablePDF()
		res.FailedStage = StageChecking
		return res, nil
	}

	totalWords := 0
	textPages := 0
	for _, p := range pageTexts {
		totalWords += p.words
		if p.hasText() {
			textPages++
		}
	}
	var msFindings []Finding
	if textPages == 0 {
		msFindings = append(msFindings, Finding{
			Code:     CodePDFFixedLayoutNoText,
			Severity: SeverityInfo,
			Count:    len(boxes),
		})
	}
	res.Manuscript = &ManuscriptReport{
		Format:    FormatPDF,
		Buildable: true,
		Findings:  msFindings,
		Stats: ManuscriptStats{
			Images: len(boxes),
			Words:  totalWords,
		},
	}

	// Stage 2: render TrimBox-cropped JPEG pages and extract outline.
	t0 = time.Now()
	dpi := clampFXLDPI(req.Reading.FXLDPI)
	rendered, err := renderFXLPages(ctx, req.SourcePath, mutool, req.WorkDir, len(boxes), dpi, pageTexts)
	if err != nil {
		res.Timings.ConvertMs = time.Since(t0).Milliseconds()
		res.FailedStage = StageConverting
		res.Error = err.Error()
		return res, nil
	}
	outline := readPDFOutline(ctx, req.SourcePath, mutool, len(rendered))
	res.Timings.ConvertMs = time.Since(t0).Milliseconds()

	// Mapping report summarizes the built fixed-layout pages.
	meta := req.Meta
	if meta.Identifier == "" {
		return nil, fmt.Errorf("fxl: metadata identifier is required")
	}
	if strings.TrimSpace(meta.Title) == "" {
		meta.Title = strings.TrimSuffix(filepath.Base(req.SourcePath), filepath.Ext(req.SourcePath))
	}
	if len(meta.Languages) == 0 {
		meta.Languages = []string{"sq"}
	}
	now := req.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	meta.Modified = now.UTC().Format("2006-01-02T15:04:05Z")

	L := newLocale(meta.Language())
	mapping := MappingReport{
		Counts: MappingCounts{
			Sections: len(rendered),
			Words:    totalWords,
			Images:   len(rendered),
		},
	}
	for _, rp := range rendered {
		mapping.Sections = append(mapping.Sections, SectionSummary{
			Kind:  "page",
			Title: fmt.Sprintf("%s %d", L.PageLabel, rp.number),
			Words: pageTexts[rp.number].words,
		})
	}
	res.Mapping = &mapping

	// Stage 3: assemble the EPUB 3 pre-paginated container.
	t0 = time.Now()
	files := assembleFXL(meta, req.Cover, rendered, outline, textPages, L)
	if err := writeEPUBFile(req.OutputPath, files); err != nil {
		res.Timings.AssembleMs = time.Since(t0).Milliseconds()
		res.FailedStage = StageAssembling
		res.Error = err.Error()
		return res, nil
	}
	res.Timings.AssembleMs = time.Since(t0).Milliseconds()
	res.EPUBPath = req.OutputPath
	if st, err := os.Stat(req.OutputPath); err == nil {
		res.SizeBytes = st.Size()
	}

	// Output checks (metadata completeness).
	res.Output = checkFXLOutput(meta)

	// Stage 4: validate with EPUBCheck.
	t0 = time.Now()
	spec, err := runEPUBCheckTool(ctx, req.EPUBCheckPath, req.OutputPath, req.WorkDir)
	res.Timings.ValidateMs = time.Since(t0).Milliseconds()
	if err != nil {
		res.FailedStage = StageValidating
		res.Error = err.Error()
		return res, nil
	}
	res.Spec = spec
	res.OK = !hasBlocking(res.Output) && !hasSpecErrors(spec)
	return res, nil
}

// checkFXLOutput checks metadata completeness on a fixed-layout build,
// matching the metadata findings CheckOutput emits for reflowable builds.
func checkFXLOutput(meta Metadata) []Finding {
	var out []Finding
	add := func(code string) {
		out = append(out, Finding{Code: code, Severity: SeverityInfo, Count: 1})
	}
	if strings.TrimSpace(meta.ISBN) == "" {
		add(CodeOutNoISBN)
	}
	if strings.TrimSpace(meta.Description) == "" {
		add(CodeOutNoDescription)
	}
	if len(meta.Subjects) == 0 {
		add(CodeOutNoSubjects)
	}
	return out
}

// assembleFXL packs all fixed-layout XHTML pages, JPEGs, nav, OPF and
// Apple display options into container files.
func assembleFXL(meta Metadata, cover *Cover, pages []fxlRenderedPage, outline []fxlOutlineItem, textPages int, L *localeStrings) []containerFile {
	files := []containerFile{
		{Path: "META-INF/container.xml", Data: []byte(containerXML)},
		{Path: "META-INF/com.apple.ibooks.display-options.xml", Data: []byte(fxlAppleDisplayOptions)},
		{Path: "EPUB/css/fxl.css", Data: []byte(fxlCSS)},
	}

	items := []manifestItem{
		{ID: "fxl-css", Href: "css/fxl.css", MediaType: "text/css"},
	}
	var spine []fxlSpineItem

	hasExplicitCover := cover != nil && len(cover.Data) > 0
	if hasExplicitCover {
		name := "cover" + coverExtension(cover)
		files = append(files, containerFile{Path: "EPUB/images/" + name, Data: cover.Data})
		items = append(items, manifestItem{
			ID:         "cover-image",
			Href:       "images/" + name,
			MediaType:  cover.MediaType,
			Properties: "cover-image",
		})
	}

	for i, rp := range pages {
		files = append(files, containerFile{
			Path: "EPUB/" + rp.imgHref,
			Data: rp.jpegData,
		})
		imgProps := ""
		if !hasExplicitCover && i == 0 {
			imgProps = "cover-image"
		}
		items = append(items, manifestItem{
			ID:         rp.imgID,
			Href:       rp.imgHref,
			MediaType:  "image/jpeg",
			Properties: imgProps,
		})

		xhtml := renderFXLPageXHTML(rp, meta.Language(), L)
		files = append(files, containerFile{
			Path: "EPUB/" + rp.docHref,
			Data: []byte(xhtml),
		})
		items = append(items, manifestItem{
			ID:        rp.docID,
			Href:      rp.docHref,
			MediaType: "application/xhtml+xml",
		})

		spreadProp := "page-spread-right"
		if float64(rp.width) > float64(rp.height)*1.15 {
			spreadProp = "rendition:page-spread-center"
		} else if rp.number%2 == 0 {
			spreadProp = "page-spread-left"
		}
		spine = append(spine, fxlSpineItem{
			IDRef:      rp.docID,
			Properties: spreadProp,
		})
	}

	nav := buildFXLNav(meta, pages, outline, L)
	files = append(files, containerFile{Path: "EPUB/nav.xhtml", Data: []byte(nav)})
	items = append(items, manifestItem{
		ID:         "nav",
		Href:       "nav.xhtml",
		MediaType:  "application/xhtml+xml",
		Properties: "nav",
	})

	opf := buildFXLOPF(meta, items, spine, len(pages), textPages, L)
	files = append(files, containerFile{Path: "EPUB/content.opf", Data: []byte(opf)})
	return files
}

type fxlSpineItem struct {
	IDRef      string
	Properties string
}

func renderFXLPageXHTML(rp fxlRenderedPage, lang string, L *localeStrings) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	fmt.Fprintf(&b, `<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops" xml:lang="%s" lang="%s">`+"\n",
		escapeAttr(lang), escapeAttr(lang))
	b.WriteString("\t<head>\n")
	fmt.Fprintf(&b, "\t\t<title>%s %d</title>\n", escapeText(L.PageLabel), rp.number)
	fmt.Fprintf(&b, "\t\t"+`<meta name="viewport" content="width=%d, height=%d"/>`+"\n", rp.width, rp.height)
	b.WriteString("\t\t" + `<link href="../css/fxl.css" rel="stylesheet" type="text/css"/>` + "\n")
	b.WriteString("\t</head>\n")
	fmt.Fprintf(&b, "\t"+`<body epub:type="bodymatter" style="width:%dpx;height:%dpx">`+"\n", rp.width, rp.height)
	fmt.Fprintf(&b, "\t\t"+`<div class="page" style="width:%dpx;height:%dpx">`+"\n", rp.width, rp.height)

	hasText := len(rp.blocks) > 0 && rp.pdfW > 0 && rp.pdfH > 0
	if hasText {
		fmt.Fprintf(&b, "\t\t\t"+`<img class="page-img" src="../%s" width="%d" height="%d" alt="" aria-hidden="true"/>`+"\n",
			escapeAttr(rp.imgHref), rp.width, rp.height)
	} else {
		fmt.Fprintf(&b, "\t\t\t"+`<img class="page-img" src="../%s" width="%d" height="%d" alt="%s %d"/>`+"\n",
			escapeAttr(rp.imgHref), rp.width, rp.height, escapeAttr(L.PageLabel), rp.number)
	}

	if hasText {
		sx := float64(rp.width) / rp.pdfW
		sy := float64(rp.height) / rp.pdfH
		b.WriteString("\t\t\t<div class=\"text-layer\">\n")
		for _, blk := range rp.blocks {
			var spans []string
			for _, ln := range blk {
				txt := sanitizeXMLText(ln.text)
				if strings.TrimSpace(txt) == "" {
					continue
				}
				x := ln.x0 * sx
				if x < 0 {
					x = 0
				}
				w := (ln.x1 - ln.x0) * sx
				fontSize := ln.size * sy
				if fontSize < 6 {
					fontSize = math.Max((ln.y1-ln.y0)*sy, 8)
				}
				top := ln.y0 * sy
				if ln.baseline > 0 {
					top = ln.baseline*sy - 0.85*fontSize
				}
				if top < 0 {
					top = 0
				}
				style := fmt.Sprintf("left:%.1fpx;top:%.1fpx;font-size:%.1fpx", x, top, fontSize)
				if w > 1 {
					if est := estimateSpanWidth(txt, fontSize); est > 0 {
						scaleX := w / est
						if scaleX < 0.65 {
							scaleX = 0.65
						} else if scaleX > 1.45 {
							scaleX = 1.45
						}
						style += fmt.Sprintf(";transform:scaleX(%.3f)", scaleX)
					}
				}
				spans = append(spans, fmt.Sprintf(`<span style="%s">%s</span>`, style, escapeText(txt)))
			}
			if len(spans) > 0 {
				fmt.Fprintf(&b, "\t\t\t\t<p>%s</p>\n", strings.Join(spans, " "))
			}
		}
		b.WriteString("\t\t\t</div>\n")
	}

	b.WriteString("\t\t</div>\n")
	b.WriteString("\t</body>\n")
	b.WriteString("</html>\n")
	return b.String()
}

// estimateSpanWidth approximates the natural rendered width of s in a generic
// sans-serif face so horizontal scaleX aligns the invisible HTML span closely
// with the printed PDF line without distorting selection or hit-testing.
func estimateSpanWidth(s string, fontSize float64) float64 {
	var units float64
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			units += 0.28
		case strings.ContainsRune("ilI1.,;:'!|()", r):
			units += 0.28
		case strings.ContainsRune("fjrt-/", r):
			units += 0.38
		case strings.ContainsRune("mwMW@", r):
			units += 0.80
		case unicode.IsUpper(r):
			units += 0.66
		default:
			units += 0.54
		}
	}
	return units * fontSize
}

// sanitizeXMLText strips control runes forbidden in XML 1.0 so EPUBCheck never
// rejects stray PDF control characters in the invisible text layer.
func sanitizeXMLText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 0x09 || r == 0x0A || r == 0x0D ||
			(r >= 0x20 && r <= 0xD7FF) ||
			(r >= 0xE000 && r <= 0xFFFD) ||
			(r >= 0x10000 && r <= 0x10FFFF) {
			return r
		}
		return -1
	}, s)
}

func buildFXLNav(meta Metadata, pages []fxlRenderedPage, outline []fxlOutlineItem, L *localeStrings) string {
	var entries []navEntry
	if len(outline) > 0 {
		entries = outlineToNavEntries(outline)
	}
	if len(entries) == 0 && len(pages) > 0 {
		entries = []navEntry{{
			Text: meta.Title,
			Href: pages[0].docHref,
		}}
	}

	dd := &docBuilder{indent: 2}
	dd.line(`<nav epub:type="toc" role="doc-toc" id="toc">`)
	dd.indent++
	dd.line("<h2>%s</h2>", escapeText(L.Contents))
	writeNavList(dd, entries)
	dd.indent--
	dd.line("</nav>")

	if len(pages) > 0 {
		dd.line(`<nav epub:type="page-list" role="doc-pagelist" id="page-list" hidden="hidden">`)
		dd.indent++
		dd.line("<h2>%s</h2>", escapeText(L.PageList))
		dd.line("<ol>")
		dd.indent++
		for _, rp := range pages {
			dd.line(`<li><a href="%s">%d</a></li>`, escapeAttr(rp.docHref), rp.number)
		}
		dd.indent--
		dd.line("</ol>")
		dd.indent--
		dd.line("</nav>")

		dd.line(`<nav epub:type="landmarks" id="landmarks" hidden="hidden">`)
		dd.indent++
		dd.line("<h2>%s</h2>", escapeText(L.Landmarks))
		dd.line("<ol>")
		dd.indent++
		dd.line(`<li><a href="%s" epub:type="bodymatter">%s</a></li>`,
			escapeAttr(pages[0].docHref), escapeText(meta.Title))
		dd.indent--
		dd.line("</ol>")
		dd.indent--
		dd.line("</nav>")
	}

	return wrapFXLNavDocument(dd, L.Contents, meta.Language())
}

func wrapFXLNavDocument(body *docBuilder, title, lang string) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	fmt.Fprintf(&b, `<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops" xml:lang="%s" lang="%s">`+"\n",
		escapeAttr(lang), escapeAttr(lang))
	b.WriteString("\t<head>\n")
	fmt.Fprintf(&b, "\t\t<title>%s</title>\n", escapeText(title))
	b.WriteString("\t</head>\n")
	b.WriteString("\t<body>\n")
	b.WriteString(body.b.String())
	b.WriteString("\t</body>\n")
	b.WriteString("</html>\n")
	return b.String()
}

func outlineToNavEntries(items []fxlOutlineItem) []navEntry {
	out := make([]navEntry, 0, len(items))
	for _, it := range items {
		href := fmt.Sprintf("text/page-%04d.xhtml", it.page)
		out = append(out, navEntry{
			Text:     it.title,
			Href:     href,
			Children: outlineToNavEntries(it.children),
		})
	}
	return out
}

func buildFXLOPF(m Metadata, items []manifestItem, spine []fxlSpineItem, totalPages, textPages int, L *localeStrings) string {
	var b strings.Builder

	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	fmt.Fprintf(&b, `<package xmlns="http://www.idpf.org/2007/opf" dir="ltr" unique-identifier="uid" version="3.0" xml:lang="%s">`+"\n", escapeAttr(m.Language()))
	b.WriteString("\t" + `<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">` + "\n")

	fmt.Fprintf(&b, "\t\t"+`<dc:identifier id="uid">urn:uuid:%s</dc:identifier>`+"\n", escapeText(m.Identifier))
	if isbn := NormalizeISBN(m.ISBN); isbn != "" {
		fmt.Fprintf(&b, "\t\t"+`<dc:identifier>urn:isbn:%s</dc:identifier>`+"\n", escapeText(isbn))
	}

	fmt.Fprintf(&b, "\t\t"+`<dc:title id="title">%s</dc:title>`+"\n", escapeText(m.Title))
	b.WriteString("\t\t" + `<meta refines="#title" property="title-type">main</meta>` + "\n")
	if st := strings.TrimSpace(m.Subtitle); st != "" {
		fmt.Fprintf(&b, "\t\t"+`<dc:title id="subtitle">%s</dc:title>`+"\n", escapeText(st))
		b.WriteString("\t\t" + `<meta refines="#subtitle" property="title-type">subtitle</meta>` + "\n")
	}

	for _, lang := range m.Languages {
		if lang = strings.TrimSpace(lang); lang != "" {
			fmt.Fprintf(&b, "\t\t"+`<dc:language>%s</dc:language>`+"\n", escapeText(lang))
		}
	}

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

	// Fixed-layout rendition metadata.
	b.WriteString("\t\t" + `<meta property="rendition:layout">pre-paginated</meta>` + "\n")
	b.WriteString("\t\t" + `<meta property="rendition:orientation">auto</meta>` + "\n")
	b.WriteString("\t\t" + `<meta property="rendition:spread">auto</meta>` + "\n")

	// Honest accessibility metadata for fixed-layout editions.
	b.WriteString("\t\t" + `<meta property="schema:accessMode">visual</meta>` + "\n")
	if textPages > 0 {
		b.WriteString("\t\t" + `<meta property="schema:accessMode">textual</meta>` + "\n")
	}
	b.WriteString("\t\t" + `<meta property="schema:accessModeSufficient">visual</meta>` + "\n")
	for _, f := range []string{"structuralNavigation", "tableOfContents", "readingOrder", "pageNavigation"} {
		fmt.Fprintf(&b, "\t\t"+`<meta property="schema:accessibilityFeature">%s</meta>`+"\n", f)
	}
	for _, h := range []string{"noFlashingHazard", "noSoundHazard", "noMotionSimulationHazard"} {
		fmt.Fprintf(&b, "\t\t"+`<meta property="schema:accessibilityHazard">%s</meta>`+"\n", h)
	}
	fmt.Fprintf(&b, "\t\t"+`<meta property="schema:accessibilitySummary">%s</meta>`+"\n", escapeText(L.FXLAccessibilitySummary))

	for _, it := range items {
		if strings.Contains(it.Properties, "cover-image") {
			fmt.Fprintf(&b, "\t\t"+`<meta name="cover" content="%s"/>`+"\n", escapeAttr(it.ID))
			break
		}
	}

	b.WriteString("\t</metadata>\n")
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
	b.WriteString("\t<spine>\n")
	for _, s := range spine {
		a := map[string]string{
			"idref":      s.IDRef,
			"properties": s.Properties,
		}
		fmt.Fprintf(&b, "\t\t<itemref%s/>\n", attrs(a))
	}
	b.WriteString("\t</spine>\n")
	b.WriteString("</package>\n")
	return b.String()
}

// ---------------------------------------------------------------- MuPDF helpers

var (
	rePageObj   = regexp.MustCompile(`^page\s+(\d+)\s*=\s*(\d+)\s+\d+\s+R`)
	reBoxNumber = regexp.MustCompile(`-?\d+(?:\.\d+)?`)
	reMediaBox  = regexp.MustCompile(`/MediaBox\s*\[([^\]]+)\]`)
	reCropBox   = regexp.MustCompile(`/CropBox\s*\[([^\]]+)\]`)
	reTrimBox   = regexp.MustCompile(`/TrimBox\s*\[([^\]]+)\]`)
	reRotate    = regexp.MustCompile(`/Rotate\s+(-?\d+)`)
	reObjPrefix = regexp.MustCompile(`^(\d+)\s+\d+\s+obj\b`)
	reOutlinePg = regexp.MustCompile(`#page=(\d+)`)
)

func parsePDFBox(dict string, re *regexp.Regexp) (pdfBox, bool) {
	m := re.FindStringSubmatch(dict)
	if len(m) < 2 {
		return pdfBox{}, false
	}
	nums := reBoxNumber.FindAllString(m[1], -1)
	if len(nums) < 4 {
		return pdfBox{}, false
	}
	var vals [4]float64
	for i := 0; i < 4; i++ {
		v, err := strconv.ParseFloat(nums[i], 64)
		if err != nil {
			return pdfBox{}, false
		}
		vals[i] = v
	}
	x0, x1 := vals[0], vals[2]
	y0, y1 := vals[1], vals[3]
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	b := pdfBox{x0: x0, y0: y0, x1: x1, y1: y1}
	return b, b.valid()
}

// readPDFPageBoxes returns one fxlPageBox per page (1-indexed via slice index+1)
// containing the top-left offset between MediaBox and TrimBox so stext
// coordinates align pixel-for-pixel with `mutool draw -b TrimBox`.
func readPDFPageBoxes(ctx context.Context, path, mutool string) ([]fxlPageBox, error) {
	cmd := exec.CommandContext(ctx, mutool, "show", path, "pages")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("mutool show pages: %w", err)
	}
	var objIDs []string
	objToPages := map[string][]int{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		m := rePageObj.FindStringSubmatch(strings.TrimSpace(sc.Text()))
		if len(m) < 3 {
			continue
		}
		pno, _ := strconv.Atoi(m[1])
		obj := m[2]
		if pno > 0 {
			if _, seen := objToPages[obj]; !seen {
				objIDs = append(objIDs, obj)
			}
			objToPages[obj] = append(objToPages[obj], pno)
		}
	}
	totalPages := 0
	for _, ps := range objToPages {
		for _, p := range ps {
			if p > totalPages {
				totalPages = p
			}
		}
	}
	if totalPages == 0 {
		return nil, nil
	}

	boxes := make([]fxlPageBox, totalPages)
	for start := 0; start < len(objIDs); start += fxlBoxShowBatch {
		end := start + fxlBoxShowBatch
		if end > len(objIDs) {
			end = len(objIDs)
		}
		args := append([]string{"show", "-g", path}, objIDs[start:end]...)
		bout, berr := exec.CommandContext(ctx, mutool, args...).Output()
		if berr != nil {
			continue
		}
		bsc := bufio.NewScanner(bytes.NewReader(bout))
		bsc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for bsc.Scan() {
			line := bsc.Text()
			om := reObjPrefix.FindStringSubmatch(line)
			if len(om) < 2 {
				continue
			}
			pnos := objToPages[om[1]]
			if len(pnos) == 0 {
				continue
			}
			media, hasMedia := parsePDFBox(line, reMediaBox)
			if !hasMedia {
				continue
			}
			crop, hasCrop := parsePDFBox(line, reCropBox)
			trim, hasTrim := parsePDFBox(line, reTrimBox)
			effective := media
			if hasTrim {
				effective = trim
			} else if hasCrop {
				effective = crop
			}
			rot := 0
			if rm := reRotate.FindStringSubmatch(line); len(rm) == 2 {
				rot, _ = strconv.Atoi(rm[1])
				rot = ((rot % 360) + 360) % 360
			}
			var dx, dy, effW, effH float64
			switch rot {
			case 90:
				dx = effective.y0 - media.y0
				dy = effective.x0 - media.x0
				effW = effective.y1 - effective.y0
				effH = effective.x1 - effective.x0
			case 180:
				dx = media.x1 - effective.x1
				dy = effective.y0 - media.y0
				effW = effective.x1 - effective.x0
				effH = effective.y1 - effective.y0
			case 270:
				dx = media.y1 - effective.y1
				dy = media.x1 - effective.x1
				effW = effective.y1 - effective.y0
				effH = effective.x1 - effective.x0
			default:
				dx = effective.x0 - media.x0
				dy = media.y1 - effective.y1
				effW = effective.x1 - effective.x0
				effH = effective.y1 - effective.y0
			}
			for _, pno := range pnos {
				if pno >= 1 && pno <= totalPages {
					boxes[pno-1] = fxlPageBox{dx: dx, dy: dy, width: effW, height: effH}
				}
			}
		}
	}
	return boxes, nil
}

// reIllegalXMLRef matches numeric references to XML 1.0 illegal C0 control
// characters (everything below 0x20 except tab, LF and CR).
var reIllegalXMLRef = regexp.MustCompile(`&#(?:[xX]0*(?:[0-8bBcCeEfF]|1[0-9a-fA-F])|0*(?:[0-8]|1[124-9]|2[0-9]|3[01]));`)

type fxlControlRefFilter struct {
	r    io.Reader
	out  []byte
	held []byte
	err  error
}

func (c *fxlControlRefFilter) Read(p []byte) (int, error) {
	const maxRefLen = 16
	for len(c.out) == 0 {
		if c.err != nil {
			return 0, c.err
		}
		buf := make([]byte, 64<<10)
		n, err := c.r.Read(buf)
		c.err = err
		chunk := append(c.held, buf[:n]...)
		c.held = nil
		if amp := bytes.LastIndexByte(chunk, '&'); err == nil && amp >= 0 && amp > len(chunk)-maxRefLen && bytes.IndexByte(chunk[amp:], ';') < 0 {
			c.held = append([]byte(nil), chunk[amp:]...)
			chunk = chunk[:amp]
		}
		c.out = reIllegalXMLRef.ReplaceAll(chunk, nil)
	}
	n := copy(p, c.out)
	c.out = c.out[n:]
	return n, nil
}

// readPDFTextLines runs `mutool convert -F stext` (consistent across MuPDF 1.23
// on Ubuntu 24.04 and newer MuPDF releases) and returns a map of 1-based page
// number -> fxlPageText with lines grouped by <block> and shifted into the
// page's TrimBox coordinate space.
func readPDFTextLines(ctx context.Context, path, mutool string, boxes []fxlPageBox) (map[int]fxlPageText, error) {
	tmpFile, err := os.CreateTemp("", "fxl-stext-*.xml")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()
	defer os.Remove(tmpPath)

	cmd := exec.CommandContext(ctx, mutool, "convert", "-F", "stext", "-o", tmpPath, path)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("mutool stext: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}

	f, err := os.Open(tmpPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	result := make(map[int]fxlPageText, len(boxes))
	dec := xml.NewDecoder(&fxlControlRefFilter{r: bufio.NewReaderSize(f, 1<<20)})
	dec.Strict = false
	pageSeq := 0
	var curPage *fxlPageText
	var curBlock []fxlTextLine
	var curLine *fxlTextLine
	var curLineFallbackText string
	var curFontSize float64
	var lineBuf strings.Builder
	var curBox fxlPageBox

	for {
		tok, derr := dec.Token()
		if derr == io.EOF {
			break
		}
		if derr != nil {
			return nil, fmt.Errorf("parse stext xml: %w", derr)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "page":
				pageSeq++
				var pw, ph float64
				for _, a := range el.Attr {
					switch a.Name.Local {
					case "width":
						pw, _ = strconv.ParseFloat(a.Value, 64)
					case "height":
						ph, _ = strconv.ParseFloat(a.Value, 64)
					}
				}
				if pageSeq <= len(boxes) {
					curBox = boxes[pageSeq-1]
				} else {
					curBox = fxlPageBox{}
				}
				effW, effH := curBox.width, curBox.height
				if effW <= 0 || effH <= 0 {
					effW, effH = pw, ph
				}
				curPage = &fxlPageText{number: pageSeq, width: effW, height: effH}
			case "block":
				curBlock = nil
			case "line":
				if curPage == nil {
					continue
				}
				curLine = &fxlTextLine{}
				curLineFallbackText = ""
				lineBuf.Reset()
				for _, a := range el.Attr {
					switch a.Name.Local {
					case "bbox":
						parts := strings.Fields(a.Value)
						if len(parts) == 4 {
							curLine.x0, _ = strconv.ParseFloat(parts[0], 64)
							curLine.y0, _ = strconv.ParseFloat(parts[1], 64)
							curLine.x1, _ = strconv.ParseFloat(parts[2], 64)
							curLine.y1, _ = strconv.ParseFloat(parts[3], 64)
						}
					case "text":
						curLineFallbackText = a.Value
					}
				}
			case "font":
				curFontSize = 0
				for _, a := range el.Attr {
					if a.Name.Local == "size" {
						curFontSize, _ = strconv.ParseFloat(a.Value, 64)
					}
				}
				if curLine != nil && curFontSize > curLine.size {
					curLine.size = curFontSize
				}
			case "char":
				if curLine == nil {
					continue
				}
				var ch string
				var cy float64
				for _, a := range el.Attr {
					switch a.Name.Local {
					case "c":
						ch = a.Value
					case "y":
						cy, _ = strconv.ParseFloat(a.Value, 64)
					}
				}
				lineBuf.WriteString(ch)
				if curLine.baseline == 0 && cy > 0 {
					curLine.baseline = cy
				}
			}
		case xml.EndElement:
			switch el.Name.Local {
			case "line":
				if curPage != nil && curLine != nil {
					txt := strings.TrimSpace(lineBuf.String())
					if txt == "" {
						txt = strings.TrimSpace(curLineFallbackText)
					}
					if txt != "" {
						curLine.text = txt
						curLine.x0 -= curBox.dx
						curLine.x1 -= curBox.dx
						curLine.y0 -= curBox.dy
						curLine.y1 -= curBox.dy
						if curLine.baseline > 0 {
							curLine.baseline -= curBox.dy
						}
						// Drop text entirely outside the TrimBox (e.g., printer slug/crop marks).
						if curLine.x1 > 0 && curLine.x0 < curPage.width && curLine.y1 > 0 && curLine.y0 < curPage.height {
							curBlock = append(curBlock, *curLine)
							curPage.words += len(strings.Fields(txt))
						}
					}
				}
				curLine = nil
			case "block":
				if curPage != nil && len(curBlock) > 0 {
					curPage.blocks = append(curPage.blocks, curBlock)
				}
				curBlock = nil
			case "page":
				if curPage != nil {
					result[curPage.number] = *curPage
				}
				curPage = nil
			}
		}
	}

	return result, nil
}

// renderFXLPages renders PDF pages in small batches via MuPDF into RGB JPEGs.
func renderFXLPages(ctx context.Context, pdfPath, mutool, workDir string, totalPages, dpi int, pageTexts map[int]fxlPageText) ([]fxlRenderedPage, error) {
	renderDir := filepath.Join(workDir, "fxl-pages")
	if err := os.MkdirAll(renderDir, 0o755); err != nil {
		return nil, err
	}
	defer os.RemoveAll(renderDir)

	pages := make([]fxlRenderedPage, 0, totalPages)
	for start := 1; start <= totalPages; start += fxlRenderBatch {
		end := start + fxlRenderBatch - 1
		if end > totalPages {
			end = totalPages
		}
		pageRange := fmt.Sprintf("%d-%d", start, end)
		pattern := filepath.Join(renderDir, "p-%d.png")
		cmd := exec.CommandContext(ctx, mutool, "draw", "-q",
			"-b", "TrimBox",
			"-r", strconv.Itoa(dpi),
			"-w", strconv.Itoa(maxFXLEdgePx),
			"-h", strconv.Itoa(maxFXLEdgePx),
			"-c", "rgb",
			"-o", pattern,
			pdfPath,
			pageRange,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("mutool draw pages %s: %w (%s)", pageRange, err, strings.TrimSpace(string(out)))
		}

		for pno := start; pno <= end; pno++ {
			pngPath := filepath.Join(renderDir, fmt.Sprintf("p-%d.png", pno))
			f, err := os.Open(pngPath)
			if err != nil {
				return nil, fmt.Errorf("open rendered page %d: %w", pno, err)
			}
			img, derr := png.Decode(f)
			f.Close()
			_ = os.Remove(pngPath)
			if derr != nil {
				return nil, fmt.Errorf("decode rendered page %d: %w", pno, derr)
			}

			var jbuf bytes.Buffer
			if err := jpeg.Encode(&jbuf, img, &jpeg.Options{Quality: fxlJPEGQuality}); err != nil {
				return nil, fmt.Errorf("encode page %d jpeg: %w", pno, err)
			}
			bounds := img.Bounds()
			pt := pageTexts[pno]
			pages = append(pages, fxlRenderedPage{
				number:   pno,
				width:    bounds.Dx(),
				height:   bounds.Dy(),
				jpegData: jbuf.Bytes(),
				imgHref:  fmt.Sprintf("images/page-%04d.jpg", pno),
				docHref:  fmt.Sprintf("text/page-%04d.xhtml", pno),
				docID:    fmt.Sprintf("page-%04d", pno),
				imgID:    fmt.Sprintf("img-page-%04d", pno),
				blocks:   pt.blocks,
				pdfW:     pt.width,
				pdfH:     pt.height,
			})
		}
	}
	return pages, nil
}

// readPDFOutline parses `mutool show <pdf> outline` into a nested TOC tree.
func readPDFOutline(ctx context.Context, path, mutool string, totalPages int) []fxlOutlineItem {
	out, err := exec.CommandContext(ctx, mutool, "show", path, "outline").Output()
	if err != nil || len(bytes.TrimSpace(out)) == 0 {
		return nil
	}
	type levelNode struct {
		depth int
		item  fxlOutlineItem
	}
	var flat []levelNode
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		raw := sc.Text()
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		// Depth is the count of leading '|' or '\t' indent markers MuPDF prints.
		depth := 0
		for i := 0; i < len(raw); i++ {
			if raw[i] == '|' || raw[i] == '\t' {
				depth++
			} else if raw[i] != ' ' && raw[i] != '+' && raw[i] != '-' {
				break
			}
		}
		pm := reOutlinePg.FindStringSubmatch(raw)
		if len(pm) < 2 {
			continue
		}
		pno, err := strconv.Atoi(pm[1])
		if err != nil || pno < 1 || pno > totalPages {
			continue
		}
		// Title sits inside double quotes in `mutool show outline` output.
		qStart := strings.IndexByte(raw, '"')
		qEnd := strings.LastIndexByte(raw, '"')
		if qStart < 0 || qEnd <= qStart {
			continue
		}
		title := strings.TrimSpace(raw[qStart+1 : qEnd])
		if unq, uerr := strconv.Unquote(raw[qStart : qEnd+1]); uerr == nil {
			title = strings.TrimSpace(unq)
		}
		if title == "" {
			continue
		}
		flat = append(flat, levelNode{depth: depth, item: fxlOutlineItem{title: title, page: pno}})
	}
	if len(flat) == 0 {
		return nil
	}
	var build func(start, end, minDepth int) []fxlOutlineItem
	build = func(start, end, minDepth int) []fxlOutlineItem {
		var res []fxlOutlineItem
		i := start
		for i < end {
			node := flat[i].item
			d := flat[i].depth
			j := i + 1
			for j < end && flat[j].depth > d {
				j++
			}
			if j > i+1 {
				node.children = build(i+1, j, d+1)
			}
			res = append(res, node)
			i = j
		}
		return res
	}
	return build(0, len(flat), 0)
}
