package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// heifCanaries are planted in every place a HEIF file can hold text: item
// payloads, SEI and OBU messages, hvcC and av1C arrays, Exif and XMP items,
// item names, properties, meta and top-level boxes, unreferenced gaps and
// boxes appended after the file.
var heifCanaries = []string{
	"CANARY_T35", "CANARY_UDU", "CANARY_HVCC", "CANARY_FILLER", "CANARY_MAKE",
	"CANARY_XMP", "CANARY_DEPTH", "CANARY_JUNK", "CANARY_UDES", "CANARY_UUID",
	"CANARY_XML", "CANARY_HDLR", "CANARY_FREE", "CANARY_UUIDBOX", "CANARY_UNKNOWNBOX",
	"CANARY_APPENDED", "CANARY_GAP", "CANARY_ALPHANAME", "CANARY_THUMBNAME",
	"CANARY_CTYPE", "CANARY_CENC", "CANARY_SKIP", "CANARY_UDTA", "CANARY_METAUDTA",
}

// richHEIF builds a file with a kept primary, alpha, Exif, XMP, a thumbnail, a
// depth map, an unknown item and a canary in each place from heifCanaries.
func richHEIF() tFile {
	vps, sps, pps := nal(32, []byte("VPS")), nal(33, []byte("SPS")), nal(34, []byte("PPS"))
	slice := nal(19, []byte("SLICEDATA"))
	prefixSEI := seiNAL(seiMessage(4, []byte("CANARY_T35")), seiMessage(132, []byte("KEEPME_HASH")))
	suffixSEI := seiNALType(40, seiMessage(5, []byte("CANARY_UDU")))
	filler := nal(38, []byte("CANARY_FILLER"))
	primaryData := lenPrefixed(vps, sps, pps, slice, prefixSEI, suffixSEI, filler)
	hvcc := tHvcC(
		hvcArray(32, vps, sps, pps),
		hvcArray(39, seiNAL(seiMessage(5, []byte("CANARY_HVCC")))),
	)
	alphaData := lenPrefixed(nal(19, []byte("ALPHADATA")))
	uuidBody := append(make([]byte, 16), []byte("CANARY_UUID")...)
	topUUID := append(make([]byte, 16), []byte("CANARY_UUIDBOX")...)
	udes := tFull("udes", 0, 0, []byte("en\x00CANARY_UDES\x00\x00"))
	return tFile{
		primary: 1,
		items: []tItem{
			{id: 1, typ: "hvc1", data: primaryData, props: []tAssoc{{prop: 1, essential: true}, {prop: 2}, {prop: 3}, {prop: 4}, {prop: 5}}},
			{id: 2, typ: "Exif", data: exifItem(0, "CANARY_MAKE")},
			{id: 3, typ: "mime", name: "application/rdf+xml", contentType: "application/CANARY_CTYPE", contentEncoding: "CANARY_CENC", data: []byte("CANARY_XMP")},
			{id: 4, typ: "hvc1", name: "CANARY_THUMBNAME", data: lenPrefixed(nal(19, []byte("THUMB"))), props: []tAssoc{{prop: 2}}},
			{id: 5, typ: "hvc1", data: lenPrefixed(nal(19, []byte("CANARY_DEPTH"))), props: []tAssoc{{prop: 6}}},
			{id: 6, typ: "hvc1", name: "CANARY_ALPHANAME", data: alphaData, props: []tAssoc{{prop: 7}, {prop: 8}}},
			{id: 7, typ: "junk", data: []byte("CANARY_JUNK")},
		},
		props: [][]byte{
			hvcc,
			tIspe(320, 240),
			tNclx(),
			udes,
			tBox("uuid", uuidBody),
			tAuxC("urn:mpeg:hevc:2015:auxid:2"),
			tAuxC("urn:mpeg:hevc:2015:auxid:1"),
			tHvcC(hvcArray(32, vps, sps, pps)),
		},
		refs: []tRef{
			{typ: "thmb", from: 4, to: []uint32{1}},
			{typ: "cdsc", from: 2, to: []uint32{1}},
			{typ: "cdsc", from: 3, to: []uint32{1}},
			{typ: "auxl", from: 5, to: []uint32{1}},
			{typ: "auxl", from: 6, to: []uint32{1}},
		},
		groups:    [][]byte{tFull("altr", 0, 0, append(append(be32b(100), be32b(2)...), append(be32b(1), be32b(4)...)...))},
		metaExtra: [][]byte{tFull("xml ", 0, 0, []byte("CANARY_XML\x00")), tBox("udta", []byte("CANARY_METAUDTA"))},
		topBefore: [][]byte{tBox("free", []byte("CANARY_FREE")), tBox("skip", []byte("CANARY_SKIP"))},
		topAfter: [][]byte{
			tBox("uuid", topUUID),
			tBox("zzzz", []byte("CANARY_UNKNOWNBOX")),
			tBox("apnd", []byte("CANARY_APPENDED")),
			tBox("udta", []byte("CANARY_UDTA")),
		},
		mdatGap:  []byte("CANARY_GAP"),
		hdlrName: "CANARY_HDLR",
	}
}

