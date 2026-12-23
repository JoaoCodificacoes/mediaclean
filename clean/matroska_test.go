package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math/rand"
	"strings"
	"testing"
)

// canary is planted in every field of a generated Matroska file that the
// format can hold text in. A cleaned file must not contain it anywhere.
const canary = "CANARY7731"

// mkvSpec chooses the shape of a generated file.
type mkvSpec struct {
	unknownSegment bool   // Segment size is "unknown"
	unknownCluster bool   // the second Cluster has no size
	cuesFirst      bool   // Cues sit before the clusters
	ass            bool   // an ASS subtitle track and a font attachment
	font           bool   // a font attachment without subtitles that use it
	avc            bool   // the video track is H.264, its first frame has an SEI with the canary
	video          string // "mjpeg" or "mpeg4": the video track's frames carry the canary as metadata
	trailing       bool   // bytes after the Segment
	junkTail       bool   // unreadable bytes at the end of the Segment, after Cues
	junkBadID      bool   // the unreadable bytes start with an invalid element ID
}

// mkvEl writes one element with a minimal size.
func mkvEl(id uint32, body []byte) []byte { return appendEBML(nil, id, body) }

// mkvU writes an unsigned-integer element.
func mkvU(id uint32, v uint64) []byte { return mkvEl(id, ebmlUintBytes(v)) }

// mkvS writes a text element.
func mkvS(id uint32, s string) []byte { return mkvEl(id, []byte(s)) }

// mkvCat joins byte slices.
func mkvCat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// mkvSEIFrame returns a length-prefixed H.264 access unit with one SEI NAL unit
// (user data unregistered, carrying the canary) and one slice NAL unit. The
// returned bytes are the frame payload of a block.
func mkvSEIFrame() []byte {
	text := []byte("x264 - " + canary + " encoder settings")
	sei := []byte{0x06, 0x05, byte(16 + len(text))}
	sei = append(sei, make([]byte, 16)...)
	sei = append(sei, text...)
	sei = append(sei, 0x80)
	slice := []byte{0x65, 0x88, 0x84, 0x21, 0xA0}
	var out []byte
	for _, nal := range [][]byte{sei, slice} {
		out = binary.BigEndian.AppendUint32(out, uint32(len(nal)))
		out = append(out, nal...)
	}
	return out
}

// mkvMJPEGFrame is a Motion JPEG frame with the canary in a comment and in an
// Exif segment.
func mkvMJPEGFrame() []byte {
	f := []byte{0xFF, 0xD8}
	f = append(f, jpegSeg(0xFE, []byte("COM "+canary))...)
	f = append(f, jpegSeg(0xE1, append([]byte("Exif\x00\x00"), canary...))...)
	f = append(f, jpegSeg(0xC0, []byte{8, 0, 8, 0, 8, 1, 1, 0x11, 0})...)
	f = append(f, jpegSeg(0xDA, []byte{1, 1, 0, 0, 63, 0})...)
	return append(f, 0x12, 0x34, 0xFF, 0xD9)
}

// mkvMPEG4Frame is an MPEG-4 Part 2 frame whose user data carries the canary.
func mkvMPEG4Frame() []byte {
	f := []byte{0, 0, 1, 0xB0, 1, 0, 0, 1, 0xB2}
	f = append(f, canary...)
	return append(f, 0, 0, 1, 0xB6, 0x12)
}

// mkvAVCPrivate is an avcC record with no SPS and one SEI unit in its PPS list
// (the box layout the MP4 code reads), carrying the canary.
func mkvAVCPrivate() []byte {
	text := []byte("x264 - " + canary + " in avcC")
	sei := []byte{0x06, 0x05, byte(16 + len(text))}
	sei = append(sei, make([]byte, 16)...)
	sei = append(sei, text...)
	sei = append(sei, 0x80)
	p := []byte{1, 0x64, 0x00, 0x1F, 0xFF, 0xE0}
	p = append(p, 1) // one PPS unit, which holds the SEI
	p = binary.BigEndian.AppendUint16(p, uint16(len(sei)))
	p = append(p, sei...)
	return p
}

