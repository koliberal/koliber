package ebook

import (
	"strings"
	"unicode"
)

// Albanian typography.
//
// The rules are Kolibër's house rules, the same ones its pipeline for the
// classics applies, so a publisher book and a Kolibër classic are set the
// same way.
//
// The pass reads a whole block at a time: a paragraph, a heading, a verse
// line, an attribution. Its text nodes are laid end to end so every rule sees
// the characters on both sides of the one it is deciding, even when an editor
// italicised half a phrase and the neighbour lives in another element. What it
// writes goes back into the node each character came from, so it never moves
// text across markup and never runs inside code.
//
// It is deliberately conservative: it rewrites only punctuation it can
// identify with confidence and leaves anything ambiguous exactly as the editor
// typed it. A typographic pass that guesses is a pass that corrupts books.
//
// It is also idempotent. Running it twice produces the same text as running it
// once, which is what makes it safe to rebuild a book that was already built.

const (
	leftDouble  = '“' // "
	rightDouble = '”' // "
	leftSingle  = '‘' // '
	rightSingle = '’' // ' and the Albanian elision apostrophe
	lowDouble   = '„'
	leftGuill   = '«'
	rightGuill  = '»'
	enDash      = '–'
	emDash      = '—'
	ellipsis    = '…'
	nbsp        = '\u00a0'
	narrowNbsp  = ' '
)

// The invisible characters Standard Ebooks uses to control line breaking. A
// word joiner forbids a break at that point; a hair space is the thinnest
// visible gap.
const (
	wordJoiner = '⁠'
	hairSpace  = ' '
)

// beforeEllipsis is the sequence Standard Ebooks places before every ellipsis
// that does not open a paragraph: a word joiner, a hair space, a word joiner.
// It holds the ellipsis to the word before it while still setting it off.
var beforeEllipsis = string([]rune{wordJoiner, hairSpace, wordJoiner})

// objectMark stands in a block's text for whatever is not text: a note
// reference, an image, a span of code. The rules see that something is
// there, and nothing they do can change it.
const objectMark = '￼'

// gone marks a character a rule has removed, until the rule compacts.
const gone rune = -1

// cell is one character of a block's text and the text node it came from.
// A node of -1 is context: a character the pass may read and must not write,
// such as a line break or the text either side of a run typeset on its own.
type cell struct {
	r    rune
	node int
}

// applyTypography typesets every text node of the manuscript's own divisions
// and notes.
func applyTypography(d *Document) {
	for _, s := range d.AllSections() {
		typesetSection(s)
	}
	for _, n := range d.Notes {
		typesetBlocks(n.Blocks)
	}
}

func typesetSection(s *Section) {
	s.Label = typesetInlines(s.Label)
	s.Ordinal = typesetInlines(s.Ordinal)
	s.Title = typesetInlines(s.Title)
	s.Subtitle = typesetInlines(s.Subtitle)
	typesetBlocks(s.Blocks)
}

// typesetMetadata sets the details that reach the package document and the
// generated pages. The invisible line-breaking characters are left out: a
// catalogue that imports the title should find the words, not joiners
// between them. The pages built from these details get those characters
// when they are typeset as pages.
func typesetMetadata(m *Metadata) {
	m.Title = typesetPlain(m.Title)
	m.Subtitle = typesetPlain(m.Subtitle)
	m.WorkForm = typesetPlain(m.WorkForm)
	m.Description = typesetPlain(m.Description)
	m.Rights = typesetPlain(m.Rights)
	m.Dedication = typesetPlain(m.Dedication)
	m.Publisher = typesetPlain(m.Publisher)
	if len(m.PriorEditions) > 0 {
		editions := make([]PriorEdition, len(m.PriorEditions))
		for i, ed := range m.PriorEditions {
			ed.Publisher = typesetPlain(ed.Publisher)
			editions[i] = ed
		}
		m.PriorEditions = editions
	}
	m.CopyrightHolder = typesetPlain(m.CopyrightHolder)
}