// tAuxC builds an auxC property with the given auxiliary type URN.
func tAuxC(urn string) []byte {
	return tFull("auxC", 0, 0, append([]byte(urn), 0))
}

// seiNALType builds an SEI NAL unit of the given type (39 prefix, 40 suffix).
func seiNALType(typ byte, msgs ...[]byte) []byte {
	var rbsp []byte
	for _, m := range msgs {
		rbsp = append(rbsp, m...)
	}
	rbsp = append(rbsp, 0x80)
	return append([]byte{typ << 1, 0x01}, rbsp...)
}

// tBoxes walks the top-level boxes of a file. It is a plain reader for the
// tests, not the cleaner's parser.
func tBoxes(t *testing.T, data []byte) map[string][][]byte {
	t.Helper()
	out := map[string][][]byte{}
	for p := 0; p+8 <= len(data); {
		size := int(be32(data, p))
		typ := string(data[p+4 : p+8])
		if size < 8 || p+size > len(data) {
			t.Fatalf("bad top-level box %q at %d", typ, p)
		}
		out[typ] = append(out[typ], data[p+8:p+size])
		p += size
	}
	return out
}

// tPropTypes returns the property types linked to an item in the output, read
// from the ipma and ipco boxes by a plain walk. irot and imir are written with
// their value (irot:3, imir:0).
func tPropTypes(t *testing.T, out []byte, id uint32) []string {
	t.Helper()
	meta := tChildren(t, tBoxes(t, out)["meta"][0][4:])
	iprp := tChildren(t, meta["iprp"][0])
	var props []string
	for _, b := range tChildrenList(t, iprp["ipco"][0]) {
		desc := b.typ
		if (b.typ == "irot" || b.typ == "imir") && len(b.payload) > 0 {
			desc = fmt.Sprintf("%s:%d", b.typ, b.payload[0]&3)
			if b.typ == "imir" {
				desc = fmt.Sprintf("imir:%d", b.payload[0]&1)
			}
		}
		props = append(props, desc)
	}
	ipma := iprp["ipma"][0][4:]
	n := int(be32(ipma, 0))
	p := 4
	for i := 0; i < n; i++ {
		item := uint32(binary.BigEndian.Uint16(ipma[p:]))
		p += 2
		cnt := int(ipma[p])
		p++
		var got []string
		for k := 0; k < cnt; k++ {
			idx := int(ipma[p] & 0x7F)
			p++
			if item == id && idx >= 1 {
				got = append(got, props[idx-1])
			}
		}
		if item == id {
			return got
		}
	}
	return nil
}

type tBoxInfo struct {
	typ     string
	payload []byte
}

// tChildrenList walks the child boxes of a payload that starts with boxes.
func tChildrenList(t *testing.T, b []byte) []tBoxInfo {
	t.Helper()
	var out []tBoxInfo
	for p := 0; p+8 <= len(b); {
		size := int(be32(b, p))
		if size < 8 || p+size > len(b) {
			t.Fatalf("bad child box at %d", p)
		}
		out = append(out, tBoxInfo{typ: string(b[p+4 : p+8]), payload: b[p+8 : p+size]})
		p += size
	}
	return out
}

// tChildren maps the child boxes of a payload by type.
func tChildren(t *testing.T, b []byte) map[string][][]byte {
	t.Helper()
	out := map[string][][]byte{}
	for _, c := range tChildrenList(t, b) {
		out[c.typ] = append(out[c.typ], c.payload)
	}
	return out
}

func tMdat(t *testing.T, out []byte) []byte {
	t.Helper()
	m := tBoxes(t, out)["mdat"]
	if len(m) != 1 {
		t.Fatalf("want one mdat, got %d", len(m))
	}
	return m[0]
}

func cleanHEIFBytes(t *testing.T, data []byte) Result {
	t.Helper()
	return mustClean(t, data, Options{})
}

func TestHEIFCanariesRemoved(t *testing.T) {
	in := richHEIF().bytes()
	for _, c := range heifCanaries {
		if !bytes.Contains(in, []byte(c)) {
			t.Fatalf("test file does not hold canary %s", c)
		}
	}
	res := cleanHEIFBytes(t, in)
	for _, c := range heifCanaries {
		if bytes.Contains(res.Data, []byte(c)) {
			t.Errorf("canary %s survived cleaning", c)
		}
	}
	if res.Format != FormatHEIC {
		t.Errorf("format = %s, want HEIC", res.Format)
	}
}