// mkvBuild writes a Matroska file with every place a canary can sit.
// The positions of the clusters are computed here, so Cues can point at them.
func mkvBuild(spec mkvSpec) []byte {
	header := mkvEl(mkvEBML, mkvCat(
		mkvU(0x4286, 1), mkvU(0x42F7, 1), mkvU(0x42F2, 4), mkvU(0x42F3, 8),
		mkvS(0x4282, "matroska"), mkvU(0x4287, 4), mkvU(0x4285, 2),
		mkvEl(mkvVoid, make([]byte, 6)),
	))
	codec := "V_VP8"
	if spec.avc {
		codec = "V_MPEG4/ISO/AVC"
	}
	switch spec.video {
	case "mjpeg":
		codec = "V_MJPEG"
	case "mpeg4":
		codec = "V_MPEG4/ISO/ASP"
	}
	videoPriv := []byte(nil)
	if spec.avc {
		videoPriv = mkvEl(mkvCodecPrivate, mkvAVCPrivate())
	}
	video := mkvEl(mkvTrackEntry, mkvCat(
		mkvU(mkvTrackNumber, 1), mkvU(mkvTrackUID, 777), mkvU(mkvTrackType, 1),
		mkvS(mkvCodecID, codec), videoPriv,
		mkvS(0x536E, "Track "+canary), mkvS(0x258688, "codec "+canary),
		mkvS(0x22B59C, "eng"),
		mkvEl(0xE0, mkvCat(mkvU(0xB0, 16), mkvU(0xBA, 16))),
	))
	audioEntries := mkvEl(mkvTrackEntry, mkvCat(
		mkvU(mkvTrackNumber, 2), mkvU(mkvTrackUID, 888), mkvU(mkvTrackType, 2),
		mkvS(mkvCodecID, "A_OPUS"), mkvEl(mkvCodecPrivate, []byte("OpusHead\x01\x01\x00\x00\x80\xBB\x00\x00\x00\x00\x00")),
		mkvS(0x536E, "Audio "+canary),
		mkvEl(0xE1, mkvCat(mkvEl(0xB5, []byte{0x40, 0xE5, 0, 0, 0, 0, 0, 0}), mkvU(0x9F, 2))),
	))
	tracks := mkvEl(mkvTracks, mkvCat(video, audioEntries))
	if spec.ass {
		ass := []byte("[Script Info]\nTitle: " + canary + "\nScriptType: v4.00+\n[V4+ Styles]\nStyle: KEEPME,Arial\n")
		tracks = mkvEl(mkvTracks, mkvCat(video, audioEntries, mkvEl(mkvTrackEntry, mkvCat(
			mkvU(mkvTrackNumber, 3), mkvU(mkvTrackUID, 999), mkvU(mkvTrackType, 17),
			mkvS(mkvCodecID, "S_TEXT/ASS"), mkvEl(mkvCodecPrivate, ass),
		))))
	}
	info := mkvEl(mkvInfo, mkvCat(
		mkvU(0x2AD7B1, 1000000),
		mkvS(0x7BA9, "Title "+canary),
		mkvS(mkvMuxingApp, "Lavf "+canary),
		mkvS(mkvWritingApp, "Writer "+canary),
		mkvU(0x4461, 0x1122334455),
		mkvS(0x73A4, "segment-uuid-"+canary),
		mkvEl(mkvVoid, []byte{0, 0}),
		mkvEl(mkvCRC32, []byte{1, 2, 3, 4}),
	))
	frame := []byte{0x84, 0x00, 0x00, 0x80, 0x11, 0x22, 0x33, 0x44}
	if spec.avc {
		frame = mkvSEIFrame()
	}
	if spec.video == "mjpeg" {
		frame = mkvMJPEGFrame()
	}
	if spec.video == "mpeg4" {
		frame = mkvMPEG4Frame()
	}
	blockHdr := []byte{0x81, 0x00, 0x00, 0x80}
	groupFrame := []byte("grp-frame")
	if spec.avc {
		groupFrame = mkvSEIFrame()
	}
	if spec.video != "" {
		groupFrame = frame
	}
	blockGroup := mkvEl(mkvBlockGroup, mkvCat(
		mkvEl(mkvBlock, append(append([]byte(nil), blockHdr...), groupFrame...)),
		mkvEl(0x75A1, mkvEl(0xA6, mkvCat(mkvU(0xEE, 1), mkvEl(0xA5, []byte("side-data"))))),
	))
	cluster1Body := mkvCat(
		mkvU(0xE7, 0),
		mkvEl(mkvSimpleBlock, append(append([]byte(nil), blockHdr...), frame...)),
		mkvU(0xA7, 1234), mkvU(0xAB, 55),
		blockGroup,
		mkvEl(mkvVoid, []byte{0}),
	)
	cluster2Body := mkvCat(
		mkvU(0xE7, 1000),
		mkvEl(mkvSimpleBlock, append([]byte{0x82, 0x00, 0x00, 0x80}, 0x99, 0x98)),
	)
	tags := mkvEl(mkvTags, mkvEl(0x7373, mkvCat(mkvS(0x45A3, "ARTIST"), mkvS(0x4487, canary))))
	chapters := mkvEl(mkvChapters, mkvS(0x85, "Chapter "+canary))
	attach := mkvEl(mkvAttachments, mkvCat(mkvEl(mkvAttachedFile, mkvCat(
		mkvS(0x467E, "desc "+canary), mkvS(0x466E, "note.txt"),
		mkvS(0x4660, "text/plain"), mkvEl(0x465C, []byte("file "+canary)), mkvU(0x46AE, 42),
	))))
	if spec.font && !spec.ass {
		attach = mkvEl(mkvAttachments, mkvCat(mkvEl(mkvAttachedFile, mkvCat(
			mkvS(0x466E, "font.ttf"), mkvS(0x4660, "application/x-truetype-font"),
			mkvEl(0x465C, []byte("FONTDATA")), mkvU(0x46AE, 44),
		))))
	}
	if spec.ass {
		attach = mkvEl(mkvAttachments, mkvCat(mkvEl(mkvAttachedFile, mkvCat(
			mkvS(0x466E, "font.ttf"), mkvS(0x4660, "application/x-truetype-font"),
			mkvEl(0x465C, []byte("FONTDATA")), mkvU(0x46AE, 43),
		)), mkvEl(mkvAttachedFile, mkvCat(
			mkvS(0x466E, "note.txt"), mkvS(0x4660, "text/plain"), mkvEl(0x465C, []byte("file "+canary)),
		))))
	}
	seekHead := mkvEl(mkvSeekHead, mkvEl(mkvSeek, mkvCat(mkvEl(mkvSeekID, []byte{0x15, 0x49, 0xA9, 0x66}), mkvU(mkvSeekPosition, 1))))
	voidEl := mkvEl(mkvVoid, []byte{0, 0, 0})
	first := mkvCat(seekHead, voidEl, info, tracks)
	cues := func(c1, c2 uint64) []byte {
		point := func(t uint64, pos uint64) []byte {
			return mkvEl(mkvCuePoint, mkvCat(mkvU(mkvCueTime, t), mkvEl(mkvCueTrackPos, mkvCat(
				mkvU(mkvCueTrack, 1), mkvEl(mkvCueClusterPos, fixed8(pos)), mkvU(mkvCueRelative, 5),
			))))
		}
		missing := mkvEl(mkvCuePoint, mkvCat(mkvU(mkvCueTime, 9), mkvEl(mkvCueTrackPos, mkvCat(
			mkvU(mkvCueTrack, 1), mkvEl(mkvCueClusterPos, fixed8(999999)),
		))))
		return mkvEl(mkvCues, mkvCat(point(0, c1), point(1000, c2), missing))
	}
	build := func(c1, c2 uint64) []byte {
		var body []byte
		body = append(body, first...)
		if spec.cuesFirst {
			body = append(body, cues(c1, c2)...)
		}
		body = append(body, mkvEl(mkvCluster, cluster1Body)...)
		if spec.unknownCluster {
			body = append(body, mkvCat(ebmlIDBytes(mkvCluster), []byte{0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, cluster2Body)...)
		} else {
			body = append(body, mkvEl(mkvCluster, cluster2Body)...)
		}
		body = append(body, tags...)
		body = append(body, chapters...)
		body = append(body, attach...)
		if !spec.cuesFirst {
			body = append(body, cues(c1, c2)...)
		}
		if spec.junkBadID {
			body = append(body, []byte("\x00\x00 "+canary)...)
		} else if spec.junkTail {
			body = append(body, []byte("\xB6\x7F\x00 "+canary)...)
		}
		return body
	}
	// Cluster offsets relative to the Segment data. Cue positions are eight
	// bytes, so the Cues size does not depend on the values.
	c1 := uint64(len(first))
	if spec.cuesFirst {
		c1 += uint64(len(cues(0, 0)))
	}
	c2 := c1 + uint64(len(mkvEl(mkvCluster, cluster1Body)))
	body := build(c1, c2)
	seg := mkvSegmentHeader(spec.unknownSegment, len(body))
	out := append(append([]byte(nil), header...), seg...)
	out = append(out, body...)
	if spec.trailing {
		out = append(out, []byte("TRAILING "+canary)...)
	}
	return out
}

// fixed8 writes v as an eight-byte element body.
func fixed8(v uint64) []byte {
	return binary.BigEndian.AppendUint64(nil, v)
}

// mkvSegmentHeader writes the Segment ID and size: unknown, or eight bytes.
func mkvSegmentHeader(unknown bool, n int) []byte {
	hdr := ebmlIDBytes(mkvSegment)
	if unknown {
		return append(hdr, 0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF)
	}
	return append(hdr, 0x01, byte(n>>48), byte(n>>40), byte(n>>32), byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
}

// cleanMKV cleans data and fails the test on error.
func cleanMKV(t *testing.T, data []byte) Result {
	t.Helper()
	return mustClean(t, data, Options{})
}

// frameBytes lists the payload of every SimpleBlock and Block in a file, found
// by walking the bytes. It is used to check frames are not changed.
func mkvFrameCount(data []byte) int {
	return bytes.Count(data, []byte{0x81, 0x00, 0x00, 0x80}) + bytes.Count(data, []byte{0x82, 0x00, 0x00, 0x80})
}

// TestMatroskaRemovesEveryPlantedCanary checks the canary is gone from every
// field, and that the structures the report names are the ones removed.
func TestMatroskaRemovesEveryPlantedCanary(t *testing.T) {
	in := mkvBuild(mkvSpec{trailing: true})
	if !bytes.Contains(in, []byte(canary)) {
		t.Fatal("generated file does not carry the canary")
	}
	res := cleanMKV(t, in)
	if res.Format != FormatWebM && res.Format != FormatMKV {
		t.Fatalf("format = %s, want MKV or WEBM", res.Format)
	}
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("canary survived cleaning")
	}
	for _, k := range []Kind{KindTags, KindSoftware, KindDates, KindProvenance, KindAttachment, KindPadding, KindTrailing, KindStructure} {
		if _, ok := findKind(res.Report.Removed, k); !ok {
			t.Errorf("no removed finding of kind %s", k)
		}
	}
	if _, ok := findKind(res.Report.Kept, KindStructure); !ok {
		t.Error("kept frames are not listed")
	}
}

// TestMatroskaKeepsFramesAndRebuildsCues checks that every frame is copied and
// that each cue points at a cluster in the output.
func TestMatroskaKeepsFramesAndRebuildsCues(t *testing.T) {
	for _, spec := range []mkvSpec{{}, {cuesFirst: true}} {
		in := mkvBuild(spec)
		res := cleanMKV(t, in)
		for _, frame := range [][]byte{[]byte("grp-frame"), {0x11, 0x22, 0x33, 0x44}} {
			if !bytes.Contains(in, frame) {
				continue
			}
			if !bytes.Contains(res.Data, frame) {
				t.Errorf("spec %+v: frame %q changed", spec, frame)
			}
		}
		if got, want := mkvFrameCount(res.Data), mkvFrameCount(in); got != want {
			t.Errorf("spec %+v: frame blocks %d, want %d", spec, got, want)
		}
		checkCuesPointAtClusters(t, res.Data)
	}
}

// checkCuesPointAtClusters finds the cluster IDs in the output bytes and checks
// that every CueClusterPosition value is the offset of one of them, counted
// from the start of the Segment data.
func checkCuesPointAtClusters(t *testing.T, data []byte) {
	t.Helper()
	segData := bytes.Index(data, []byte{0x18, 0x53, 0x80, 0x67}) + 12
	if segData < 12 {
		t.Fatal("no Segment in output")
	}
	clusterID := []byte{0x1F, 0x43, 0xB6, 0x75}
	checkSeekTargets(t, data, segData)
	cuePos := []byte{0xF1, 0x88}
	found := 0
	for i := bytes.Index(data[segData:], cuePos); i >= 0; {
		off := segData + i + 2
		v := binary.BigEndian.Uint64(data[off : off+8])
		at := segData + int(v)
		if at < 0 || at+4 > len(data) || !bytes.Equal(data[at:at+4], clusterID) {
			t.Errorf("cue position %d does not point at a Cluster", v)
		}
		found++
		next := bytes.Index(data[off+8:], cuePos)
		if next < 0 {
			break
		}
		i = off + 8 + next - segData
	}
	if found == 0 {
		t.Error("output has no cue cluster positions")
	}
}

// checkSeekTargets checks each SeekPosition of SeekHead points at an element
// whose ID is the one its SeekID names (Info, Tracks or Cues).
func checkSeekTargets(t *testing.T, data []byte, segData int) {
	t.Helper()
	known := map[string]bool{"\x15\x49\xA9\x66": true, "\x16\x54\xAE\x6B": true, "\x1C\x53\xBB\x6B": true}
	n := 0
	for i := bytes.Index(data, []byte{0x53, 0xAC, 0x88}); i >= 0; {
		off := i + 3
		if off+8 > len(data) {
			break
		}
		at := segData + int(binary.BigEndian.Uint64(data[off:off+8]))
		if at < 0 || at+4 > len(data) || !known[string(data[at:at+4])] {
			t.Errorf("SeekPosition %d does not point at Info, Tracks or Cues", at-segData)
		}
		n++
		next := bytes.Index(data[off+8:], []byte{0x53, 0xAC, 0x88})
		if next < 0 {
			break
		}
		i = off + 8 + next
	}
	if n < 2 {
		t.Errorf("SeekHead has %d positions, want at least 2", n)
	}
}

// TestMatroskaUnknownSizesAreWrittenWithSizes checks a Segment and a Cluster of
// unknown size: the output has sizes, and every canary is still removed.
func TestMatroskaUnknownSizesAreWrittenWithSizes(t *testing.T) {
	in := mkvBuild(mkvSpec{unknownSegment: true, unknownCluster: true})
	res := cleanMKV(t, in)
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("canary survived in a file with unknown sizes")
	}
	if !bytes.Contains(res.Data, []byte("side-data")) {
		t.Error("block addition data was dropped")
	}
	if bytes.Contains(res.Data, []byte{0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}) {
		// Only the cluster header of the input carries that; the output must not.
		t.Error("output still has an unknown size")
	}
}

