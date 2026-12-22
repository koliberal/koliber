package ebook

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/koliberal/koliber/ebook/pdfread"
)

// The build.
//
// One function, four stages, in the order the publisher meets them: check the
// manuscript, convert it, assemble the book, check what came out. Each stage
// either produces something the next one can use or stops with a reason.
//
// There is no queue, no job state machine and no gate flag in here. Those are
// the caller's business. This is the part that turns a manuscript, a Word file
// or a print PDF, into a book, and it is deliberately something you can call
// from a test or a command line without a database.

// BuildRequest is everything a build needs.
type BuildRequest struct {
	// SourcePath is the manuscript: a Word file, a print PDF, a Kindle book
	// or an EPUB, told apart by extension.
	SourcePath string
	// Cover is the image for the front of the book. Optional.
	Cover *Cover
	// Meta is the book's details.
	Meta Metadata
	// OutputPath is where the finished EPUB is written.
	OutputPath string
	// WorkDir is scratch space. The caller owns and cleans it.
	WorkDir string
	// Typography enables the Albanian typographic pass. On by default in the
	// service; exposed per build so a publisher can turn it off for a
	// manuscript that is already typeset.
	Typography bool
	// Reading is how a print PDF or a Kindle book is read.
	Reading ReadOptions

	// Pandoc, MuPDF and EPUBCheck command overrides. Empty means look on
	// PATH.
	PandocPath    string
	MutoolPath    string
	EPUBCheckPath string

	// Now is the build time. Injectable for tests.
	Now time.Time
}

// ReadOptions are the publisher's choices about how a print PDF or a Kindle
// book is read. A Word file says everything in its styles and has none.
type ReadOptions struct {
	// KeepPrintPages keeps the file's own title pages and copyright page in
	// the book, as they are set, in place of the pages made from the
	// details. Its cover and contents are never kept: the book makes its
	// own from the same cover and the same titles.
	KeepPrintPages bool
	// NoFileCover leaves out the cover picture the file carries. A book
	// whose details give no cover otherwise keeps the file's, and a layout
	// program asked for no cover hands over a picture of the first page
	// under that name.
	NoFileCover bool
	// Layout chooses between reflowable (default / LayoutReflowable) and
	// pre-paginated fixed-layout (LayoutFixed) for PDF sources.
	Layout string
	// FXLDPI sets the rasterization DPI for LayoutFixed PDFs (default 150,
	// clamped to 72..300 and bounded to 1800 px on the long edge).
	FXLDPI int
}

// BuildResult is what a build produced.
type BuildResult struct {
	// OK is true when the book was written and nothing blocking was found.
	OK bool `json:"ok"`
	// EPUBPath is the finished book, empty when the build stopped early.
	EPUBPath string `json:"epub_path,omitempty"`
	// SizeBytes is the size of the finished book.
	SizeBytes int64 `json:"size_bytes,omitempty"`

	// Manuscript is what the manuscript looked like going in.
	Manuscript *ManuscriptReport `json:"manuscript,omitempty"`
	// Mapping is what the converter made of it.
	Mapping *MappingReport `json:"mapping,omitempty"`
	// Output is what the finished book looks like.
	Output []Finding `json:"output,omitempty"`
	// Spec is what EPUBCheck said.
	Spec []SpecIssue `json:"spec,omitempty"`

	// Stage names where a build stopped, empty when it ran to the end.
	FailedStage string `json:"failed_stage,omitempty"`
	// Error is a technical message for the log, never shown to a publisher
	// as-is.
	Error string `json:"error,omitempty"`

	Timings BuildTimings `json:"timings"`
}

// BuildTimings records where the time went.
type BuildTimings struct {
	CheckMs    int64 `json:"check_ms"`
	ConvertMs  int64 `json:"convert_ms"`
	AssembleMs int64 `json:"assemble_ms"`
	ValidateMs int64 `json:"validate_ms"`
	TotalMs    int64 `json:"total_ms"`
}

