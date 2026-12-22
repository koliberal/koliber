package pdfread

import (
	"strings"
	"testing"
)

// A synthetic collection of poems: each title in capitals, centred at the
// head of its page in the text's own face, the stanzas flush left with a
// line of space between them.

func (p *page) poem(title string, stanzas ...[]string) *page {
	w := float64(len([]rune(title))) * advance
	p.lines = append(p.lines, textLine((left+right)/2-w/2, p.y, 10, "Garamond", title))
	p.y += pitch * 3
	p.stanzas(stanzas...)
	return p
}

func (p *page) stanzas(stanzas ...[]string) *page {
	for i, st := range stanzas {
		if i > 0 {
			p.y += pitch
		}
		for _, l := range st {
			p.lines = append(p.lines, textLine(left, p.y, 10, "Garamond", l))
			p.y += pitch
		}
	}
	return p
}

// preface is a page of justified prose under a centred title, so the book
// has a measure its verse stops short of.
func preface(num int, title string, sentences ...string) *page {
	p := newPage(num)
	w := float64(len([]rune(title))) * advance
	p.lines = append(p.lines, textLine((left+right)/2-w/2, p.y, 10, "Garamond", title))
	p.y += pitch * 3
	for _, s := range sentences {
		p.run(false, s)
	}
	return p
}

var prefaceSq = []string{
	"Ky vëllim mbledh poezitë që kam shkruar gjatë viteve të fundit, në",
	"qytete të ndryshme, por që nuk i kisha mbledhur kurrë në një libër",
	"më parë. Disa janë shkruar në rini, kur ende nuk dija ç’do të thoshte",
	"të botoje, të tjera vetëm pak muaj para se ky libër të dilte. Nuk u",
	"kam vënë datë, por i kam renditur në cikle që lidhen me vendet ku u",
	"shkruan. Lexuesi i kujdesshëm do t’i dallojë këto vende nga drita dhe",
	"nga era që kalon nëpër vargje. Për mua ky është një libër i dashur,",
	"sepse aty janë të gjitha qytetet ku kam jetuar, dhe përkthimi e çon",
	"atë te lexues që nuk e flasin shqipen, të cilët deri tani e kanë",
	"lexuar vetëm në faqet e ndonjë reviste a antologjie të huaj.",
	"Falënderoj përkthyesin dhe botuesin për durimin dhe kujdesin e tyre.",
	"Ua kushtoj këto faqe atyre që lexojnë poezi në heshtje, natën vonë.",
}

func TestVerseKeepsItsLinesAndTitlesStandApart(t *testing.T) {
	p1 := preface(1, "PARATHËNIE", prefaceSq...)
	p2 := newPage(2).poem("TË KAM PRITUR",
		[]string{"Të kam pritur", "edhe sot", "në stacionin e vjetër"},
		[]string{"Nëpër pasthirrmat e mia", "si shtegtime të lodhura shpendësh", "diçka ka humbur"})
	p3 := newPage(3).poem("SA SHPEJT",
		[]string{"Sa shpejt u tret veli i kaltër", "në kohën që na shtang", "në skelete nusesh"},
		[]string{"dhe pastaj heshtja", "si një dimër i gjatë", "në sytë e tu"})
	b := analyse(book(p1, p2, p3), Hints{}, Options{})
	want := "h1 p h1 verse verse h1 verse verse"
	if got := kinds(b); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if got := b.Blocks[3].Text(); got != "Të kam pritur / edhe sot / në stacionin e vjetër" {
		t.Errorf("first stanza = %q", got)
	}
	if !b.Blocks[2].Poem || b.Blocks[0].Poem {
		t.Errorf("poem flags: preface %v, poem %v", b.Blocks[0].Poem, b.Blocks[2].Poem)
	}
	if !strings.HasSuffix(b.Blocks[1].Text(), "natën vonë.") {
		t.Errorf("the preface is one paragraph of prose, got %q", b.Blocks[1].Text())
	}
}