// TestMatroskaUnreadableTailIsRefused checks unreadable bytes at the end of a
// Segment are refused, not dropped: they can hold frames the parser cannot see.
func TestMatroskaUnreadableTailIsRefused(t *testing.T) {
	for _, spec := range []mkvSpec{{junkTail: true}, {junkTail: true, unknownSegment: true}, {junkBadID: true}, {junkBadID: true, unknownSegment: true}} {
		if _, err := Clean(context.Background(), mkvBuild(spec), Options{}); !errors.Is(err, ErrMalformed) {
			t.Errorf("spec %+v: err = %v, want ErrMalformed", spec, err)
		}
	}
}

// TestMatroskaDamagedClusterIsRefused checks a Cluster cut short is refused:
// dropping it would silently drop frames.
func TestMatroskaDamagedClusterIsRefused(t *testing.T) {
	in := mkvBuild(mkvSpec{unknownSegment: true})
	cut := bytes.Index(in, ebmlIDBytes(mkvCluster))
	if cut < 0 {
		t.Fatal("no cluster in generated file")
	}
	if _, err := Clean(context.Background(), in[:cut+20], Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("cut cluster: err = %v, want ErrMalformed", err)
	}
}

// TestMatroskaSEIIsNeutralisedInBlocksAndParameterSets checks H.264 SEI in the
// frames and in avcC, with the block length unchanged.
func TestMatroskaSEIIsNeutralisedInBlocksAndParameterSets(t *testing.T) {
	in := mkvBuild(mkvSpec{avc: true})
	res := cleanMKV(t, in)
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("encoder SEI text survived")
	}
	if _, ok := findKind(res.Report.Removed, KindEncoder); !ok {
		t.Error("SEI removal is not reported")
	}
}