// tExtent returns the bytes that the iloc entry of an item points to.
func tExtent(t *testing.T, out []byte, id uint32) []byte {
	t.Helper()
	meta := tChildren(t, tBoxes(t, out)["meta"][0][4:])
	iloc := meta["iloc"][0]
	ver := iloc[0]
	offSize, lenSize := int(iloc[4]>>4), int(iloc[4]&15)
	n := int(binary.BigEndian.Uint16(iloc[6:]))
	p := 8
	for i := 0; i < n; i++ {
		item := uint32(binary.BigEndian.Uint16(iloc[p:]))
		p += 2
		if ver >= 1 {
			p += 2
		}
		p += 2 // data reference index
		count := int(binary.BigEndian.Uint16(iloc[p:]))
		p += 2
		off := int(binary.BigEndian.Uint32(iloc[p:]))
		if offSize != 4 {
			t.Fatalf("test expects 4-byte offsets")
		}
		p += offSize
		length := int(binary.BigEndian.Uint32(iloc[p:]))
		p += lenSize
		if count != 1 {
			t.Fatalf("test expects one extent per item")
		}
		if item == id {
			return out[off : off+length]
		}
	}
	t.Fatalf("item %d not in iloc", id)
	return nil
}

// TestHEIFExtentsResolve checks that every kept item's iloc extent points at its
// own bytes in the file, not at a neighbour.
func TestHEIFExtentsResolve(t *testing.T) {
	res := cleanHEIFBytes(t, richHEIF().bytes())
	if got := tExtent(t, res.Data, 6); !bytes.Equal(got, lenPrefixed(nal(19, []byte("ALPHADATA")))) {
		t.Errorf("alpha extent = %x", got)
	}
	primary := tExtent(t, res.Data, 1)
	if !bytes.Contains(primary, []byte("SLICEDATA")) || !bytes.Contains(primary, []byte("KEEPME_HASH")) {
		t.Errorf("primary extent does not hold the primary picture: %x", primary)
	}
}

func TestHEIFKeptPicturesAreByteIdentical(t *testing.T) {
	res := cleanHEIFBytes(t, richHEIF().bytes())
	mdat := tMdat(t, res.Data)
	for _, want := range []string{"SLICEDATA", "ALPHADATA", "KEEPME_HASH"} {
		if !bytes.Contains(mdat, []byte(want)) {
			t.Errorf("kept data %s missing from mdat", want)
		}
	}
	if bytes.Contains(mdat, []byte("THUMB")) || bytes.Contains(mdat, []byte("CANARY_DEPTH")) {
		t.Errorf("thumbnail or depth picture kept in mdat")
	}
	if !bytes.Contains(res.Data, []byte("ALPHADATA")) {
		t.Errorf("alpha picture missing")
	}
}

func TestHEIFPropertiesOfKeptItem(t *testing.T) {
	res := cleanHEIFBytes(t, richHEIF().bytes())
	got := tPropTypes(t, res.Data, 1)
	want := []string{"hvcC", "ispe", "colr"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("primary properties = %v, want %v (udes and uuid dropped)", got, want)
	}
	if alpha := tPropTypes(t, res.Data, 2); len(alpha) != 0 {
		t.Errorf("dropped item 2 unexpectedly kept properties %v", alpha)
	}
}

func TestHEIFHEVCSEIFilter(t *testing.T) {
	vps, sps, pps := nal(32, []byte("VPS")), nal(33, []byte("SPS")), nal(34, []byte("PPS"))
	slice := nal(19, []byte("SLICEDATA"))
	item := lenPrefixed(vps, sps, pps, slice,
		seiNAL(seiMessage(4, []byte("CANARY_T35")), seiMessage(132, []byte("KEEPME_HASH"))),
		nal(38, []byte("CANARY_FILLER")))
	f := tFile{
		items: []tItem{{id: 1, typ: "hvc1", data: item, props: []tAssoc{{prop: 1, essential: true}}}},
		props: [][]byte{tHvcC(hvcArray(32, vps, sps, pps))},
	}
	res := cleanHEIFBytes(t, f.bytes())
	want := lenPrefixed(vps, sps, pps, slice, seiNAL(seiMessage(132, []byte("KEEPME_HASH"))))
	if got := tMdat(t, res.Data); !bytes.Equal(got, want) {
		t.Errorf("filtered HEVC item differs:\n got %x\nwant %x", got, want)
	}
	if _, ok := findKind(res.Report.Removed, KindUserData); !ok {
		t.Errorf("T.35 removal not reported")
	}
	if _, ok := findKind(res.Report.Removed, KindPadding); !ok {
		t.Errorf("filler removal not reported")
	}
}

