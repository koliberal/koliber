package ebook

// HouseFonts are the faces Kolibër's generated pages are set in (Newsreader,
// under the SIL Open Font License), by the file names the pages' CSS uses:
// regular, italic, semibold, semibold-i and display. Documents made outside
// the book pipeline, such as statements, set themselves in the same faces.
func HouseFonts() map[string][]byte {
	out := make(map[string][]byte, len(frontPageFonts))
	for name, data := range frontPageFonts {
		out[name] = data
	}
	return out
}
