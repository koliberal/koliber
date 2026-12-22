package ebook

import (
	"context"
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/koliberal/koliber/ebook/mobiread"
	"github.com/koliberal/koliber/ebook/pdfread"
)

// The ISBN excerpt.
//
// An ISBN agency assigns a number on the strength of the book's title page,
// its rights page and a sample of its text, sent as one PDF. This file makes
// that PDF.
//
// The two pages are built from the book's details by the same functions that
// build them for the EPUB, so the agency is shown what the edition will
// carry, and are laid out here as printed pages. The text is taken from
// whatever the book is: a print PDF is already pages, so its own pages are
// cut from where the text begins; an EPUB, or a Word manuscript once it has
// been made into one, is laid out on pages by MuPDF, the program that reads
// print PDFs elsewhere in this package.

// ExcerptTextPages is how many pages of text the excerpt carries.
const ExcerptTextPages = 10

// FormatEPUB names an EPUB. An excerpt is made from one as from a finished
// book; a build reads one as a manuscript (see epub.go).
const FormatEPUB = "epub"

// ExcerptFormat names the format of a book an excerpt can be made from, or
// returns "" for a file it cannot.
func ExcerptFormat(path string) string {
	if strings.EqualFold(filepath.Ext(path), ".epub") {
		return FormatEPUB
	}
	return SourceFormat(path)
}

// Reasons an excerpt could not be made from the publisher's file. As with
// every finding, the frontend words them.
const (
	CodeExcerptUnreadable = "excerpt_unreadable"
	CodeExcerptProtected  = "excerpt_protected"
	CodeExcerptNoText     = "excerpt_no_text"
)

// ExcerptError is a failure that lies with the file, not the host.
type ExcerptError struct {
	Code string
	Err  error
}

func (e *ExcerptError) Error() string {
	if e.Err != nil {
		return e.Code + ": " + e.Err.Error()
	}
	return e.Code
}

func (e *ExcerptError) Unwrap() error { return e.Err }

// ExcerptRequest is everything an excerpt needs.
type ExcerptRequest struct {
	// SourcePath is the book: an EPUB, a Word manuscript or a print PDF,
	// told apart by extension.
	SourcePath string
	// Meta is the book's details, which make the title and rights pages.
	Meta Metadata
	// OutputPath is where the PDF is written.
	OutputPath string
	// WorkDir is scratch space. The caller owns and cleans it.
	WorkDir string
	// Typography applies the Albanian typographic pass, as a build does.
	Typography bool

	PandocPath string
	MutoolPath string
}

// pageSize is a page in points.
type pageSize struct{ W, H float64 }

// a5 is the page an EPUB or a Word manuscript is laid out on: the commonest
// trim for a book printed in Albania.
var a5 = pageSize{W: 419.53, H: 595.28}

// margins are in proportion to the page, so the generated pages sit on a
// print PDF's own trim the way they sit on A5.
func (p pageSize) margins() (top, side, bottom float64) {
	return p.H * 0.09, p.W * 0.115, p.H * 0.1
}

// textBody is the font size of the generated pages and of an EPUB laid out
// on pages, in points.
const textBody = 11.0