func TestHEIFReservedNALDropped(t *testing.T) {
	vps := nal(32, []byte("VPS"))
	slice := nal(19, []byte("S"))
	reserved := nal(41, []byte("CANARY_RESERVED"))
	f := tFile{
		items: []tItem{{id: 1, typ: "hvc1", data: lenPrefixed(vps, slice, reserved), props: []tAssoc{{prop: 1, essential: true}}}},
		props: [][]byte{tHvcC(hvcArray(32, vps))},
	}
	res := cleanHEIFBytes(t, f.bytes())
	if bytes.Contains(res.Data, []byte("CANARY_RESERVED")) {
		t.Fatal("reserved NAL unit kept")
	}
	if want := lenPrefixed(vps, slice); !bytes.Equal(tMdat(t, res.Data), want) {
		t.Errorf("item after reserved NAL drop = %x, want %x", tMdat(t, res.Data), want)
	}
}

// TestHEIFColourProfileScrubbed checks that an ICC profile keeps its colour
// data and loses the device field that holds the canary.
func TestHEIFColourProfileScrubbed(t *testing.T) {
	icc := make([]byte, 132)
	binary.BigEndian.PutUint32(icc[0:], 132)
	copy(icc[12:], "mntr")
	copy(icc[16:], "RGB ")
	copy(icc[20:], "XYZ ")
	copy(icc[36:], "acsp")
	copy(icc[48:], "CANARY_ICC")
	colr := tBox("colr", append([]byte("prof"), icc...))
	f := tFile{
		items: []tItem{{id: 1, typ: "hvc1", data: lenPrefixed(nal(19, []byte("S"))), props: []tAssoc{{prop: 1, essential: true}, {prop: 2}}}},
		props: [][]byte{tHvcC(hvcArray(32, nal(32, []byte("VPS")))), colr},
	}
	res := cleanHEIFBytes(t, f.bytes())
	if bytes.Contains(res.Data, []byte("CANARY_ICC")) {
		t.Fatal("ICC device field survived")
	}
	if _, ok := findKind(res.Report.Kept, KindColorProfile); !ok {
		t.Error("colour profile kept but not reported")
	}
}

func TestHEIFHvcCArraysFiltered(t *testing.T) {
	vps := nal(32, []byte("VPS"))
	f := tFile{
		items: []tItem{{id: 1, typ: "hvc1", data: lenPrefixed(nal(19, []byte("S"))), props: []tAssoc{{prop: 1, essential: true}}}},
		props: [][]byte{tHvcC(hvcArray(32, vps), hvcArray(39, seiNAL(seiMessage(5, []byte("CANARY_HVCC")))))},
	}
	res := cleanHEIFBytes(t, f.bytes())
	if bytes.Contains(res.Data, []byte("CANARY_HVCC")) {
		t.Fatal("canary in hvcC SEI array survived")
	}
	if !bytes.Contains(res.Data, vps) {
		t.Error("VPS parameter set was removed")
	}
}

func TestHEIFAV1OBUFilter(t *testing.T) {
	td := av1OBU(2, nil)
	seq := av1OBU(1, []byte("SEQHDR"))
	t35 := av1OBU(5, append([]byte{4}, []byte("CANARY_T35")...))
	cll := av1OBU(5, append([]byte{1}, []byte("HDRCLL")...))
	pad := av1OBU(15, []byte("CANARY_PAD"))
	frame := av1OBU(6, []byte("FRAME"))
	var item []byte
	for _, o := range [][]byte{td, t35, seq, pad, cll, frame} {
		item = append(item, o...)
	}
	av1c := tBox("av1C", append([]byte{0x81, 0, 0x0C, 0}, append(append([]byte{}, seq...), t35...)...))
	f := tFile{
		brand: "avif",
		items: []tItem{{id: 1, typ: "av01", data: item, props: []tAssoc{{prop: 1, essential: true}}}},
		props: [][]byte{av1c},
	}
	res := cleanHEIFBytes(t, f.bytes())
	if res.Format != FormatAVIF {
		t.Fatalf("format = %s, want AVIF", res.Format)
	}
	want := append(append(append(append([]byte{}, td...), seq...), cll...), frame...)
	if got := tMdat(t, res.Data); !bytes.Equal(got, want) {
		t.Errorf("AV1 item differs:\n got %x\nwant %x", got, want)
	}
	for _, c := range []string{"CANARY_T35", "CANARY_PAD"} {
		if bytes.Contains(res.Data, []byte(c)) {
			t.Errorf("%s in AV1 OBU or av1C survived", c)
		}
	}
}

