package pdfread

import (
	"sort"
	"strings"
	"unicode"
)

// Telling languages apart.
//
// A bilingual edition sets both languages in the same type, so the page does
// not say which is which; the words do. The question is never "what language
// is this" but only "which of the book's two languages is this", and for that
// the commonest short words of each language are evidence enough: a page of
// Albanian is full of "të", "në" and "dhe", a page of English of "the", "and"
// and "of". Letters a language does not use count too.

// stopwords are the commonest function words of the languages a Kolibër book
// is published in or translated from. Only words that are not also common in
// the others are listed, so a hit is evidence for one language alone.
var stopwords = map[string][]string{
	"sq": {"të", "në", "dhe", "që", "një", "për", "nga", "është", "janë", "ishte", "si", "nuk", "më", "ka", "kur", "se", "ai", "ajo", "unë", "ti", "tij", "saj", "edhe", "por", "mbi", "pas", "tek", "ku", "kjo", "ky", "u", "e"},
	"en": {"the", "and", "of", "to", "in", "is", "was", "that", "with", "for", "you", "it", "he", "she", "his", "her", "my", "your", "are", "were", "on", "at", "by", "this", "from", "not", "but", "have", "had", "which", "when", "there", "their", "an"},
	"it": {"il", "lo", "la", "gli", "le", "di", "che", "non", "per", "una", "sono", "della", "del", "nel", "con", "come", "anche", "più", "e", "si", "se"},
	"fr": {"le", "la", "les", "des", "du", "et", "est", "une", "que", "qui", "dans", "pour", "pas", "sur", "avec", "ce", "il", "elle", "nous", "vous"},
	"de": {"der", "die", "das", "und", "ist", "nicht", "ein", "eine", "zu", "den", "mit", "sich", "auf", "für", "von", "dem", "auch", "es"},
}

// letters are characters only one of the languages writes.
var letters = map[string]string{
	"sq": "ëç",
	"de": "äöüß",
	"fr": "àâæèéêîïôœùûÿ",
	"it": "àèéìòù",
}

// detectLanguage says which of the given languages a text is in, or "" when
// the text is too short or too even to tell.
func detectLanguage(text string, langs []string) string {
	if len(langs) < 2 {
		return ""
	}
	score := map[string]float64{}
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && r != '\''
	})
	sets := map[string]map[string]bool{}
	wordLangs := map[string]int{}
	letterLangs := map[rune]int{}
	for _, l := range langs {
		set := map[string]bool{}
		for _, w := range stopwords[base(l)] {
			if !set[w] {
				set[w] = true
				wordLangs[w]++
			}
		}
		sets[l] = set
		seen := map[rune]bool{}
		for _, r := range letters[base(l)] {
			if !seen[r] {
				seen[r] = true
				letterLangs[r]++
			}
		}
	}
	for _, w := range words {
		if wordLangs[w] != 1 {
			continue
		}
		for _, l := range langs {
			if sets[l][w] {
				score[l]++
			}
		}
	}
	lower := strings.ToLower(text)
	for _, l := range langs {
		for _, r := range letters[base(l)] {
			if letterLangs[r] != 1 {
				continue
			}
			score[l] += 0.5 * float64(strings.Count(lower, string(r)))
		}
		if base(l) == "el" {
			for _, r := range text {
				if unicode.Is(unicode.Greek, r) {
					score[l]++
				}
			}
		}
	}
	best, second := "", ""
	for _, l := range langs {
		switch {
		case best == "" || score[l] > score[best]:
			best, second = l, best
		case second == "" || score[l] > score[second]:
			second = l
		}
	}
	// Two clear signs and twice the evidence of the runner-up, or, in a line
	// too short for two, one sign and none for the other.
	switch {
	case score[best] >= 2 && score[best] >= 2*score[second]:
	case score[best] >= 1 && score[second] == 0:
	default:
		return ""
	}
	return best
}

// knownLanguages are the languages detectLanguage can tell apart.
func knownLanguages() []string {
	out := []string{"el"}
	for l := range stopwords {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

func base(tag string) string {
	if i := strings.IndexAny(tag, "-_"); i > 0 {
		return strings.ToLower(tag[:i])
	}
	return strings.ToLower(tag)
}
