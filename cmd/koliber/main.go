// Command koliber turns a manuscript, a Word file, a print PDF, a Kindle
// book or a layout program's EPUB, into a Kolibër edition.
//
// It is the same code Kolibër's Studio service runs, with no database, no
// queue and no HTTP in the way. Use it to check a manuscript, to build a book, or to
// find out why a build did what it did.
//
//	koliber check libri.docx
//	koliber check libri.pdf --title "Titulli" --author "Autori"
//	koliber check libri.azw3 --title "Titulli"
//	koliber build libri.epub --title "Titulli" --author "Autori" -o botimi.epub
//	koliber build libri.docx --cover kopertina.jpg --title "Titulli" --author "Autori" -o libri.epub
//	koliber excerpt libri.epub --title "Titulli" --author "Autori" --work-form roman -o isbn.pdf
//	koliber styles
//	koliber tools
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/koliberal/koliber/ebook"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "check":
		err = cmdCheck(os.Args[2:])
	case "build":
		err = cmdBuild(os.Args[2:])
	case "excerpt":
		err = cmdExcerpt(os.Args[2:])
	case "styles":
		err = cmdStyles(os.Args[2:])
	case "tools":
		err = cmdTools(os.Args[2:])
	case "template":
		err = cmdTemplate(os.Args[2:])
	case "-h", "--help", "help":
		usage()
		return
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `koliber turns a manuscript into a Kolibër edition: a Word file, a print
PDF, a Kindle book (.mobi, .azw3, .prc) or a reflowable EPUB exported from
a layout program.

  koliber check  <manuscript>         report what the manuscript needs
  koliber build  <manuscript>         build the book
  koliber excerpt <file.epub|manuscript>
                                       write the PDF an ISBN agency asks for
  koliber styles                      print the Word style contract
  koliber template <out.dotx>         write the Word template
  koliber tools                       report on the toolchain

Build flags:
  -o, --out <path>       output EPUB (default: alongside the manuscript)
      --cover <path>     cover image
      --identifier <uuid>  the book's UUID, to build an edition again under
                         its own identity (default: a new one)
      --title <text>     book title (default: the manuscript's filename)
      --subtitle <text>
      --work-form <text> kind of work: roman, poezi
      --author <name>    repeatable
      --translator <name>
      --editor <name>
      --illustrator <name>
      --cover-artist <name>
      --publisher <name>
      --place <city>     place of publication
      --language <tag>   BCP-47, repeatable, the book's own first; default sq
      --isbn <isbn>
      --date <YYYY-MM-DD>
      --description <text>
      --rights <text>
      --copyright-holder <name>
      --copyright-year <year>
      --subject <text>   repeatable
      --dedication <text>
      --first-publisher <name>  publisher of an earlier edition
      --first-year <year>       year of that edition
      --no-typography    leave the author's punctuation exactly as typed
      --keep-print-pages keep a PDF's, a Kindle book's or an EPUB's own title
                         pages and copyright page instead of making them from
                         the details
      --no-file-cover    leave out the cover picture the file itself carries
      --layout <mode>    PDF layout: reflowable (default) or fixed (EPUB-FXL)
      --dpi <n>          rasterization DPI for fixed-layout PDFs (default 150)
      --json             print the full report as JSON
`)
}

// reorderArgs moves the positional arguments after the flags.
//
// Go's flag package stops parsing at the first non-flag argument, so
// "koliber build libri.docx --title X" would silently ignore every flag and
// build a book with none of the details the caller supplied. Putting the file
// first is the natural way to type the command, so the command adapts rather
// than the person.
func reorderArgs(args []string, isBool func(string) bool) []string {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			flags = append(flags, a)
			// A flag written as "--name value" consumes the next argument,
			// unless it is a boolean or already carries "=value".
			name := strings.TrimLeft(a, "-")
			if !strings.Contains(a, "=") && !isBool(name) && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		positional = append(positional, a)
	}
	return append(flags, positional...)
}