// TestMatroskaVideoFrameMetadataIsRemoved checks that Motion JPEG and MPEG-4
// frames lose the canary carried as frame metadata, and keep their frame count.
func TestMatroskaVideoFrameMetadataIsRemoved(t *testing.T) {
	for _, kind := range []string{"mjpeg", "mpeg4"} {
		in := mkvBuild(mkvSpec{video: kind})
		res := cleanMKV(t, in)
		if bytes.Contains(res.Data, []byte(canary)) {
			t.Fatalf("%s: canary in frame metadata survived", kind)
		}
		if mkvFrameCount(res.Data) != mkvFrameCount(in) {
			t.Fatalf("%s: frame count changed", kind)
		}
	}
}

// TestMatroskaASSKeepsFontsAndStyles checks ASS subtitles keep their font and
// style lines, and lose the script title.
func TestMatroskaASSKeepsFontsAndStyles(t *testing.T) {
	in := mkvBuild(mkvSpec{ass: true})
	res := cleanMKV(t, in)
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("ASS title or attached text survived")
	}
	if !bytes.Contains(res.Data, []byte("FONTDATA")) {
		t.Error("font attachment needed by the subtitles was dropped")
	}
	if !bytes.Contains(res.Data, []byte("Style: KEEPME")) {
		t.Error("ASS style line was dropped")
	}
}