// TestHEIFExifOrientationNotApplied checks that Exif orientation never adds a
// transform. Decoders display a HEIF or AVIF picture as its irot and imir
// properties say; Exif is informational. A picture with no transforms must
// come out with none, for every Exif orientation.
func TestHEIFExifOrientationNotApplied(t *testing.T) {
	for o := uint16(1); o <= 8; o++ {
		f := tFile{
			items: []tItem{
				{id: 1, typ: "hvc1", data: lenPrefixed(nal(19, []byte("S"))), props: []tAssoc{{prop: 1, essential: true}}},
				{id: 2, typ: "Exif", data: exifItem(o, "CANARY_MAKE")},
			},
			props: [][]byte{tHvcC(hvcArray(32, nal(32, []byte("VPS"))))},
			refs:  []tRef{{typ: "cdsc", from: 2, to: []uint32{1}}},
		}
		res := cleanHEIFBytes(t, f.bytes())
		if got := tPropTypes(t, res.Data, 1); fmt.Sprint(got) != "[hvcC]" {
			t.Errorf("Exif orientation %d: properties %v, want [hvcC] only", o, got)
		}
		if bytes.Contains(res.Data, []byte("CANARY_MAKE")) {
			t.Errorf("Exif orientation %d: Make survived", o)
		}
	}
}

// TestHEIFExifOrientationWithCropKept checks that a crop does not make an Exif
// orientation a refusal: the orientation is dropped, the crop is kept.
func TestHEIFExifOrientationWithCropKept(t *testing.T) {
	f := tFile{
		items: []tItem{
			{id: 1, typ: "hvc1", data: lenPrefixed(nal(19, []byte("S"))), props: []tAssoc{{prop: 1, essential: true}, {prop: 2, essential: true}}},
			{id: 2, typ: "Exif", data: exifItem(6, "CANARY_MAKE")},
		},
		props: [][]byte{tHvcC(hvcArray(32, nal(32, []byte("VPS")))), tBox("clap", make([]byte, 32))},
		refs:  []tRef{{typ: "cdsc", from: 2, to: []uint32{1}}},
	}
	res := cleanHEIFBytes(t, f.bytes())
	if got := tPropTypes(t, res.Data, 1); fmt.Sprint(got) != "[hvcC clap]" {
		t.Errorf("properties %v, want [hvcC clap]", got)
	}
}

func TestHEIFExifOrientationKeepsExistingTransform(t *testing.T) {
	f := tFile{
		items: []tItem{
			{id: 1, typ: "hvc1", data: lenPrefixed(nal(19, []byte("S"))), props: []tAssoc{{prop: 1, essential: true}, {prop: 2, essential: true}}},
			{id: 2, typ: "Exif", data: exifItem(6, "CANARY_MAKE")},
		},
		props: [][]byte{tHvcC(hvcArray(32, nal(32, []byte("VPS")))), tBox("irot", []byte{1})},
		refs:  []tRef{{typ: "cdsc", from: 2, to: []uint32{1}}},
	}
	res := cleanHEIFBytes(t, f.bytes())
	if got := tPropTypes(t, res.Data, 1); fmt.Sprint(got) != "[hvcC irot:1]" {
		t.Errorf("properties %v, want the existing irot only", got)
	}
	if _, ok := findKind(res.Report.Removed, KindOrientation); !ok {
		t.Errorf("Exif orientation that differs from irot was not reported")
	}
}

func TestHEIFThumbnailReported(t *testing.T) {
	res := cleanHEIFBytes(t, richHEIF().bytes())
	f, ok := findKind(res.Report.Removed, KindThumbnail)
	if !ok || f.Count != 1 {
		t.Errorf("thumbnail removal = %+v, %v; want one thumbnail finding", f, ok)
	}
}

func TestHEIFDepthAndMatteDropped(t *testing.T) {
	res := cleanHEIFBytes(t, richHEIF().bytes())
	if _, ok := findKind(res.Report.Removed, KindAuxiliary); !ok {
		t.Error("depth map removal not reported")
	}
	if _, ok := findKind(res.Report.Kept, KindAuxiliary); !ok {
		t.Error("alpha kept but not reported")
	}
}

func TestHEIFGainMapKept(t *testing.T) {
	gain := []byte("GAINMAPDATA")
	f := tFile{
		items: []tItem{
			{id: 1, typ: "hvc1", data: lenPrefixed(nal(19, []byte("S"))), props: []tAssoc{{prop: 1, essential: true}}},
			{id: 2, typ: "hvc1", data: lenPrefixed(nal(19, gain)), props: []tAssoc{{prop: 2}, {prop: 3}}},
		},
		props: [][]byte{tHvcC(hvcArray(32, nal(32, []byte("VPS")))), tAuxC("urn:iso:std:iso:ts:21496:-1"), tHvcC(hvcArray(32, nal(32, []byte("VPS"))))},
		refs:  []tRef{{typ: "auxl", from: 2, to: []uint32{1}}},
	}
	res := cleanHEIFBytes(t, f.bytes())
	if !bytes.Contains(tMdat(t, res.Data), gain) {
		t.Error("gain map picture dropped")
	}
}