// SpecIssue is one EPUBCheck message.
type SpecIssue struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	File     string `json:"file,omitempty"`
	// Where is the division the file holds, so a publisher reads "Chapter 4"
	// rather than "EPUB/text/chapter-4.xhtml".
	Where   string `json:"where,omitempty"`
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
	HelpURL string `json:"help_url,omitempty"`
}

// Build stages, used in BuildResult.FailedStage.
const (
	StageChecking   = "checking"
	StageConverting = "converting"
	StageAssembling = "assembling"
	StageValidating = "validating"
)

// Build runs the whole thing.
func Build(ctx context.Context, req BuildRequest) (*BuildResult, error) {
	start := time.Now()
	res := &BuildResult{}
	finish := func() *BuildResult {
		res.Timings.TotalMs = time.Since(start).Milliseconds()
		return res
	}

	if req.WorkDir == "" {
		return nil, fmt.Errorf("build: no work directory")
	}
	if err := os.MkdirAll(req.WorkDir, 0o755); err != nil {
		return nil, err
	}

	if buildFormat(req.SourcePath) == FormatPDF && NormalizeLayout(req.Reading.Layout) == LayoutFixed {
		out, err := buildPDFFixedLayout(ctx, req, res)
		if err != nil {
			return nil, err
		}
		res = out
		return finish(), nil
	}

	// Stage 1: the manuscript. A print PDF is read once, here, and the
	// conversion works from that reading.
	t0 := time.Now()
	var ms *ManuscriptReport
	var pdfBook *pdfread.Book
	var mobiBook *mobiText
	var err error
	switch buildFormat(req.SourcePath) {
	case FormatDOCX:
		ms, err = CheckManuscript(req.SourcePath)
	case FormatPDF:
		pdfBook, err = readPDF(ctx, req.SourcePath, req.Meta, req.MutoolPath, req.Reading, false)
		if err != nil {
			// mutool missing is a broken host; a file it cannot open is
			// the publisher's, and the check says so.
			if _, lerr := exec.LookPath(mutoolCommand(req.MutoolPath)); lerr != nil {
				break
			}
			ms, err = unreadablePDF(), nil
		} else {
			ms = pdfManuscriptReport(pdfBook)
		}
	case FormatMOBI:
		// A file that cannot be read is the publisher's, and the check
		// says why.
		var rerr error
		mobiBook, rerr = readMOBI(req.SourcePath, req.Meta, req.Reading)
		if rerr != nil {
			ms = mobiReadError(rerr)
		} else {
			ms = mobiManuscriptReport(mobiBook)
		}
	case FormatEPUB:
		// Read and understood as a Kindle book is: the same markup in a
		// different container.
		var rerr error
		mobiBook, rerr = readEPUB(req.SourcePath, req.Meta, req.Reading)
		if rerr != nil {
			ms = epubReadError(rerr)
		} else {
			ms = epubManuscriptReport(mobiBook)
		}
	default:
		err = fmt.Errorf("build: %s is not a Word file, a PDF, a Kindle book or an EPUB", filepath.Base(req.SourcePath))
	}
	res.Timings.CheckMs = time.Since(t0).Milliseconds()
	if err != nil {
		res.FailedStage = StageChecking
		res.Error = err.Error()
		return finish(), nil
	}
	res.Manuscript = ms
	if !ms.Buildable {
		// Not an error: the tool worked, and the answer is that this
		// manuscript cannot become a good book yet. The findings say why.
		res.FailedStage = StageChecking
		return finish(), nil
	}

	// Stage 2: the conversion.
	t0 = time.Now()
	var doc *Document
	cover := req.Cover
	switch {
	case pdfBook != nil:
		doc = convertPDFBook(pdfBook, req.Meta)
	case mobiBook != nil:
		doc = convertMOBIBook(mobiBook, req.Meta)
		// A book whose details give no cover keeps the one its file
		// carries; the check says so.
		if cover == nil {
			cover = mobiCover(mobiBook)
		}
	default:
		doc, err = ConvertDOCX(ctx, req.SourcePath, req.Meta, ConvertOptions{
			PandocPath: req.PandocPath,
			WorkDir:    req.WorkDir,
		})
	}
	res.Timings.ConvertMs = time.Since(t0).Milliseconds()
	if err != nil {
		res.FailedStage = StageConverting
		res.Error = err.Error()
		return finish(), nil
	}
	report := doc.Report
	res.Mapping = &report

	// Stage 3: the assembly.
	t0 = time.Now()
	files, err := Assemble(doc, AssembleOptions{
		Cover:      cover,
		Now:        req.Now,
		Typography: req.Typography,
	})
	if err != nil {
		res.Timings.AssembleMs = time.Since(t0).Milliseconds()
		res.FailedStage = StageAssembling
		res.Error = err.Error()
		return finish(), nil
	}
	if err := writeEPUBFile(req.OutputPath, files); err != nil {
		res.Timings.AssembleMs = time.Since(t0).Milliseconds()
		res.FailedStage = StageAssembling
		res.Error = err.Error()
		return finish(), nil
	}
	res.Timings.AssembleMs = time.Since(t0).Milliseconds()
	res.EPUBPath = req.OutputPath
	if st, err := os.Stat(req.OutputPath); err == nil {
		res.SizeBytes = st.Size()
	}

	// The book's own checks, which need the tree rather than the zip.
	res.Output = CheckOutput(doc)

	// Stage 4: the specification.
	t0 = time.Now()
	spec, err := runEPUBCheckTool(ctx, req.EPUBCheckPath, req.OutputPath, req.WorkDir)
	res.Timings.ValidateMs = time.Since(t0).Milliseconds()
	if err != nil {
		// A validator that cannot run is a broken production host, not a
		// publisher's problem, and it must never pass silently.
		res.FailedStage = StageValidating
		res.Error = err.Error()
		return finish(), nil
	}
	nameDivisions(spec, doc)
	res.Spec = spec

	res.OK = !hasBlocking(res.Output) && !hasSpecErrors(spec)
	return finish(), nil
}