func TestTurnedOverLineGoesBackOnItsLine(t *testing.T) {
	// Prose on a page of each hand, so both have a measure.
	p1 := preface(1, "PARATHËNIE", prefaceSq...)
	p2 := filler(newPage(2), 6)
	p3 := newPage(3).poem("MËSUESI",
		[]string{"Mësuesi i fshatit dinte shumë këngë", "njihte çdo shteg"})
	// A line too long for the measure, its last words set flush right on a
	// line of their own.
	long := textLine(left, p3.y, 10, "Garamond", "dhe rrallë i linin të zbrisnin në qytet, natyrisht nën")
	stretch(long, right)
	p3.line(long)
	turned := "shoqërinë e"
	p3.line(textLine(right-float64(len([]rune(turned)))*advance, p3.y, 10, "Garamond", turned))
	p3.stanzas([]string{"rojës dhe vetëm për pak orë", "sa për të blerë kripë dhe vaj"})
	b := analyse(book(p1, p2, p3), Hints{}, Options{})
	for _, bl := range b.Blocks {
		if bl.Kind != KindVerse {
			continue
		}
		if len(bl.Lines) != 5 {
			t.Fatalf("stanza has %d lines, want 5: %q", len(bl.Lines), bl.Text())
		}
		if got := runsText(bl.Lines[2]); got != "dhe rrallë i linin të zbrisnin në qytet, natyrisht nën shoqërinë e" {
			t.Fatalf("turned line = %q", got)
		}
		return
	}
	t.Fatalf("no verse read: %s", kinds(b))
}

func TestParallelTextPairsEachPoemWithItsTranslation(t *testing.T) {
	p1 := preface(1, "PARATHËNIE", prefaceSq...)
	// English on the left-hand pages, Albanian on the right; the second poem
	// runs over a page in both languages.
	p2 := newPage(2).poem("I HAVE LOOKED FOR YOU",
		[]string{"I have looked for you", "even there", "where I hardly believed you were"})
	p3 := newPage(3).poem("TË KAM PRITUR",
		[]string{"Të kam pritur", "edhe sot", "në stacionin e vjetër"})
	p4 := newPage(4).poem("THE WRECKED SHIPS",
		[]string{"The wrecked ships", "are more interesting", "than the living ships at anchor."})
	p5 := newPage(5).poem("ANIJET E MBYTURA",
		[]string{"Anijet e mbytura", "janë më interesante", "se anijet sipër, nëpër limane."})
	p6 := newPage(6).stanzas([]string{"Yet the wrecked ships are better", "than the ones we see", "and the ones we have"})
	p7 := newPage(7).stanzas([]string{"Po anijet e mbytura janë më të mira", "se ato që duken", "dhe se ato që kemi"})
	p8 := newPage(8).poem("HOW QUICKLY",
		[]string{"How quickly the blue veil disappeared", "into the time that freezes us", "with the skeletons of brides"})
	p9 := newPage(9).poem("SA SHPEJT",
		[]string{"Sa shpejt u tret veli i kaltër", "në kohën që na shtang", "në skelete nusesh"})
	b := analyse(book(p1, p2, p3, p4, p5, p6, p7, p8, p9), Hints{Languages: []string{"sq", "en"}}, Options{})

	want := "h1 p h1 verse translation h1 verse verse translation h1 verse translation"
	if got := kinds(b); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if b.Report.ParallelPages != 8 || len(b.Report.UnpairedPages) != 0 {
		t.Errorf("parallel pages %d, unpaired %v", b.Report.ParallelPages, b.Report.UnpairedPages)
	}
	ships := b.Blocks[5]
	if ships.Text() != "ANIJET E MBYTURA" || !ships.Poem {
		t.Fatalf("second poem title = %q, poem %v", ships.Text(), ships.Poem)
	}
	tr := b.Blocks[8]
	if tr.Lang != "en" || runsText(tr.Runs) != "THE WRECKED SHIPS" {
		t.Fatalf("translation %q in %q", runsText(tr.Runs), tr.Lang)
	}
	if len(tr.Children) != 2 || tr.Children[1].Text() != "Yet the wrecked ships are better / than the ones we see / and the ones we have" {
		t.Fatalf("translation text: %d blocks, last %q", len(tr.Children), tr.Children[len(tr.Children)-1].Text())
	}
}