func typesetBlocks(blocks []Block) {
	for _, b := range blocks {
		switch v := b.(type) {
		case *Paragraph:
			v.Content = typesetInlines(v.Content)
		case *Heading:
			v.Content = typesetInlines(v.Content)
			v.Subtitle = typesetInlines(v.Subtitle)
		case *Quote:
			typesetBlocks(v.Blocks)
		case *Cite:
			v.Content = typesetInlines(v.Content)
		case *Verse:
			for si := range v.Stanzas {
				for li := range v.Stanzas[si] {
					v.Stanzas[si][li].Content = typesetInlines(v.Stanzas[si][li].Content)
				}
			}
		case *List:
			for _, item := range v.Items {
				typesetBlocks(item)
			}
		case *Table:
			v.Caption = typesetInlines(v.Caption)
			for _, r := range append(append([]TableRow{}, v.Head...), v.Body...) {
				for _, c := range r.Cells {
					typesetBlocks(c.Blocks)
				}
			}
		case *Figure:
			v.Caption = typesetInlines(v.Caption)
			// Alt text is read aloud, so it gets the same treatment.
			v.Alt = typesetRun(v.Alt, "", "")
		}
	}
}

// typesetInlines typesets a block's inline content in place.
func typesetInlines(content []Inline) []Inline {
	texts, cs := cellsOf(content)
	if len(texts) == 0 {
		return content
	}
	cs = typesetCells(cs, true)
	for i, t := range texts {
		t.Value = textOfNode(cs, i)
	}
	return content
}

// typesetRun typesets one string, reading prev and next as the text either
// side of it.
func typesetRun(s, prev, next string) string {
	return typesetString(s, prev, next, true)
}

// typesetPlain applies the punctuation rules without the invisible
// line-breaking characters.
func typesetPlain(s string) string {
	return typesetString(s, "", "", false)
}

func typesetString(s, prev, next string, breaking bool) string {
	if s == "" {
		return s
	}
	var cs []cell
	for _, r := range prev {
		cs = append(cs, cell{r, -1})
	}
	for _, r := range s {
		cs = append(cs, cell{r, 0})
	}
	for _, r := range next {
		cs = append(cs, cell{r, -1})
	}
	return textOfNode(typesetCells(cs, breaking), 0)
}

func typesetCells(cs []cell, breaking bool) []cell {
	cs = normalizeEllipsis(cs)
	cs = normalizeDashes(cs)
	cs = convertQuotes(cs)
	cs = requote(cs)
	cs = collapseWhitespace(cs)
	if breaking {
		cs = applyBreakingRules(cs)
	}
	return cs
}

// cellsOf lays a block's text nodes end to end. Nodes inside code are
// skipped: their contents are literal.
func cellsOf(content []Inline) ([]*Text, []cell) {
	var texts []*Text
	var cs []cell
	var walk func([]Inline)
	walk = func(in []Inline) {
		for _, n := range in {
			switch v := n.(type) {
			case *Text:
				idx := len(texts)
				texts = append(texts, v)
				for _, r := range v.Value {
					cs = append(cs, cell{r, idx})
				}
			case *Styled:
				if v.Tag == "code" {
					cs = append(cs, cell{objectMark, -1})
					continue
				}
				walk(v.Content)
			case *Link:
				walk(v.Content)
			case *LineBreak:
				cs = append(cs, cell{'\n', -1})
			case *NoteRef, *InlineImage:
				cs = append(cs, cell{objectMark, -1})
			}
		}
	}
	walk(content)
	return texts, cs
}

func textOfNode(cs []cell, node int) string {
	var b strings.Builder
	for _, c := range cs {
		if c.node == node && c.r != gone {
			b.WriteRune(c.r)
		}
	}
	return b.String()
}

func compact(cs []cell) []cell {
	out := cs[:0]
	for _, c := range cs {
		if c.r != gone {
			out = append(out, c)
		}
	}
	return out
}

// isInlineSpace is a space inside a line: ordinary, tab, or non-breaking.
func isInlineSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == nbsp || r == narrowNbsp
}

