package clean

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"testing"
)

// zipTestEntry is one member for the hand-built archives below. The bytes are
// written as given; the test controls every header field.
type zipTestEntry struct {
	name   string
	data   []byte // uncompressed content
	method uint16 // 0 stored, 8 deflate
	extra  []byte // central directory extra field
	flags  uint16 // extra flag bits (for example 0x0001 for encryption)
	gap    []byte // bytes written after this member's data, before the next header
	// badCRC writes a wrong CRC in the directory and local header.
	badCRC bool
	// comment is the member's directory comment.
	comment []byte
}

// buildZIP writes a ZIP archive from entries, then the archive comment and any
// trailer bytes after the end record. Every field is written by hand, so the
// tests control the layout exactly.
func buildZIP(entries []zipTestEntry, archiveComment, trailer []byte) []byte {
	var out []byte
	type central struct {
		off   int
		entry zipTestEntry
		crc   uint32
		csize int
	}
	var dir []central
	for _, e := range entries {
		stored := e.data
		if e.method == 8 {
			var buf bytes.Buffer
			w, _ := flate.NewWriter(&buf, flate.BestCompression)
			_, _ = w.Write(e.data)
			_ = w.Close()
			stored = buf.Bytes()
		}
		crc := crc32.ChecksumIEEE(e.data)
		if e.badCRC {
			crc ^= 0xFFFF
		}
		off := len(out)
		out = binary.LittleEndian.AppendUint32(out, zipLocalSig)
		out = binary.LittleEndian.AppendUint16(out, 20)
		out = binary.LittleEndian.AppendUint16(out, e.flags)
		out = binary.LittleEndian.AppendUint16(out, e.method)
		out = binary.LittleEndian.AppendUint16(out, 0x6000) // time 12:00
		out = binary.LittleEndian.AppendUint16(out, 0x5A21) // date 2026-01-01
		out = binary.LittleEndian.AppendUint32(out, crc)
		out = binary.LittleEndian.AppendUint32(out, uint32(len(stored)))
		out = binary.LittleEndian.AppendUint32(out, uint32(len(e.data)))
		out = binary.LittleEndian.AppendUint16(out, uint16(len(e.name)))
		out = binary.LittleEndian.AppendUint16(out, 0)
		out = append(out, e.name...)
		out = append(out, stored...)
		out = append(out, e.gap...)
		dir = append(dir, central{off: off, entry: e, crc: crc, csize: len(stored)})
	}
	cdStart := len(out)
	for _, c := range dir {
		e := c.entry
		out = binary.LittleEndian.AppendUint32(out, zipCentralSig)
		out = binary.LittleEndian.AppendUint16(out, 0x0314) // made by unix, version 20
		out = binary.LittleEndian.AppendUint16(out, 20)
		out = binary.LittleEndian.AppendUint16(out, e.flags)
		out = binary.LittleEndian.AppendUint16(out, e.method)
		out = binary.LittleEndian.AppendUint16(out, 0x6000)
		out = binary.LittleEndian.AppendUint16(out, 0x5A21)
		out = binary.LittleEndian.AppendUint32(out, c.crc)
		out = binary.LittleEndian.AppendUint32(out, uint32(c.csize))
		out = binary.LittleEndian.AppendUint32(out, uint32(len(e.data)))
		out = binary.LittleEndian.AppendUint16(out, uint16(len(e.name)))
		out = binary.LittleEndian.AppendUint16(out, uint16(len(e.extra)))
		out = binary.LittleEndian.AppendUint16(out, uint16(len(e.comment)))
		out = binary.LittleEndian.AppendUint16(out, 0)
		out = binary.LittleEndian.AppendUint16(out, 0)
		out = binary.LittleEndian.AppendUint32(out, 0o100644<<16)
		out = binary.LittleEndian.AppendUint32(out, uint32(c.off))
		out = append(out, e.name...)
		out = append(out, e.extra...)
		out = append(out, e.comment...)
	}
	cdLen := len(out) - cdStart
	out = binary.LittleEndian.AppendUint32(out, zipEndSig)
	out = binary.LittleEndian.AppendUint16(out, 0)
	out = binary.LittleEndian.AppendUint16(out, 0)
	out = binary.LittleEndian.AppendUint16(out, uint16(len(dir)))
	out = binary.LittleEndian.AppendUint16(out, uint16(len(dir)))
	out = binary.LittleEndian.AppendUint32(out, uint32(cdLen))
	out = binary.LittleEndian.AppendUint32(out, uint32(cdStart))
	out = binary.LittleEndian.AppendUint16(out, uint16(len(archiveComment)))
	out = append(out, archiveComment...)
	out = append(out, trailer...)
	return out
}

