package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// jxlCodestream returns the codestream of a naked fixture.
func jxlCodestream(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "jxl", name))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(b, jxlSignatureBox) {
		boxes, err := parseJP2Boxes(newJob(context.Background(), Options{}.withDefaults(), FormatJXL), b)
		if err != nil {
			t.Fatal(err)
		}
		var cs []byte
		for _, bx := range boxes {
			switch bx.typ {
			case "jxlc":
				cs = append(cs, bx.body...)
			case "jxlp":
				cs = append(cs, bx.body[4:]...)
			}
		}
		return cs
	}
	return b
}

// jxlFixtures are naked or container fixtures that the cleaner must accept.
var jxlFixtures = []string{
	"rgb_lossy.jxl", "rgb_lossless.jxl", "rgb_prog.jxl", "gray_lossless.jxl",
	"alpha.jxl", "orient.jxl", "orient_jpeg.jxl", "xmp_container.jxl",
	"jpeg_plain.jxl", "jpeg_container.jxl", "plain_enc.jxl",
}

func TestJXLFixturesHeaderChecked(t *testing.T) {
	for _, f := range jxlFixtures {
		cs := jxlCodestream(t, f)
		if err := jxlCheckCodestream(cs); err != nil {
			t.Errorf("%s: header refused: %v", f, err)
		}
	}
}

// TestJXLNamedFixturesRefused checks the frame name and the extra channel name
// written by libjxl's own encoder are found and refused. The fixtures are
// produced by scripts/gates/jxl_named_fixtures.py.
func TestJXLNamedFixturesRefused(t *testing.T) {
	cases := []struct {
		file, want string
	}{
		{"named_frame_enc.jxl", "frame name"},
		{"named_extra_enc.jxl", "extra channel name"},
	}
	for _, c := range cases {
		err := jxlCheckCodestream(jxlCodestream(t, c.file))
		if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want an unsupported %s refusal, got %v", c.file, c.want, err)
		}
	}
	if err := jxlCheckCodestream(jxlCodestream(t, "plain_enc.jxl")); err != nil {
		t.Errorf("plain encoder output refused: %v", err)
	}
}