func isInvisible(r rune) bool { return r == wordJoiner || r == hairSpace }

func isDashRune(r rune) bool { return r == '-' || r == enDash || r == emDash }

// prevIndex is the nearest character before i that is not skipped, or -1.
func prevIndex(cs []cell, i int, skip func(rune) bool) int {
	for j := i - 1; j >= 0; j-- {
		if cs[j].r == gone || skip(cs[j].r) {
			continue
		}
		return j
	}
	return -1
}

// nextIndex is the nearest character after i that is not skipped, or -1.
func nextIndex(cs []cell, i int, skip func(rune) bool) int {
	for j := i + 1; j < len(cs); j++ {
		if cs[j].r == gone || skip(cs[j].r) {
			continue
		}
		return j
	}
	return -1
}

func spaceOrInvisible(r rune) bool { return isInlineSpace(r) || isInvisible(r) }

// normalizeEllipsis turns three periods into the ellipsis character, and four
// into an ellipsis and a full stop. The periods may be typed tight or with a
// single space between them; a longer run is one trailing-off. A block that
// is nothing but a spaced row of dots is a printer's break and is left alone.
func normalizeEllipsis(cs []cell) []cell {
	if isDotRow(cs) {
		return cs
	}
	out := make([]cell, 0, len(cs))
	for i := 0; i < len(cs); {
		if cs[i].r != '.' || cs[i].node < 0 {
			out = append(out, cs[i])
			i++
			continue
		}
		n, last := 0, i
		for j := i; j < len(cs) && cs[j].node >= 0; j++ {
			if cs[j].r == '.' {
				n++
				last = j
				continue
			}
			if cs[j].r == ' ' && j+1 < len(cs) && cs[j+1].r == '.' && cs[j+1].node >= 0 {
				continue
			}
			break
		}
		if n < 3 {
			out = append(out, cs[i:last+1]...)
			i = last + 1
			continue
		}
		out = append(out, cell{ellipsis, cs[i].node})
		if n == 4 {
			out = append(out, cell{'.', cs[last].node})
		}
		i = last + 1
	}
	return out
}

func isDotRow(cs []cell) bool {
	dots, spaced := 0, false
	for i, c := range cs {
		if c.node < 0 {
			continue
		}
		switch {
		case c.r == '.':
			dots++
			if i > 0 && isInlineSpace(cs[i-1].r) && dots > 1 {
				spaced = true
			}
		case isInlineSpace(c.r):
		default:
			return false
		}
	}
	return dots >= 3 && spaced
}

// normalizeDashes applies the house dash rules.
//
//   - Two or more hyphens become an em dash, which is what a typewriter
//     convention meant.
//   - A hyphen or en dash between two numbers is a range: an en dash with no
//     space around it. Only a pair is a range; 978-9928-183 is an ISBN and
//     2026-10-27 a date, and both keep their hyphens.
//   - A hyphen or en dash opening a line and followed by a space opens a
//     line of dialogue or a clause of a list: an em dash.
//   - A hyphen or en dash with a space on both sides is a parenthetical
//     break: an em dash. Albanian sets these with em dashes, and Word's
//     AutoFormat types a spaced en dash in their place.
//   - A hyphen or en dash after a space at the end of a line closes a broken
//     off phrase: an em dash.
//
// A hyphen inside a word is left alone, because that is a real hyphen.
func normalizeDashes(cs []cell) []cell {
	out := make([]cell, 0, len(cs))
	for i := 0; i < len(cs); {
		if cs[i].r == '-' && cs[i].node >= 0 && i+1 < len(cs) && cs[i+1].r == '-' && cs[i+1].node >= 0 {
			j := i
			for j < len(cs) && cs[j].r == '-' && cs[j].node >= 0 {
				j++
			}
			out = append(out, cell{emDash, cs[i].node})
			i = j
			continue
		}
		out = append(out, cs[i])
		i++
	}
	cs = out

	for i := range cs {
		r := cs[i].r
		if cs[i].node < 0 || (r != '-' && r != enDash) {
			continue
		}
		prev := prevIndex(cs, i, spaceOrInvisible)
		next := nextIndex(cs, i, spaceOrInvisible)
		spaceBefore := i > 0 && isInlineSpace(cs[i-1].r)
		spaceAfter := i+1 < len(cs) && isInlineSpace(cs[i+1].r)
		lineStart := prev < 0 || cs[prev].r == '\n'
		lineEnd := next < 0 || cs[next].r == '\n'

		switch {
		case isRange(cs, i, prev, next):
			cs[i].r = enDash
			for j := prev + 1; j < next; j++ {
				if j != i && cs[j].node >= 0 && isInlineSpace(cs[j].r) {
					cs[j].r = gone
				}
			}
		case lineStart && spaceAfter && !lineEnd && opensClause(cs[next].r):
			cs[i].r = emDash
		case spaceBefore && spaceAfter && !lineStart && !lineEnd &&
			cs[prev].r != '|' && !isDashRune(cs[prev].r) && !isDashRune(cs[next].r):
			cs[i].r = emDash
		case spaceBefore && lineEnd && !lineStart &&
			!unicode.IsDigit(cs[prev].r) && !isDashRune(cs[prev].r):
			cs[i].r = emDash
		}
	}
	return compact(cs)
}