// readZIPStdlib reads every member with archive/zip (the oracle) and returns
// the names in directory order and the contents. Any error fails the test.
func readZIPStdlib(t *testing.T, data []byte) ([]string, map[string][]byte) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("archive/zip rejects the output: %v", err)
	}
	var names []string
	files := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", f.Name, err)
		}
		names = append(names, f.Name)
		files[f.Name] = b
	}
	return names, files
}

// stdlibZIP builds an archive with archive/zip: the oracle's own writer.
func stdlibZIP(t *testing.T, members map[string][]byte, order []string, comment string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range order {
		fw, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(members[name]); err != nil {
			t.Fatal(err)
		}
	}
	w.SetComment(comment)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// tinyPNGWithText returns a 4x4 PNG with a tEXt chunk holding text.
func tinyPNGWithText(t testing.TB, text string) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 7)
	}
	_ = color.NRGBA{}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return insertBeforeIEND(buf.Bytes(), pngChunk("tEXt", append([]byte("Comment\x00"), []byte(text)...)))
}

// TestZIPRewriteKeepsMembersAndDropsMetadata: a stdlib-written archive with
// comments, owner ids and times is rewritten. The oracle reads the same members
// with the same bytes, and the metadata is gone and reported.
func TestZIPRewriteKeepsMembersAndDropsMetadata(t *testing.T) {
	members := map[string][]byte{
		"a.txt":   bytes.Repeat([]byte("hello zip "), 50),
		"dir/b.x": {1, 2, 3, 4, 5},
	}
	order := []string{"a.txt", "dir/b.x"}
	in := stdlibZIP(t, members, order, "CANARY7731 archive comment")
	res := mustClean(t, in, Options{IncludeValues: true})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("archive comment survived")
	}
	names, files := readZIPStdlib(t, res.Data)
	if len(names) != 2 || names[0] != "a.txt" || names[1] != "dir/b.x" {
		t.Fatalf("names = %v, want the same two in order", names)
	}
	for _, n := range order {
		if !bytes.Equal(files[n], members[n]) {
			t.Fatalf("%s changed", n)
		}
	}
	if !hasKind(res.Report.Removed, KindComment) {
		t.Fatal("archive comment not reported")
	}
	if !hasKind(res.Report.Removed, KindDates) {
		t.Fatal("member times not reported")
	}
}

