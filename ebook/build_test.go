package ebook

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestBuildEndToEnd is the whole tool in one assertion: a real Word file and a
// cover go in, a valid book comes out, and every report is populated.
func TestBuildEndToEnd(t *testing.T) {
	requirePandoc(t)
	if epubcheckBinary() == "" {
		t.Skip("epubcheck not installed")
	}

	dir := t.TempDir()
	out := filepath.Join(dir, "book.epub")

	res, err := Build(context.Background(), BuildRequest{
		SourcePath:    contractFixture,
		Cover:         &Cover{Data: tinyPNG, MediaType: "image/png", Filename: "cover.png"},
		OutputPath:    out,
		WorkDir:       filepath.Join(dir, "work"),
		Typography:    true,
		EPUBCheckPath: epubcheckBinary(),
		Now:           time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC),
		Meta: Metadata{
			Identifier:      "0f8fad5b-d9cb-469f-a165-70867728950e",
			ISBN:            "978-3-16-148410-0",
			Title:           "Prova e kontratës",
			Languages:       []string{"sq"},
			Contributors:    []Contributor{{Name: "Autor Prove", Role: RoleAuthor}},
			Publisher:       "Botime Kolibër",
			Description:     "Një libër prove.",
			Subjects:        []string{"Letërsi shqipe"},
			CopyrightHolder: "Botime Kolibër",
			CopyrightYear:   "2026",
		},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	if res.FailedStage != "" {
		t.Fatalf("build stopped at %s: %s", res.FailedStage, res.Error)
	}
	for _, i := range res.Spec {
		t.Errorf("EPUBCheck %s %s: %s (%s:%d)", i.Severity, i.Code, i.Message, i.File, i.Line)
	}
	if !res.OK {
		t.Errorf("build not OK; output findings: %+v", res.Output)
	}
	if res.SizeBytes == 0 {
		t.Error("the finished book is empty")
	}
	if res.Manuscript == nil || res.Mapping == nil {
		t.Fatal("a completed build must carry both reports")
	}
	if res.Mapping.Counts.Chapters != 2 {
		t.Errorf("mapping counted %d chapters, want 2", res.Mapping.Counts.Chapters)
	}
	if res.Mapping.Counts.Notes != 2 {
		t.Errorf("mapping counted %d notes, want 2", res.Mapping.Counts.Notes)
	}
	if res.Timings.TotalMs == 0 {
		t.Error("no timings were recorded")
	}
}

// TestBuildRefusesUnbuildableManuscript asserts the tool stops before
// converting when the manuscript cannot become a good book, and says why.
func TestBuildRefusesUnbuildableManuscript(t *testing.T) {
	dir := t.TempDir()
	notADocx := filepath.Join(dir, "broken.docx")
	if err := writeFileString(notADocx, "not a zip at all"); err != nil {
		t.Fatal(err)
	}

	res, err := Build(context.Background(), BuildRequest{
		SourcePath: notADocx,
		OutputPath: filepath.Join(dir, "book.epub"),
		WorkDir:    filepath.Join(dir, "work"),
		Meta:       Metadata{Identifier: "x", Title: "T", Languages: []string{"sq"}},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if res.OK {
		t.Error("a build on a non-DOCX reported success")
	}
	if res.FailedStage != StageChecking {
		t.Errorf("failed stage: got %q, want %q", res.FailedStage, StageChecking)
	}
	if res.EPUBPath != "" {
		t.Error("a refused build still wrote an EPUB")
	}
	if res.Manuscript == nil || len(res.Manuscript.Findings) == 0 {
		t.Error("a refused build must say what is wrong")
	}
}

// TestCheckToolsReportsToolchain asserts the host health probe works.
func TestCheckToolsReportsToolchain(t *testing.T) {
	requirePandoc(t)
	statuses := CheckTools(context.Background(), "", "", epubcheckBinary())
	if len(statuses) != 3 {
		t.Fatalf("got %d tool statuses, want 3", len(statuses))
	}
	for _, s := range statuses {
		if s.Name == "pandoc" || (s.Name == "mutool" && mutoolAvailable()) {
			if !s.Available {
				t.Errorf("%s reported unavailable: %s", s.Name, s.Message)
			}
			if s.Version == "" {
				t.Errorf("%s reported no version", s.Name)
			}
		}
	}
}

func mutoolAvailable() bool {
	_, err := exec.LookPath("mutool")
	return err == nil
}

func writeFileString(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}