func facingPoems() *pdfDocument {
	p1 := preface(1, "PARATHËNIE", prefaceSq...)
	p2 := newPage(2).poem("I HAVE LOOKED FOR YOU", []string{"I have looked for you", "even there", "where I hardly believed you were"})
	p3 := newPage(3).poem("TË KAM PRITUR", []string{"Të kam pritur", "edhe sot", "në stacionin e vjetër"})
	p4 := newPage(4).poem("HOW QUICKLY", []string{"How quickly the blue veil disappeared", "into the time that freezes us", "with the skeletons of brides"})
	p5 := newPage(5).poem("SA SHPEJT", []string{"Sa shpejt u tret veli i kaltër", "në kohën që na shtang", "në skelete nusesh"})
	p6 := newPage(6).poem("THE WOMAN", []string{"This woman fearing fading", "like a beacon in a remote station", "makes up her face for the night"})
	p7 := newPage(7).poem("GRUAJA", []string{"Kjo grua e trembur nga venitja", "si një fener i vjetër në një stacion", "lyen fytyrën për natën"})
	return book(p1, p2, p3, p4, p5, p6, p7)
}

// Facing pages in two languages are recognised when the publisher named
// only the book's own language, and when the language facing it is not the
// first of the others named.
func TestParallelTextIsFoundAmongTheBooksLanguages(t *testing.T) {
	for _, langs := range [][]string{{"sq"}, {"sq", "it", "en"}} {
		b := analyse(facingPoems(), Hints{Languages: langs}, Options{})
		if got, want := kinds(b), "h1 p h1 verse translation h1 verse translation h1 verse translation"; got != want {
			t.Fatalf("%v: got  %s\nwant %s", langs, got, want)
		}
		if b.Report.FacingLanguage != "en" {
			t.Fatalf("%v: facing language = %q, want en", langs, b.Report.FacingLanguage)
		}
	}
}

// Prose that opens a page after the last poem is a text of its own, such as
// a note on the author, not more of the poem.
func TestProseAfterTheLastPoemStandsApart(t *testing.T) {
	p1 := preface(1, "PARATHËNIE", prefaceSq...)
	p2 := newPage(2).poem("TË KAM PRITUR", []string{"Të kam pritur", "edhe sot", "në stacionin e vjetër"})
	p3 := newPage(3).poem("SA SHPEJT", []string{"Sa shpejt u tret veli i kaltër", "në kohën që na shtang", "në skelete nusesh"})
	p4 := newPage(4)
	for _, s := range prefaceSq[:8] {
		p4.run(false, s)
	}
	b := analyse(book(p1, p2, p3, p4), Hints{Languages: []string{"sq"}}, Options{})
	last := b.Blocks[len(b.Blocks)-1]
	if last.Kind != KindParagraph || !last.StartsDivision {
		t.Fatalf("last block %s starts a division: %v (%s)", last.Kind, last.StartsDivision, kinds(b))
	}
	for _, bl := range b.Blocks {
		if bl.Kind == KindHeading && bl.Level == 1 && bl.Text() == "SA SHPEJT" && !bl.Poem {
			t.Fatal("the last poem was read as a chapter")
		}
	}
}

func TestOneLanguageBookIsNotReadAsParallel(t *testing.T) {
	p1 := preface(1, "PARATHËNIE", prefaceSq...)
	p2 := newPage(2).poem("TË KAM PRITUR", []string{"Të kam pritur", "edhe sot", "në stacionin e vjetër"})
	p3 := newPage(3).poem("SA SHPEJT", []string{"Sa shpejt u tret veli i kaltër", "në kohën që na shtang", "në skelete nusesh"})
	p4 := newPage(4).poem("KËRKIM", []string{"Përsëri këto rrugë", "këto dritare të zbehta", "me perde që hapen pak"})
	p5 := newPage(5).poem("GJENDJE", []string{"Edhe më ti do të kridhesh", "në fundin e etjes", "përtej çdo pritjeje"})
	b := analyse(book(p1, p2, p3, p4, p5), Hints{Languages: []string{"sq", "en"}}, Options{})
	if b.Report.ParallelPages != 0 {
		t.Fatalf("%d pages read as parallel text", b.Report.ParallelPages)
	}
	for _, bl := range b.Blocks {
		if bl.Kind == KindTranslation || bl.Lang != "" {
			t.Fatalf("block %s %q marked as a translation", bl.Kind, bl.Text())
		}
	}
}