// BuildExcerpt writes the excerpt.
func BuildExcerpt(ctx context.Context, req ExcerptRequest) error {
	if req.WorkDir == "" {
		return fmt.Errorf("excerpt: no work directory")
	}
	if err := os.MkdirAll(req.WorkDir, 0o755); err != nil {
		return err
	}
	mutool := mutoolCommand(req.MutoolPath)
	if _, err := exec.LookPath(mutool); err != nil {
		return fmt.Errorf("excerpt: mutool is not on this host: %w", err)
	}

	// The text first: it decides the size of the pages.
	var (
		textPDF   string
		textPages []int
		size      = a5
	)
	// The agency is sent this edition's title page and rights page, made
	// from the details, so the file's own are always left out of the text.
	switch ExcerptFormat(req.SourcePath) {
	case FormatPDF:
		book, err := readPDF(ctx, req.SourcePath, req.Meta, req.MutoolPath, ReadOptions{}, true)
		if err != nil {
			return &ExcerptError{Code: CodeExcerptUnreadable, Err: err}
		}
		textPages = printTextPages(book.Report, ExcerptTextPages)
		if len(textPages) == 0 {
			return &ExcerptError{Code: CodeExcerptNoText}
		}
		if book.Report.PageWidth > 0 && book.Report.PageHeight > 0 {
			size = pageSize{W: book.Report.PageWidth, H: book.Report.PageHeight}
		}
		textPDF = req.SourcePath

	case FormatDOCX:
		opts := ConvertOptions{PandocPath: req.PandocPath, WorkDir: filepath.Join(req.WorkDir, "convert")}
		if _, err := exec.LookPath(opts.pandoc()); err != nil {
			return fmt.Errorf("excerpt: pandoc is not on this host: %w", err)
		}
		// The EPUB made here never leaves the work directory, so a book
		// that has no identity yet is given a placeholder.
		bookMeta := req.Meta
		if strings.TrimSpace(bookMeta.Identifier) == "" {
			bookMeta.Identifier = "isbn-excerpt"
		}
		doc, err := ConvertDOCX(ctx, req.SourcePath, bookMeta, opts)
		if err != nil {
			return &ExcerptError{Code: CodeExcerptUnreadable, Err: err}
		}
		if textPDF, err = excerptText(ctx, mutool, doc, req, size); err != nil {
			return err
		}

	case FormatMOBI:
		bookMeta := req.Meta
		if strings.TrimSpace(bookMeta.Identifier) == "" {
			bookMeta.Identifier = "isbn-excerpt"
		}
		t, err := readMOBI(req.SourcePath, bookMeta, ReadOptions{})
		if err != nil {
			code := CodeExcerptUnreadable
			if errors.Is(err, mobiread.ErrEncrypted) {
				code = CodeExcerptProtected
			}
			return &ExcerptError{Code: code, Err: err}
		}
		if textPDF, err = excerptText(ctx, mutool, convertMOBIBook(t, bookMeta), req, size); err != nil {
			return err
		}

	case FormatEPUB:
		var err error
		if textPDF, err = layOutEPUBText(ctx, mutool, req.SourcePath, req.WorkDir, size); err != nil {
			return err
		}

	default:
		return fmt.Errorf("excerpt: %s is not an EPUB, a Word file, a PDF or a Kindle book", filepath.Base(req.SourcePath))
	}

	meta := req.Meta
	if req.Typography {
		typesetMetadata(&meta)
	}
	front, err := layOutFrontPages(ctx, mutool, meta, req.WorkDir, size)
	if err != nil {
		return err
	}

	args := []string{"merge", "-o", req.OutputPath, "-O", "compress,garbage"}
	args = append(args, front...)
	args = append(args, textPDF)
	if len(textPages) > 0 {
		args = append(args, pageList(textPages))
	}
	if err := os.MkdirAll(filepath.Dir(req.OutputPath), 0o755); err != nil {
		return err
	}
	return runMutool(ctx, mutool, args...)
}

// printTextPages chooses the pages of a print PDF the excerpt carries: from
// the page the text begins on, leaving out the print edition's own pages and
// the blank ones, until there are n.
func printTextPages(rep pdfread.Report, n int) []int {
	if rep.TextStart == 0 {
		return nil
	}
	skip := map[int]bool{}
	for _, e := range rep.Excluded {
		skip[e.Page] = true
	}
	for _, p := range rep.BlankPages {
		skip[p] = true
	}
	var out []int
	for p := rep.TextStart; p <= rep.Pages && len(out) < n; p++ {
		if !skip[p] {
			out = append(out, p)
		}
	}
	return out
}