// TestZIPPlantedMetadataIsGone: a canary in the member comment, an extra field
// (owner ids and a timestamp), the directory comment, the bytes after the end
// record, a gap between members and an unlisted local entry is absent from the
// output, and each place is reported.
func TestZIPPlantedMetadataIsGone(t *testing.T) {
	ownerExtra := append(binaryLE16(0x7875), append(binaryLE16(11), []byte{1, 4, 0xE8, 3, 0, 0, 4, 0xE8, 3, 0, 0}...)...)
	timeExtra := append(binaryLE16(0x5455), append(binaryLE16(5), []byte{1, 0, 0, 0, 0}...)...)
	in := buildZIP([]zipTestEntry{
		{name: "one.txt", data: []byte("first member"), method: 8, extra: append(ownerExtra, timeExtra...), comment: []byte("CANARY7731 member comment"), gap: []byte("CANARY7731 gap")},
		{name: "two.txt", data: []byte("second member"), method: 0},
	}, []byte("CANARY7731 archive"), []byte("CANARY7731 after end"))
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("planted text survived: %q", res.Data)
	}
	names, files := readZIPStdlib(t, res.Data)
	if len(names) != 2 || string(files["one.txt"]) != "first member" || string(files["two.txt"]) != "second member" {
		t.Fatalf("members changed: %v %v", names, files)
	}
	for _, k := range []Kind{KindComment, KindDevice, KindDates, KindTrailing} {
		if !hasKind(res.Report.Removed, k) {
			t.Fatalf("kind %s not reported: %+v", k, res.Report.Removed)
		}
	}
}

// TestZIPUnlistedLocalEntryIsDropped: a local header that the directory does not
// list is data the archive does not describe. It is dropped and reported.
func TestZIPUnlistedLocalEntryIsDropped(t *testing.T) {
	ghost := buildZIP([]zipTestEntry{{name: "ghost.txt", data: []byte("CANARY7731 hidden")}}, nil, nil)
	ghost = ghost[:len(ghost)-zipEndLen] // local entry only, without directory
	in := buildZIP([]zipTestEntry{{name: "real.txt", data: []byte("visible"), gap: ghost}}, nil, nil)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("unlisted local entry survived")
	}
	if !hasKind(res.Report.Removed, KindTrailing) {
		t.Fatal("unlisted bytes not reported")
	}
}

// TestZIPMemberIsCleanedRecursively: a PNG inside the archive is cleaned by the
// PNG cleaner, and its findings are reported with the member name.
func TestZIPMemberIsCleanedRecursively(t *testing.T) {
	png := tinyPNGWithText(t, "CANARY7731 inside")
	in := buildZIP([]zipTestEntry{{name: "pic.png", data: png, method: 8}}, nil, nil)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("text in an embedded PNG survived")
	}
	_, files := readZIPStdlib(t, res.Data)
	if _, err := png2(files["pic.png"]); err != nil {
		t.Fatalf("embedded PNG no longer decodes: %v", err)
	}
	found := false
	for _, f := range res.Report.Removed {
		if bytes.HasPrefix([]byte(f.Location), []byte("member pic.png: ")) {
			found = true
		}
	}
	if !found {
		t.Fatalf("embedded findings not listed under the member name: %+v", res.Report.Removed)
	}
}

// TestZIPUnknownMemberIsKeptAndListed: a member of a type the package does not
// clean is kept byte for byte, and it is listed under Kept with its name.
func TestZIPUnknownMemberIsKeptAndListed(t *testing.T) {
	blob := []byte("\x00\x01 opaque bytes CANARY7731")
	in := buildZIP([]zipTestEntry{{name: "blob.bin", data: blob, method: 8}}, nil, nil)
	res := mustClean(t, in, Options{})
	_, files := readZIPStdlib(t, res.Data)
	if !bytes.Equal(files["blob.bin"], blob) {
		t.Fatal("unknown member changed")
	}
	if !hasLocationContaining(res.Report.Kept, "blob.bin") {
		t.Fatalf("unknown member not listed under Kept: %+v", res.Report.Kept)
	}
}