// boolFlags are the flags that take no value.
func boolFlags(names ...string) func(string) bool {
	set := map[string]bool{}
	for _, n := range names {
		set[n] = true
	}
	return func(name string) bool { return set[name] }
}

// nameList collects a repeatable flag.
type nameList []string

func (n *nameList) String() string     { return strings.Join(*n, ", ") }
func (n *nameList) Set(v string) error { *n = append(*n, v); return nil }

// orDefault is the list given, or the one value when none was.
func (n nameList) orDefault(v string) []string {
	if len(n) == 0 {
		return []string{v}
	}
	return n
}

func cmdCheck(args []string) error {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "print the report as JSON")
	// A print PDF's title page is recognised by what it says, so the check
	// takes the same details a build does.
	title := fs.String("title", "", "book title, to recognise a PDF's title page")
	var authors nameList
	fs.Var(&authors, "author", "author, repeatable")
	publisher := fs.String("publisher", "", "publisher")
	var languages nameList
	fs.Var(&languages, "language", "BCP-47 language tag, repeatable, the book's own first; default sq")
	keep := fs.Bool("keep-print-pages", false, "keep the file's own title pages and copyright page")
	layout := fs.String("layout", ebook.LayoutReflowable, "PDF layout: reflowable or fixed")
	if err := fs.Parse(reorderArgs(args, boolFlags("json", "keep-print-pages"))); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: koliber check <file.docx|file.pdf|file.mobi|file.azw3|file.epub>")
	}
	normLayout := ebook.NormalizeLayout(*layout)
	if normLayout == "" {
		return fmt.Errorf("--layout must be reflowable or fixed, got %q", *layout)
	}

	meta := ebook.Metadata{Title: *title, Publisher: *publisher, Languages: languages.orDefault("sq")}
	for _, a := range authors {
		meta.Contributors = append(meta.Contributors, ebook.Contributor{Name: a, Role: ebook.RoleAuthor})
	}
	report, err := ebook.CheckSource(context.Background(), fs.Arg(0), meta, "", ebook.ReadOptions{KeepPrintPages: *keep, Layout: normLayout})
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(report)
	}

	fmt.Printf("%s\n\n", filepath.Base(fs.Arg(0)))
	fmt.Printf("  %d paragraphs, %d words, %d headings\n",
		report.Stats.Paragraphs, report.Stats.Words, report.Stats.Headings)
	fmt.Printf("  %d images, %d tables, %d notes, %d list paragraphs\n\n",
		report.Stats.Images, report.Stats.Tables, report.Stats.Notes, report.Stats.Lists)

	printFindings(report.Findings)

	if len(report.Styles) > 0 {
		fmt.Println("\nStyles used:")
		for _, s := range report.Styles {
			mark := " "
			if !s.Known {
				mark = "?"
			}
			fmt.Printf("  %s %-40s %d\n", mark, truncate(s.Name, 40), s.Count)
		}
	}
	if len(report.TypeStyles) > 0 {
		fmt.Println("\nType read as:")
		for _, s := range report.TypeStyles {
			weight := ""
			if s.Bold {
				weight = " bold"
			}
			role := s.Role
			if role == "" {
				role = "-"
			}
			fmt.Printf("  %-28s %-10s %d characters\n", fmt.Sprintf("%s %.1f pt%s", s.Font, s.Size, weight), role, s.Chars)
		}
	}

	fmt.Println()
	if report.Buildable {
		fmt.Println("This manuscript can be built.")
		return nil
	}
	fmt.Println("This manuscript cannot be built yet.")
	os.Exit(1)
	return nil
}

// bookFlags are the book's details, which build and excerpt both take.
type bookFlags struct {
	identifier                                                      *string
	title, subtitle, workForm, publisher, place                     *string
	isbn, date, description, rights, copyrightHolder, copyrightYear *string
	dedication                                                      *string

	languages, authors, translators, editors, illustrators, coverArtists, subjects, priorEditions nameList
}

