package ebook

import (
	"fmt"
	"strings"
)

// Generated pages carry text, and the text has to be in the book's language.
// Albanian is first class because Kolibër's catalogue is Albanian; English is
// the fallback for everything else. A book in a third language gets English
// furniture around its own text, which is honest, and better than Albanian
// furniture the reader cannot read.

type localeStrings struct {
	code string

	// Page titles.
	Cover         string
	TitlePage     string
	Imprint       string
	Dedication    string
	Endnotes      string
	Contents      string
	Landmarks     string
	Illustrations string
	PageLabel     string
	PageList      string

	// Imprint labels.
	PublishedBy    string
	CopyrightLabel string
	AllRights      string
	ISBNLabel      string

	// Contributor labels, used on the title page and the rights page.
	TranslatedBy  string
	EditedBy      string
	IllustratedBy string
	CoverBy       string

	// The rights page.
	DigitalEdition string
	FirstPublished string
	// FirstPublishedBy names the publisher of an earlier edition.
	FirstPublishedBy string

	// Accessibility.
	AccessibilitySummary    string
	FXLAccessibilitySummary string

	// Alt text for generated imagery.
	CoverAlt string

	// Endnote backlink label, read out by screen readers.
	BackToText string

	// Default section titles, used when a division carries no heading of
	// its own.
	sectionTitles map[string]string
}

func newLocale(language string) *localeStrings {
	switch languageBase(language) {
	case "sq":
		return &localeStrings{
			code:          "sq",
			Cover:         "Kopertina",
			TitlePage:     "Faqja e titullit",
			Imprint:       "Të dhënat e botimit",
			Dedication:    "Dedikimi",
			Endnotes:      "Shënime",
			Contents:      "Përmbajtja",
			Landmarks:     "Pikat e referimit",
			Illustrations: "Lista e ilustrimeve",
			PageLabel:     "Faqja",
			PageList:      "Lista e faqeve",

			PublishedBy:    "Botuar nga",
			CopyrightLabel: "Të drejtat e autorit",
			AllRights:      "Të gjitha të drejtat e rezervuara.",
			ISBNLabel:      "ISBN",

			TranslatedBy:  "Përkthyer nga",
			EditedBy:      "Redaktuar nga",
			IllustratedBy: "Ilustruar nga",
			CoverBy:       "Kopertina",

			DigitalEdition:   "Botim digjital",
			FirstPublished:   "Botuar për herë të parë",
			FirstPublishedBy: "Botuar për herë të parë nga",

			AccessibilitySummary:    "Ky botim ka strukturë semantike, navigim strukturor dhe rend leximi logjik.",
			FXLAccessibilitySummary: "Ky botim është me faqosje fikse (pre-paginated) me navigim sipas faqeve.",
			CoverAlt:                "Kopertina e librit",
			BackToText:              "Kthehu te teksti",

			sectionTitles: map[string]string{
				"halftitlepage":     "Gjysmëtitulli",
				"dedication":        "Dedikimi",
				"epigraph":          "Epigrafi",
				"foreword":          "Parathënie",
				"preface":           "Parathënia e autorit",
				"introduction":      "Hyrje",
				"dramatis-personae": "Personazhet",
				"part":              "Pjesë",
				"prologue":          "Prologu",
				"chapter":           "Kapitull",
				"poem":              "Poezi",
				"epilogue":          "Epilogu",
				"conclusion":        "Përfundim",
				"afterword":         "Pasthënie",
				"appendix":          "Shtojcë",
				"glossary":          "Fjalorth",
				"bibliography":      "Bibliografia",
				"index":             "Tregues",
				"acknowledgments":   "Falënderime",
				"note-on-the-text":  "Shënim mbi tekstin",
				"cover":             "Kopertina",
				"titlepage":         "Faqja e titullit",
				"imprint":           "Të dhënat e botimit",
				"colophon":          "Kolofoni",
				"endnotes":          "Shënime",
				"loi":               "Lista e ilustrimeve",
			},
		}
	default:
		return &localeStrings{
			code:          "en",
			Cover:         "Cover",
			TitlePage:     "Title Page",
			Imprint:       "Imprint",
			Dedication:    "Dedication",
			Endnotes:      "Endnotes",
			Contents:      "Contents",
			Landmarks:     "Landmarks",
			Illustrations: "List of Illustrations",
			PageLabel:     "Page",
			PageList:      "Page List",

			PublishedBy:    "Published by",
			CopyrightLabel: "Copyright",
			AllRights:      "All rights reserved.",
			ISBNLabel:      "ISBN",

			TranslatedBy:  "Translated by",
			EditedBy:      "Edited by",
			IllustratedBy: "Illustrated by",
			CoverBy:       "Cover",

			DigitalEdition:   "Digital edition",
			FirstPublished:   "First published",
			FirstPublishedBy: "First published by",

			AccessibilitySummary:    "This publication has semantic structure, structural navigation, and a logical reading order.",
			FXLAccessibilitySummary: "This is a fixed-layout (pre-paginated) publication with page navigation.",
			CoverAlt:                "The book cover",
			BackToText:              "Back to text",

			sectionTitles: map[string]string{
				"halftitlepage":     "Half Title",
				"dedication":        "Dedication",
				"epigraph":          "Epigraph",
				"foreword":          "Foreword",
				"preface":           "Preface",
				"introduction":      "Introduction",
				"dramatis-personae": "Dramatis Personae",
				"part":              "Part",
				"prologue":          "Prologue",
				"chapter":           "Chapter",
				"poem":              "Poem",
				"epilogue":          "Epilogue",
				"conclusion":        "Conclusion",
				"afterword":         "Afterword",
				"appendix":          "Appendix",
				"glossary":          "Glossary",
				"bibliography":      "Bibliography",
				"index":             "Index",
				"acknowledgments":   "Acknowledgments",
				"note-on-the-text":  "A Note on the Text",
				"cover":             "Cover",
				"titlepage":         "Title Page",
				"imprint":           "Imprint",
				"colophon":          "Colophon",
				"endnotes":          "Endnotes",
				"loi":               "List of Illustrations",
			},
		}
	}
}