func TestDetectLanguage(t *testing.T) {
	langs := []string{"sq", "en"}
	for _, c := range []struct{ text, want string }{
		{"Të kam pritur edhe sot në stacionin e vjetër", "sq"},
		{"I have looked for you even there where I hardly believed you were", "en"},
		{"I PROBABLY DON’T MISS YOU", "en"},
		{"KOPSHTI I TË TJERËVE", "sq"},
		// "i" is Albanian and English alike, and nothing else here says
		// which.
		{"MBARIMI I NGJARJES", ""},
		{"FRAGMENT", ""},
		{"* * *", ""},
	} {
		if got := detectLanguage(c.text, langs); got != c.want {
			t.Errorf("detectLanguage(%q) = %q, want %q", c.text, got, c.want)
		}
	}
	if got := detectLanguage("the and of", []string{"sq"}); got != "" {
		t.Errorf("one language to choose from must not choose, got %q", got)
	}
	// Shared stopwords ("e", "si", "se" between sq and it; "la", "le", "il",
	// "une" between it and fr) must not skew detection toward the wrong side.
	if got := detectLanguage("Marco si ferma e guarda se piove", []string{"sq", "it"}); got == "sq" {
		t.Errorf("sq vs it (shared words only) = %q, must not pick sq", got)
	}
	if got := detectLanguage("Marco si ferma e guarda se la luna brilla nel porto", []string{"sq", "it"}); got != "it" {
		t.Errorf("sq vs it = %q, want it", got)
	}
	if got := detectLanguage("Il vento della sera porta una luce nel porto", []string{"it", "fr"}); got != "it" {
		t.Errorf("it vs fr = %q, want it", got)
	}
	if got := detectLanguage("Le vent du soir porte une lumière dans le port", []string{"it", "fr"}); got != "fr" {
		t.Errorf("it vs fr (fr text) = %q, want fr", got)
	}
}

// Prose that opens a page after examples set as verse in a chapter's prose
// goes on with the chapter.
func TestProseAfterVerseInProseGoesOn(t *testing.T) {
	p1 := newPage(1).at(60).heading(18, "BookAntiqua", "Kapitulli", true).prose(6)
	p1.run(false, "Poeti shkroi tre sonete, i fundit prej të cilëve thotë si vijon:")
	p1.y += pitch
	p1.verseLines(left+15,
		"Në mbrëmjen time prej udhëtari",
		"me shallin e vjetër mbi supe",
		"do të rrija gjatë pranë dritares,",
		"me një mik që s’flet kurrë për vete")
	p2 := newPage(2).at(60)
	for _, s := range prefaceSq[:8] {
		p2.run(false, s)
	}
	b := analyse(book(p1, p2, newPage(3).at(60).prose(20)), Hints{Languages: []string{"sq"}}, Options{})
	if !strings.Contains(kinds(b), "verse") {
		t.Fatalf("no verse: %s", kinds(b))
	}
	for _, bl := range b.Blocks {
		if bl.StartsDivision {
			t.Fatalf("p%d %s starts a division (%s)", bl.Page, bl.Kind, kinds(b))
		}
	}
}

