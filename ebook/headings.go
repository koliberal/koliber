package ebook

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Numbered divisions.
//
// "Kapitulli i parë", "Kreu II. Fillimi i Komitetit", "Pjesa e dytë": a
// division's heading often carries its number as well as, or instead of, a
// name. Standard Ebooks marks the label and the ordinal apart from the name,
// so a reading system can announce "chapter two" and list the name on its
// own, and the table of contents reads "Kreu II: Fillimi i Komitetit".
//
// The label has to be one of the words books use for their divisions. The
// shape alone is not enough: "Dita e parë" has the same shape as "Pjesa e
// parë" and is a chapter's name, not its number.

// divisionLabels are the words that name a numbered division, lowercased.
var divisionLabels = map[string]bool{
	"kapitulli": true, "kapitull": true, "kaptina": true, "kaptinë": true,
	"kreu": true, "krye": true,
	"pjesa": true, "pjesë": true,
	"libri": true, "libër": true,
	"vëllimi": true, "vëllim": true,
	"kënga": true, "këngë": true, "kanga": true, "kangë": true,
	"akti": true, "akt": true,
	"skena": true, "skenë": true,
	"chapter": true, "part": true, "book": true, "volume": true,
	"act": true, "scene": true, "canto": true,
}

// partLabels are the labels of a division that gathers chapters.
var partLabels = map[string]bool{
	"pjesa": true, "pjesë": true, "libri": true, "libër": true,
	"vëllimi": true, "vëllim": true,
	"part": true, "book": true, "volume": true,
}

// isPartHeading reports whether a heading numbers a part: "Pjesa e dytë",
// "LIBRI I".
func isPartHeading(text string) bool {
	ls, ok := splitLabelOrdinal(text, isAllCaps(text))
	return ok && partLabels[strings.ToLower(ls.label)]
}

// numbersFirst reports whether a numbered heading is the first of its kind:
// "Pjesa e parë", "LIBRI I", "Part One".
func numbersFirst(text string) bool {
	ls, ok := splitLabelOrdinal(text, isAllCaps(text))
	if !ok {
		return false
	}
	words := strings.Fields(strings.ToLower(ls.ordinal))
	switch words[len(words)-1] {
	case "parë", "pare", "para", "i", "1", "first", "one":
		return true
	}
	return false
}

// partsByLabel reports whether a book's parts are told from its chapters by
// their label alone, set in the chapters' style: its first numbered part
// numbers one and comes before any chapter. A story in parts, "Pjesa II"
// under the story's title, numbers sections of a chapter instead.
func partsByLabel(titles []string) bool {
	for _, t := range titles {
		if isPartHeading(t) {
			return numbersFirst(t)
		}
		if sectionKindForTitle(t).ID == "chapter" {
			return false
		}
	}
	return false
}

// ordinalStems are the numeral stems an Albanian ordinal is built on:
// "parë", "dytë", "njëzetë". The article alone is not an ordinal; "Kangët e
// mjerimit" has the same shape and is a genitive.
var ordinalStems = []string{
	"par", "dyt", "tret", "katërt", "kater", "pest", "gjasht", "shtat", "tet",
	"nënt", "nand", "ndand", "dhjet",
	"njëmbëdhjet", "njimdhet", "dymbëdhjet", "dymdhet", "trembëdhjet", "tremdhet",
	"katërmbëdhjet", "katermdhet", "pesëmbëdhjet", "gjashtëmbëdhjet", "gjashtmdhet",
	"shtatëmbëdhjet", "shtatmdhet", "tetëmbëdhjet", "tetmdhet", "nëntëmbëdhjet", "ndandmdhet",
	"njëzet", "njizet", "tridhjet", "dyzet", "pesëdhjet", "gjashtëdhjet",
	"shtatëdhjet", "tetëdhjet", "nëntëdhjet", "qind",
}