func TestHEIFIdatItem(t *testing.T) {
	vps := nal(32, []byte("VPS"))
	slice := nal(19, []byte("IDATSLICE"))
	f := tFile{
		items: []tItem{
			{id: 1, typ: "hvc1", method: 1, data: lenPrefixed(slice), props: []tAssoc{{prop: 1, essential: true}}},
		},
		props:     [][]byte{tHvcC(hvcArray(32, vps))},
		idatExtra: []byte("CANARY_IDAT"),
		ilocVer:   1,
		noMdat:    true,
	}
	res := cleanHEIFBytes(t, f.bytes())
	if bytes.Contains(res.Data, []byte("CANARY_IDAT")) {
		t.Fatal("unreferenced idat bytes survived")
	}
	idat := tBoxes(t, res.Data)
	if _, ok := idat["mdat"]; ok {
		t.Error("empty mdat written")
	}
	meta := tChildren(t, idat["meta"][0][4:])
	if len(meta["idat"]) != 1 || !bytes.Equal(meta["idat"][0], lenPrefixed(slice)) {
		t.Errorf("idat content wrong: %x", meta["idat"])
	}
}

func TestHEIFAccountsForEveryTopLevelBox(t *testing.T) {
	res := cleanHEIFBytes(t, richHEIF().bytes())
	for _, c := range []string{"CANARY_FREE", "CANARY_UNKNOWNBOX", "CANARY_APPENDED", "CANARY_UUIDBOX"} {
		if bytes.Contains(res.Data, []byte(c)) {
			t.Errorf("%s survived", c)
		}
	}
	if _, ok := findKind(res.Report.Removed, KindProvenance); !ok {
		t.Error("uuid box removal not reported")
	}
	if _, ok := findKind(res.Report.Removed, KindUnknownBlock); !ok {
		t.Error("unknown top-level box removal not reported")
	}
}

func TestHEIFIdempotent(t *testing.T) {
	in := richHEIF().bytes()
	first := cleanHEIFBytes(t, in)
	second := cleanHEIFBytes(t, first.Data)
	if !bytes.Equal(first.Data, second.Data) {
		t.Fatal("Clean(Clean(x)) differs from Clean(x)")
	}
	if len(second.Report.Removed) != 0 {
		t.Errorf("second run removed %v", second.Report.Removed)
	}
}

