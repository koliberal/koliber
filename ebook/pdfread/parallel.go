package pdfread

// Parallel texts.
//
// A bilingual edition sets a text and its translation on facing pages: one
// language on every left-hand page, the other on every right-hand page, each
// page the counterpart of the one it faces. Read in page order, the two
// languages take turns page by page, and a poem that runs over a page is cut
// in two by its own translation. Read the way the book is meant to be read,
// each language is a text of its own: the right-hand pages in order are one,
// the left-hand pages in order the other.
//
// So a spread of the two languages is read as two streams. Each stream is cut
// into its pieces where a title begins one, and each piece in the book's own
// language is followed by the piece on the facing page, its translation.
//
// Pages that are not one language facing the other, such as a part's title
// page carrying the part's name in both languages opposite a blank page, are
// read once, in order.

import "strings"

type parallel struct {
	// lang is the language of the left-hand and of the right-hand pages,
	// by page parity.
	lang [2]string
	// own is the parity of the pages in the book's own language.
	own int
	// spread marks the pages read as parallel text.
	spread map[int]bool
}

// parallelPlan finds whether the book sets its own language and another on
// facing pages, and which pages it does so on. When the publisher named the
// book's other languages, those are the ones looked for; otherwise each
// language the reader can tell apart from the book's own is tried, and the
// pages say which, if any, faces it.
func (r *reader) parallelPlan(pages []*pdfPage) *parallel {
	if len(r.hints.Languages) == 0 {
		return nil
	}
	others := r.hints.Languages[1:]
	if len(others) == 0 {
		others = knownLanguages()
	}
	own := r.hints.Languages[0]
	var best *parallel
	for _, other := range others {
		if base(other) == base(own) {
			continue
		}
		if plan := r.parallelIn(pages, []string{own, other}); plan != nil && (best == nil || len(plan.spread) > len(best.spread)) {
			best = plan
		}
	}
	return best
}

// parallelIn finds whether the book sets the two languages, its own first,
// on facing pages.
func (r *reader) parallelIn(pages []*pdfPage, langs []string) *parallel {
	byNumber := map[int]*pdfPage{}
	lang := map[int]string{}
	for _, p := range pages {
		byNumber[p.Number] = p
		lang[p.Number] = detectLanguage(pageText(r.contentLines(p)), langs)
	}

	// A spread is a left-hand page and the right-hand page after it.
	type spread struct{ left, right *pdfPage }
	var spreads []spread
	for _, p := range pages {
		if p.Number%2 == 0 && byNumber[p.Number+1] != nil {
			spreads = append(spreads, spread{p, byNumber[p.Number+1]})
		}
	}

	// The two languages face each other the same way round on every spread
	// that carries both.
	votes := map[[2]string]int{}
	both := 0
	for _, s := range spreads {
		l, rt := lang[s.left.Number], lang[s.right.Number]
		if l != "" && rt != "" && l != rt {
			votes[[2]string{l, rt}]++
			both++
		}
	}
	var way [2]string
	for k, n := range votes {
		if n > votes[way] {
			way = k
		}
	}
	if votes[way] < 3 || votes[way]*10 < both*8 || (way[0] != langs[0] && way[1] != langs[0]) {
		return nil
	}

	plan := &parallel{lang: way, spread: map[int]bool{}}
	if way[1] != langs[0] {
		plan.own = 0
	} else {
		plan.own = 1
	}
	for _, s := range spreads {
		l, rt := lang[s.left.Number], lang[s.right.Number]
		if len(r.contentLines(s.left)) == 0 || len(r.contentLines(s.right)) == 0 {
			continue
		}
		if (l != "" && l != way[0]) || (rt != "" && rt != way[1]) || (l == "" && rt == "") {
			continue
		}
		plan.spread[s.left.Number] = true
		plan.spread[s.right.Number] = true
	}
	return plan
}

// readParallel reads the book's pages with the spreads of the two languages
// read as two streams and paired.
func (r *reader) readParallel(pages []*pdfPage, plan *parallel) {
	for i := 0; i < len(pages); {
		if !plan.spread[pages[i].Number] {
			r.readPage(pages[i])
			i++
			continue
		}
		j := i
		for j < len(pages) && plan.spread[pages[j].Number] {
			j++
		}
		r.close()
		own := r.readStream(pages[i:j], plan.own)
		other := r.readStream(pages[i:j], 1-plan.own)
		for k := range other {
			other[k].Lang = plan.lang[1-plan.own]
		}
		r.blocks = append(r.blocks, r.pair(own, other)...)
		r.rep.ParallelPages += j - i
		i = j
	}
	r.close()
	r.rep.FacingLanguage = plan.lang[1-plan.own]
}

// readStream reads the pages of one parity as a text of their own.
func (r *reader) readStream(pages []*pdfPage, parity int) []Block {
	saved := r.blocks
	r.blocks = nil
	r.lastPage = 0
	r.versePage = false
	for _, p := range pages {
		if p.Number%2 == parity {
			r.readPage(p)
		}
	}
	r.close()
	blocks := r.finish(r.blocks)
	r.blocks = saved
	markUntitledPieces(blocks)
	return blocks
}

