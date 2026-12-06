package mobiread

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// realMOBIEnv names Kindle books to read in TestRealMOBI, separated by
// commas. Publisher books are not committed, so the test runs only when a
// path is given. KOLIBER_MOBI_DUMP names a directory to write each book's
// documents into, for reading.
const realMOBIEnv = "KOLIBER_REAL_MOBI"

func TestRealMOBI(t *testing.T) {
	paths := os.Getenv(realMOBIEnv)
	if paths == "" {
		t.Skipf("set %s to Kindle books to run this", realMOBIEnv)
	}
	for _, path := range strings.Split(paths, ",") {
		path = strings.TrimSpace(path)
		book, err := Read(path)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		fmt.Printf("== %s\n", filepath.Base(path))
		fmt.Printf("format %s combined=%v parts %d resources %d cover=%v styles %d\n",
			book.Format, book.Combined, len(book.Parts), len(book.Resources), book.Cover != nil, len(book.Styles))
		fmt.Printf("meta %+v\n", book.Meta)
		fmt.Printf("report %+v\n", book.Report)
		for i, e := range book.TOC {
			if i >= 40 {
				fmt.Printf("toc … %d more\n", len(book.TOC)-i)
				break
			}
			fmt.Printf("toc %s%q → %s (parent %d)\n", strings.Repeat("  ", e.Depth), e.Title, e.Target, e.Parent)
		}
		for _, g := range book.Guide {
			fmt.Printf("guide %s %q → %s\n", g.Type, g.Title, g.Target)
		}
		if dir := os.Getenv("KOLIBER_MOBI_DUMP"); dir != "" {
			base := filepath.Join(dir, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
			if err := os.MkdirAll(base, 0o755); err != nil {
				t.Fatal(err)
			}
			for k, p := range book.Parts {
				var b bytes.Buffer
				if err := html.Render(&b, p.Doc); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(base, fmt.Sprintf("part%04d.html", k)), b.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}