func TestHEIFRefusals(t *testing.T) {
	base := func() tFile {
		return tFile{
			items: []tItem{{id: 1, typ: "hvc1", data: lenPrefixed(nal(19, []byte("S"))), props: []tAssoc{{prop: 1, essential: true}}}},
			props: [][]byte{tHvcC(hvcArray(32, nal(32, []byte("VPS"))))},
		}
	}
	cases := map[string]struct {
		make func() tFile
		want error
	}{
		"primary is a thumbnail of another item": {
			make: func() tFile {
				f := base()
				f.items = append(f.items, tItem{id: 2, typ: "hvc1", data: lenPrefixed(nal(19, []byte("T"))), props: []tAssoc{{prop: 1, essential: true}}})
				f.refs = []tRef{{typ: "thmb", from: 1, to: []uint32{2}}}
				f.primary = 1
				return f
			},
			want: ErrMalformed,
		},
		"primary is an auxiliary image": {
			make: func() tFile {
				f := base()
				f.items = append(f.items, tItem{id: 2, typ: "hvc1", data: lenPrefixed(nal(19, []byte("T"))), props: []tAssoc{{prop: 1, essential: true}}})
				f.refs = []tRef{{typ: "auxl", from: 1, to: []uint32{2}}}
				return f
			},
			want: ErrMalformed,
		},
		"primary is an uncompressed image": {
			make: func() tFile {
				f := base()
				f.items[0].typ = "unci"
				return f
			},
			want: ErrUnsupported,
		},
		"primary is not a picture item": {
			make: func() tFile {
				f := base()
				f.items[0].typ = "Exif"
				return f
			},
			want: ErrMalformed,
		},
		"image sequence (moov)": {
			make: func() tFile { f := base(); f.topAfter = [][]byte{tBox("moov", nil)}; return f },
			want: ErrUnsupported,
		},
		"construction method 2": {
			make: func() tFile {
				f := base()
				f.items[0].method = 2
				f.ilocVer = 1
				return f
			},
			want: ErrUnsupported,
		},
		"external data reference": {
			make: func() tFile {
				f := base()
				f.items[0].dataRef = 1
				return f
			},
			want: ErrUnsupported,
		},
		"essential unsupported property": {
			make: func() tFile {
				f := base()
				f.props = append(f.props, tFull("udes", 0, 0, []byte("x\x00\x00\x00")))
				f.items[0].props = append(f.items[0].props, tAssoc{prop: 2, essential: true})
				return f
			},
			want: ErrUnsupported,
		},
		"HEVC item without hvcC": {
			make: func() tFile {
				f := base()
				f.props = nil
				f.items[0].props = nil
				return f
			},
			want: ErrMalformed,
		},
		"external dinf": {
			make: func() tFile {
				f := base()
				f.dinf = tFull("dinf", 0, 0, tFull("dref", 0, 0, append(be32b(1), tFull("url ", 0, 0, []byte("https://example.invalid/x\x00"))...)))
				return f
			},
			want: ErrUnsupported,
		},
		"meta version 1": {
			make: func() tFile { f := base(); f.metaVer = 1; return f },
			want: ErrUnsupported,
		},
		"handler not pict": {
			make: func() tFile { f := base(); f.handler = "auxv"; return f },
			want: ErrUnsupported,
		},
		"kept derived item refers to an unknown type": {
			make: func() tFile {
				f := base()
				f.items = append(f.items, tItem{id: 2, typ: "unci", data: []byte("U")})
				f.refs = []tRef{{typ: "dimg", from: 1, to: []uint32{2}}}
				return f
			},
			want: ErrUnsupported,
		},
		"primary item missing from iinf": {
			make: func() tFile { f := base(); f.primary = 9; return f },
			want: ErrMalformed,
		},
		"iloc names a missing item": {
			make: func() tFile {
				f := base()
				b := []byte{0x44, 0x00}
				b = append(b, be16b(1)...) // one item
				b = append(b, be16b(9)...) // item 9, which iinf does not list
				b = append(b, 0, 0, 0, 1)  // data reference, one extent
				b = append(b, be32b(0)...)
				b = append(b, be32b(0)...)
				f.iloc = tFull("iloc", 0, 0, b)
				return f
			},
			want: ErrMalformed,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Clean(context.Background(), c.make().bytes(), Options{})
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

// TestHEIFDetect checks the brands that select the HEIF cleaner.
func TestHEIFDetect(t *testing.T) {
	cases := map[string]Format{
		"heic": FormatHEIC,
		"mif1": FormatHEIC,
		"avif": FormatAVIF,
		"avis": FormatAVIF,
	}
	for brand, want := range cases {
		f := tFile{brand: brand, items: []tItem{{id: 1, typ: "hvc1", data: lenPrefixed(nal(19, []byte("S")))}}, props: [][]byte{tHvcC(hvcArray(32, nal(32, []byte("V"))))}}
		got, err := detect(newJob(context.Background(), Options{}.withDefaults(), ""), f.bytes())
		if err != nil || got != want {
			t.Errorf("brand %s: detect = %s, %v; want %s", brand, got, err, want)
		}
	}
	mp4 := tBox("ftyp", []byte("isom\x00\x00\x02\x00isomiso2"))
	if got, _ := detect(newJob(context.Background(), Options{}.withDefaults(), ""), mp4); got == FormatHEIC || got == FormatAVIF {
		t.Errorf("MP4 detected as %s", got)
	}
}

// heifNALCanaries are planted inside HEVC NAL units. A bit flip can turn such a
// unit into a slice, and a slice is picture data that must be kept byte for
// byte, so these canaries are checked only on truncated inputs. Known limit:
// the cleaner cannot tell a corrupted slice from a real one.
var heifNALCanaries = map[string]bool{"CANARY_T35": true, "CANARY_UDU": true, "CANARY_HVCC": true, "CANARY_FILLER": true}

// TestHEIFHostileInputs cuts the file at every length and flips every bit. Each
// call must return an error or a result, never panic, and never keep a canary.
func TestHEIFHostileInputs(t *testing.T) {
	in := richHEIF().bytes()
	for n := 0; n < len(in); n++ {
		checkHostile(t, in[:n], false)
	}
	for i := range in {
		for bit := 0; bit < 8; bit++ {
			b := append([]byte{}, in...)
			b[i] ^= 1 << bit
			checkHostile(t, b, true)
		}
	}
}

func checkHostile(t *testing.T, data []byte, flipped bool) {
	t.Helper()
	res, err := Clean(context.Background(), data, Options{})
	if err != nil {
		return
	}
	for _, c := range heifCanaries {
		if flipped && heifNALCanaries[c] {
			continue
		}
		if bytes.Contains(res.Data, []byte(c)) {
			t.Fatalf("canary %s kept from hostile input", c)
		}
	}
}

// TestHEIFEntryLimitCoversExtents checks that a file with many extents in one
// iloc entry hits the entry limit, instead of building a huge list.
func TestHEIFEntryLimitCoversExtents(t *testing.T) {
	const extents = 50
	b := []byte{0x44, 0x00}
	b = append(b, be16b(1)...)
	b = append(b, be16b(1)...)
	b = append(b, 0, 0)
	b = append(b, be16b(extents)...)
	for i := 0; i < extents; i++ {
		b = append(b, be32b(0)...)
		b = append(b, be32b(0)...)
	}
	f := tFile{
		items: []tItem{{id: 1, typ: "hvc1", data: lenPrefixed(nal(19, []byte("S"))), props: []tAssoc{{prop: 1, essential: true}}}},
		props: [][]byte{tHvcC(hvcArray(32, nal(32, []byte("VPS"))))},
		iloc:  tFull("iloc", 0, 0, b),
	}
	_, err := Clean(context.Background(), f.bytes(), Options{MaxEntries: 10})
	if !errors.Is(err, ErrLimit) {
		t.Fatalf("err = %v, want ErrLimit", err)
	}
}

// TestHEIFMiniHeaderRefusedExplicitly checks that a compact mif3 file is
// refused for its layout, not reported as a missing moov box.
func TestHEIFMiniHeaderRefusedExplicitly(t *testing.T) {
	data := []byte("\x00\x00\x00\x10ftypmif3\x00\x00\x00\x00")
	data = append(data, []byte("\x00\x00\x00\x08mini")...)
	_, err := Clean(context.Background(), data, Options{})
	if !errors.Is(err, ErrUnsupported) || strings.Contains(err.Error(), "moov") {
		t.Fatalf("err = %v, want ErrUnsupported about the mini header", err)
	}
}

// TestHEIFTrailingGarbageDropped checks that bytes after a complete file, which
// do not parse as boxes, are dropped and reported as trailing data.
func TestHEIFTrailingGarbageDropped(t *testing.T) {
	base := richHEIF().bytes()
	data := append(append([]byte{}, base...), []byte("0123456789")...)
	res := cleanHEIFBytes(t, data)
	f, ok := findKind(res.Report.Removed, KindTrailing)
	if !ok || f.Count != 10 {
		t.Fatalf("trailing data finding = %+v, %v; want 10 bytes", f, ok)
	}
	if bytes.Contains(res.Data, []byte("0123456789")) {
		t.Error("trailing bytes survived")
	}
}

// TestHEIFSamsungTrailerDropped checks that a Samsung SEFT marker after the
// file is dropped, with a finding that names it.
func TestHEIFSamsungTrailerDropped(t *testing.T) {
	data := append(richHEIF().bytes(), []byte("\xff\xff\xff\xffSEFH\x00\x00\x00\x10SEFT CANARY_SEFT")...)
	res := cleanHEIFBytes(t, data)
	f, ok := findKind(res.Report.Removed, KindTrailing)
	if !ok || !strings.Contains(f.Location, "SEFT") {
		t.Fatalf("trailing finding = %+v, %v; want a SEFT finding", f, ok)
	}
	if bytes.Contains(res.Data, []byte("CANARY_SEFT")) {
		t.Error("SEFT trailer survived")
	}
}

// TestHEIFAppendedMP4Dropped checks that an MP4 appended after the image (a
// motion photo) is dropped as one trailing file, not refused as a sequence.
func TestHEIFAppendedMP4Dropped(t *testing.T) {
	mp4 := append(append(tBox("ftyp", []byte("isom\x00\x00\x02\x00")), tBox("moov", []byte("CANARY_MP4MOOV"))...),
		tBox("mdat", []byte("CANARY_MP4DATA"))...)
	data := append(richHEIF().bytes(), mp4...)
	res := cleanHEIFBytes(t, data)
	f, ok := findKind(res.Report.Removed, KindTrailing)
	if !ok || !strings.Contains(f.Location, "appended file") {
		t.Fatalf("trailing finding = %+v, %v; want an appended-file finding", f, ok)
	}
	for _, c := range []string{"CANARY_MP4MOOV", "CANARY_MP4DATA"} {
		if bytes.Contains(res.Data, []byte(c)) {
			t.Errorf("%s survived", c)
		}
	}
}

// TestHEIFTrailerNeverCoversExtent checks that a file whose picture data runs
// past the complete file is refused, not cut: the bytes after the complete file
// would then hold picture data.
func TestHEIFTrailerNeverCoversExtent(t *testing.T) {
	base := richHEIF().bytes()
	// Cut 20 bytes into the mdat box: its picture data is then past the
	// complete file.
	cut := bytes.Index(base, []byte("mdat")) - 4 + 20
	_, err := Clean(context.Background(), base[:cut], Options{})
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// TestHEIFTrailerCoveringPictureRefused checks that a broken mdat, whose
// picture data is still inside the file, is refused rather than dropped as
// trailing bytes.
func TestHEIFTrailerCoveringPictureRefused(t *testing.T) {
	data := richHEIF().bytes()
	at := bytes.Index(data, []byte("mdat")) - 4
	binary.BigEndian.PutUint32(data[at:], 0xFFFFFFF0)
	_, err := Clean(context.Background(), data, Options{})
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// TestHEIFPictureWithoutDataRefused: a picture item with no bytes has no
// picture. Accepting it once wrote an extent past the end of the output.
func TestHEIFPictureWithoutDataRefused(t *testing.T) {
	data := tFile{brand: "avif", items: []tItem{{id: 1, typ: "av01", data: nil}},
		props: [][]byte{tBox("av1C", []byte{0x81, 0, 0x0C, 0})}}.bytes()
	if _, err := Clean(context.Background(), data, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}
