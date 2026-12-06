package ebook

import (
	"strings"
	"testing"
)

// The typography pass is the highest-risk transformation in the package: it
// rewrites the author's own words. Every rule below is one it must apply, and
// every rule in the second table is one it must not.

func typeset(s string) string { return typesetRun(s, "", "") }

func TestTypographyAppliesHouseRules(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"straight double quotes become curly",
			`Ai tha "mirëmëngjes" dhe iku.`,
			"Ai tha “mirëmëngjes” dhe iku."},

		{"an apostrophe between letters is an elision, not a quote",
			"s'ka gjë, t'i themi",
			"s’ka gjë, t’i themi"},

		{"a year cut short keeps its apostrophe, even inside a quotation",
			`Ai tha: "Në vitin '51 isha në Tiranë."`,
			"Ai tha: “Në vitin ’51 isha në Tiranë.”"},

		{"a nested quotation steps down to single quotes",
			`Ai tha: "Po vij 'nesër' patjetër."`,
			"Ai tha: “Po vij ‘nesër’ patjetër.”"},

		{"quotation marks standing side by side are parted by a hair space",
			`Ai tha "Ajo tha 'po'" dhe iku.`,
			"Ai tha “Ajo tha ‘po’\u200a” dhe iku."},

		{"an ampersand is held to the words around it",
			"Hoxha & Shehu",
			"Hoxha\u00a0& Shehu"},

		{"three periods become an ellipsis, held to the word before it",
			"Po prisja... dhe ai erdhi.",
			"Po prisja\u2060\u200a\u2060… dhe ai erdhi."},

		{"a double hyphen becomes an em dash, bound to the word before it",
			"Ai erdhi--dhe iku.",
			"Ai erdhi\u2060—dhe iku."},

		{"a spaced hyphen becomes an em dash after a non-breaking space",
			"Ai erdhi - dhe iku.",
			"Ai erdhi\u00a0— dhe iku."},

		{"a hyphen between numbers becomes an unbreakable en dash range",
			"faqe 10-15",
			"faqe 10\u2060–\u206015"},

		{"a hyphen inside a word is left alone",
			"gjysmë-hënë",
			"gjysmë-hënë"},

		{"double spaces collapse",
			"Dy  hapësira.",
			"Dy hapësira."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := typeset(tc.in); got != tc.want {
				t.Errorf("\n in:   %q\n got:  %q\n want: %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestTypographyIsIdempotent is what makes the pass safe to run on a book that
// was already built. Running it twice must equal running it once.
func TestTypographyIsIdempotent(t *testing.T) {
	inputs := []string{
		`Ai tha "mirëmëngjes" dhe iku.`,
		"s'ka gjë, t'i themi",
		"Po prisja... dhe ai erdhi.",
		"Ai erdhi--dhe iku.",
		"faqe 10-15",
		"gjysmë-hënë",
		"Dy  hapësira.",
		`Një citim "brenda 'një tjetri'" këtu.`,
		"Një varg — me dash të gjatë tashmë.",
		"Tashmë “i shtypur” mirë.",
		`Ai tha "Ajo tha 'po'" dhe iku.`,
		"Hoxha & Shehu",
		"faqe 10-15",
		"Fjala… pastaj tjetra.",
	}
	for _, in := range inputs {
		once := typeset(in)
		twice := typeset(once)
		if once != twice {
			t.Errorf("not idempotent\n in:    %q\n once:  %q\n twice: %q", in, once, twice)
		}
	}
}

// TestTypographyLeavesCodeAlone asserts the pass never touches literal text.
func TestTypographyLeavesCodeAlone(t *testing.T) {
	content := []Inline{
		&Text{Value: `Shkruaj "kështu": `},
		&Styled{Tag: "code", Content: []Inline{&Text{Value: `printf("%s...", x--)`}}},
	}
	typesetInlines(content)

	code := content[1].(*Styled).Content[0].(*Text).Value
	if code != `printf("%s...", x--)` {
		t.Errorf("the typography pass rewrote code: %q", code)
	}
	if got := content[0].(*Text).Value; got != "Shkruaj “kështu”: " {
		t.Errorf("surrounding prose was not typeset: %q", got)
	}
}

// TestTypographyCrossesInlineBoundaries asserts a quotation that opens in one
// run and closes in another still faces the right way, which is what happens
// whenever an editor italicises part of a quoted phrase.
func TestTypographyCrossesInlineBoundaries(t *testing.T) {
	content := []Inline{
		&Text{Value: `Ai tha "`},
		&Styled{Tag: "em", Content: []Inline{&Text{Value: "mirë"}}},
		&Text{Value: `" dhe iku.`},
	}
	typesetInlines(content)

	if got := content[0].(*Text).Value; got != "Ai tha “" {
		t.Errorf("opening quote: got %q, want %q", got, "Ai tha “")
	}
	if got := content[2].(*Text).Value; got != "” dhe iku." {
		t.Errorf("closing quote: got %q, want %q", got, "” dhe iku.")
	}
}

// TestTypographyCanBeTurnedOff asserts the toggle actually does nothing when
// off, so a manuscript that is already typeset survives untouched.
func TestTypographyCanBeTurnedOff(t *testing.T) {
	build := func(on bool) string {
		d := &Document{
			Meta: Metadata{Identifier: "x", Title: "T", Languages: []string{"sq"}},
			Sections: []*Section{{
				Kind:      SectionKindByID("chapter"),
				Title:     text("Kapitulli"),
				TitleText: "Kapitulli",
				Blocks:    []Block{para(`Ai tha "mirë"... dhe iku.`)},
			}},
		}
		if on {
			applyTypography(d)
		}
		return InlineText(d.Sections[0].Blocks[0].(*Paragraph).Content)
	}

	if got := build(false); got != `Ai tha "mirë"... dhe iku.` {
		t.Errorf("with typography off the text changed: %q", got)
	}
	if got := build(true); got != "Ai tha “mirë”\u2060\u200a\u2060… dhe iku." {
		t.Errorf("with typography on: %q", got)
	}
}

// TestTypographyAppliesTheClassicsRules covers the rules ported from the
// digitalisation pipeline, so a publisher's book and a classic are set alike.
func TestTypographyAppliesTheClassicsRules(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"guillemets become the modern pair",
			"Ai tha «po» dhe iku.",
			"Ai tha “po” dhe iku."},

		{"a quotation inside guillemets steps down a level",
			"«Ai lexoi “Ditarin” sonte»",
			"“Ai lexoi ‘Ditarin’ sonte”"},

		{"straight quotes inside guillemets step down too",
			`«Ai tha "po"»`,
			"“Ai tha ‘po’ ”"},

		{"nested guillemets step down",
			"«Ai tha «po» sot»",
			"“Ai tha ‘po’ sot”"},

		{"the space a French setting puts inside guillemets goes",
			"« Fjala »",
			"“Fjala”"},

		{"an opening mark where a quotation closes turns to face it",
			"Ai tha “po“ dhe iku.",
			"Ai tha “po” dhe iku."},

		{"a German low pair becomes the house pair",
			"Ai tha „po“ dhe iku.",
			"Ai tha “po” dhe iku."},

		{"a hyphen opening a line is a dialogue dash",
			"- Po, tha ai.",
			"— Po, tha ai."},

		{"an en dash opening a line is a dialogue dash",
			"– Po, tha ai.",
			"— Po, tha ai."},

		{"a spaced hyphen after punctuation is a dash",
			"Ai tha: - Po.",
			"Ai tha: — Po."},

		{"a spaced en dash is a dash",
			"Ai erdhi – dhe iku.",
			"Ai erdhi — dhe iku."},

		{"a hyphen closing a line closes a broken phrase",
			"vetë vedit, -",
			"vetë vedit, —"},

		{"a spaced range loses its spaces",
			"faqe 10 - 15",
			"faqe 10⁠–⁠15"},

		{"a spaced en dash between years is a range",
			"1990 – 2000",
			"1990⁠–⁠2000"},

		{"a date between two years and a word keeps its dash",
			"10 mars 1952 - Gjenerali",
			"10 mars 1952 — Gjenerali"},

		{"an ISBN is not a range",
			"ISBN 978-9928-183-77-4",
			"ISBN 978-9928-183-77-4"},

		{"an ISO date is not a range",
			"më 2026-10-27",
			"më 2026-10-27"},

		{"spaced periods are an ellipsis",
			"Po prisja. . . dhe ai erdhi.",
			"Po prisja⁠ ⁠… dhe ai erdhi."},

		{"four periods are an ellipsis and a full stop",
			"Dhe kështu....",
			"Dhe kështu⁠ ⁠…."},

		{"an ellipsis opening a paragraph stays put",
			"…dhe pastaj heshtje.",
			"…dhe pastaj heshtje."},

		{"a row of spaced dots is a break and stays",
			". . . . .",
			". . . . ."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := typeset(tc.in); got != tc.want {
				t.Errorf("\n in:   %q\n got:  %q\n want: %q", tc.in, got, tc.want)
			}
			if twice := typeset(typeset(tc.in)); twice != typeset(tc.in) {
				t.Errorf("not idempotent\n once:  %q\n twice: %q", typeset(tc.in), twice)
			}
		})
	}
}

