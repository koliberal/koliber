package ebook

import (
	"strings"
	"unicode"
)

// Headings typed in capitals.
//
// A heading in full capitals is display typography, not orthography: the
// author would write the same words in ordinary case in a sentence. Carried
// into the book, the capitals reach the table of contents, and a screen
// reader spells an all-capitals word out letter by letter. So a heading with
// no lowercase letter at all is set the way a sentence is: a capital to open
// it and after a full stop inside it, everything else in lowercase. A roman
// numeral numbering the heading stays in capitals. A heading in mixed case is
// the author's own casing and is never touched.
//
// Lowercasing everything else would also lowercase names and acronyms, which
// is what the classics pipeline accepts and a publisher's book cannot: "Koha e
// vëllazërisë Mao Ce Dun" must not lose its capitals. The book itself knows
// how those words are written, because it writes them in its running text.
// A word the book writes in capitals mid-sentence (CIA, NATO, SHBA, UÇK)
// keeps its capitals; a word it capitalises where no sentence begins (Mao,
// Tirana) keeps its initial capital. Everything the book only writes in
// lowercase, or never writes at all, is lowercased.

// casingEvidence counts how the book's running text writes each word.
type casingEvidence struct {
	// upper counts a word written entirely in capitals inside text that is
	// not itself all capitals.
	upper map[string]int
	// title counts a word capitalised where no sentence begins.
	title map[string]int
	// lower counts a word written entirely in lowercase.
	lower map[string]int
}

func collectCasingEvidence(d *Document) *casingEvidence {
	ev := &casingEvidence{upper: map[string]int{}, title: map[string]int{}, lower: map[string]int{}}
	for _, s := range d.AllSections() {
		ev.scanBlocks(s.Blocks)
	}
	for _, n := range d.Notes {
		ev.scanBlocks(n.Blocks)
	}
	return ev
}

// scanBlocks reads the running text, leaving headings out: they are display
// lines, and what is being learned is how the book writes words in prose.
func (ev *casingEvidence) scanBlocks(blocks []Block) {
	for _, b := range blocks {
		switch v := b.(type) {
		case *Paragraph:
			ev.scanText(runningText(v.Content))
		case *Cite:
			ev.scanText(runningText(v.Content))
		case *Quote:
			ev.scanBlocks(v.Blocks)
		case *Verse:
			for _, st := range v.Stanzas {
				for _, ln := range st {
					ev.scanText(runningText(ln.Content))
				}
			}
		case *List:
			for _, item := range v.Items {
				ev.scanBlocks(item)
			}
		case *Table:
			for _, r := range append(append([]TableRow{}, v.Head...), v.Body...) {
				for _, c := range r.Cells {
					ev.scanBlocks(c.Blocks)
				}
			}
		case *Figure:
			ev.scanText(runningText(v.Caption))
		}
	}
}

// runningText flattens inline content with its line breaks kept, since a
// line break starts a line as a full stop starts a sentence.
func runningText(content []Inline) string {
	var b strings.Builder
	var walk func([]Inline)
	walk = func(cs []Inline) {
		for _, in := range cs {
			switch v := in.(type) {
			case *Text:
				b.WriteString(v.Value)
			case *Styled:
				walk(v.Content)
			case *Link:
				walk(v.Content)
			case *LineBreak:
				b.WriteString("\n")
			}
		}
	}
	walk(content)
	return b.String()
}

func (ev *casingEvidence) scanText(text string) {
	// Text with no lowercase letter at all is display type itself, and says
	// nothing about how any word in it is written.
	if strings.IndexFunc(text, unicode.IsLower) < 0 {
		return
	}
	opens := true
	for _, line := range strings.Split(text, "\n") {
		opens = true
		for _, word := range strings.Fields(line) {
			runs := letterRuns(word)
			for i, run := range runs {
				key := strings.ToLower(run)
				n := len([]rune(run))
				switch {
				case n >= 2 && isAllCaps(run):
					ev.upper[key]++
				case unicode.IsUpper(firstRune(run)) && (n == 1 || !strings.ContainsFunc(run[len(string(firstRune(run))):], unicode.IsUpper)):
					// A capital opening a sentence says nothing about the
					// word; one anywhere else says it is a name.
					if !(opens && i == 0) {
						ev.title[key]++
					}
				case !strings.ContainsFunc(run, unicode.IsUpper):
					ev.lower[key]++
				}
			}
			if len(runs) > 0 {
				opens = endsSentence(word, true)
			}
		}
	}
}

// letterRuns splits a word into its runs of letters: "SHBA-të" is "SHBA" and
// "të", "t’i" is "t" and "i".
func letterRuns(word string) []string {
	var out []string
	start := -1
	for i, r := range word {
		letter := unicode.IsLetter(r) || unicode.Is(unicode.Mn, r)
		switch {
		case letter && start < 0:
			start = i
		case !letter && start >= 0:
			out = append(out, word[start:i])
			start = -1
		}
	}
	if start >= 0 {
		out = append(out, word[start:])
	}
	return out
}

// endsSentence reports whether a word closes a sentence, looking past
// closing quotation marks and brackets. withColon counts a colon as a close
// too, which is right when gathering evidence: speech after a colon opens
// with a capital that says nothing about the word.
func endsSentence(word string, withColon bool) bool {
	w := strings.TrimRight(word, "»”“\"'’)]⁠ ")
	if w == "" {
		return false
	}
	switch []rune(w)[len([]rune(w))-1] {
	case '.', '!', '?', '…':
		return true
	case ':':
		return withColon
	}
	return false
}

