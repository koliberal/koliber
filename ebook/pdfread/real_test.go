package pdfread

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// realPDFEnv names a print PDF to read in TestRealPDF. Publisher books are not
// committed, so the test runs only when a path is given.
const realPDFEnv = "KOLIBER_REAL_PDF"

func TestRealPDFText(t *testing.T) {
	path := os.Getenv(realPDFEnv)
	if path == "" {
		t.Skipf("set %s to a print PDF to run this", realPDFEnv)
	}
	doc, err := readPDFText(context.Background(), path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d pages, %d glyphs, %d unmapped", len(doc.Pages), doc.Glyphs, doc.Unmapped)
	for _, spec := range strings.Split(os.Getenv("KOLIBER_PAGES"), ",") {
		n, err := strconv.Atoi(strings.TrimSpace(spec))
		if err != nil || n < 1 || n > len(doc.Pages) {
			continue
		}
		p := doc.Pages[n-1]
		fmt.Printf("--- page %d (%d images)\n", n, len(p.Images))
		for _, img := range p.Images {
			fmt.Printf("image %.1f,%.1f-%.1f,%.1f\n", img.X0, img.Y0, img.X1, img.Y1)
		}
		for _, l := range p.Lines {
			var parts []string
			for _, s := range l.Spans {
				tag := ""
				if s.Bold {
					tag += "b"
				}
				if s.Italic {
					tag += "i"
				}
				if s.Super {
					tag += "^"
				}
				parts = append(parts, fmt.Sprintf("[%s %.1f%s]%s", faceFamily(s.Font), s.Size, tag, s.Text))
			}
			fmt.Printf("%6.1f-%6.1f b%6.1f | %s\n", l.X0, l.X1, l.Baseline, strings.Join(parts, ""))
		}
	}
}

// TestRealPDF reads a whole print PDF and prints what it made of it.
func TestRealPDF(t *testing.T) {
	path := os.Getenv(realPDFEnv)
	if path == "" {
		t.Skipf("set %s to a print PDF to run this", realPDFEnv)
	}
	hints := Hints{Title: os.Getenv("KOLIBER_TITLE"), Publisher: os.Getenv("KOLIBER_PUBLISHER")}
	if a := os.Getenv("KOLIBER_AUTHOR"); a != "" {
		hints.Authors = []string{a}
	}
	if l := os.Getenv("KOLIBER_LANGUAGES"); l != "" {
		hints.Languages = strings.Split(l, ",")
	}
	book, err := Read(context.Background(), path, hints, Options{})
	if err != nil {
		t.Fatal(err)
	}
	rep := book.Report
	fmt.Printf("pages %d, text pages %d, glyphs %d, unmapped %d\n", rep.Pages, rep.TextPages, rep.Glyphs, rep.Unmapped)
	fmt.Printf("running heads: %q\n", rep.RunningHeads)
	for _, e := range rep.Excluded {
		fmt.Printf("excluded p%d %s: %s\n", e.Page, e.Reason, e.Text)
	}
	for _, s := range rep.Styles {
		fmt.Printf("style %s %.1f bold=%v → %s (%d)\n", s.Font, s.Size, s.Bold, s.Role, s.Chars)
	}
	fmt.Printf("uncertain hyphens %d: %q\n", len(rep.UncertainHyphens), firstSome(rep.UncertainHyphens, 30))
	fmt.Printf("unmatched refs %q, unreferenced notes %q\n", rep.UnmatchedNoteRefs, rep.UnreferencedNotes)
	fmt.Printf("parallel pages %d, unpaired %v\n", rep.ParallelPages, rep.UnpairedPages)
	fmt.Printf("untitled chapters %v\n", rep.UntitledChapters)
	full := os.Getenv("KOLIBER_FULL") != ""
	var show func(blocks []Block, indent string)
	show = func(blocks []Block, indent string) {
		for _, b := range blocks {
			text := b.Text()
			if b.Kind == KindTranslation {
				text = runsText(b.Runs)
			}
			if !full && (b.Kind == KindVerse || (b.Kind == KindParagraph && b.Role == RoleText)) {
				text = firstN(text, 70)
			}
			extra := ""
			if b.Kind == KindHeading {
				extra = fmt.Sprintf("%d", b.Level)
			}
			if b.Poem {
				extra += " poem"
			}
			if b.StartsDivision {
				extra += " starts"
			}
			if b.OpensChapter {
				extra += " opens"
			}
			if b.Lang != "" {
				extra += " " + b.Lang
			}
			if b.Role != RoleText {
				extra += fmt.Sprintf(" role%d", b.Role)
			}
			fmt.Printf("%sp%-3d %s%s | %s\n", indent, b.Page, b.Kind, extra, text)
			if b.Kind == KindTranslation {
				show(b.Children, indent+"    ")
			}
			if b.Kind == KindTable && os.Getenv("KOLIBER_TABLES") != "" {
				for _, row := range b.Cells {
					var cells []string
					for _, c := range row {
						cells = append(cells, runsText(c))
					}
					fmt.Printf("      | %s\n", strings.Join(cells, " ‖ "))
				}
			}
		}
	}
	show(book.Blocks, "")
	fmt.Printf("%d notes\n", len(book.Notes))
	for _, n := range firstNotes(book.Notes, 5) {
		fmt.Printf("  note %d [%s] p%d: %s\n", n.Number, n.Label, n.Page, firstN(runsText(n.Paras[0]), 100))
	}
}

func firstSome(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func firstNotes(s []Note, n int) []Note {
	if len(s) > n {
		return s[:n]
	}
	return s
}
