package mobiread

import (
	"bytes"
	"encoding/binary"
	"strconv"
)

// Writing small Kindle books for the tests, by the format's own rules: a
// Palm database, the MOBI header and its metadata, and the INDX indexes a
// KF8 book keeps its map in. Nothing here compresses; the decompressors have
// their own tests.

func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

// palmFile writes a Palm database holding the records.
func palmFile(name string, records [][]byte) []byte {
	head := make([]byte, palmHeaderLen+8*len(records)+2)
	copy(head, name)
	copy(head[60:], "BOOKMOBI")
	binary.BigEndian.PutUint16(head[76:], uint16(len(records)))
	off := len(head)
	for i, r := range records {
		binary.BigEndian.PutUint32(head[palmHeaderLen+8*i:], uint32(off))
		off += len(r)
	}
	out := head
	for _, r := range records {
		out = append(out, r...)
	}
	return out
}

type exthEntry struct {
	typ  uint32
	data []byte
}

// headerSpec is what a MOBI header says, record numbers relative to the
// header's own record.
type headerSpec struct {
	version       uint32
	textLength    int
	textRecords   int
	encryption    uint16
	firstResource uint32
	fdst          uint32
	fdstCount     uint32
	ncx, frag     uint32
	skel, guide   uint32
	title         string
	exth          []exthEntry
}

const testHeaderLen = 0x108

func mobiHeader(s headerSpec) []byte {
	rec := make([]byte, 16+testHeaderLen)
	binary.BigEndian.PutUint16(rec[0:], compressionNone)
	binary.BigEndian.PutUint32(rec[4:], uint32(s.textLength))
	binary.BigEndian.PutUint16(rec[8:], uint16(s.textRecords))
	binary.BigEndian.PutUint16(rec[10:], 4096)
	binary.BigEndian.PutUint16(rec[12:], s.encryption)
	copy(rec[16:], "MOBI")
	binary.BigEndian.PutUint32(rec[20:], testHeaderLen)
	binary.BigEndian.PutUint32(rec[24:], 2)
	binary.BigEndian.PutUint32(rec[28:], codepageUTF8)
	binary.BigEndian.PutUint32(rec[36:], s.version)
	binary.BigEndian.PutUint32(rec[0x68:], s.version)
	for _, off := range []int{0x28, 0x2c, 0x50, 0x70} {
		binary.BigEndian.PutUint32(rec[off:], noIndex)
	}
	binary.BigEndian.PutUint32(rec[0x6c:], s.firstResource)
	binary.BigEndian.PutUint32(rec[0xc0:], s.fdst)
	binary.BigEndian.PutUint32(rec[0xc4:], s.fdstCount)
	binary.BigEndian.PutUint32(rec[0xf4:], s.ncx)
	binary.BigEndian.PutUint32(rec[0xf8:], s.frag)
	binary.BigEndian.PutUint32(rec[0xfc:], s.skel)
	binary.BigEndian.PutUint32(rec[0x104:], s.guide)

	var exth []byte
	for _, e := range s.exth {
		exth = append(exth, u32(e.typ)...)
		exth = append(exth, u32(uint32(8+len(e.data)))...)
		exth = append(exth, e.data...)
	}
	block := append([]byte("EXTH"), u32(uint32(12+len(exth)))...)
	block = append(block, u32(uint32(len(s.exth)))...)
	block = append(block, exth...)
	for len(block)%4 != 0 {
		block = append(block, 0)
	}
	binary.BigEndian.PutUint32(rec[0x80:], 0x40)
	binary.BigEndian.PutUint32(rec[0x54:], uint32(len(rec)+len(block)))
	binary.BigEndian.PutUint32(rec[0x58:], uint32(len(s.title)))
	rec = append(rec, block...)
	rec = append(rec, s.title...)
	return rec
}

// varintBytes writes a forward variable-width number.
func varintBytes(v int) []byte {
	var out []byte
	for {
		out = append([]byte{byte(v & 0x7f)}, out...)
		v >>= 7
		if v == 0 {
			break
		}
	}
	out[len(out)-1] |= 0x80
	return out
}

type testTag struct {
	tag, perEntry, mask int
}

type testEntry struct {
	name   string
	values map[int][]int
}