// A page of a poem with too few lines at the verse's pitch to tell goes on
// with the verse of the page before it.
func TestSparseVersePageGoesOn(t *testing.T) {
	p1 := newPage(2).poem("SKELA", []string{"Në skelën e vjetër", "larg nga qyteti i ri", "një varkë, dy", "bashkë", "presin", "erën"})
	p2 := newPage(3).at(60)
	p2.verseLines(left, "III.")
	p2.y += pitch * 1.5
	p2.verseLines(left, "Netët e dimrit bëhen të gjata")
	p2.y += pitch * 1.5
	p2.verseLines(left, "Të paktën sot", "Heshtje")
	p2.y += pitch * 1.5
	p2.verseLines(left, "Qyteti zgjohet ngadalë")
	b := analyse(book(newPage(1).at(60).prose(20), p1, p2, newPage(4).at(60).heading(18, "BookAntiqua", "Shënime", true).prose(20)), Hints{Languages: []string{"sq"}}, Options{})
	for _, bl := range b.Blocks {
		if bl.Page == 3 && bl.Kind != KindVerse && bl.Kind != KindBreak {
			t.Fatalf("page 3 has %s: %s", bl.Kind, kinds(b))
		}
	}
}

func TestNumberedLinesAreAList(t *testing.T) {
	p := newPage(2).poem("RREGULLAT", []string{"1. ujit lulet në mëngjes", "2. mbyll derën", "3. fik dritën", "4. lër çelësat te dera e oborrit", "5. ushqe macen", "6. hap postën", "7. pastro ballkonin e madh", "8. shkruaj çdo shpenzim"})
	b := analyse(book(preface(1, "PARATHËNIE", prefaceSq...), p, newPage(3).poem("SA SHPEJT",
		[]string{"Sa shpejt u tret veli i kaltër", "në kohën që na shtang", "në skelete nusesh"},
		[]string{"dhe pastaj heshtja", "si një dimër i gjatë", "në sytë e tu"})), Hints{}, Options{})
	var marks []string
	for _, bl := range b.Blocks {
		if bl.Kind == KindVerse && bl.Page == 2 {
			t.Fatalf("numbered lines read as verse: %s", kinds(b))
		}
		if bl.Kind == KindListItem && bl.Ordered {
			marks = append(marks, bl.Marker+" "+bl.Runs[0].Text)
		}
	}
	if len(marks) != 8 || marks[0] != "1 ujit lulet në mëngjes" || marks[7] != "8 shkruaj çdo shpenzim" {
		t.Fatalf("items %q: %s", marks, kinds(b))
	}
}

func TestLetteredListPageIsNotVerse(t *testing.T) {
	p1 := filler(newPage(1), 10)
	p2 := newPage(2).at(60)
	p2.run(false,
		"Shkon tek arka, mban radhën, por kur i vjen radha, kërkon papritur",
		"ndjesë dhe kthehet mbrapsht te raftet e librave pa blerë asgjë.")
	p2.para("Edhe për lexuesin hedhim disa hipoteza:")
	p2.line(textLine(left, p2.y, 10, "Garamond", "a. Do të donte të blinte gjithçka."))
	p2.line(textLine(left, p2.y, 10, "Garamond", "b. Nuk do që të blejë asgjë, bie shi."))
	c := textLine(left, p2.y, 10, "Garamond", "c. Nuk do që të blejë asgjë, jashtë ka një njeri që e ndjek.")
	stretch(c, right)
	p2.line(c)
	p2.line(textLine(left, p2.y, 10, "Garamond", "d. Është i dashuruar me arkëtaren."))
	p2.line(textLine(left, p2.y, 10, "Garamond", "e. Nuk di të lexojë."))

	b := analyse(book(p1, p2, filler(newPage(3), 10)), Hints{}, Options{})
	var texts []string
	for _, bl := range b.Blocks {
		if bl.Page == 2 {
			if bl.Kind == KindVerse {
				t.Fatalf("lettered list page read as verse: %s", kinds(b))
			}
			texts = append(texts, bl.Text())
		}
	}
	foundD := false
	for _, tx := range texts {
		if strings.HasPrefix(tx, "d. Është i dashuruar") {
			foundD = true
		}
	}
	if !foundD {
		t.Fatalf("item d. was merged onto full-width item c.: %q", texts)
	}
}

