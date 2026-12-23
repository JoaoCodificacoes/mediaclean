package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"testing"
)

// jpBox writes a JP2 box with a 4-byte length.
func jpBox(typ string, parts ...[]byte) []byte {
	var body []byte
	for _, p := range parts {
		body = append(body, p...)
	}
	out := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(out, uint32(8+len(body)))
	copy(out[4:], typ)
	return append(out, body...)
}

// jpSig is the JP2 signature box.
var jpSig = jpBox("jP  ", []byte{0x0D, 0x0A, 0x87, 0x0A})

// jpIHDR is an image header for a 32 by 24 picture, 3 components, 8 bits.
var jpIHDR = jpBox("ihdr", []byte{0, 0, 0, 24, 0, 0, 0, 32, 0, 3, 7, 7, 0, 0})

// jpSRGB is an enumerated sRGB colour specification.
var jpSRGB = jpBox("colr", []byte{1, 0, 0, 0, 0, 0, 16})

// loadJ2K reads the committed codestream fixture (opj_compress output).
func loadJ2K(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/jp2/gen.j2k")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// jpFile assembles a JP2 file from its top-level boxes.
func jpFile(boxes ...[]byte) []byte {
	out := append([]byte(nil), jpSig...)
	for _, b := range boxes {
		out = append(out, b...)
	}
	return out
}

// jpBasic is a file with the usual boxes around cs.
func jpBasic(cs []byte, header ...[]byte) []byte {
	ftyp := jpBox("ftyp", []byte("jp2 \x00\x00\x00\x00jp2 "))
	hdr := append([][]byte{jpIHDR, jpSRGB}, header...)
	return jpFile(ftyp, jpBox("jp2h", hdr...), jpBox("jp2c", cs))
}

// TestJP2MetadataBoxesDropped checks XML, UUID, UUID-info, IPR, association, label,
// free and unknown boxes are dropped at the top level and in the header, and the
// canary inside each one is gone. The XMP uuid box is reported as XMP.
func TestJP2MetadataBoxesDropped(t *testing.T) {
	cs := loadJ2K(t)
	xmpUUID := append(append([]byte(nil), jp2XMPUUID...), []byte("CANARY7731-xmp")...)
	in := jpFile(
		jpBox("ftyp", []byte("jp2 \x00\x00\x00\x00jp2 ")),
		jpBox("jp2h", jpIHDR, jpSRGB,
			jpBox("CANA", []byte("CANARY7731-hdr")),
			jpBox("res ", jpBox("resc", make([]byte, 10)), jpBox("labl", []byte("CANARY7731-res")))),
		jpBox("jp2c", cs),
		jpBox("xml ", []byte("<x>CANARY7731-xml</x>")),
		jpBox("uuid", xmpUUID),
		jpBox("uuid", make([]byte, 16), []byte("CANARY7731-uuid")),
		jpBox("uinf", []byte("CANARY7731-uinf")),
		jpBox("ipr ", []byte("CANARY7731-ipr")),
		jpBox("asoc", []byte("CANARY7731-asoc")),
		jpBox("free", []byte("CANARY7731-free")),
		jpBox("CANA", []byte("CANARY7731-top")),
	)
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("a metadata box survived:\n%q", res.Data)
	}
	if _, ok := findKind(res.Report.Removed, KindXMP); !ok {
		t.Fatal("the XML or XMP box is not reported")
	}
	boxes, err := parseJP2Boxes(newJob(context.Background(), Options{}.withDefaults(), FormatJP2), res.Data)
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, b := range boxes {
		types = append(types, b.typ)
	}
	if len(types) != 4 || types[2] != "jp2h" || types[3] != "jp2c" {
		t.Fatalf("top-level boxes = %q, want jP, ftyp, jp2h, jp2c", types)
	}
}