// testIndex writes an index: the main record with its tag table, one record of
// entries, and the strings record when there are strings.
func testIndex(tags []testTag, entries []testEntry, ctoc []byte) [][]byte {
	const hdr = 192
	tagx := []byte("TAGX")
	tagx = append(tagx, u32(uint32(12+4*(len(tags)+1)))...)
	tagx = append(tagx, u32(1)...)
	for _, t := range tags {
		tagx = append(tagx, byte(t.tag), byte(t.perEntry), byte(t.mask), 0)
	}
	tagx = append(tagx, 0, 0, 0, 1)

	nctoc := 0
	if ctoc != nil {
		nctoc = 1
	}
	main := make([]byte, hdr)
	copy(main, "INDX")
	binary.BigEndian.PutUint32(main[4:], hdr)
	binary.BigEndian.PutUint32(main[24:], 1)
	binary.BigEndian.PutUint32(main[28:], codepageUTF8)
	binary.BigEndian.PutUint32(main[36:], uint32(len(entries)))
	binary.BigEndian.PutUint32(main[52:], uint32(nctoc))
	main = append(main, tagx...)

	var body []byte
	var offsets []int
	for _, e := range entries {
		offsets = append(offsets, hdr+len(body))
		body = append(body, byte(len(e.name)))
		body = append(body, e.name...)
		control := 0
		var values []byte
		for _, t := range tags {
			vs, ok := e.values[t.tag]
			if !ok {
				continue
			}
			shift := 0
			for (t.mask>>shift)&1 == 0 {
				shift++
			}
			control |= (len(vs) / t.perEntry) << shift
			for _, v := range vs {
				values = append(values, varintBytes(v)...)
			}
		}
		body = append(body, byte(control))
		body = append(body, values...)
	}
	data := make([]byte, hdr)
	copy(data, "INDX")
	binary.BigEndian.PutUint32(data[4:], hdr)
	binary.BigEndian.PutUint32(data[20:], uint32(hdr+len(body)))
	binary.BigEndian.PutUint32(data[24:], uint32(len(entries)))
	data = append(data, body...)
	data = append(data, "IDXT"...)
	for _, o := range offsets {
		data = binary.BigEndian.AppendUint16(data, uint16(o))
	}
	out := [][]byte{main, data}
	if ctoc != nil {
		out = append(out, ctoc)
	}
	return out
}

// strings writes a strings record and says where each string starts.
func ctocRecord(ss ...string) ([]byte, []int) {
	var out []byte
	var at []int
	for _, s := range ss {
		at = append(at, len(out))
		out = append(out, varintBytes(len(s))...)
		out = append(out, s...)
	}
	return out, at
}

var testPNG = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 32)...)

// kf8Book is a KF8 book of two files, a link from the first to the second,
// a picture in the second and a style sheet, as the records after its
// header, numbered from the header. resource is the number the header gives
// for its first resource.
type kf8Parts struct {
	text    []byte
	records [][]byte // text, then the indexes, in the order the header names them
	spec    headerSpec
}

func kf8Book(firstResource uint32) kf8Parts {
	skel0 := `<html><head><title>x</title></head><body aid="0"></body></html>`
	frag0 := `<h1 id="one">One</h1><p>Text <a href="kindle:pos:fid:0001:off:0000000000">next</a></p>`
	skel1 := `<html><head></head><body></body></html>`
	frag1 := `<h1>Two</h1><p>More</p><p><img src="kindle:embed:0001?mime=image/png" alt="A picture"/></p>`
	css := `p { margin: 0 }`

	text := skel0 + frag0 + skel1 + frag1
	skel1Start := len(skel0) + len(frag0)
	insert0 := bytes.Index([]byte(skel0), []byte("</body>"))
	insert1 := skel1Start + bytes.Index([]byte(skel1), []byte("</body>"))
	flow := text + css

	fdst := append([]byte("FDST"), u32(12)...)
	fdst = append(fdst, u32(2)...)
	fdst = append(fdst, u32(0)...)
	fdst = append(fdst, u32(uint32(len(text)))...)
	fdst = append(fdst, u32(uint32(len(text)))...)
	fdst = append(fdst, u32(uint32(len(flow)))...)

	skel := testIndex([]testTag{{1, 1, 3}, {6, 2, 12}}, []testEntry{
		{name: "SKEL0000000", values: map[int][]int{1: {1}, 6: {0, len(skel0)}}},
		{name: "SKEL0000001", values: map[int][]int{1: {1}, 6: {skel1Start, len(skel1)}}},
	}, nil)
	frag := testIndex([]testTag{{2, 1, 1}, {3, 1, 2}, {4, 1, 4}, {6, 2, 8}}, []testEntry{
		{name: strconv.Itoa(insert0), values: map[int][]int{2: {0}, 3: {0}, 4: {0}, 6: {0, len(frag0)}}},
		{name: strconv.Itoa(insert1), values: map[int][]int{2: {0}, 3: {1}, 4: {1}, 6: {0, len(frag1)}}},
	}, nil)
	ctoc, at := ctocRecord("One", "Two")
	ncx := testIndex([]testTag{{3, 1, 1}, {4, 1, 2}, {6, 2, 4}, {21, 1, 8}}, []testEntry{
		{name: "0", values: map[int][]int{3: {at[0]}, 4: {0}, 6: {0, 0}}},
		{name: "1", values: map[int][]int{3: {at[1]}, 4: {0}, 6: {1, 0}}},
	}, ctoc)

	// Records after the header: 1 text, 2 FDST, 3-4 skeleton, 5-6
	// fragments, 7-9 contents.
	records := [][]byte{[]byte(flow), fdst}
	records = append(records, skel...)
	records = append(records, frag...)
	records = append(records, ncx...)
	return kf8Parts{
		text:    []byte(flow),
		records: records,
		spec: headerSpec{
			version: 8, textLength: len(flow), textRecords: 1,
			firstResource: firstResource, fdst: 2, fdstCount: 2,
			skel: 3, frag: 5, ncx: 7, guide: noIndex,
			title: "Libri",
		},
	}
}