// opensClause is what may follow a line-opening dash: not a digit, which
// makes it a minus or a folio, and not another dash.
func opensClause(r rune) bool {
	return !unicode.IsDigit(r) && !isDashRune(r) && !isInlineSpace(r)
}

// isRange decides whether the dash at i joins exactly two numbers.
func isRange(cs []cell, i, prev, next int) bool {
	if prev < 0 || next < 0 || !unicode.IsDigit(cs[prev].r) || !unicode.IsDigit(cs[next].r) {
		return false
	}
	// The number before the dash must not itself hang off a dash.
	j := prev
	for j >= 0 && (unicode.IsDigit(cs[j].r) || cs[j].r == gone) {
		j--
	}
	if j >= 0 && isDashRune(cs[j].r) && j+1 <= prev {
		return false
	}
	// Nor may the number after it lead on to another.
	k := next
	for k < len(cs) && (unicode.IsDigit(cs[k].r) || cs[k].r == gone) {
		k++
	}
	if k+1 < len(cs) && isDashRune(cs[k].r) && unicode.IsDigit(cs[k+1].r) {
		return false
	}
	return true
}

// opensAfter is the set a straight quotation mark opens after. Anything else
// means the mark is closing, whatever direction it was typed.
func opensAfter(r rune) bool {
	switch r {
	case 0, ' ', '\t', '\n', nbsp, narrowNbsp, '(', '[', '{', emDash, enDash, '-', '/',
		wordJoiner, hairSpace, leftDouble, leftSingle, leftGuill:
		return true
	}
	return false
}

// refaceOpensAfter is the set a curly opening mark may legitimately follow.
// A typed “ anywhere else is closing a quotation, and turns to face it: a
// manuscript's quotation marks often face the wrong way at one end, because a
// keyboard's autocorrect guessed and the author never looked.
func refaceOpensAfter(r rune) bool {
	switch r {
	case rightSingle, '\'', lowDouble:
		return true
	}
	return opensAfter(r)
}