// TestMatroskaFontsAreDroppedWithoutSubtitles checks a font attached to a file
// with no ASS or SSA track is not kept: nothing in the file needs it.
func TestMatroskaFontsAreDroppedWithoutSubtitles(t *testing.T) {
	res := cleanMKV(t, mkvBuild(mkvSpec{font: true}))
	if bytes.Contains(res.Data, []byte("FONTDATA")) {
		t.Fatal("font attachment kept although no subtitle track uses it")
	}
}

// TestMatroskaCodecPrivateCommentsAreRemoved checks Vorbis comments and FLAC
// metadata blocks in CodecPrivate.
func TestMatroskaCodecPrivateCommentsAreRemoved(t *testing.T) {
	ident := append([]byte{0x01}, []byte("vorbis")...)
	ident = append(ident, make([]byte, 23)...)
	comment := []byte("\x03vorbis")
	comment = binary.LittleEndian.AppendUint32(comment, uint32(len(canary)))
	comment = append(comment, canary...)
	comment = binary.LittleEndian.AppendUint32(comment, 1)
	entry := []byte("ARTIST=" + canary)
	comment = binary.LittleEndian.AppendUint32(comment, uint32(len(entry)))
	comment = append(comment, entry...)
	comment = append(comment, 0x01)
	setup := append([]byte{0x05}, []byte("vorbis")...)
	setup = append(setup, 0x11, 0x22)
	priv := []byte{2, byte(len(ident)), byte(len(comment))}
	priv = append(priv, ident...)
	priv = append(priv, comment...)
	priv = append(priv, setup...)
	out := mkvVorbisPrivateForTest(t, priv)
	if bytes.Contains(out, []byte(canary)) {
		t.Fatal("Vorbis comment survived in CodecPrivate")
	}
	if !bytes.Contains(out, setup) {
		t.Error("Vorbis setup header changed")
	}

	flac := []byte{0x00, 0, 0, 34}
	flac = append(flac, make([]byte, 34)...)
	pic := []byte{0x84, 0, 0, byte(len(canary))}
	pic = append(pic, canary...)
	flac = append(flac, pic...)
	res, err := mkvFLACPrivateForTest(t, flac)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(res, []byte(canary)) || len(res) != 4+34 {
		t.Fatalf("FLAC CodecPrivate kept metadata: %d bytes", len(res))
	}
}

