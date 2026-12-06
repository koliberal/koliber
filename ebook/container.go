package ebook

import (
	"archive/zip"
	"bytes"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// The OCF container.
//
// An EPUB is a zip with three rules that are easy to break and awkward to
// diagnose when broken: the first entry must be the mimetype, it must be
// stored rather than deflated, and it must carry no extra field. Every EPUB
// this package writes goes through writeContainer, so those rules are obeyed
// in exactly one place and cannot drift.

const mimetypeEPUB = "application/epub+zip"

// containerFile is one entry in the finished book.
type containerFile struct {
	// Path is the entry name inside the zip, using forward slashes.
	Path string
	Data []byte
}

// epubEpoch is the timestamp stamped on every entry.
//
// Builds are deterministic: the same manuscript and the same details produce
// a byte-identical EPUB. That is what makes it possible to tell whether a
// rebuild actually changed anything, and it means a build can be compared
// against its predecessor rather than merely replaced by it. A wall-clock
// timestamp would defeat that, so entries carry a fixed date and the real
// build time lives in dcterms:modified where it belongs.
var epubEpoch = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// writeContainer assembles the zip.
func writeContainer(w io.Writer, files []containerFile) error {
	zw := zip.NewWriter(w)

	// The mimetype entry, first and stored. archive/zip writes no extra
	// field for a Store entry created through CreateRaw with an explicit
	// header, which is what the OCF specification requires.
	mh := &zip.FileHeader{
		Name:               "mimetype",
		Method:             zip.Store,
		Modified:           epubEpoch,
		CompressedSize64:   uint64(len(mimetypeEPUB)),
		UncompressedSize64: uint64(len(mimetypeEPUB)),
		CRC32:              crc32Of([]byte(mimetypeEPUB)),
	}
	mw, err := zw.CreateRaw(mh)
	if err != nil {
		return fmt.Errorf("create mimetype entry: %w", err)
	}
	if _, err := mw.Write([]byte(mimetypeEPUB)); err != nil {
		return fmt.Errorf("write mimetype entry: %w", err)
	}

	// Everything else, deflated, in a stable order so the output is
	// reproducible regardless of map iteration.
	rest := make([]containerFile, 0, len(files))
	for _, f := range files {
		if f.Path == "mimetype" {
			continue
		}
		rest = append(rest, f)
	}
	sort.Slice(rest, func(i, j int) bool { return rest[i].Path < rest[j].Path })

	for _, f := range rest {
		h := &zip.FileHeader{
			Name:     f.Path,
			Method:   zip.Deflate,
			Modified: epubEpoch,
		}
		h.SetMode(0o644)
		fw, err := zw.CreateHeader(h)
		if err != nil {
			return fmt.Errorf("create entry %s: %w", f.Path, err)
		}
		if _, err := fw.Write(f.Data); err != nil {
			return fmt.Errorf("write entry %s: %w", f.Path, err)
		}
	}

	if err := zw.Close(); err != nil {
		return fmt.Errorf("close container: %w", err)
	}
	return nil
}

// WriteEPUBFile writes the container to a path, atomically: a build that
// fails part way through must not leave a half-written EPUB where the next
// stage will pick it up as if it were finished.
func writeEPUBFile(path string, files []containerFile) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".epub-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		tmp.Close()
		os.Remove(tmpName)
	}()

	var buf bytes.Buffer
	if err := writeContainer(&buf, files); err != nil {
		return err
	}
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// containerXML is the fixed OCF root file pointer.
const containerXML = `<?xml version="1.0" encoding="utf-8"?>
<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container" version="1.0">
	<rootfiles>
		<rootfile full-path="EPUB/content.opf" media-type="application/oebps-package+xml"/>
	</rootfiles>
</container>
`

// crc32Of computes the IEEE CRC-32 used by zip entries.
func crc32Of(b []byte) uint32 { return crc32.ChecksumIEEE(b) }