// TestJP2CodestreamCommentRemoved checks the codestream inside a JP2 file has its
// COM marker removed, and that the JP2 output reads back as a JP2 file.
func TestJP2CodestreamCommentRemoved(t *testing.T) {
	cs := loadJ2K(t)
	res, err := Clean(context.Background(), jpBasic(cs), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findKind(res.Report.Removed, KindComment); !ok {
		t.Fatal("the codestream comment is not reported")
	}
	if _, err := Clean(context.Background(), res.Data, Options{}); err != nil {
		t.Fatalf("the output does not clean again: %v", err)
	}
}

// TestJP2ColourICCScrubbed checks an ICC profile in a colour specification goes
// through the ICC cleaner: the manufacturer name is removed, the file is kept.
func TestJP2ColourICCScrubbed(t *testing.T) {
	cs := loadJ2K(t)
	icc := testICC("CANARY7731-mfr")
	colr := jpBox("colr", append([]byte{2, 0, 0}, icc...))
	in := jpFile(jpBox("ftyp", []byte("jp2 \x00\x00\x00\x00jp2 ")), jpBox("jp2h", jpIHDR, colr), jpBox("jp2c", cs))
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(res.Data, []byte("CANARY7731-mfr")) {
		t.Fatal("the ICC manufacturer survived")
	}
	if _, ok := findKind(res.Report.Kept, KindColorProfile); !ok {
		t.Fatal("the kept profile is not listed")
	}
}

// TestJP2ColourOnlyICCDroppedRefused checks that when the only colour
// specification is an ICC profile that is dropped, the file is refused: the
// header would have no colour.
func TestJP2ColourOnlyICCDroppedRefused(t *testing.T) {
	cs := loadJ2K(t)
	colr := jpBox("colr", append([]byte{2, 0, 0}, []byte("not a profile")...))
	in := jpFile(jpBox("ftyp", []byte("jp2 \x00\x00\x00\x00jp2 ")), jpBox("jp2h", jpIHDR, colr), jpBox("jp2c", cs))
	_, err := Clean(context.Background(), in, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestJP2JPXRefused checks a JPX file (brand or JPX-only box) is refused.
func TestJP2JPXRefused(t *testing.T) {
	cs := loadJ2K(t)
	brand := jpFile(jpBox("ftyp", []byte("jpx \x00\x00\x00\x00jp2 ")), jpBox("jp2h", jpIHDR, jpSRGB), jpBox("jp2c", cs))
	compat := jpFile(jpBox("ftyp", []byte("jp2 \x00\x00\x00\x00jpx ")), jpBox("jp2h", jpIHDR, jpSRGB), jpBox("jp2c", cs))
	layers := jpFile(jpBox("ftyp", []byte("jp2 \x00\x00\x00\x00jp2 ")), jpBox("jp2h", jpIHDR, jpSRGB), jpBox("jp2c", cs), jpBox("jplh", []byte{}))
	for name, in := range map[string][]byte{"brand": brand, "compatible": compat, "layer box": layers} {
		_, err := Clean(context.Background(), in, Options{})
		if !errors.Is(err, ErrUnsupported) {
			t.Fatalf("%s: err = %v, want ErrUnsupported", name, err)
		}
	}
}

// TestJP2StructureRefused checks a file with no image header, or two codestreams,
// is refused.
func TestJP2StructureRefused(t *testing.T) {
	cs := loadJ2K(t)
	ftyp := jpBox("ftyp", []byte("jp2 \x00\x00\x00\x00jp2 "))
	noHeader := jpFile(ftyp, jpBox("jp2h", jpSRGB), jpBox("jp2c", cs))
	twoCodestreams := jpFile(ftyp, jpBox("jp2h", jpIHDR, jpSRGB), jpBox("jp2c", cs), jpBox("jp2c", cs))
	for name, in := range map[string][]byte{"no header": noHeader, "two codestreams": twoCodestreams} {
		if _, err := Clean(context.Background(), in, Options{}); err == nil {
			t.Fatalf("%s: cleaned", name)
		}
	}
}

// j2kSeg writes a marker segment with its length.
func j2kSeg(marker uint16, body ...[]byte) []byte {
	var b []byte
	for _, p := range body {
		b = append(b, p...)
	}
	out := []byte{byte(marker >> 8), byte(marker), 0, 0}
	binary.BigEndian.PutUint16(out[2:], uint16(len(b)+2))
	return append(out, b...)
}

// j2kTP writes a tile-part with the given header markers and data, with Psot set
// to its length. psot0 writes Psot 0 (the last tile-part).
func j2kTP(isot uint16, header []byte, data []byte, psot0 bool) []byte {
	part := []byte{0xFF, 0x90, 0, 10, byte(isot >> 8), byte(isot), 0, 0, 0, 0, 0, 1}
	part = append(part, header...)
	part = append(part, 0xFF, 0x93)
	part = append(part, data...)
	if !psot0 {
		binary.BigEndian.PutUint32(part[6:], uint32(len(part)))
	}
	return part
}

// synthCodestream builds a codestream with a main-header comment, a TLM marker
// listing two tile-parts (tile index and 4-byte length), and tile-parts with
// comments of their own.
func synthCodestream(lastPsot0 bool) []byte {
	return synthCodestreamTLM(lastPsot0, 0x50)
}

// synthCodestreamTLM is synthCodestream with the TLM Stlm byte given: 0x50 is a
// one-byte tile index and a 4-byte length, 0x10 a one-byte index and a 2-byte length.
// Its TLM entries are zero, so any patch shows.
func synthCodestreamTLM(lastPsot0 bool, stlm byte) []byte {
	st := int(stlm>>4) & 3
	pl := 2
	if stlm&0x40 != 0 {
		pl = 4
	}
	tlmBody := make([]byte, 2+2*(st+pl))
	tlmBody[1] = stlm
	siz := j2kSeg(0xFF51, make([]byte, 38), []byte{0, 0x03, 0x07, 1, 1, 0, 0, 0, 0})
	com := j2kSeg(0xFF64, []byte("\x00\x01CANARY7731-main"))
	// TLM: Ztlm 0, Stlm 0x50 (ST 1: one-byte tile index, SP 1: four-byte length).
	tlm := j2kSeg(0xFF55, tlmBody)
	cod := j2kSeg(0xFF52, []byte{0, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	hdr0 := append(append([]byte(nil), j2kSeg(0xFF64, []byte("\x00\x01CANARY7731-tile"))...), cod...)
	part0 := j2kTP(0, hdr0, []byte("PACKETS-0"), false)
	part1 := j2kTP(1, nil, []byte("PACKETS-1-DATA"), lastPsot0)
	cs := []byte{0xFF, 0x4F}
	cs = append(cs, siz...)
	cs = append(cs, com...)
	cs = append(cs, tlm...)
	cs = append(cs, part0...)
	cs = append(cs, part1...)
	return append(cs, 0xFF, 0xD9)
}

// checkTileParts walks a codestream and checks every Psot reaches the next SOT or
// EOC, that the TLM entries equal the tile-part lengths, and that no comment is
// left. It returns the tile-part data.
func checkTileParts(t *testing.T, cs []byte) [][]byte {
	t.Helper()
	var data [][]byte
	p := 2
	var tlmEntries []uint32
	for p+2 <= len(cs) {
		m := binary.BigEndian.Uint16(cs[p:])
		if m == j2kSOT {
			break
		}
		if m == j2kCOM {
			t.Fatalf("a comment marker survived at %d", p)
		}
		l := int(binary.BigEndian.Uint16(cs[p+2:]))
		if m == j2kTLM {
			stlm := cs[p+5]
			st := int(stlm>>4) & 3
			pl := 2
			if stlm&0x40 != 0 {
				pl = 4
			}
			for e := 6; e+st+pl <= 2+l; e += st + pl {
				v := uint32(0)
				for _, c := range cs[p+e+st : p+e+st+pl] {
					v = v<<8 | uint32(c)
				}
				tlmEntries = append(tlmEntries, v)
			}
		}
		p += 2 + l
	}
	var lengths []uint32
	for binary.BigEndian.Uint16(cs[p:]) == j2kSOT {
		psot := int(binary.BigEndian.Uint32(cs[p+6:]))
		end := p + psot
		if psot == 0 {
			end = len(cs) - 2
		}
		lengths = append(lengths, uint32(end-p))
		data = append(data, cs[p:end])
		p = end
	}
	if len(tlmEntries) != len(lengths) {
		t.Fatalf("TLM has %d entries for %d tile-parts", len(tlmEntries), len(lengths))
	}
	for i := range lengths {
		if tlmEntries[i] != lengths[i] {
			t.Fatalf("TLM entry %d = %d, tile-part is %d", i, tlmEntries[i], lengths[i])
		}
	}
	return data
}

// TestJ2KCommentsRemovedPsotAndTLMConsistent checks COM markers in the main header
// and in a tile-part header are dropped, each Psot and TLM entry is rewritten to
// the new length, and the packet data is copied unchanged.
func TestJ2KCommentsRemovedPsotAndTLMConsistent(t *testing.T) {
	for _, c := range []struct {
		psot0 bool
		stlm  byte
	}{{false, 0x50}, {true, 0x50}, {false, 0x10}, {true, 0x10}} {
		psot0 := c.psot0
		in := synthCodestreamTLM(psot0, c.stlm)
		res, err := Clean(context.Background(), in, Options{})
		if err != nil {
			t.Fatalf("psot0=%v: %v", psot0, err)
		}
		if bytes.Contains(res.Data, []byte("CANARY7731")) {
			t.Fatalf("psot0=%v stlm=%#x: a comment survived:\n%q", psot0, c.stlm, res.Data)
		}
		data := checkTileParts(t, res.Data)
		if !bytes.HasSuffix(data[0], []byte("PACKETS-0")) || !bytes.HasSuffix(data[1], []byte("PACKETS-1-DATA")) {
			t.Fatalf("psot0=%v: packet data changed: %q", psot0, data)
		}
		if _, ok := findKind(res.Report.Removed, KindComment); !ok {
			t.Fatal("comments are not reported")
		}
		if _, err := Clean(context.Background(), res.Data, Options{}); err != nil {
			t.Fatalf("psot0=%v stlm=%#x: output does not clean again: %v", psot0, c.stlm, err)
		}
	}
}

// TestJ2KTrailingAfterEOCDropped checks bytes after the end-of-codestream marker
// are dropped and reported.
func TestJ2KTrailingAfterEOCDropped(t *testing.T) {
	in := append(loadJ2K(t), []byte("CANARY7731-after-eoc")...)
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("bytes after EOC survived")
	}
	if _, ok := findKind(res.Report.Removed, KindTrailing); !ok {
		t.Fatal("trailing bytes not reported")
	}
}

// TestJ2KMalformedRefused checks a codestream with an unknown main-header marker,
// no end-of-codestream marker, or a bad length is refused with a typed error.
func TestJ2KMalformedRefused(t *testing.T) {
	good := synthCodestream(false)
	noEOC := good[:len(good)-2]
	unknown := append([]byte(nil), good[:2]...)
	unknown = append(unknown, j2kSeg(0xFF51, make([]byte, 38), []byte{0, 0x03, 0x07, 1, 1, 0, 0, 0, 0})...)
	unknown = append(unknown, j2kSeg(0xFF70, []byte("x"))...)
	unknown = append(unknown, good[2+len(unknown)-2:]...)
	badLen := append([]byte(nil), good...)
	binary.BigEndian.PutUint16(badLen[2+2:], 0xFFFF)
	for name, in := range map[string][]byte{"no EOC": noEOC, "unknown marker": unknown, "bad SIZ length": badLen} {
		_, err := Clean(context.Background(), in, Options{})
		if err == nil || !(errors.Is(err, ErrMalformed) || errors.Is(err, ErrUnsupported)) {
			t.Fatalf("%s: err = %v, want a typed refusal", name, err)
		}
	}
}
