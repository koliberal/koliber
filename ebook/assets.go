package ebook

import (
	_ "embed"
	"sync"
)

// Embedded assets.
//
// Every Kolibër edition carries the same stylesheet and the same typeface, so
// they are compiled into the binary rather than fetched or configured. A book
// built on this machine and a book built on the production host are identical
// in everything but their content.

//go:embed assets/css/core.css
var coreCSS []byte

//go:embed assets/css/local.css
var localCSS []byte

//go:embed assets/fonts/newsreader/Newsreader16pt-Regular.ttf
var fontRegular []byte

//go:embed assets/fonts/newsreader/Newsreader16pt-Italic.ttf
var fontItalic []byte

//go:embed assets/fonts/newsreader/Newsreader16pt-SemiBold.ttf
var fontSemiBold []byte

//go:embed assets/fonts/newsreader/Newsreader16pt-SemiBoldItalic.ttf
var fontSemiBoldItalic []byte

//go:embed assets/fonts/newsreader/Newsreader6pt-Regular.ttf
var fontCaption []byte

//go:embed assets/fonts/newsreader/Newsreader72pt-SemiBold.ttf
var fontDisplay []byte

//go:embed assets/fonts/newsreader/OFL.txt
var fontLicense []byte

// asset is one embedded file and how the manifest should describe it.
type asset struct {
	ID        string
	Href      string
	MediaType string
	Data      []byte
}

var (
	assetsOnce sync.Once
	assetList  []asset
)

// styleAssets returns the stylesheets, typeface and licence every book gets.
func styleAssets() []asset {
	assetsOnce.Do(func() {
		assetList = []asset{
			{ID: "core-css", Href: "css/core.css", MediaType: "text/css", Data: coreCSS},
			{ID: "local-css", Href: "css/local.css", MediaType: "text/css", Data: localCSS},

			{ID: "font-regular", Href: "fonts/newsreader/Newsreader16pt-Regular.ttf", MediaType: "font/ttf", Data: fontRegular},
			{ID: "font-italic", Href: "fonts/newsreader/Newsreader16pt-Italic.ttf", MediaType: "font/ttf", Data: fontItalic},
			{ID: "font-semibold", Href: "fonts/newsreader/Newsreader16pt-SemiBold.ttf", MediaType: "font/ttf", Data: fontSemiBold},
			{ID: "font-semibold-italic", Href: "fonts/newsreader/Newsreader16pt-SemiBoldItalic.ttf", MediaType: "font/ttf", Data: fontSemiBoldItalic},
			{ID: "font-caption", Href: "fonts/newsreader/Newsreader6pt-Regular.ttf", MediaType: "font/ttf", Data: fontCaption},
			{ID: "font-display", Href: "fonts/newsreader/Newsreader72pt-SemiBold.ttf", MediaType: "font/ttf", Data: fontDisplay},

			// The SIL Open Font License requires the licence to travel with
			// the fonts. It is a manifest item so it is part of the
			// publication rather than a stray file EPUBCheck would flag.
			{ID: "font-license", Href: "fonts/newsreader/OFL.txt", MediaType: "text/plain", Data: fontLicense},
		}
	})
	return assetList
}