func hasBlocking(findings []Finding) bool {
	for _, f := range findings {
		if f.Severity == SeverityBlocking {
			return true
		}
	}
	return false
}

func hasSpecErrors(issues []SpecIssue) bool {
	for _, i := range issues {
		switch strings.ToUpper(i.Severity) {
		case "ERROR", "FATAL":
			return true
		}
	}
	return false
}

// runEPUBCheckTool validates the finished book.
//
// EPUBCheck is invoked with its JSON report rather than by scraping console
// text, so every issue carries a real code, file and line. The exit status is
// deliberately ignored: a non-zero exit only means findings exist, and the
// report is the truth. What is not ignored is a missing report, which means
// the validator did not run and the build cannot be trusted.
func runEPUBCheckTool(ctx context.Context, bin, epubPath, workDir string) ([]SpecIssue, error) {
	if strings.TrimSpace(bin) == "" {
		bin = strings.TrimSpace(os.Getenv("EPUBCHECK_CMD"))
	}
	if bin == "" {
		if p, err := exec.LookPath("epubcheck"); err == nil {
			bin = p
		}
	}
	if bin == "" {
		return nil, fmt.Errorf("epubcheck is not installed or configured")
	}
	// A configured command that is not there produces no report and no
	// stderr, which reads as "the validator ran and found nothing". Say what
	// is actually wrong.
	if _, err := exec.LookPath(strings.Fields(bin)[0]); err != nil {
		return nil, fmt.Errorf("epubcheck was configured as %q but is not on this host", bin)
	}

	reportPath := filepath.Join(workDir, "epubcheck.json")
	cmd := exec.CommandContext(ctx, bin, epubPath, "--json", reportPath, "--quiet")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	_ = cmd.Run()

	data, err := os.ReadFile(reportPath)
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("epubcheck produced no report: %s", firstN(msg, 400))
	}

	var report struct {
		Messages []struct {
			ID        string `json:"ID"`
			Severity  string `json:"severity"`
			Message   string `json:"message"`
			Locations []struct {
				Path   string `json:"path"`
				Line   int    `json:"line"`
				Column int    `json:"column"`
			} `json:"locations"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, fmt.Errorf("epubcheck report could not be read: %w", err)
	}

	var out []SpecIssue
	for _, m := range report.Messages {
		sev := strings.ToUpper(strings.TrimSpace(m.Severity))
		switch sev {
		case "ERROR", "FATAL", "WARNING":
		default:
			// USAGE and INFO are not the publisher's business.
			continue
		}
		issue := SpecIssue{
			Code:     m.ID,
			Severity: sev,
			Message:  m.Message,
		}
		if m.ID != "" {
			issue.HelpURL = "https://www.w3.org/publishing/epubcheck/docs/messages/#" + m.ID
		}
		if len(m.Locations) > 0 {
			issue.File = m.Locations[0].Path
			issue.Line = m.Locations[0].Line
			issue.Column = m.Locations[0].Column
		}
		out = append(out, issue)
	}
	return out, nil
}

// nameDivisions turns each spec issue's filename into the division it holds.
//
// EPUBCheck reports "EPUB/text/chapter-4.xhtml", which means nothing to a
// publisher. The assembler knows that file is "Kreu i katërt".
func nameDivisions(issues []SpecIssue, d *Document) {
	if d == nil {
		return
	}
	byFile := map[string]string{}
	for _, s := range d.AllSections() {
		if s.Filename == "" {
			continue
		}
		byFile[s.Filename] = sectionLabel(s)
	}
	for i := range issues {
		if issues[i].File == "" {
			continue
		}
		base := issues[i].File
		if idx := strings.LastIndex(base, "/"); idx >= 0 {
			base = base[idx+1:]
		}
		if name, ok := byFile[base]; ok {
			issues[i].Where = name
		}
	}
}

// ToolStatus reports whether a required tool is present and what version it is.
type ToolStatus struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	Message   string `json:"message,omitempty"`
}

// CheckTools reports on the toolchain, so a broken host is visible before a
// publisher runs into it.
func CheckTools(ctx context.Context, pandocPath, mutoolPath, epubcheckPath string) []ToolStatus {
	return []ToolStatus{
		toolStatus(ctx, "pandoc", pandocPath, "PANDOC_CMD", "pandoc", "--version"),
		toolStatus(ctx, "mutool", mutoolPath, "MUTOOL_CMD", "mutool", "-v"),
		toolStatus(ctx, "epubcheck", epubcheckPath, "EPUBCHECK_CMD", "epubcheck", "--version"),
	}
}

// mutoolCommand is the MuPDF binary a build will run.
func mutoolCommand(configured string) string {
	return pdfread.Options{MutoolPath: configured}.Mutool()
}

func toolStatus(ctx context.Context, name, configured, envVar, fallback string, args ...string) ToolStatus {
	bin := strings.TrimSpace(configured)
	if bin == "" {
		bin = strings.TrimSpace(os.Getenv(envVar))
	}
	if bin == "" {
		bin = fallback
	}
	path, err := exec.LookPath(bin)
	if err != nil {
		return ToolStatus{Name: name, Available: false, Message: bin + " was not found"}
	}

	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, args...).CombinedOutput()
	if err != nil {
		return ToolStatus{Name: name, Available: false, Message: firstN(strings.TrimSpace(string(out)), 200)}
	}
	return ToolStatus{Name: name, Available: true, Version: firstLine(string(out))}
}

func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}