func TestCentredBookListIsNotVerse(t *testing.T) {
	p1 := newPage(1).at(80)
	for _, line := range []string{
		"Veprat e autorit:",
		"Eshtrat e Gramshit",
		"Letra luterane",
		"Aroma e Indisë",
		"Pasion e ideologji",
		"Teatri 1 (Kalderon — Piladi)",
		"Jetë e dhunshme",
	} {
		w := float64(len([]rune(line))) * advance
		p1.line(textLine((left+right)/2-w/2, p1.y, 10, "Garamond", line))
	}
	b := analyse(book(p1, filler(newPage(2), 10), filler(newPage(3), 10)), Hints{}, Options{})
	for _, bl := range b.Blocks {
		if bl.Page == 1 && bl.Kind == KindVerse {
			t.Fatalf("centred book list read as verse: %s", kinds(b))
		}
	}
}

func TestNumberedListWithHangingContinuationAndSkippedNumber(t *testing.T) {
	p := newPage(2).at(60)
	p.heading(12, "Garamond", "VERBA MUNDI", true)
	p.y += pitch
	p.line(textLine(left+5, p.y, 10, "Garamond", "1. Eqrem Çabej Shqiptarët midis Perëndimit"))
	p.line(textLine(left+5, p.y, 10, "Garamond", "2. Gabriel Partos Bota që erdhi"))
	p.line(textLine(left+5, p.y, 10, "Garamond", "3. Amik Kasoruho Një ankth gjysmëshekullor –"))
	p.line(textLine(left+80, p.y, 10, "Garamond", "Shqipëria e Enver Hoxhës"))
	p.line(textLine(left+5, p.y, 10, "Garamond", "4. Vittorio Messori Hipoteza mbi Krishtin"))
	p.line(textLine(left+5, p.y, 10, "Garamond", "7. Ardian Vehbiu Kulla e Sahatit"))

	b := analyse(book(filler(newPage(1), 10), p, filler(newPage(3), 10), filler(newPage(4), 10)), Hints{}, Options{})
	var items []string
	for _, bl := range b.Blocks {
		if bl.Page == 2 && bl.Kind == KindVerse {
			t.Fatalf("numbered catalog read as verse: %s", kinds(b))
		}
		if bl.Page == 2 && bl.Kind == KindListItem && bl.Ordered {
			items = append(items, bl.Marker+": "+bl.Text())
		}
	}
	if len(items) != 5 {
		t.Fatalf("got %d list items %q, want 5", len(items), items)
	}
	if !strings.Contains(items[2], "Shqipëria e Enver Hoxhës") {
		t.Errorf("hanging continuation not joined to item 3: %q", items[2])
	}
}

func TestVersePageWithIndentedRunoverLinesStaysVerse(t *testing.T) {
	p0 := newPage(1).at(60).prose(20)
	p1 := newPage(2).poem("POEMË", []string{
		"A e ndien Shpirti im, këtu poshtë këndohet,",
		"Këtu poshtë njerëzit duan të këndojnë,",
		"Me qirinj të ndezur apo duar të ngritura lart.",
	})
	p2 := newPage(3).at(72)
	long := func(s string, edge float64) {
		l := textLine(left, p2.y, 10, "Garamond", s)
		stretch(l, edge)
		p2.lines = append(p2.lines, l)
		p2.y += pitch
	}
	runover := func(s string) {
		p2.lines = append(p2.lines, textLine(left+115, p2.y, 10, "Garamond", s))
		p2.y += pitch
	}
	p2.verseLines(left, "Ndërsa ne na duhet të këndojmë", "Edhe kur shemben kullat e lavdisë")
	long("E poshtë tyre mbeten njerëzit me ëndrrën e", right-20)
	runover("qiellit në shpirt,")
	long("Na duhet të këndojmë edhe pse Krishtin e", right-25)
	runover("gozhdojnë përditë")
	long("Dhe Muhametin e rrënojnë në gërmadha", right-30)
	runover("hakmarrjesh.")
	long("Kush tha se droga të vdes, ajo të bën të këndosh", right-6)
	long("Ata ëndërrojnë më bukur se ne; s’merren me shpresa", right-2)

	b := analyse(book(p0, p1, p2), Hints{}, Options{})
	for _, bl := range b.Blocks {
		if bl.Page == 3 && bl.Kind != KindVerse {
			t.Fatalf("page 3 with indented runover lines read as %s (%s)", bl.Kind, kinds(b))
		}
	}
}