// convertQuotes turns straight quotes into the Albanian house marks, and
// turns curly opening marks that stand where a quotation closes.
//
// Primary quotation is the curly double pair, nested quotation the curly
// single pair, per the house rules. The straight apostrophe
// becomes the right single quote, which in Albanian is also the elision mark
// in s'ka and t'i, so it is by far the most common case and must never be
// mistaken for an opening quote. The German low mark „ is never used: a „…“
// pair becomes “…”.
func convertQuotes(cs []cell) []cell {
	// inDouble tracks whether we are inside a double-quoted span, which
	// decides whether a single quote is opening a nested quotation or is an
	// elision.
	inDouble := false
	lowOpen := false
	set := func(i int, r rune) {
		if cs[i].node >= 0 {
			cs[i].r = r
		}
	}
	for i := range cs {
		prev := rune(0)
		if i > 0 {
			prev = cs[i-1].r
		}
		sig := rune(0)
		if j := prevIndex(cs, i, isInvisible); j >= 0 {
			sig = cs[j].r
		}
		switch cs[i].r {
		case '"':
			if opensAfter(prev) {
				set(i, leftDouble)
				inDouble = true
			} else {
				set(i, rightDouble)
				inDouble = false
			}
		case '\'':
			prevIsLetter := unicode.IsLetter(prev)
			nextIsLetter := i+1 < len(cs) && unicode.IsLetter(cs[i+1].r)
			nextIsDigit := i+1 < len(cs) && unicode.IsDigit(cs[i+1].r)
			switch {
			case prevIsLetter && nextIsLetter:
				set(i, rightSingle)
			case nextIsDigit:
				// A year cut short, "vitin '51", "vitet '90": an elision,
				// even inside a quotation.
				set(i, rightSingle)
			case inDouble && opensAfter(prev):
				set(i, leftSingle)
			default:
				// Opening a quotation without an enclosing double is unusual
				// enough that leaving it as an apostrophe is the safer
				// reading.
				set(i, rightSingle)
			}
		case lowDouble:
			if !refaceOpensAfter(sig) {
				set(i, rightDouble)
				inDouble = false
				continue
			}
			set(i, leftDouble)
			lowOpen, inDouble = true, true
		case leftDouble:
			switch {
			case lowOpen:
				// The mark that closes a „…“ pair.
				set(i, rightDouble)
				lowOpen, inDouble = false, false
			case !refaceOpensAfter(sig):
				set(i, rightDouble)
				inDouble = false
			default:
				inDouble = true
			}
		case rightDouble:
			inDouble = false
		case leftGuill:
			if !refaceOpensAfter(sig) {
				set(i, rightGuill)
			}
		}
	}
	return cs
}

// requote recasts guillemets to the modern pair: «…» becomes “…”, and a
// quotation inside it steps down a level, so «Ai tha “po”» becomes
// “Ai tha ‘po’”. The space a French-style setting puts inside the marks goes.
//
// Only double marks are stepped down. The closing single quote and the
// apostrophe are one character, and Albanian is full of elisions, so
// promoting or demoting singles would corrupt the text.
//
// A block holding nothing but » is a ditto mark in a table, not a quotation,
// and keeps it.
func requote(cs []cell) []cell {
	if onlyDittoMarks(cs) {
		return cs
	}
	depth := 0
	set := func(i int, r rune) {
		if cs[i].node >= 0 {
			cs[i].r = r
		}
	}
	for i := range cs {
		switch cs[i].r {
		case leftGuill:
			depth++
			if depth == 1 {
				set(i, leftDouble)
			} else {
				set(i, leftSingle)
			}
			for j := i + 1; j < len(cs) && cs[j].node >= 0 && isInlineSpace(cs[j].r); j++ {
				cs[j].r = gone
			}
		case rightGuill:
			for j := i - 1; j >= 0 && cs[j].node >= 0 && isInlineSpace(cs[j].r); j-- {
				cs[j].r = gone
			}
			if depth <= 1 {
				set(i, rightDouble)
			} else {
				set(i, rightSingle)
			}
			if depth > 0 {
				depth--
			}
		case leftDouble:
			if depth > 0 {
				set(i, leftSingle)
			}
		case rightDouble:
			if depth > 0 {
				set(i, rightSingle)
			}
		}
	}
	return compact(cs)
}

func onlyDittoMarks(cs []cell) bool {
	seen := false
	for _, c := range cs {
		if c.node < 0 {
			continue
		}
		switch {
		case c.r == rightGuill:
			seen = true
		case isInlineSpace(c.r):
		default:
			return false
		}
	}
	return seen
}