// jxlBox builds an ISOBMFF-style box.
func jxlBox(t *testing.T, typ string, body []byte) []byte {
	t.Helper()
	b, err := makeJP2Box(typ, body)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// jxlContainer wraps a codestream with metadata boxes.
func jxlContainer(t *testing.T, cs []byte, extra ...[]byte) []byte {
	t.Helper()
	out := append([]byte{}, jxlSignatureBox...)
	out = append(out, jxlBox(t, "ftyp", []byte("jxl \x00\x00\x00\x00jxl "))...)
	for _, e := range extra {
		out = append(out, e...)
	}
	return append(out, jxlBox(t, "jxlc", cs)...)
}

// TestJXLContainerMetadataDropped checks that every metadata box is removed,
// the codestream bytes are unchanged, and the output cleans to itself.
func TestJXLContainerMetadataDropped(t *testing.T) {
	cs := jxlCodestream(t, "rgb_lossy.jxl")
	exif := jxlBox(t, "Exif", append([]byte{0, 0, 0, 0}, []byte("II*\x00CANARY-EXIF-7731")...))
	xml := jxlBox(t, "xml ", []byte("<x:xmpmeta>CANARY-XMP-7731</x:xmpmeta>"))
	jumb := jxlBox(t, "jumb", []byte("CANARY-JUMB-7731"))
	brob := jxlBox(t, "brob", []byte("btxtCANARY-BROB-7731"))
	jbrd := jxlBox(t, "jbrd", []byte("CANARY-JBRD-7731 APP COM"))
	unknown := jxlBox(t, "zzzz", []byte("CANARY-UNKNOWN-7731"))
	in := jxlContainer(t, cs, exif, xml, jumb, brob, jbrd, unknown)
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	for _, c := range []string{"CANARY-EXIF", "CANARY-XMP", "CANARY-JUMB", "CANARY-BROB", "CANARY-JBRD", "CANARY-UNKNOWN"} {
		if bytes.Contains(res.Data, []byte(c)) {
			t.Errorf("%s survived", c)
		}
	}
	if !bytes.Contains(res.Data, cs) {
		t.Error("codestream bytes changed")
	}
	if len(res.Report.Removed) == 0 {
		t.Error("no removals listed")
	}
	again, err := Clean(context.Background(), res.Data, Options{})
	if err != nil {
		t.Fatalf("second clean: %v", err)
	}
	if !bytes.Equal(again.Data, res.Data) {
		t.Error("cleaning is not idempotent")
	}
}

// TestJXLPartsJoinedAsCodestream splits the codestream across jxlp boxes and
// checks the output carries it once as jxlc.
func TestJXLPartsJoinedAsCodestream(t *testing.T) {
	cs := jxlCodestream(t, "rgb_lossy.jxl")
	half := len(cs) / 2
	part := func(idx uint32, last bool, body []byte) []byte {
		v := idx
		if last {
			v |= 0x80000000
		}
		hdr := make([]byte, 4)
		binary.BigEndian.PutUint32(hdr, v)
		return jxlBox(t, "jxlp", append(hdr, body...))
	}
	var in []byte
	in = append(in, jxlSignatureBox...)
	in = append(in, jxlBox(t, "ftyp", []byte("jxl \x00\x00\x00\x00jxl "))...)
	in = append(in, part(0, false, cs[:half])...)
	in = append(in, part(1, true, cs[half:])...)
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	if !bytes.Contains(res.Data, jxlBox(t, "jxlc", cs)) {
		t.Error("joined codestream is not written as one jxlc box")
	}
}

// TestJXLPartsOutOfOrderRefused checks that a part index out of sequence is
// refused.
func TestJXLPartsOutOfOrderRefused(t *testing.T) {
	cs := jxlCodestream(t, "rgb_lossy.jxl")
	hdr := make([]byte, 4)
	binary.BigEndian.PutUint32(hdr, 1|0x80000000)
	var in []byte
	in = append(in, jxlSignatureBox...)
	in = append(in, jxlBox(t, "jxlp", append(hdr, cs...))...)
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("out-of-order part not refused as malformed: %v", err)
	}
}

// TestJXLNakedCodestreamKept checks a naked codestream is returned unchanged.
func TestJXLNakedCodestreamKept(t *testing.T) {
	cs := jxlCodestream(t, "rgb_lossy.jxl")
	res, err := Clean(context.Background(), cs, Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	if !bytes.Equal(res.Data, cs) {
		t.Error("naked codestream changed")
	}
}

// TestJXLFrameDCWalked checks a progressive DC frame, which is a second frame,
// is walked to the end of the codestream and accepted unchanged.
func TestJXLFrameDCWalked(t *testing.T) {
	cs := jxlCodestream(t, "rgb_dc.jxl")
	if end, err := jxlWalk(cs); err != nil || end != len(cs) {
		t.Fatalf("DC frame walk ends at %d of %d: %v", end, len(cs), err)
	}
	res, err := Clean(context.Background(), cs, Options{})
	if err != nil {
		t.Fatalf("DC frame not accepted: %v", err)
	}
	if !bytes.Equal(res.Data, cs) {
		t.Error("DC frame codestream changed")
	}
}

// TestJXLBoxesOverrun checks a container box that runs past the file is
// malformed.
func TestJXLBoxesOverrun(t *testing.T) {
	in := append([]byte{}, jxlSignatureBox...)
	in = append(in, []byte{0, 0, 0, 40, 'j', 'x', 'l', 'c', 1, 2, 3}...)
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("overrunning box not refused as malformed: %v", err)
	}
}