// ContentsTitle is the table of contents heading for a book in language, for
// navigation documents generated outside this package.
func ContentsTitle(language string) string {
	return newLocale(language).Contents
}

func (l *localeStrings) sectionTitle(kindID string) string {
	if t, ok := l.sectionTitles[kindID]; ok {
		return t
	}
	return ""
}

// priorEditionPrefix returns the opening phrase for the nth prior edition
// (1-based): "Botuar për herë të parë nga" / "First published by" for the
// first, then "Botimi i dytë nga" / "Second edition by", and so on.
func (l *localeStrings) priorEditionPrefix(n int) string {
	if n <= 1 {
		return l.FirstPublishedBy
	}
	if l.code == "sq" {
		if n <= len(sqEditionOrdinals) {
			return "Botimi " + sqEditionOrdinals[n-1] + " nga"
		}
		suffix := "të"
		if n%10 == 4 && n%100 != 14 {
			suffix = "t"
		}
		return fmt.Sprintf("Botimi i %d-%s nga", n, suffix)
	}
	if n <= len(enEditionOrdinals) {
		return enEditionOrdinals[n-1] + " edition by"
	}
	return fmt.Sprintf("%d%s edition by", n, enOrdinalSuffix(n))
}

var sqEditionOrdinals = [...]string{
	"i parë",
	"i dytë",
	"i tretë",
	"i katërt",
	"i pestë",
	"i gjashtë",
	"i shtatë",
	"i tetë",
	"i nëntë",
	"i dhjetë",
}

var enEditionOrdinals = [...]string{
	"First",
	"Second",
	"Third",
	"Fourth",
	"Fifth",
	"Sixth",
	"Seventh",
	"Eighth",
	"Ninth",
	"Tenth",
}

func enOrdinalSuffix(n int) string {
	if n%100 >= 11 && n%100 <= 13 {
		return "th"
	}
	switch n % 10 {
	case 1:
		return "st"
	case 2:
		return "nd"
	case 3:
		return "rd"
	default:
		return "th"
	}
}

// languageBase reduces a BCP-47 tag to its primary subtag.
func languageBase(language string) string {
	language = strings.ToLower(strings.TrimSpace(language))
	if i := strings.IndexAny(language, "-_"); i >= 0 {
		language = language[:i]
	}
	return language
}