// collapseWhitespace removes the double spaces and stray tabs that survive
// every manuscript, without touching the single spaces that carry meaning.
func collapseWhitespace(cs []cell) []cell {
	afterSpace := false
	for i := range cs {
		if cs[i].r != ' ' && cs[i].r != '\t' {
			afterSpace = false
			continue
		}
		if cs[i].node >= 0 {
			if afterSpace {
				cs[i].r = gone
				continue
			}
			cs[i].r = ' '
		}
		afterSpace = true
	}
	return compact(cs)
}

// applyBreakingRules adds the invisible characters that decide where a line
// may break, following the Standard Ebooks manual of style.
//
// None of them is visible. What they do is stop a reading system from
// stranding a dash at the start of a line, or splitting a pair of quotation
// marks, or breaking a line just before an ellipsis. They are the difference
// between text that is merely correct and text that is set.
//
// Every rule is written so that running it twice changes nothing, because a
// book can be rebuilt any number of times.
func applyBreakingRules(cs []cell) []cell {
	out := make([]cell, 0, len(cs)+16)
	last := func() rune {
		if len(out) == 0 {
			return 0
		}
		return out[len(out)-1].r
	}
	// trimSpaces removes ordinary spaces already written, so an inserted
	// joiner sits flush against the word.
	trimSpaces := func() {
		for len(out) > 0 && out[len(out)-1].node >= 0 && (last() == ' ' || last() == '\t') {
			out = out[:len(out)-1]
		}
	}
	textBefore := func() bool {
		for _, c := range out {
			if !isInlineSpace(c.r) && c.r != '\n' {
				return true
			}
		}
		return false
	}

	for i, c := range cs {
		if c.node < 0 {
			out = append(out, c)
			continue
		}
		switch c.r {

		case ellipsis:
			// An ellipsis opening a paragraph is left alone.
			if !textBefore() {
				out = append(out, c)
				continue
			}
			trimSpaces()
			if !endsWithSequence(out, beforeEllipsis) {
				for _, r := range beforeEllipsis {
					out = append(out, cell{r, c.node})
				}
			}
			out = append(out, c)

		case emDash:
			// Keep the dash with the word before it, so it never begins a
			// line on its own. Standard Ebooks sets English em dashes tight
			// and uses a word joiner; Albanian sets a space before the dash
			// in dialogue, and there the same intent means making that space
			// non-breaking. Both end up unbreakable. A dash opening a line
			// has nothing to hold on to.
			switch {
			case !textBefore() || last() == '\n':
			case (last() == ' ' || last() == '\t') && out[len(out)-1].node >= 0:
				out[len(out)-1].r = nbsp
			case last() != wordJoiner && last() != nbsp:
				out = append(out, cell{wordJoiner, c.node})
			}
			out = append(out, c)

		case enDash:
			// A range is one token: neither side may be left alone.
			if textBefore() && last() != wordJoiner && last() != '\n' {
				out = append(out, cell{wordJoiner, c.node})
			}
			out = append(out, c)
			if i+1 < len(cs) && cs[i+1].r != wordJoiner && cs[i+1].r != '\n' {
				out = append(out, cell{wordJoiner, c.node})
			}

		case '&':
			// An ampersand belongs to the words around it.
			trimSpaces()
			if textBefore() && last() != nbsp {
				out = append(out, cell{nbsp, c.node})
			}
			out = append(out, c)

		case leftDouble, rightDouble, leftSingle, rightSingle:
			// Two quotation marks side by side are separated by a hair
			// space, so they do not collide and cannot be split.
			if isQuoteMark(last()) {
				out = append(out, cell{hairSpace, c.node})
			}
			out = append(out, c)

		default:
			out = append(out, c)
		}
	}
	return out
}

func endsWithSequence(cs []cell, seq string) bool {
	rs := []rune(seq)
	if len(cs) < len(rs) {
		return false
	}
	for k, r := range rs {
		if cs[len(cs)-len(rs)+k].r != r {
			return false
		}
	}
	return true
}

func isQuoteMark(r rune) bool {
	switch r {
	case leftDouble, rightDouble, leftSingle, rightSingle:
		return true
	}
	return false
}