// TestZIPRefusals: each structure the rewrite cannot reproduce exactly is
// refused with its typed error.
func TestZIPRefusals(t *testing.T) {
	ok := buildZIP([]zipTestEntry{{name: "a.txt", data: []byte("x")}}, nil, nil)
	cases := map[string]struct {
		data []byte
		want error
	}{
		"encrypted member": {buildZIP([]zipTestEntry{{name: "a.txt", data: []byte("x"), flags: 1}}, nil, nil), ErrEncrypted},
		"duplicate name":   {buildZIP([]zipTestEntry{{name: "a.txt", data: []byte("x")}, {name: "a.txt", data: []byte("y")}}, nil, nil), ErrMalformed},
		"path traversal":   {buildZIP([]zipTestEntry{{name: "../evil.txt", data: []byte("x")}}, nil, nil), ErrMalformed},
		"absolute name":    {buildZIP([]zipTestEntry{{name: "/etc/x", data: []byte("x")}}, nil, nil), ErrMalformed},
		"bad member CRC":   {buildZIP([]zipTestEntry{{name: "a.txt", data: []byte("x"), badCRC: true}}, nil, nil), ErrMalformed},
		"ZIP64 locator": {append(append([]byte(nil), ok[:len(ok)-zipEndLen]...),
			append(binaryLE32(zipZip64Sig), append(make([]byte, 16), ok[len(ok)-zipEndLen:]...)...)...), ErrUnsupported},
	}
	for name, c := range cases {
		_, err := Clean(context.Background(), c.data, Options{})
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", name, err, c.want)
		}
	}
}

// TestZIPEmptyArchiveAndIdempotence: an empty archive is valid, and cleaning a
// cleaned archive changes nothing.
func TestZIPEmptyArchiveAndIdempotence(t *testing.T) {
	empty := buildZIP(nil, nil, nil)
	res := mustClean(t, empty, Options{})
	if _, files := readZIPStdlib(t, res.Data); len(files) != 0 {
		t.Fatal("empty archive gained members")
	}
	in := buildZIP([]zipTestEntry{{name: "a.txt", data: []byte("abc"), method: 8, comment: []byte("c")}}, []byte("c"), nil)
	first := mustClean(t, in, Options{})
	second := mustClean(t, first.Data, Options{})
	if !bytes.Equal(first.Data, second.Data) {
		t.Fatal("cleaning twice changed the archive")
	}
	if len(second.Report.Removed) != 1 || second.Report.Removed[0].Kind != KindDates {
		t.Fatalf("second pass should only report the fixed member date, got %+v", second.Report.Removed)
	}
}

// binaryLE16 and binaryLE32 return little-endian bytes for test records.
func binaryLE16(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }
func binaryLE32(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }

// png2 decodes a PNG with the standard library, the independent decoder.
func png2(b []byte) (image.Image, error) { return png.Decode(bytes.NewReader(b)) }

// hasKind reports whether a finding of kind k is in list.
func hasKind(list []Finding, k Kind) bool {
	_, ok := findKind(list, k)
	return ok
}

// TestDeflateLevelOfManySmallParts checks that a normal archive gets the level that was
// asked for, and that only small parts after the first slowParts get the fastest one.
func TestDeflateLevelOfManySmallParts(t *testing.T) {
	want := func(level int, plain []byte) []byte {
		var b bytes.Buffer
		w, err := flate.NewWriter(&b, level)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(plain)
		_ = w.Close()
		return b.Bytes()
	}
	small := bytes.Repeat([]byte("abcdefg hijk abcd efghi "), 100)
	large := bytes.Repeat(small, 3)
	if bytes.Equal(want(flate.BestSpeed, small), want(flate.BestCompression, small)) {
		t.Fatal("the levels give the same bytes, so this test checks nothing")
	}
	j := newJob(context.Background(), Options{}.withDefaults(), FormatZIP)
	for _, c := range []struct {
		packed int
		plain  []byte
		level  int
	}{
		{0, small, flate.BestCompression}, {slowParts - 1, small, flate.BestCompression},
		{slowParts, small, flate.BestSpeed}, {slowParts, large, flate.BestCompression},
	} {
		j.shared.packed = c.packed
		got, err := j.deflate(flate.BestCompression, c.plain)
		if err != nil || !bytes.Equal(got, want(c.level, c.plain)) {
			t.Errorf("part %d of %d bytes: not level %d (%v)", c.packed+1, len(c.plain), c.level, err)
		}
	}
}