// pageList writes pages the way mutool takes them: "12,13,15".
func pageList(pages []int) string {
	parts := make([]string, len(pages))
	for i, p := range pages {
		parts[i] = strconv.Itoa(p)
	}
	return strings.Join(parts, ",")
}

// excerptText assembles a converted manuscript into an EPUB in the work
// directory and lays its text out as pages.
func excerptText(ctx context.Context, mutool string, doc *Document, req ExcerptRequest, size pageSize) (string, error) {
	files, err := Assemble(doc, AssembleOptions{Typography: req.Typography})
	if err != nil {
		return "", &ExcerptError{Code: CodeExcerptUnreadable, Err: err}
	}
	epubPath := filepath.Join(req.WorkDir, "book.epub")
	if err := writeEPUBFile(epubPath, files); err != nil {
		return "", err
	}
	return layOutEPUBText(ctx, mutool, epubPath, req.WorkDir, size)
}

// layOutEPUBText lays the text of an EPUB out on pages and returns a PDF of
// its first ExcerptTextPages. The EPUB is rewritten so that its reading order
// starts where the text does; MuPDF does the rest.
func layOutEPUBText(ctx context.Context, mutool, epubPath, workDir string, size pageSize) (string, error) {
	textEPUB := filepath.Join(workDir, "text.epub")
	if err := writeTextEPUB(epubPath, textEPUB); err != nil {
		return "", err
	}

	top, side, bottom := size.margins()
	css := filepath.Join(workDir, "text.css")
	page := fmt.Sprintf("@page { margin: %.1fpt %.1fpt %.1fpt %.1fpt; }\n", top, side, bottom, side)
	if err := os.WriteFile(css, []byte(page), 0o644); err != nil {
		return "", err
	}

	out := filepath.Join(workDir, "text.pdf")
	err := runMutool(ctx, mutool, "convert", "-F", "pdf",
		"-W", formatPoints(size.W), "-H", formatPoints(size.H), "-S", formatPoints(textBody),
		"-U", css, "-o", out, textEPUB, fmt.Sprintf("1-%d", ExcerptTextPages))
	if err != nil {
		return "", &ExcerptError{Code: CodeExcerptUnreadable, Err: err}
	}
	return out, nil
}

// layOutFrontPages writes the title page and the rights page, each as its
// own PDF so that neither can run into the other, and returns them in order.
func layOutFrontPages(ctx context.Context, mutool string, m Metadata, workDir string, size pageSize) ([]string, error) {
	dir := filepath.Join(workDir, "front")
	if err := os.MkdirAll(filepath.Join(dir, "fonts"), 0o755); err != nil {
		return nil, err
	}
	for name, data := range frontPageFonts {
		if err := os.WriteFile(filepath.Join(dir, "fonts", name), data, 0o644); err != nil {
			return nil, err
		}
	}

	L := newLocale(m.Language())
	lang := m.Language()
	if lang == "" {
		lang = "sq"
	}
	render := func(name, body string) (string, error) {
		src := filepath.Join(dir, name+".html")
		if err := os.WriteFile(src, []byte(frontPageDocument(lang, body, size)), 0o644); err != nil {
			return "", err
		}
		pdf := filepath.Join(dir, name+".pdf")
		err := runMutool(ctx, mutool, "convert", "-F", "pdf",
			"-W", formatPoints(size.W), "-H", formatPoints(size.H), "-o", pdf, src)
		return pdf, err
	}

	title, err := layOutTitlePage(ctx, mutool, buildTitlePage(m, L), size, render)
	if err != nil {
		return nil, err
	}
	rights, err := render("rights", rightsPageBody(buildImprint(m, L)))
	if err != nil {
		return nil, err
	}
	return []string{title, rights}, nil
}

// titleDrop is the space above the title, as a share of the text area: the
// title sits a fifth of the way down, under the authors.
const titleDrop = 0.16