// TestTypographyLeavesADittoMarkAlone asserts a table cell holding only »,
// the press's ditto mark, is not taken for half a quotation.
func TestTypographyLeavesADittoMarkAlone(t *testing.T) {
	for _, in := range []string{"»", "» »"} {
		if got := typeset(in); got != in {
			t.Errorf("ditto %q became %q", in, got)
		}
	}
}

// TestTypographyReadsAcrossMarkup is the rule that a dash or a quotation mark
// is decided by its neighbours even when they sit in another element. A date
// set in bold followed by a spaced hyphen is the shape that went wrong.
func TestTypographyReadsAcrossMarkup(t *testing.T) {
	content := []Inline{
		&Styled{Tag: "strong", Content: []Inline{&Text{Value: "10 mars 1952 -"}}},
		&Text{Value: " Gjenerali Batista."},
	}
	typesetInlines(content)
	if got := content[0].(*Styled).Content[0].(*Text).Value; got != "10 mars 1952 —" {
		t.Errorf("bold run: got %q", got)
	}
	if got := content[1].(*Text).Value; got != " Gjenerali Batista." {
		t.Errorf("following run: got %q", got)
	}

	// A quotation opened by a guillemet in one run and closed in another.
	quoted := []Inline{
		&Text{Value: "Libri «"},
		&Styled{Tag: "em", Content: []Inline{&Text{Value: "Ditari"}}},
		&Text{Value: "» doli."},
	}
	typesetInlines(quoted)
	if got := InlineText(quoted); got != "Libri “Ditari” doli." {
		t.Errorf("guillemets across runs: got %q", got)
	}

	// A double space split across two runs collapses to one.
	spaced := []Inline{&Text{Value: "Dy "}, &Styled{Tag: "em", Content: []Inline{&Text{Value: " fjalë"}}}}
	typesetInlines(spaced)
	if got := InlineText(spaced); got != "Dy fjalë" {
		t.Errorf("spaces across runs: got %q", got)
	}
}