func addBookFlags(fs *flag.FlagSet) *bookFlags {
	f := &bookFlags{
		identifier:      fs.String("identifier", "", "the book's UUID, to build an edition again under its own identity; default: a new one"),
		title:           fs.String("title", "", "book title"),
		subtitle:        fs.String("subtitle", "", "book subtitle"),
		workForm:        fs.String("work-form", "", "kind of work, as the title page names it: roman, poezi"),
		publisher:       fs.String("publisher", "", "publisher"),
		place:           fs.String("place", "", "place of publication"),
		isbn:            fs.String("isbn", "", "ISBN"),
		date:            fs.String("date", "", "publication date, YYYY-MM-DD"),
		description:     fs.String("description", "", "description"),
		rights:          fs.String("rights", "", "rights statement"),
		copyrightHolder: fs.String("copyright-holder", "", "who holds the copyright"),
		copyrightYear:   fs.String("copyright-year", "", "year of the copyright"),
		dedication:      fs.String("dedication", "", "dedication"),
	}
	fs.Var(&f.languages, "language", "BCP-47 language tag, repeatable, the book's own first; default sq")
	fs.Var(&f.authors, "author", "author, repeatable")
	fs.Var(&f.translators, "translator", "translator, repeatable")
	fs.Var(&f.editors, "editor", "editor, repeatable")
	fs.Var(&f.illustrators, "illustrator", "illustrator, repeatable")
	fs.Var(&f.coverArtists, "cover-artist", "cover artist, repeatable")
	fs.Var(&f.subjects, "subject", "subject, repeatable")
	fs.Var(&f.priorEditions, "prior-edition", "earlier edition as 'publisher' or 'publisher, year', repeatable in order")
	return f
}

// metadata is the details as the book receives them, titled after the file
// when no title was given.
func (f *bookFlags) metadata(source string) (ebook.Metadata, error) {
	title := *f.title
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
	}
	identifier := uuid.NewString()
	if v := strings.TrimSpace(*f.identifier); v != "" {
		id, err := uuid.Parse(strings.TrimPrefix(v, "urn:uuid:"))
		if err != nil {
			return ebook.Metadata{}, fmt.Errorf("--identifier: %q is not a UUID", v)
		}
		identifier = id.String()
	}
	meta := ebook.Metadata{
		Identifier:       identifier,
		ISBN:             *f.isbn,
		Title:            title,
		Subtitle:         *f.subtitle,
		WorkForm:         *f.workForm,
		Languages:        f.languages.orDefault("sq"),
		Publisher:        *f.publisher,
		PublicationPlace: *f.place,
		PublicationDate:  *f.date,
		Description:      *f.description,
		Rights:           *f.rights,
		Subjects:         f.subjects,
		CopyrightHolder:  *f.copyrightHolder,
		CopyrightYear:    *f.copyrightYear,
		Dedication:       *f.dedication,
		PriorEditions:    parsePriorEditions(f.priorEditions),
	}
	addAll := func(names []string, role string) {
		for _, n := range names {
			meta.Contributors = append(meta.Contributors, ebook.Contributor{Name: n, Role: role})
		}
	}
	addAll(f.authors, ebook.RoleAuthor)
	addAll(f.translators, ebook.RoleTranslator)
	addAll(f.editors, ebook.RoleEditor)
	addAll(f.illustrators, ebook.RoleIllustrator)
	addAll(f.coverArtists, ebook.RoleCoverArtist)
	return meta, nil
}

