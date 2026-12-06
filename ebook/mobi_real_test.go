package ebook

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/koliberal/koliber/ebook/mobiread"

	"golang.org/x/net/html"
)

// realMOBIEnv names Kindle books to build in TestRealMOBIBuild, separated by
// commas. Publisher books are not committed, so the test runs only when a
// path is given. KOLIBER_TITLE and KOLIBER_LANGUAGES give the details;
// KOLIBER_OUT names a directory to write the EPUBs into, and with
// KOLIBER_PAGES set the pages the reading split the book into are printed.
const realMOBIEnv = "KOLIBER_REAL_MOBI"

func TestRealMOBIBuild(t *testing.T) {
	paths := os.Getenv(realMOBIEnv)
	if paths == "" {
		t.Skipf("set %s to Kindle books to run this", realMOBIEnv)
	}
	out := os.Getenv("KOLIBER_OUT")
	if out == "" {
		out = t.TempDir()
	}
	for _, path := range strings.Split(paths, ",") {
		path = strings.TrimSpace(path)
		meta := Metadata{
			Identifier: "urn:uuid:3b0d8a4e-5f43-4d0e-9a0f-2f1c7f0b9e11",
			Title:      os.Getenv("KOLIBER_TITLE"),
			Languages:  strings.Split(envOr("KOLIBER_LANGUAGES", "en"), ","),
		}
		if meta.Title == "" {
			src, err := mobiread.Read(path)
			if err != nil {
				t.Fatal(err)
			}
			meta.Title = src.Meta.Title
			for _, a := range src.Meta.Authors {
				meta.Contributors = append(meta.Contributors, Contributor{Name: a, Role: RoleAuthor})
			}
		}
		if os.Getenv("KOLIBER_PAGES") != "" {
			src, err := mobiread.Read(path)
			if err != nil {
				t.Fatal(err)
			}
			tx := newMobiText(src)
			tx.shape()
			ids := tx.index()
			starts := map[*html.Node]bool{}
			for _, e := range src.TOC {
				if n := ids[e.Target]; n != nil {
					starts[n] = true
				}
			}
			for i, p := range tx.pages() {
				links, toStarts, share := p.links(ids, starts)
				fmt.Printf("page %d: %d chars, links %d to starts %d line share %.2f: %s\n", i, len([]rune(p.text())), links, toStarts, share, firstN(p.text(), 100))
			}
		}
		name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		res, err := Build(context.Background(), BuildRequest{
			SourcePath:    path,
			Meta:          meta,
			OutputPath:    filepath.Join(out, name+".epub"),
			WorkDir:       t.TempDir(),
			Typography:    true,
			EPUBCheckPath: os.Getenv("EPUBCHECK_CMD"),
			Now:           time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC),
		})
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("== %s ok=%v stage=%q err=%q\n", name, res.OK, res.FailedStage, res.Error)
		if ms := res.Manuscript; ms != nil {
			fmt.Printf("stats %+v\n", ms.Stats)
			for _, f := range ms.Findings {
				fmt.Printf("  %-8s %-28s %d %v\n", f.Severity, f.Code, f.Count, f.Occurrences)
			}
		}
		if m := res.Mapping; m != nil {
			fmt.Printf("counts %+v\n", m.Counts)
			for i, s := range m.Sections {
				if i < 12 || i >= len(m.Sections)-4 {
					fmt.Printf("  %-12s %-40q %d words\n", s.Kind, firstN(s.Title, 60), s.Words)
				} else if i == 12 {
					fmt.Printf("  … %d more\n", len(m.Sections)-16)
				}
			}
			for _, a := range m.Anomalies {
				fmt.Printf("  anomaly %s %q\n", a.Code, a.Where)
			}
		}
		for _, f := range res.Output {
			fmt.Printf("  out %-8s %-28s %d %v\n", f.Severity, f.Code, f.Count, firstOcc(f.Occurrences))
		}
		counts := map[string]int{}
		for _, s := range res.Spec {
			counts[s.Severity]++
		}
		fmt.Printf("epubcheck %v\n", counts)
		for i, s := range res.Spec {
			if i >= 15 {
				break
			}
			fmt.Printf("  %s %s %s:%d %s\n", s.Severity, s.Code, s.File, s.Line, firstN(s.Message, 160))
		}
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func firstOcc(o []Occurrence) []Occurrence {
	if len(o) > 3 {
		return o[:3]
	}
	return o
}