// isAllCaps reports whether text has letters and none of them is lowercase.
func isAllCaps(text string) bool {
	letters := 0
	for _, r := range text {
		if unicode.IsLower(r) {
			return false
		}
		if unicode.IsLetter(r) {
			letters++
		}
	}
	return letters >= 2
}

// recaseDisplayCapitals sets every heading typed in capitals in sentence case.
func recaseDisplayCapitals(d *Document) {
	ev := collectCasingEvidence(d)
	for _, s := range d.AllSections() {
		s.Label = ev.recase(s.Label)
		s.Ordinal = recaseOrdinal(s.Ordinal)
		s.Title = ev.recase(s.Title)
		s.Subtitle = ev.recase(s.Subtitle)
		for _, b := range s.Blocks {
			if h, ok := b.(*Heading); ok {
				h.Content = ev.recase(h.Content)
				h.Subtitle = ev.recase(h.Subtitle)
			}
		}
	}
}

// recaseOrdinal sets "I PARË" as "i parë". The ordinal continues the label
// rather than opening anything, so it is lowercase throughout, and a roman
// numeral keeps its capitals. A numeral is the ordinal's last word: the "I"
// of "I PARË" is the article before the ordinal written out.
func recaseOrdinal(content []Inline) []Inline {
	if !isAllCaps(InlineText(content)) {
		return content
	}
	nodes := collectTextNodes(content)
	for n, t := range nodes {
		words := strings.Split(t.Value, " ")
		for i, w := range words {
			last := n == len(nodes)-1 && strings.TrimSpace(strings.Join(words[i+1:], "")) == ""
			if !(last && isRomanNumeral(strings.Trim(w, ".,:;"))) {
				words[i] = strings.ToLower(w)
			}
		}
		t.Value = strings.Join(words, " ")
	}
	return content
}

// recase sets one heading in capitals in sentence case. The heading's words
// are read across its text nodes, so a word half in italics is still one
// word, and each letter is written back where it came from.
func (ev *casingEvidence) recase(content []Inline) []Inline {
	if !isAllCaps(InlineText(content)) {
		return content
	}
	texts, cs := cellsOf(content)
	if len(texts) == 0 {
		return content
	}

	// The words, as index ranges into the cells.
	var words [][2]int
	start := -1
	for i, c := range cs {
		space := isInlineSpace(c.r) || c.r == '\n'
		switch {
		case space && start >= 0:
			words = append(words, [2]int{start, i})
			start = -1
		case !space && start < 0:
			start = i
		}
	}
	if start >= 0 {
		words = append(words, [2]int{start, len(cs)})
	}

	opens := true
	name := false
	for wi, w := range words {
		reading := cellString(cs[w[0]:w[1]])
		// A roman numeral numbering the heading stays in capitals: the
		// last word, or the first when a full stop closes it ("III. Mendia").
		roman := isRomanNumeral(strings.Trim(reading, ".,:;!?’'"))
		if roman && (wi == len(words)-1 || (wi == 0 && strings.HasSuffix(reading, "."))) {
			opens = endsSentence(reading, false)
			continue
		}
		first := true
		for i := w[0]; i < w[1]; {
			if !isLetterRune(cs[i].r) {
				i++
				continue
			}
			j := i
			for j < w[1] && isLetterRune(cs[j].r) {
				j++
			}
			name = ev.recaseRun(cs[i:j], opens && first, name && first)
			first = false
			i = j
		}
		if !first {
			opens = endsSentence(reading, false)
		}
	}

	for i, t := range texts {
		t.Value = textOfNode(cs, i)
	}
	return content
}

// recaseRun decides one run of letters, and reports whether it is a name.
// afterName is set when the word before is a name: a word the book never
// writes goes on that name, "EDGAR ALLAN POE" a writer the book names only
// in the heading.
func (ev *casingEvidence) recaseRun(run []cell, opens, afterName bool) bool {
	word := cellString(run)
	key := strings.ToLower(word)
	n := len(run)
	up, ti, lo := ev.upper[key], ev.title[key], ev.lower[key]
	switch {
	case n >= 2 && up > 0 && up >= ti+lo:
		// An acronym: the book writes it in capitals.
		return false
	case n >= 2 && isRomanNumeral(word) && ti == 0 && lo == 0:
		// A roman numeral the book never writes as a word: "LUFTA E II
		// BOTËRORE". "DI" is a numeral in form and a verb in the text,
		// and the text decides.
		return false
	case ti > 0 && ti >= lo, afterName && up+ti+lo == 0, opens:
		// A name, or the word opening the heading.
		for k := range run {
			if k == 0 {
				run[k].r = unicode.ToUpper(run[k].r)
			} else {
				run[k].r = unicode.ToLower(run[k].r)
			}
		}
		finalSigma(run)
		return (ti > 0 && ti >= lo) || (afterName && up+ti+lo == 0)
	default:
		for k := range run {
			run[k].r = unicode.ToLower(run[k].r)
		}
		finalSigma(run)
		return false
	}
}

// finalSigma writes the sigma that ends a Greek word in lowercase as the
// final form: "ΝΙΚΟΛΑΟΣ" is "Νικολαος", where a lowercasing one letter at a
// time gives "Σεφερησ".
func finalSigma(run []cell) {
	if n := len(run); n >= 2 && run[n-1].r == 'σ' {
		run[n-1].r = 'ς'
	}
}

func isLetterRune(r rune) bool { return unicode.IsLetter(r) || unicode.Is(unicode.Mn, r) }

func cellString(cs []cell) string {
	var b strings.Builder
	for _, c := range cs {
		b.WriteRune(c.r)
	}
	return b.String()
}

// collectTextNodes returns every text node under a run, in reading order,
// skipping code.
func collectTextNodes(content []Inline) []*Text {
	texts, _ := cellsOf(content)
	return texts
}