// jxlBitWriter appends bits least significant bit first, as JPEG XL reads them.
type jxlBitWriter struct {
	out []byte
	n   uint64
}

func (w *jxlBitWriter) bit(b uint32) {
	if w.n%8 == 0 {
		w.out = append(w.out, 0)
	}
	if b&1 == 1 {
		w.out[w.n/8] |= 1 << (w.n % 8)
	}
	w.n++
}

// bits writes a string of '0' and '1' characters.
func (w *jxlBitWriter) bits(s string) {
	for _, c := range s {
		w.bit(uint32(c - '0'))
	}
}

// zeros writes n zero bits.
func (w *jxlBitWriter) zeros(n int) {
	for i := 0; i < n; i++ {
		w.bit(0)
	}
}

// copyBits copies bits [from, to) of src.
func (w *jxlBitWriter) copyBits(src []byte, from, to uint64) {
	for p := from; p < to; p++ {
		w.bit(uint32(src[p/8]>>(p%8)) & 1)
	}
}

// TestJXLLoopFilterLayouts checks the loop filter parse ends exactly where the
// bits say. The header up to the frame name comes from a real fixture; each case
// appends one loop filter layout, the extension selector, and the expected end.
// The fixtures alone never exercise the optional loop filter branches.
func TestJXLLoopFilterLayouts(t *testing.T) {
	cs := jxlCodestream(t, "rgb_lossy.jxl")
	lay, err := jxlLocateFrame(cs)
	if err != nil {
		t.Fatal(err)
	}
	stream := cs[2:]
	// Each layout is written after the empty frame name and before the
	// extension selector, which the loop below appends.
	// A non-default loop filter ends with its own extension selector ("00").
	cases := []struct {
		name string
		lf   func(w *jxlBitWriter)
	}{
		{"all default", func(w *jxlBitWriter) { w.bits("1") }},
		{"gaborish off, epf off", func(w *jxlBitWriter) { w.bits("0"); w.bits("0"); w.bits("00"); w.bits("00") }},
		{"gaborish on, default weights, epf off", func(w *jxlBitWriter) { w.bits("0"); w.bits("1"); w.bits("0"); w.bits("00"); w.bits("00") }},
		{"gaborish custom, epf off", func(w *jxlBitWriter) {
			w.bits("0")
			w.bits("1")
			w.bits("1")
			w.zeros(6 * 16)
			w.bits("00")
			w.bits("00")
		}},
		{"epf on with sharp, weights and sigma custom", func(w *jxlBitWriter) {
			w.bits("0")  // all default: no
			w.bits("0")  // gaborish off
			w.bits("01") // epf iterations = 2
			w.bits("1")  // sharpness table
			w.zeros(8 * 16)
			w.bits("1") // channel scales
			w.zeros(5 * 16)
			w.bits("1") // sigma: quant multiplier and three scales
			w.zeros(4 * 16)
			w.bits("00") // loop filter extensions: none
		}},
		{"epf on with sigma custom only", func(w *jxlBitWriter) {
			w.bits("0")
			w.bits("0")
			w.bits("01")
			w.bits("0") // sharpness table default
			w.bits("0") // channel scales default
			w.bits("1") // sigma custom
			w.zeros(4 * 16)
			w.bits("00") // loop filter extensions: none
		}},
	}
	for _, c := range cases {
		var w jxlBitWriter
		w.copyBits(stream, 0, lay.nameStart)
		w.bits("00") // empty frame name
		c.lf(&w)
		w.bits("00") // extension selector: none
		cut := append([]byte{0xFF, 0x0A}, w.out...)
		got, err := jxlLocateFrame(cut)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got.headerEnd != w.n {
			t.Errorf("%s: header ends at bit %d, want %d", c.name, got.headerEnd, w.n)
		}
	}
}