// markUntitledPieces marks the start of a piece that has no title: prose
// that opens a page after a poem is not the poem going on, but a new text,
// like a note on the author after the last poem. A poem is verse under its
// own title; verse set inside prose, as examples are, is the prose's.
func markUntitledPieces(blocks []Block) {
	for i := 1; i < len(blocks); i++ {
		b := &blocks[i]
		if b.pageTop && b.Kind == KindParagraph && blocks[i-1].Kind == KindVerse && underTitle(blocks[:i]) {
			b.StartsDivision = true
		}
	}
}

// underTitle reports whether the verse that ends blocks stands directly
// under a title, its stanzas parted by nothing but breaks.
func underTitle(blocks []Block) bool {
	i := len(blocks) - 1
	for i >= 0 && (blocks[i].Kind == KindVerse || blocks[i].Kind == KindBreak) {
		i--
	}
	return i < 0 || blocks[i].Kind == KindHeading
}

// piece is a run of blocks from one title, or one untitled opening, to the
// next.
type piece struct {
	blocks []Block
	page   int
}

func pieces(blocks []Block) []piece {
	var out []piece
	for _, b := range blocks {
		if n := len(out); n == 0 || (b.Kind == KindHeading && b.Level >= 1) || b.StartsDivision {
			out = append(out, piece{page: b.Page})
		}
		n := len(out) - 1
		out[n].blocks = append(out[n].blocks, b)
	}
	return out
}

// pair puts each piece of the book's own language before its translation,
// the piece that begins on the facing page. A piece of the other language
// that faces no piece goes on the translation before it; both kinds of
// stray are reported.
func (r *reader) pair(own, other []Block) []Block {
	ours, theirs := pieces(own), pieces(other)
	// The pieces beginning on each page, in order, so two short poems set on
	// one page each find their own.
	starts := map[int][]int{}
	for i, t := range theirs {
		starts[t.page] = append(starts[t.page], i)
	}
	match := make([]int, len(ours))
	paired := make([]bool, len(theirs))
	seen := map[int]int{}
	for i, o := range ours {
		match[i] = -1
		k := seen[o.page]
		seen[o.page]++
		if f := starts[facing(o.page)]; k < len(f) {
			match[i] = f[k]
			paired[f[k]] = true
		}
	}

	var out []Block
	last := -1
	next := 0
	strays := func(limit int) {
		for ; next < limit; next++ {
			if paired[next] {
				continue
			}
			r.rep.UnpairedPages = append(r.rep.UnpairedPages, theirs[next].page)
			if last >= 0 {
				out[last].Children = append(out[last].Children, theirs[next].blocks...)
				continue
			}
			out = append(out, translationOf(theirs[next]))
			last = len(out) - 1
		}
	}
	for i, o := range ours {
		if match[i] >= 0 {
			strays(match[i])
		}
		out = append(out, o.blocks...)
		if match[i] < 0 {
			r.rep.UnpairedPages = append(r.rep.UnpairedPages, o.page)
			continue
		}
		out = append(out, translationOf(theirs[match[i]]))
		last = len(out) - 1
		if next <= match[i] {
			next = match[i] + 1
		}
	}
	strays(len(theirs))
	return out
}

// translationOf makes a piece of the other language into the translation of
// the piece before it: its title becomes the translation's title, the rest
// its text.
func translationOf(t piece) Block {
	tr := Block{Kind: KindTranslation, Page: t.page, Lang: t.blocks[0].Lang}
	body := t.blocks
	if body[0].Kind == KindHeading {
		tr.Runs = body[0].Runs
		body = body[1:]
	}
	tr.Children = append([]Block(nil), body...)
	if len(tr.Children) > 0 {
		tr.Children[0].StartsDivision = false
	}
	return tr
}

// markPoems marks the title of each piece that is all verse.
func (r *reader) markPoems() {
	for i := range r.blocks {
		h := &r.blocks[i]
		if h.Kind != KindHeading || h.Level < 1 {
			continue
		}
		verse, prose := false, false
		for _, b := range r.blocks[i+1:] {
			if b.Kind == KindHeading || b.Kind == KindTranslation || b.StartsDivision {
				break
			}
			switch b.Kind {
			case KindVerse:
				verse = true
			case KindSubtitle, KindBreak, KindSignature:
			default:
				prose = true
			}
		}
		h.Poem = verse && !prose
	}
}

// facing is the page across the spread from a page.
func facing(page int) int {
	if page%2 == 0 {
		return page + 1
	}
	return page - 1
}

// tagLanguages marks each block of the main text that is set in one of the
// book's other languages. A book in two languages has a few such blocks
// outside its parallel pages: a dedication in both languages, a part's name
// in the other.
func (r *reader) tagLanguages(blocks []Block) {
	if len(r.hints.Languages) == 0 {
		return
	}
	langs := append([]string{}, r.hints.Languages...)
	if facing := r.rep.FacingLanguage; facing != "" && !containsLanguage(langs, facing) {
		langs = append(langs, facing)
	}
	if len(langs) < 2 {
		return
	}
	for i := range blocks {
		b := &blocks[i]
		if b.Kind == KindTranslation || b.Lang != "" {
			continue
		}
		if l := detectLanguage(b.Text(), langs); l != "" && l != langs[0] {
			b.Lang = l
		}
	}
}

func containsLanguage(langs []string, lang string) bool {
	for _, l := range langs {
		if strings.EqualFold(l, lang) {
			return true
		}
	}
	return false
}