// TestTypographyTypesetsEverythingAReaderReads asserts attributions, the
// generated pages and the package metadata go through the pass too.
func TestTypographyTypesetsEverythingAReaderReads(t *testing.T) {
	d := richDocument()
	d.Meta.Title = `Libri "i parë"`
	d.Meta.Description = "Një përshkrim... me pikë."
	d.Sections[0].Blocks = append(d.Sections[0].Blocks, &Quote{EPUBType: "epigraph", Blocks: []Block{
		para("Një epigraf."),
		&Cite{Content: text(`- Autori, "Vepra"`)},
	}})

	files, err := Assemble(d, AssembleOptions{Typography: true})
	if err != nil {
		t.Fatal(err)
	}
	opf := fileText(t, files, "EPUB/content.opf")
	if !strings.Contains(opf, "<dc:title id=\"title\">Libri “i parë”</dc:title>") {
		t.Errorf("the package title was not typeset:\n%s", between(opf, "<dc:title", "</dc:title>"))
	}
	if !strings.Contains(opf, "Një përshkrim… me pikë.") {
		t.Errorf("the description was not typeset")
	}
	if strings.ContainsRune(between(opf, "<dc:title", "</dc:title>"), '⁠') {
		t.Errorf("the package title carries invisible line-breaking characters")
	}
	if title := fileText(t, files, "EPUB/text/titlepage.xhtml"); !strings.Contains(title, "Libri “i parë”") {
		t.Errorf("the title page was not typeset")
	}
	if foreword := fileText(t, files, "EPUB/text/foreword.xhtml"); !strings.Contains(foreword, "<cite>— Autori, “Vepra”</cite>") {
		t.Errorf("the attribution was not typeset:\n%s", foreword)
	}
}

func fileText(t *testing.T, files []containerFile, path string) string {
	t.Helper()
	for _, f := range files {
		if f.Path == path {
			return string(f.Data)
		}
	}
	t.Fatalf("no %s in the book", path)
	return ""
}