// parsePriorEditions reads "Publisher" or "Publisher, YYYY" flag values.
func parsePriorEditions(raw []string) []ebook.PriorEdition {
	if len(raw) == 0 {
		return nil
	}
	out := make([]ebook.PriorEdition, 0, len(raw))
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		ed := ebook.PriorEdition{Publisher: s}
		if i := strings.LastIndex(s, ","); i >= 0 {
			year := strings.TrimSpace(s[i+1:])
			if len(year) == 4 && year[0] >= '1' && year[0] <= '9' && isDigits(year) {
				ed.Publisher = strings.TrimSpace(s[:i])
				ed.Year = year
			}
		}
		if ed.Publisher != "" {
			out = append(out, ed)
		}
	}
	return out
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	out := fs.String("out", "", "output EPUB path")
	fs.StringVar(out, "o", "", "output EPUB path")
	cover := fs.String("cover", "", "cover image")
	details := addBookFlags(fs)
	noTypo := fs.Bool("no-typography", false, "leave punctuation as typed")
	keep := fs.Bool("keep-print-pages", false, "keep the file's own title pages and copyright page")
	noFileCover := fs.Bool("no-file-cover", false, "leave out the cover picture the file itself carries")
	layout := fs.String("layout", ebook.LayoutReflowable, "PDF layout: reflowable or fixed")
	dpi := fs.Int("dpi", 150, "rasterization DPI for fixed-layout PDFs (72-300)")
	asJSON := fs.Bool("json", false, "print the full report as JSON")

	if err := fs.Parse(reorderArgs(args, boolFlags("json", "no-typography", "keep-print-pages", "no-file-cover"))); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: koliber build <file.docx|file.pdf|file.mobi|file.azw3|file.epub> [flags]")
	}
	normLayout := ebook.NormalizeLayout(*layout)
	if normLayout == "" {
		return fmt.Errorf("--layout must be reflowable or fixed, got %q", *layout)
	}
	source := fs.Arg(0)
	if *out == "" {
		*out = strings.TrimSuffix(source, filepath.Ext(source)) + ".epub"
	}
	meta, err := details.metadata(source)
	if err != nil {
		return err
	}

	var coverImage *ebook.Cover
	if *cover != "" {
		data, err := os.ReadFile(*cover)
		if err != nil {
			return fmt.Errorf("read cover: %w", err)
		}
		mt := ebook.MediaTypeForFilename(*cover)
		if mt == "" {
			return fmt.Errorf("cover %s is not an image format an EPUB can carry", *cover)
		}
		coverImage = &ebook.Cover{Data: data, MediaType: mt, Filename: filepath.Base(*cover)}
	}

	work, err := os.MkdirTemp("", "koliber-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	res, err := ebook.Build(context.Background(), ebook.BuildRequest{
		SourcePath: source,
		Cover:      coverImage,
		Meta:       meta,
		OutputPath: *out,
		WorkDir:    work,
		Typography: !*noTypo,
		Reading:    ebook.ReadOptions{KeepPrintPages: *keep, NoFileCover: *noFileCover, Layout: normLayout, FXLDPI: *dpi},
		Now:        time.Now().UTC(),
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(res)
	}

	if res.Manuscript != nil && len(res.Manuscript.Findings) > 0 {
		fmt.Println("Manuscript:")
		printFindings(res.Manuscript.Findings)
		fmt.Println()
	}

	if res.FailedStage != "" {
		fmt.Printf("Build stopped while %s.\n", res.FailedStage)
		if res.Error != "" {
			fmt.Printf("  %s\n", res.Error)
		}
		os.Exit(1)
	}

	if m := res.Mapping; m != nil {
		fmt.Printf("Built %d sections: %d chapters, %d words, %d images, %d notes, %d tables.\n",
			m.Counts.Sections, m.Counts.Chapters, m.Counts.Words,
			m.Counts.Images, m.Counts.Notes, m.Counts.Tables)
		for _, u := range m.Unknown {
			fmt.Printf("  unrecognised style %q on %d paragraphs\n", u.Name, u.Count)
		}
		for _, a := range m.Anomalies {
			fmt.Printf("  %s: %s\n", a.Code, a.Where)
		}
	}

	if len(res.Spec) > 0 {
		fmt.Println("\nEPUBCheck:")
		for _, i := range res.Spec {
			where := i.Where
			if where == "" {
				where = i.File
			}
			fmt.Printf("  %-7s %-8s %s\n             in %s", strings.ToLower(i.Severity), i.Code, i.Message, where)
			if i.Line > 0 {
				fmt.Printf(", line %d", i.Line)
			}
			fmt.Println()
		}
	}
	if len(res.Output) > 0 {
		fmt.Println("\nBook:")
		printFindings(res.Output)
	}

	fmt.Printf("\n%s, %.1f KB, in %dms.\n", res.EPUBPath, float64(res.SizeBytes)/1024, res.Timings.TotalMs)
	if !res.OK {
		os.Exit(1)
	}
	return nil
}