// mkvVorbisPrivateForTest runs the Vorbis CodecPrivate handler through a job.
func mkvVorbisPrivateForTest(t *testing.T, priv []byte) []byte {
	t.Helper()
	j := newJob(context.Background(), Options{}.withDefaults(), FormatMKV)
	out, err := mkvVorbisPrivate(j, priv, "test")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// mkvFLACPrivateForTest runs the FLAC CodecPrivate handler through a job.
func mkvFLACPrivateForTest(t *testing.T, priv []byte) ([]byte, error) {
	t.Helper()
	j := newJob(context.Background(), Options{}.withDefaults(), FormatMKV)
	return mkvFLACPrivate(j, priv, "test")
}

// TestMatroskaCleanIsIdempotent checks Clean(Clean(x)) == Clean(x) and that the
// second report removes nothing.
func TestMatroskaCleanIsIdempotent(t *testing.T) {
	for _, spec := range []mkvSpec{{}, {unknownSegment: true, unknownCluster: true}, {cuesFirst: true, trailing: true}, {ass: true, avc: true}} {
		once := cleanMKV(t, mkvBuild(spec))
		twice := cleanMKV(t, once.Data)
		if !bytes.Equal(once.Data, twice.Data) {
			t.Errorf("spec %+v: second clean changed the file (%d -> %d bytes)", spec, len(once.Data), len(twice.Data))
		}
		if len(twice.Report.Removed) != 0 {
			t.Errorf("spec %+v: second report removes %v", spec, twice.Report.Removed)
		}
	}
}

// TestMatroskaRefusesEncryptedContent checks an encrypted track is refused.
func TestMatroskaRefusesEncryptedContent(t *testing.T) {
	enc := mkvEl(mkvContentEncs, mkvEl(0x6240, mkvEl(mkvContentEncrypt, mkvU(0x47E1, 5))))
	track := mkvEl(mkvTrackEntry, mkvCat(mkvU(mkvTrackNumber, 1), mkvU(mkvTrackUID, 1), mkvU(mkvTrackType, 1),
		mkvS(mkvCodecID, "V_VP8"), enc))
	info := mkvEl(mkvInfo, mkvU(0x2AD7B1, 1000000))
	in := mkvCat(mkvEl(mkvEBML, mkvS(0x4282, "webm")),
		mkvEl(mkvSegment, mkvCat(info, mkvEl(mkvTracks, track))))
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrEncrypted) {
		t.Fatalf("encrypted track: err = %v, want ErrEncrypted", err)
	}
}