// TestJXLTrailingBytesDropped checks that bytes after the last frame are dropped
// and listed, for a naked codestream and for a container's codestream box.
func TestJXLTrailingBytesDropped(t *testing.T) {
	cs := jxlCodestream(t, "plain_enc.jxl")
	tail := []byte("trailing data")
	res, err := Clean(context.Background(), append(append([]byte{}, cs...), tail...), Options{})
	if err != nil {
		t.Fatalf("naked codestream with trailing bytes: %v", err)
	}
	if !bytes.Equal(res.Data, cs) {
		t.Error("naked codestream: trailing bytes kept")
	}
	if !reportHasKind(res, KindTrailing, len(tail)) {
		t.Error("naked codestream: trailing bytes not listed")
	}
	withTail := jxlContainer(t, append(append([]byte{}, cs...), tail...))
	res, err = Clean(context.Background(), withTail, Options{})
	if err != nil {
		t.Fatalf("container with trailing bytes: %v", err)
	}
	if !bytes.Equal(res.Data, jxlContainer(t, cs)) {
		t.Error("container: trailing bytes inside the codestream box kept")
	}
	if !reportHasKind(res, KindTrailing, len(tail)) {
		t.Error("container: trailing bytes not listed")
	}
}

// TestJXLCutCodestreamRefused checks that a codestream cut inside its last frame
// is refused rather than cleaned.
func TestJXLCutCodestreamRefused(t *testing.T) {
	cs := jxlCodestream(t, "rgb_lossy.jxl")
	if _, err := Clean(context.Background(), cs[:len(cs)-10], Options{}); err == nil {
		t.Fatal("cut codestream was accepted")
	}
}

// reportHasKind reports whether the result lists count bytes or items of kind.
func reportHasKind(res Result, kind Kind, count int) bool {
	for _, f := range res.Report.Removed {
		if f.Kind == kind && f.Count == count {
			return true
		}
	}
	return false
}

// TestJXLTOCEntriesDCLevel checks the table of contents count of a progressive
// DC frame uses the DC-level size. A 1000x750 frame at DC level 1 is one group
// (5 DC levels down, 125x94 blocks); without the shift it would be 12 groups
// plus the DC sections. The counts follow libjxl's FrameDimensions.
func TestJXLTOCEntriesDCLevel(t *testing.T) {
	dc := jxlFrame{frameType: jxlFrameDC, dcLevel: 1, groupShift: 1, passes: 1, upsampling: 1, xsize: 1000, ysize: 750}
	if n, err := jxlTOCEntries(dc); err != nil || n != 1 {
		t.Errorf("DC level 1 entries = %d (%v), want 1", n, err)
	}
	full := dc
	full.frameType = jxlFrameRegular
	full.dcLevel = 0
	if n, err := jxlTOCEntries(full); err != nil || n != 15 {
		t.Errorf("full frame entries = %d (%v), want 15", n, err)
	}
}

// TestJXLAnimationWalked checks animated codestreams. anim_partial has five
// frames, the last four are 200x19 partial frames; each partial frame stores a
// blend source even in replace mode. The walk must end at the file length, a
// one-byte cut must be refused, and the file must be accepted unchanged.
func TestJXLAnimationWalked(t *testing.T) {
	for _, name := range []string{"anim_partial.jxl", "anim_alpha.jxl"} {
		cs := jxlCodestream(t, name)
		if end, err := jxlWalk(cs); err != nil || end != len(cs) {
			t.Fatalf("%s: walk ends at %d of %d: %v", name, end, len(cs), err)
		}
		res, err := Clean(context.Background(), cs, Options{})
		if err != nil {
			t.Fatalf("%s: not accepted: %v", name, err)
		}
		if !bytes.Equal(res.Data, cs) {
			t.Errorf("%s: codestream changed", name)
		}
		if _, err := Clean(context.Background(), cs[:len(cs)-1], Options{}); err == nil {
			t.Errorf("%s: one-byte cut not refused", name)
		}
	}
}
