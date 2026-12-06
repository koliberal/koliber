package ebook

import (
	"os"
	"path/filepath"
	"testing"
)

// The real publisher manuscript that motivated this check: 153 paragraphs,
// no paragraph styles at all, headings faked with bold display text, and
// eighteen images with no alt text. It lives outside the repository, so the
// test skips when it is not present.
const realManuscriptEnv = "KOLIBER_TEST_DOCX"

func findingByCode(r *ManuscriptReport, code string) *Finding {
	for i := range r.Findings {
		if r.Findings[i].Code == code {
			return &r.Findings[i]
		}
	}
	return nil
}

// TestCheckManuscriptOnContractFixture asserts a well-formed manuscript comes
// back buildable and with its structure counted correctly.
func TestCheckManuscriptOnContractFixture(t *testing.T) {
	r, err := CheckManuscript(contractFixture)
	if err != nil {
		t.Fatalf("CheckManuscript: %v", err)
	}
	if !r.Buildable {
		t.Errorf("the contract fixture should be buildable; findings: %+v", r.Findings)
	}
	if r.Stats.Headings == 0 {
		t.Error("no headings were counted in a manuscript full of them")
	}
	if r.Stats.Images == 0 {
		t.Error("the fixture's image was not counted")
	}
	if r.Stats.Notes != 2 {
		t.Errorf("notes: got %d, want 2", r.Stats.Notes)
	}
	if len(r.Styles) == 0 {
		t.Error("no style census was produced")
	}

	// The contract's own styles must be reported as known.
	var sawKolibër bool
	for _, s := range r.Styles {
		if s.Name == "Kolibër Varg" {
			sawKolibër = true
			if !s.Known {
				t.Error("Kolibër Varg was reported as an unknown style")
			}
		}
	}
	if !sawKolibër {
		t.Error("the style census did not mention Kolibër Varg")
	}
}

// TestCheckManuscriptRejectsNonDocx asserts the check refuses rather than
// crashing when handed something that is not a Word file.
func TestCheckManuscriptRejectsNonDocx(t *testing.T) {
	p := filepath.Join(t.TempDir(), "not-a-book.docx")
	if err := os.WriteFile(p, []byte("this is not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := CheckManuscript(p)
	if err != nil {
		t.Fatalf("CheckManuscript: %v", err)
	}
	if r.Buildable {
		t.Error("a non-DOCX was reported as buildable")
	}
	if findingByCode(r, CodeNotADocx) == nil {
		t.Errorf("expected a not_a_docx finding; got %+v", r.Findings)
	}
}

// TestCheckManuscriptOnRealPublisherFile is the check that matters, run
// against the actual file a publisher sent.
func TestCheckManuscriptOnRealPublisherFile(t *testing.T) {
	path := os.Getenv(realManuscriptEnv)
	if path == "" {
		t.Skipf("set %s to a real publisher manuscript to run this", realManuscriptEnv)
	}
	r, err := CheckManuscript(path)
	if err != nil {
		t.Fatalf("CheckManuscript: %v", err)
	}

	t.Logf("buildable=%v stats=%+v", r.Buildable, r.Stats)
	for _, f := range r.Findings {
		t.Logf("  %s %s count=%d where=%v", f.Severity, f.Code, f.Count, f.Occurrences)
	}

	if r.Buildable {
		t.Error("a manuscript with no heading styles must not be buildable")
	}
	if findingByCode(r, CodeNoHeadings) == nil {
		t.Error("expected a no_headings finding")
	}
	alt := findingByCode(r, CodeImageWithoutAlt)
	if alt == nil {
		t.Error("expected an image_without_alt finding")
	} else if alt.Count != 18 {
		t.Errorf("images without alt text: got %d, want 18", alt.Count)
	}
	if findingByCode(r, CodeFakeHeadings) == nil {
		t.Error("expected the bold display headings to be reported as fake headings")
	}
}
