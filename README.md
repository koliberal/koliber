# koliber

koliber turns a manuscript into a finished reflowable EPUB 3 edition. It reads:

- a Word file (`.docx`) written with the house styles, or with Word's own headings
- a print PDF, by reading its layout: running heads and folios, chapters and parts, paragraphs, footnotes, verse, tables, epigraphs, dedications, scene breaks, and facing-page translations
- a Kindle book (`.mobi`, `.azw3`, `.prc`) that carries no DRM
- a reflowable EPUB exported from a layout program

It writes an EPUB with a cover, title page, copyright page, contents and notes. The text is set with Albanian typography rules and checked with EPUBCheck. The generated pages are in Albanian or English; a book in any other language gets English ones.

It is the converter behind [Kolibër](https://koliber.al)'s Studio, run from the command line.

## Requirements

- Go 1.25 or later, to build
- [pandoc](https://pandoc.org), to read Word files
- [MuPDF](https://mupdf.com) `mutool` 1.23 or later, to read PDFs and to write excerpts
- [EPUBCheck](https://www.w3.org/publishing/epubcheck/) 5, to build

Each tool is looked up on `PATH`, or named with `PANDOC_CMD`, `MUTOOL_CMD` or `EPUBCHECK_CMD`. `koliber tools` reports what it found.

## Install

```sh
go install github.com/koliberal/koliber/cmd/koliber@latest
```

## Use

```sh
koliber check libri.docx
koliber check libri.pdf --title "Titulli" --author "Autori"
koliber build libri.docx --cover kopertina.jpg --title "Titulli" --author "Autori" -o libri.epub
koliber build libri.pdf --title "Titulli" --author "Autori" --translator "Përkthyesi" --isbn 9789928000000
koliber excerpt libri.epub --title "Titulli" --author "Autori" --work-form roman -o isbn.pdf
```

- `check` reports what a manuscript needs before it can be built.
- `build` writes the EPUB. `koliber --help` lists every detail it takes.
- `excerpt` writes the sample PDF an ISBN agency asks for: the title page, the copyright page and ten pages of text.
- `styles` prints the Word styles koliber recognises. `template <out.dotx>` writes a Word template that carries them.

Findings are printed as codes, such as `pdf_one_text` or `unknown_styles`, followed by the text they concern. `--json` prints the full report.

## As a library

The `ebook` package does the work and has no database, queue or network in it: `ebook.Build` takes a `BuildRequest` and returns the EPUB and a report. `ebook/pdfread`, `ebook/mobiread` and `ebook/epubread` read each format into a structure and know nothing about EPUB output.

## Tests

```sh
go test ./...
```

Tests that need pandoc, mutool or EPUBCheck are skipped when the tool is not installed.

Some tests read real books when they are given one: `KOLIBER_REAL_PDF`, `KOLIBER_REAL_MOBI` and `KOLIBER_TEST_DOCX` name the file. No books are included, so without these variables those tests are skipped.

## Licence

Copyright © 2026 Kolibër.

koliber is free software: you can redistribute it and modify it under the terms of the GNU Affero General Public License, version 3, as published by the Free Software Foundation. See [LICENSE](LICENSE). If you run a modified koliber as a network service, the licence requires you to offer its source to the people who use it.

Included works under their own licences:

- the Newsreader typeface by Production Type, SIL Open Font License 1.1 (`ebook/assets/fonts/newsreader`)
- the Standard Ebooks `core.css`, CC0 1.0 (`ebook/assets/css`)
