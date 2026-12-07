package ebook

import "testing"

// A heading typed in capitals is set as a sentence, and the book's own
// running text decides which words keep their capitals.

func recaseBook(headings ...string) *Document {
	chapter := SectionKindByID("chapter")
	body := []Block{
		para("Në vitin 1967 NATO dhe CIA ndiqnin nga afër Mao Ce Dun dhe Enver Hoxha në Tirana."),
		para("Ministria e SHBA-ve dërgoi një notë. Lufta e II botërore kishte mbaruar."),
		para("Shqipëria dhe kina kishin miqësi. Ai di gjithçka për ndihmat."),
		para("NJË PARAGRAF I TËRI ME SHKRONJA TË MËDHA NUK THOTË GJË PËR FJALËT."),
	}
	d := &Document{Meta: Metadata{Identifier: "x", Title: "T", Languages: []string{"sq"}}}
	for i, h := range headings {
		s := &Section{Kind: chapter, Title: text(h)}
		if i == 0 {
			s.Blocks = body
		}
		d.Sections = append(d.Sections, s)
	}
	return d
}

func TestRecasingSetsCapitalsAsASentence(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"HYRJE", "Hyrje"},
		{"INTERVISTA", "Intervista"},
		// A Greek word ends in the final sigma.
		{"ΚΩΣΤΑΣ ΝΙΚΟΛΑΟΣ, ΑΣ", "Κωστας νικολαος, ας"},
		// Acronyms the text writes in capitals keep them.
		{"SHQIPËRIA DHE NATO", "Shqipëria dhe NATO"},
		{"CIA NË TIRANË", "CIA në tiranë"},
		// Names the text capitalises where no sentence begins keep a capital.
		{"KOHA E VËLLAZËRISË MAO CE DUN - ENVER HOXHA", "Koha e vëllazërisë Mao Ce Dun - Enver Hoxha"},
		// An acronym with an Albanian ending keeps its capitals; the ending
		// does not.
		{"NOTA E SHBA-VE", "Nota e SHBA-ve"},
		// A word the text only writes in lowercase is lowercased, even when
		// the word is a name elsewhere in the world.
		{"MIQËSIA ME KINËN", "Miqësia me kinën"},
		// A word the text never writes goes on the name before it.
		{"ENVER POE (1809–1849)", "Enver Poe (1809–1849)"},
		{"NOTA E POE", "Nota e poe"},
		// A roman numeral numbering the heading stays.
		{"PJESA III", "Pjesa III"},
		{"III. MENDIA E MBLETAVE", "III. Mendia e mbletave"},
		// A roman numeral the text uses as one stays; a numeral that is a
		// word in the text does not.
		{"LUFTA E II BOTËRORE", "Lufta e II botërore"},
		{"KREU IV I LIBRIT", "Kreu IV i librit"},
		{"AI DI GJITHÇKA", "Ai di gjithçka"},
		// A new sentence inside the heading opens with a capital.
		{"PSE? SE KËSHTU.", "Pse? Se kështu."},
		// Mixed case is the author's own, and is never touched.
		{"Si u bë Shqipëria “fanar ndriçues” i botës", "Si u bë Shqipëria “fanar ndriçues” i botës"},
		{"NDIHMA MATERIALE “PIKANTE”", "Ndihma materiale “pikante”"},
	}
	for _, tc := range cases {
		d := recaseBook("HYRJE", tc.in)
		recaseDisplayCapitals(d)
		if got := InlineText(d.Sections[1].Title); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestRecasingIgnoresAllCapitalParagraphs asserts that a paragraph set
// entirely in capitals is not evidence: every word in it would otherwise look
// like an acronym.
func TestRecasingIgnoresAllCapitalParagraphs(t *testing.T) {
	d := recaseBook("HYRJE", "FJALËT PËR GJË")
	recaseDisplayCapitals(d)
	if got := InlineText(d.Sections[1].Title); got != "Fjalët për gjë" {
		t.Errorf("got %q", got)
	}
}

// TestRecasingReadsAcrossMarkup asserts a heading whose capitals are split
// across an italic run is still one heading, written back run by run.
func TestRecasingReadsAcrossMarkup(t *testing.T) {
	d := recaseBook("HYRJE")
	h := &Heading{Level: 3, Content: []Inline{
		&Text{Value: "LIBRI "},
		&Styled{Tag: "em", Content: text("DITARI")},
		&Text{Value: " I NATO-S"},
	}}
	d.Sections[0].Blocks = append(d.Sections[0].Blocks, h)
	recaseDisplayCapitals(d)
	if got := InlineText(h.Content); got != "Libri ditari i NATO-s" {
		t.Errorf("got %q", got)
	}
	if em := h.Content[1].(*Styled).Content[0].(*Text).Value; em != "ditari" {
		t.Errorf("the italic run became %q", em)
	}
}

func TestOrdinalKeepsOnlyItsNumeralInCapitals(t *testing.T) {
	for in, want := range map[string]string{
		"I PARË":   "i parë",
		"E DYTË":   "e dytë",
		"XII":      "XII",
		"III.":     "III.",
		"I":        "I",
		"E XII-TË": "e xii-të",
	} {
		if got := InlineText(recaseOrdinal(text(in))); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
