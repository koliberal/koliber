package ebook

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestFindingsNameTheirDivision asserts every output finding says where it was
// met, because a count on its own gives a publisher nothing to act on.
func TestFindingsNameTheirDivision(t *testing.T) {
	d := &Document{
		Meta: Metadata{Identifier: "x", Title: "T", Languages: []string{"sq"}},
		Sections: []*Section{
			{
				Kind: SectionKindByID("chapter"), TitleText: "Kapitulli i parë",
				Blocks: []Block{&Figure{Source: "a.jpg"}},
			},
			{
				Kind: SectionKindByID("chapter"), TitleText: "Kapitulli i dytë",
				Blocks: []Block{&Figure{Source: "b.jpg", Alt: "ka tekst"}},
			},
		},
	}
	d.Media = []*Media{{Key: "a.jpg"}, {Key: "b.jpg"}}

	f := findingWithCode(CheckOutput(d), CodeOutImageNoAlt)
	if f == nil {
		t.Fatal("expected an image_without_alt finding")
	}
	if f.Count != 1 {
		t.Fatalf("count: got %d, want 1", f.Count)
	}
	if len(f.Occurrences) != 1 || f.Occurrences[0].Where != "Kapitulli i parë" {
		t.Errorf("occurrence: got %+v, want one in %q", f.Occurrences, "Kapitulli i parë")
	}
}

// TestSpecIssuesNameTheirDivision asserts an EPUBCheck message about
// "EPUB/text/chapter-2.xhtml" is reported as the chapter a publisher knows.
func TestSpecIssuesNameTheirDivision(t *testing.T) {
	d := &Document{Sections: []*Section{
		{TitleText: "Kapitulli i parë", Filename: "chapter-1.xhtml"},
		{TitleText: "Kapitulli i dytë", Filename: "chapter-2.xhtml"},
	}}
	issues := []SpecIssue{
		{Code: "RSC-005", File: "EPUB/text/chapter-2.xhtml"},
		{Code: "OPF-003", File: "EPUB/content.opf"},
	}
	nameDivisions(issues, d)

	if issues[0].Where != "Kapitulli i dytë" {
		t.Errorf("chapter file: got %q, want %q", issues[0].Where, "Kapitulli i dytë")
	}
	if issues[1].Where != "" {
		t.Errorf("a file that is not a division must stay unnamed, got %q", issues[1].Where)
	}
}

func findingWithCode(findings []Finding, code string) *Finding {
	for i := range findings {
		if findings[i].Code == code {
			return &findings[i]
		}
	}
	return nil
}

// TestEmptyReportListsAreArrays asserts a report never sends null where a
// reader expects a list: a PDF build has no Word styles, a clean build no
// anomalies, and a stored report is written through the same encoder.
func TestEmptyReportListsAreArrays(t *testing.T) {
	res := BuildResult{Manuscript: &ManuscriptReport{Format: FormatPDF}, Mapping: &MappingReport{}}
	data, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"sections":[]`, `"unknown_styles":[]`, `"anomalies":[]`, `"findings":[]`, `"styles":[]`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("%s missing from %s", want, data)
		}
	}
	var back BuildResult
	if err := json.Unmarshal([]byte(`{"mapping":{"sections":null,"unknown_styles":null,"anomalies":null},"manuscript":{"findings":null,"styles":null}}`), &back); err != nil {
		t.Fatal(err)
	}
	again, _ := json.Marshal(back)
	if strings.Contains(string(again), "null") {
		t.Errorf("a stored report still writes null: %s", again)
	}
}