// englishOrdinals are the number words an English heading uses after its
// label, ordinal or cardinal: "Chapter Three", "Book the First" aside.
var englishOrdinals = map[string]bool{
	"first": true, "second": true, "third": true, "fourth": true, "fifth": true,
	"sixth": true, "seventh": true, "eighth": true, "ninth": true, "tenth": true,
	"eleventh": true, "twelfth": true,
	"one": true, "two": true, "three": true, "four": true, "five": true, "six": true,
	"seven": true, "eight": true, "nine": true, "ten": true, "eleven": true, "twelve": true,
}

var romanNumeral = regexp.MustCompile(`^(?i:M{0,3}(CM|CD|D?C{0,3})(XC|XL|L?X{0,3})(IX|IV|V?I{0,3}))$`)

// isRomanNumeral accepts a roman numeral written in capitals. A lowercase
// "i" is the Albanian article far more often than it is the number one.
func isRomanNumeral(w string) bool {
	return w != "" && w == strings.ToUpper(w) && romanNumeral.MatchString(w)
}

func isArabicNumber(w string) bool {
	if w == "" || len(w) > 4 {
		return false
	}
	for _, r := range w {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func isOrdinalWord(w string) bool {
	lw := strings.ToLower(w)
	if englishOrdinals[lw] {
		return true
	}
	for _, stem := range ordinalStems {
		if strings.HasPrefix(lw, stem) {
			return true
		}
	}
	return false
}

// labelSplit is a heading taken apart.
type labelSplit struct {
	label, ordinal string
	roman          bool
	// rest is where the name starts in the heading's first text node, or
	// the node's length when the heading is only a number.
	rest int
}

// splitLabelOrdinal reads a label and an ordinal off the start of a heading's
// text. The name after them must be set apart by punctuation, or begin with
// a capital, or follow a numeral: "Pjesa e parë e librit" is a name, not a
// number followed by one.
func splitLabelOrdinal(text string, allCaps bool) (labelSplit, bool) {
	words := wordSpans(text)
	if len(words) < 2 {
		return labelSplit{}, false
	}
	label := text[words[0][0]:words[0][1]]
	if !divisionLabels[strings.ToLower(label)] {
		return labelSplit{}, false
	}

	ordStart, ordEnd := -1, -1
	roman, numeral := false, false
	second := text[words[1][0]:words[1][1]]
	switch {
	case len(words) >= 3 && isArticle(second) && isOrdinalWord(text[words[2][0]:words[2][1]]):
		ordStart, ordEnd = words[1][0], words[2][1]
	case len(words) >= 3 && isArticle(second) && isRomanNumeral(text[words[2][0]:words[2][1]]):
		ordStart, ordEnd = words[1][0], words[2][1]
		roman = true
	case isRomanNumeral(second):
		ordStart, ordEnd = words[1][0], words[1][1]
		roman = true
	case isArabicNumber(second):
		ordStart, ordEnd = words[1][0], words[1][1]
		numeral = true
	case isOrdinalWord(second):
		ordStart, ordEnd = words[1][0], words[1][1]
	default:
		return labelSplit{}, false
	}
	// The label and the ordinal must be the whole of the words before it.
	if strings.TrimSpace(text[words[0][1]:ordStart]) != "" {
		return labelSplit{}, false
	}

	after := text[ordEnd:]
	trimmed := strings.TrimLeft(after, " \t ")
	rest := len(text) - len(trimmed)
	switch {
	case trimmed == "":
	case strings.ContainsRune(".:–—-", firstRune(trimmed)):
		sep := strings.TrimLeft(trimmed, ".:–—- \t ")
		rest = len(text) - len(sep)
	case !allCaps && unicode.IsUpper(firstRune(trimmed)):
	case allCaps && (roman || numeral):
		// In capitals a name cannot announce itself with a capital, but a
		// numeral cannot run on into one either: "KREU II FILLIMI".
	default:
		return labelSplit{}, false
	}
	return labelSplit{
		label:   label,
		ordinal: text[ordStart:ordEnd],
		roman:   roman,
		rest:    rest,
	}, true
}

func isArticle(w string) bool {
	switch strings.ToLower(w) {
	case "i", "e", "të":
		return true
	}
	return false
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

// wordSpans returns the byte ranges of the space-separated words in s.
func wordSpans(s string) [][2]int {
	var out [][2]int
	start := -1
	for i, r := range s {
		space := unicode.IsSpace(r) || r == ' '
		edge := strings.ContainsRune(".:–—-", r) && start >= 0
		switch {
		case (space || edge) && start >= 0:
			out = append(out, [2]int{start, i})
			start = -1
		case !space && !edge && start < 0 && !strings.ContainsRune(".:–—-", r):
			start = i
		}
	}
	if start >= 0 {
		out = append(out, [2]int{start, len(s)})
	}
	return out
}

// splitDivisionLabels marks the label and ordinal of every numbered division,
// then folds a heading that was only a number into the name that follows it.
func splitDivisionLabels(d *Document) {
	for _, s := range d.AllSections() {
		splitSectionLabel(s)
		foldNameHeading(s)
	}
	d.Sections = foldNumberOnlySections(d.Sections)
	for _, s := range d.Sections {
		s.Children = foldNumberOnlySections(s.Children)
	}
}

// splitSectionLabel takes the label and ordinal out of a division's title.
// It acts only when both sit in the title's first run of plain text; a
// number half in italics is left as the author set it.
func splitSectionLabel(s *Section) {
	if len(s.Title) == 0 || len(s.Label) > 0 || len(s.Ordinal) > 0 || s.Kind == nil || s.Kind.Display {
		return
	}
	t, ok := s.Title[0].(*Text)
	if !ok {
		return
	}
	text := t.Value
	sp, ok := splitLabelOrdinal(text, isAllCaps(InlineText(s.Title)))
	if !ok {
		return
	}
	s.Label = []Inline{&Text{Value: sp.label}}
	s.Ordinal = []Inline{&Text{Value: sp.ordinal}}
	s.OrdinalRoman = sp.roman
	rest := text[sp.rest:]
	var title []Inline
	if rest != "" {
		title = append(title, &Text{Value: rest})
	}
	title = append(title, s.Title[1:]...)
	s.Title = trimInlineSpace(title)
}

// foldNameHeading takes a numbered division's name from the heading that
// opens it, when the division's own heading was only its number: Heading 1
// "Kapitulli i parë" followed by Heading 2 "Fillimi".
func foldNameHeading(s *Section) {
	if len(s.Label)+len(s.Ordinal) == 0 || len(s.Title) > 0 || len(s.Blocks) == 0 {
		return
	}
	h, ok := s.Blocks[0].(*Heading)
	if !ok {
		return
	}
	s.Title = h.Content
	if len(s.Subtitle) == 0 {
		s.Subtitle = h.Subtitle
	}
	s.Blocks = s.Blocks[1:]
}

// foldNumberOnlySections merges a division that is nothing but its number
// into the division after it, when that one has a name and no number: two
// Heading 1 paragraphs, "KREU I" and "Fillimi", are one chapter.
func foldNumberOnlySections(ss []*Section) []*Section {
	var out []*Section
	for i := 0; i < len(ss); i++ {
		s := ss[i]
		numberOnly := len(s.Label)+len(s.Ordinal) > 0 && len(s.Title) == 0 &&
			len(s.Blocks) == 0 && len(s.Children) == 0
		if numberOnly && i+1 < len(ss) {
			next := ss[i+1]
			if next.Kind == s.Kind && len(next.Label)+len(next.Ordinal) == 0 && len(next.Title) > 0 {
				next.Label, next.Ordinal, next.OrdinalRoman = s.Label, s.Ordinal, s.OrdinalRoman
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

// divisionNavText is a division's entry in the table of contents: "Kreu II:
// Fillimi i Komitetit", or the name alone. A full stop closing the heading
// is the heading's typography and stays out of the contents. A poem whose
// title is an ornament, "* * *", is listed by its first line, the way an
// untitled poem is known, and a chapter or a poem with no title at all by
// its first sentence or its first line. The rest of a division after its
// opening page goes by the division's name.
func divisionNavText(s *Section) string {
	if s.Continues != nil {
		return divisionNavText(s.Continues)
	}
	number := strings.TrimSpace(InlineText(s.Label) + " " + InlineText(s.Ordinal))
	name := InlineText(s.Title)
	if name != "" && strings.IndexFunc(name, unicode.IsLetter) < 0 {
		if line := firstVerseLine(s.Blocks); line != "" {
			name = line
		}
	}
	if number == "" && name == "" && s.Kind != nil && s.Kind.Repeatable {
		name = openingSentence(s.Blocks)
	}
	var out string
	switch {
	case number != "" && name != "":
		out = strings.TrimRight(number, ".") + ": " + name
	case number != "":
		out = number
	default:
		out = name
	}
	return strings.TrimRight(out, ".")
}

// soleText is the division that holds a book's whole text when the book has
// no chapters: the only division of the body, with no title. The contents
// list it under the book's title, not under its first sentence, which would
// name a passage and not the book.
func soleText(sections []*Section) *Section {
	var body *Section
	for _, s := range sections {
		if s.Kind == nil || s.Kind.Matter != MatterBody {
			continue
		}
		if body != nil || len(s.Title) > 0 || len(s.Children) > 0 || s.Kind.ID != "chapter" {
			return nil
		}
		body = s
	}
	return body
}

// navSentenceChars is the longest a first sentence stands in the contents
// whole. A longer one is cut at a word, with an ellipsis.
const navSentenceChars = 64

// openingSentence is the first sentence of a division's text, or the first
// line of the poem it opens with: how the contents lists a division with no
// title. A sentence set over several lines, as on a page set apart, is read
// across them.
func openingSentence(blocks []Block) string {
	var text string
	var read func(blocks []Block) bool
	read = func(blocks []Block) bool {
		for _, b := range blocks {
			switch v := b.(type) {
			case *Verse:
				if text == "" {
					text = firstVerseLine([]Block{v})
				}
				return true
			case *Quote:
				if read(v.Blocks) {
					return true
				}
			case *Paragraph:
				line := InlineText(v.Content)
				if line == "" {
					continue
				}
				text = strings.TrimSpace(text + " " + line)
				if end := sentenceEnd(text); end >= 0 {
					text = text[:end]
					return true
				}
				if utf8.RuneCountInString(text) > navSentenceChars {
					return true
				}
			}
		}
		return false
	}
	read(blocks)
	return shortenNavText(text)
}

// sentenceEnd is where the first sentence of s ends, after its closing
// mark and any quotation mark closing with it, or -1. A full stop after a
// lone capital is an initial's, and a mark the next word goes on from in
// small letters, "p.sh. një", ends nothing.
func sentenceEnd(s string) int {
	runes := []rune(s)
	for i, r := range runes {
		if !strings.ContainsRune(".!?…", r) {
			continue
		}
		if r == '.' && i > 0 && unicode.IsUpper(runes[i-1]) && (i == 1 || !unicode.IsLetter(runes[i-2])) {
			continue
		}
		j := i + 1
		for j < len(runes) && strings.ContainsRune("”’»\"')]", runes[j]) {
			j++
		}
		if j < len(runes) && !unicode.IsSpace(runes[j]) {
			continue
		}
		next := j
		for next < len(runes) && (unicode.IsSpace(runes[next]) || runes[next] == '\u2060') {
			next++
		}
		if next < len(runes) && unicode.IsLower(runes[next]) {
			continue
		}
		return len(string(runes[:j]))
	}
	return -1
}

// shortenNavText cuts a contents entry longer than navSentenceChars at the
// last word that fits, never at a space the typography keeps unbroken.
func shortenNavText(s string) string {
	runes := []rune(s)
	if len(runes) <= navSentenceChars {
		return s
	}
	cut := strings.LastIndex(string(runes[:navSentenceChars+1]), " ")
	if cut <= 0 {
		return s
	}
	return strings.TrimRight(s[:cut], " ,;:–—\u00a0") + "…"
}

// firstVerseLine is the first line of the first stanza among blocks.
func firstVerseLine(blocks []Block) string {
	for _, b := range blocks {
		if v, ok := b.(*Verse); ok && len(v.Stanzas) > 0 && len(v.Stanzas[0]) > 0 {
			return strings.TrimRight(InlineText(v.Stanzas[0][0].Content), ",;:")
		}
	}
	return ""
}