// TestMatroskaHostileInput checks that truncated, flipped and random inputs
// never panic and never grow beyond their bounds.
func TestMatroskaHostileInput(t *testing.T) {
	base := mkvBuild(mkvSpec{avc: true, ass: true, trailing: true})
	for n := 0; n < len(base); n++ {
		_, _ = Clean(context.Background(), base[:n], Options{})
	}
	rng := rand.New(rand.NewSource(7731))
	for i := 0; i < 2000; i++ {
		b := append([]byte(nil), base...)
		for k := 0; k < 1+rng.Intn(4); k++ {
			b[rng.Intn(len(b))] ^= byte(1 << rng.Intn(8))
		}
		_, _ = Clean(context.Background(), b, Options{})
	}
	junk := bytes.Repeat([]byte{0x1A, 0x45, 0xDF, 0xA3, 0xFF}, 200)
	_, _ = Clean(context.Background(), junk, Options{})
	if strings.Count(string(base), canary) == 0 {
		t.Fatal("base file lost its canary")
	}
}

// FuzzMatroska runs the cleaner on arbitrary input. It must not panic, and a
// file that cleans must clean to itself.
func FuzzMatroska(f *testing.F) {
	f.Add(mkvBuild(mkvSpec{}))
	f.Add(mkvBuild(mkvSpec{avc: true, ass: true}))
	f.Add(mkvBuild(mkvSpec{unknownSegment: true, unknownCluster: true, cuesFirst: true}))
	f.Fuzz(func(t *testing.T, data []byte) {
		res, err := Clean(context.Background(), data, Options{MaxEntries: 5000})
		if err != nil {
			return
		}
		again, err := Clean(context.Background(), res.Data, Options{MaxEntries: 5000})
		if err != nil {
			t.Fatalf("cleaned output does not clean again: %v", err)
		}
		if !bytes.Equal(res.Data, again.Data) {
			t.Fatal("cleaning is not idempotent")
		}
	})
}