// layOutTitlePage sets the title page with the publisher as far down as the
// page allows.
//
// How far that is depends on how MuPDF sets everything above it, so MuPDF is
// asked: the space above the publisher is halved down to the largest that
// still fits one page. Box heights would say it in CSS, but MuPDF 1.23, on
// the server, ignores them. A title too long for one page keeps its whole
// text over two.
func layOutTitlePage(ctx context.Context, mutool string, s *Section, size pageSize, render func(name, body string) (string, error)) (string, error) {
	top, _, bottom := size.margins()
	area := size.H - top - bottom
	attempt := func(footDrop float64) (string, int, error) {
		pdf, err := render("title", titlePageBody(s, area*titleDrop, footDrop))
		if err != nil {
			return "", 0, err
		}
		n, err := pageCount(ctx, mutool, pdf)
		return pdf, n, err
	}

	pdf, n, err := attempt(0)
	if err != nil || n > 1 {
		return pdf, err
	}
	lo, hi := 0.0, area
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if _, n, err = attempt(mid); err != nil {
			return "", err
		}
		if n == 1 {
			lo = mid
		} else {
			hi = mid
		}
	}
	pdf, _, err = attempt(lo)
	return pdf, err
}

// pageCount is the number of pages in a PDF.
func pageCount(ctx context.Context, mutool, pdf string) (int, error) {
	out, err := exec.CommandContext(ctx, mutool, "show", pdf, "trailer/Root/Pages/Count").Output()
	if err != nil {
		return 0, fmt.Errorf("mutool show %s: %w", filepath.Base(pdf), err)
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// frontPageFonts are the faces the generated pages are set in: the book's
// own typeface, written beside the pages for MuPDF to load.
var frontPageFonts = map[string][]byte{
	"regular.ttf":    fontRegular,
	"italic.ttf":     fontItalic,
	"semibold.ttf":   fontSemiBold,
	"semibold-i.ttf": fontSemiBoldItalic,
	"display.ttf":    fontDisplay,
}

// frontLeading is the line height of the generated pages.
const frontLeading = 1.35

func frontPageDocument(lang, body string, size pageSize) string {
	top, side, bottom := size.margins()
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n<html lang=\"" + html.EscapeString(lang) + "\"><head><meta charset=\"utf-8\"/><style>\n")
	b.WriteString(`@font-face { font-family: "Newsreader"; src: url("fonts/regular.ttf"); }
@font-face { font-family: "Newsreader"; font-style: italic; src: url("fonts/italic.ttf"); }
@font-face { font-family: "Newsreader"; font-weight: bold; src: url("fonts/semibold.ttf"); }
@font-face { font-family: "Newsreader"; font-weight: bold; font-style: italic; src: url("fonts/semibold-i.ttf"); }
@font-face { font-family: "Newsreader Display"; font-weight: bold; src: url("fonts/display.ttf"); }
`)
	fmt.Fprintf(&b, "@page { margin: %.1fpt %.1fpt %.1fpt %.1fpt; }\n", top, side, bottom, side)
	fmt.Fprintf(&b, "body { margin: 0; font-family: \"Newsreader\", serif; font-size: %.1fpt; line-height: %.2f; text-align: center; }\n", textBody, frontLeading)
	b.WriteString(`p { margin: 0; text-indent: 0; }
h1 { font-family: "Newsreader Display", "Newsreader", serif; font-weight: bold; font-size: 2.1em; line-height: 1.15; margin: 0; }
.author { font-size: 1.2em; }
.author + .author { margin-top: 0.3em; }
.subtitle { font-size: 1.15em; font-style: italic; margin-top: 0.75em; }
.work-form { font-size: 0.95em; margin-top: 1.5em; }
.contributor { font-size: 0.9em; margin-top: 0.75em; }
h1 + .contributor, .subtitle + .contributor, .work-form + .contributor { margin-top: 2.5em; }
`)
	b.WriteString(".publisher { font-size: 0.95em; }\n.place { font-size: 0.85em; margin-top: 0.3em; }\n")
	b.WriteString(`.rights { font-size: 0.85em; line-height: 1.5; }
.rights p { margin: 0.9em 0 0; }
.rights .work, .rights .credit, .rights .prior-edition + .prior-edition { margin-top: 0.2em; }
.rights .edition, .rights .isbn { margin-top: 2em; }
</style></head><body>
`)
	b.WriteString(body)
	b.WriteString("\n</body></html>\n")
	return b.String()
}

// titlePageBody composes the title page the way a printed one is composed:
// the authors at the head, the title under them with what belongs to it,
// and the publisher with the place and year at the foot. The space above the
// title and above the publisher is given in points: margins are what every
// version of MuPDF honours.
func titlePageBody(s *Section, titleDrop, footDrop float64) string {
	var head, middle, foot []*Paragraph
	for _, b := range s.Blocks {
		p, ok := b.(*Paragraph)
		if !ok {
			continue
		}
		switch {
		case p.Render == RenderTitleAuthor:
			head = append(head, p)
		case p.Class == "publisher", p.Class == "place":
			foot = append(foot, p)
		default:
			middle = append(middle, p)
		}
	}

	var b strings.Builder
	b.WriteString("<div>")
	writeFrontParagraphs(&b, head)
	b.WriteString("</div>\n")
	fmt.Fprintf(&b, "<div style=\"margin-top: %.1fpt\"><h1>", titleDrop)
	writeFrontInlines(&b, s.Title)
	b.WriteString("</h1>")
	writeFrontParagraphs(&b, middle)
	fmt.Fprintf(&b, "</div>\n<div style=\"margin-top: %.1fpt\">", footDrop)
	writeFrontParagraphs(&b, foot)
	b.WriteString("</div>")
	return b.String()
}

// rightsPageBody sets the rights page from the top of the page, which
// leaves its foot for the cataloguing record an agency adds there.
func rightsPageBody(s *Section) string {
	var paras []*Paragraph
	for _, b := range s.Blocks {
		if p, ok := b.(*Paragraph); ok {
			paras = append(paras, p)
		}
	}
	var b strings.Builder
	b.WriteString("<div class=\"rights\">")
	writeFrontParagraphs(&b, paras)
	b.WriteString("</div>")
	return b.String()
}

func writeFrontParagraphs(b *strings.Builder, paras []*Paragraph) {
	for _, p := range paras {
		class := p.Class
		switch p.Render {
		case RenderTitleSubtitle:
			class = "subtitle"
		case RenderTitleAuthor:
			class = "author"
		}
		b.WriteString("<p")
		if class != "" {
			b.WriteString(" class=\"" + html.EscapeString(class) + "\"")
		}
		b.WriteString(">")
		writeFrontInlines(b, p.Content)
		b.WriteString("</p>")
	}
}

// writeFrontInlines writes the little inline markup the generated pages
// use: italics for a title, spans for names.
func writeFrontInlines(b *strings.Builder, content []Inline) {
	for _, in := range content {
		switch v := in.(type) {
		case *Text:
			b.WriteString(html.EscapeString(v.Value))
		case *Styled:
			switch v.Tag {
			case "i", "em", "b", "strong", "sub", "sup":
				b.WriteString("<" + v.Tag + ">")
				writeFrontInlines(b, v.Content)
				b.WriteString("</" + v.Tag + ">")
			default:
				writeFrontInlines(b, v.Content)
			}
		case *Link:
			writeFrontInlines(b, v.Content)
		case *LineBreak:
			b.WriteString("<br/>")
		}
	}
}

func formatPoints(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) }

// runMutool runs MuPDF and turns its complaint into the error.
func runMutool(ctx context.Context, mutool string, args ...string) error {
	cmd := exec.CommandContext(ctx, mutool, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("mutool %s: %s", args[0], firstN(strings.TrimSpace(string(out)), 400))
		}
		return fmt.Errorf("mutool %s: %w", args[0], err)
	}
	return nil
}