// cmdExcerpt writes the PDF an ISBN agency is sent: the title page, the
// rights page and the first pages of the text.
func cmdExcerpt(args []string) error {
	fs := flag.NewFlagSet("excerpt", flag.ExitOnError)
	out := fs.String("out", "", "output PDF path")
	fs.StringVar(out, "o", "", "output PDF path")
	details := addBookFlags(fs)
	noTypo := fs.Bool("no-typography", false, "leave punctuation as typed")
	if err := fs.Parse(reorderArgs(args, boolFlags("no-typography"))); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return fmt.Errorf("usage: koliber excerpt <file.epub|file.docx|file.pdf|file.mobi|file.azw3> [flags]")
	}
	source := fs.Arg(0)
	if *out == "" {
		*out = strings.TrimSuffix(source, filepath.Ext(source)) + " - ISBN.pdf"
	}

	meta, err := details.metadata(source)
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "koliber-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	start := time.Now()
	err = ebook.BuildExcerpt(context.Background(), ebook.ExcerptRequest{
		SourcePath: source,
		Meta:       meta,
		OutputPath: *out,
		WorkDir:    work,
		Typography: !*noTypo,
	})
	if err != nil {
		return err
	}
	fmt.Printf("%s, in %dms.\n", *out, time.Since(start).Milliseconds())
	return nil
}

func cmdStyles(args []string) error {
	fs := flag.NewFlagSet("styles", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "print as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	names := ebook.ContractStyleNames()
	if *asJSON {
		return printJSON(names)
	}
	fmt.Println("Word styles the Kolibër template defines:")
	for _, n := range names {
		fmt.Printf("  %s\n", n)
	}
	return nil
}

// cmdTemplate writes the Word template a publisher builds their manuscript
// on. It is generated from the same style table the converter reads, so the
// two cannot drift.
func cmdTemplate(args []string) error {
	fs := flag.NewFlagSet("template", flag.ExitOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	out := "koliber.dotx"
	if fs.NArg() > 0 {
		out = fs.Arg(0)
	}

	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()

	if err := ebook.WriteWordTemplate(f); err != nil {
		return err
	}
	fmt.Printf("%s\n", out)
	return nil
}

func cmdTools(args []string) error {
	fs := flag.NewFlagSet("tools", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "print as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	statuses := ebook.CheckTools(context.Background(), "", "", "")
	if *asJSON {
		return printJSON(statuses)
	}
	failed := false
	for _, s := range statuses {
		if s.Available {
			fmt.Printf("  ok      %-10s %s\n", s.Name, s.Version)
			continue
		}
		failed = true
		fmt.Printf("  missing %-10s %s\n", s.Name, s.Message)
	}
	if failed {
		os.Exit(1)
	}
	return nil
}

func printFindings(findings []ebook.Finding) {
	for _, f := range findings {
		fmt.Printf("  %-8s %-24s", f.Severity, f.Code)
		if f.Count > 1 {
			fmt.Printf(" ×%d", f.Count)
		}
		fmt.Println()
		for _, o := range f.Occurrences {
			if o.Page > 0 {
				fmt.Printf("             p. %d  %s\n", o.Page, truncate(o.Text, 60))
				continue
			}
			switch {
			case o.Where != "" && o.Text != "":
				fmt.Printf("             %s  (%s)\n", truncate(o.Text, 52), truncate(o.Where, 34))
			case o.Where != "":
				fmt.Printf("             in %s\n", truncate(o.Where, 72))
			case o.Text != "":
				fmt.Printf("             %s\n", truncate(o.Text, 72))
			}
		}
	}
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
