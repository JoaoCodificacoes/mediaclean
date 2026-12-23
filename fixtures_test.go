package mediaclean

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand"
	"testing"
)

// Every test file is generated here, so no real person's photo, clip or
// location is ever committed.

// newPattern returns a w x h image with a gradient, so a decode that scrambles
// pixels or orientation is visible.
func newPattern(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x * 255 / w), uint8(y * 255 / h), 128, 255})
		}
	}
	return img
}

// encodeJPEG returns img as a JPEG.
func encodeJPEG(t testing.TB, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// exifSegment returns an APP1 segment with an Exif block holding an orientation
// tag (when orient > 0) and a GPS pointer whose text marks the location.
func exifSegment(orient uint16) []byte {
	const trailer = "GPS-SECRET-COORDS 37.7749N 122.4194W"
	var tiff bytes.Buffer
	tiff.WriteString("MM\x00\x2a")
	tiff.Write([]byte{0, 0, 0, 8}) // IFD0 at 8
	entries := 1
	if orient > 0 {
		entries = 2
	}
	tiff.Write([]byte{0, byte(entries)})
	if orient > 0 {
		writeEntry(&tiff, 0x0112, 3, 1, orient) // Orientation, SHORT
	}
	writeEntry(&tiff, 0x8825, 4, 1, 0x26) // GPSInfo pointer, LONG
	tiff.Write([]byte{0, 0, 0, 0})        // next IFD
	tiff.WriteString(trailer)
	payload := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	seg := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	return append(seg, payload...)
}

// writeEntry writes one big-endian IFD entry; a SHORT value sits in the first two
// bytes of the four-byte value field.
func writeEntry(b *bytes.Buffer, tag, typ uint16, count uint32, value uint16) {
	var e [12]byte
	binary.BigEndian.PutUint16(e[0:], tag)
	binary.BigEndian.PutUint16(e[2:], typ)
	binary.BigEndian.PutUint32(e[4:], count)
	if typ == 3 {
		binary.BigEndian.PutUint16(e[8:], value)
	} else {
		binary.BigEndian.PutUint32(e[8:], uint32(value))
	}
	b.Write(e[:])
}

// jpegWithExif inserts an APP1 Exif segment right after the SOI marker.
func jpegWithExif(t testing.TB, jpg []byte, seg []byte) []byte {
	t.Helper()
	if len(jpg) < 2 || jpg[0] != 0xFF || jpg[1] != 0xD8 {
		t.Fatal("not a JPEG")
	}
	out := append([]byte{0xFF, 0xD8}, seg...)
	return append(out, jpg[2:]...)
}

// pngWithDims returns a valid 1x1 PNG whose IHDR claims w x h. The pixel data
// is not consistent with the claim, which is the point of the test: the header
// alone must be enough to refuse it. The CRC is recomputed so it stays valid.
func pngWithDims(t testing.TB, w, h uint32) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	binary.BigEndian.PutUint32(b[16:], w)
	binary.BigEndian.PutUint32(b[20:], h)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	return b
}

// gifFrames returns n frames on a screen of w x h, each with the given delay in
// centiseconds, as a GIF.
func gifFrames(t testing.TB, n, w, h, delayCS int) []byte {
	t.Helper()
	g := &gif.GIF{Config: image.Config{ColorModel: color.Palette(palette.Plan9), Width: w, Height: h}}
	for i := 0; i < n; i++ {
		g.Image = append(g.Image, image.NewPaletted(image.Rect(0, 0, w, h), palette.Plan9))
		g.Delay = append(g.Delay, delayCS)
	}
	return encodeGIFOrFail(t, g)
}

func encodeGIFOrFail(t testing.TB, g *gif.GIF) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// mp4Opts describes the clip a test builds. The zero value is a valid 6-sample
// H.264 clip of 1 s, 320x240, with no audio and no metadata.
type mp4Opts struct {
	width, height uint32
	durationMs    uint32
	videoFormat   string // "avc1" by default; "hvc1" for HEVC
	audio         bool
	metadata      bool   // GPS in udta, meta, uuid and free boxes, and a named handler
	mdatFirst     bool   // mdat before moov
	splitMdat     bool   // video samples in one mdat, the rest in a second
	co64          bool   // 64-bit chunk offsets
	fragmented    bool   // add mvex
	secondVideo   bool   // a second video track
	rotated       bool   // stored on its side with a quarter-turn matrix
	encoderName   string // compressorname in the video sample entry
	entryJunk     []byte // an unknown box inside the video sample entry
	codedWidth    uint16 // width in the sample entry, when it differs from tkhd
	sampleMs      uint32 // sample duration; durationMs spread over the samples by default
	junkInMdat    []byte // bytes no sample references, appended to the mdat
	videoSamples  [][]byte
	audioSamples  [][]byte
}

// box returns an ISO BMFF box with the given type and payload.
func mkBox(typ string, parts ...[]byte) []byte {
	n := 8
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 8, n)
	binary.BigEndian.PutUint32(out, uint32(n))
	copy(out[4:], typ)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func u32(v ...uint32) []byte {
	out := make([]byte, 4*len(v))
	for i, x := range v {
		binary.BigEndian.PutUint32(out[4*i:], x)
	}
	return out
}

// fullBox returns a box whose payload starts with version and flags.
func fullBox(typ string, payload ...[]byte) []byte {
	return mkBox(typ, append([][]byte{u32(0)}, payload...)...)
}

// defaultSamples returns n deterministic samples of size bytes.
func defaultSamples(seed int64, n, size int) [][]byte {
	r := rand.New(rand.NewSource(seed))
	out := make([][]byte, n)
	for i := range out {
		out[i] = make([]byte, size)
		r.Read(out[i])
	}
	return out
}

// buildMP4 returns a clip described by o. Chunk offsets are computed after a
// probe build, since moov's size does not depend on the offset values.
func buildMP4(o mp4Opts) []byte {
	o = defaults(o)
	ftyp := mkBox("ftyp", []byte("isom"), u32(0x200), []byte("isomavc1"))
	if o.metadata {
		ftyp = append(ftyp, flatMetadataBoxes()...)
	}
	video := chunkSamples(o.videoSamples, 2)
	var audio [][][]byte
	if o.audio {
		audio = chunkSamples(o.audioSamples, 1)
	}
	all := append(append([][][]byte{}, video...), audio...)
	blobs := layoutBlobs(o, all)
	probe := makeMoov(o, video, audio, make([]uint64, len(all)))
	offsets := chunkOffsets(o, len(ftyp), len(probe), blobs, all)
	moov := makeMoov(o, video, audio, offsets)
	var out []byte
	out = append(out, ftyp...)
	if o.mdatFirst {
		out = append(out, mdats(blobs)...)
		out = append(out, moov...)
	} else {
		out = append(out, moov...)
		out = append(out, mdats(blobs)...)
	}
	return out
}

func defaults(o mp4Opts) mp4Opts {
	if o.width == 0 {
		o.width, o.height = 320, 240
	}
	if o.durationMs == 0 {
		o.durationMs = 1000
	}
	if o.videoFormat == "" {
		o.videoFormat = "avc1"
	}
	if o.videoSamples == nil {
		o.videoSamples = defaultSamples(1, 6, 1000)
	}
	if o.audio && o.audioSamples == nil {
		o.audioSamples = defaultSamples(2, 4, 300)
	}
	return o
}

// chunkSamples groups samples into chunks of n.
func chunkSamples(samples [][]byte, n int) [][][]byte {
	var out [][][]byte
	for i := 0; i < len(samples); i += n {
		end := i + n
		if end > len(samples) {
			end = len(samples)
		}
		out = append(out, samples[i:end])
	}
	return out
}

// splitCut is how many chunks go in the first mdat. With splitMdat the rest
// go in a second mdat.
func splitCut(o mp4Opts, n int) int {
	if o.splitMdat && n > 1 {
		return 1
	}
	return n
}

// layoutBlobs returns the mdat payloads. Junk bytes go at the end of the last.
func layoutBlobs(o mp4Opts, all [][][]byte) [][]byte {
	cut := splitCut(o, len(all))
	blobs := [][]byte{concatChunks(all[:cut])}
	if cut < len(all) {
		blobs = append(blobs, concatChunks(all[cut:]))
	}
	blobs[len(blobs)-1] = append(blobs[len(blobs)-1], o.junkInMdat...)
	return blobs
}

func concatChunks(chunks [][][]byte) []byte {
	var out []byte
	for _, c := range chunks {
		for _, s := range c {
			out = append(out, s...)
		}
	}
	return out
}

// chunkOffsets returns each chunk's absolute file offset, in the order of all.
// preLen is the length of everything before the first mdat; moovLen is the
// length of moov, which sits before the mdats unless mdatFirst is set.
func chunkOffsets(o mp4Opts, preLen, moovLen int, blobs [][]byte, all [][][]byte) []uint64 {
	pos := uint64(preLen)
	if !o.mdatFirst {
		pos += uint64(moovLen)
	}
	starts := make([]uint64, len(blobs))
	for i, b := range blobs {
		starts[i] = pos + 8
		pos += 8 + uint64(len(b))
	}
	cut := splitCut(o, len(all))
	within := make([]uint64, len(blobs))
	offs := make([]uint64, len(all))
	for i, c := range all {
		b := 0
		if i >= cut {
			b = 1
		}
		offs[i] = starts[b] + within[b]
		for _, s := range c {
			within[b] += uint64(len(s))
		}
	}
	return offs
}

// mdats returns the mdat boxes for blobs.
func mdats(blobs [][]byte) []byte {
	var out []byte
	for _, b := range blobs {
		out = append(out, mkBox("mdat", b)...)
	}
	return out
}

// buildMoov returns the moov box. offsets has one entry per chunk, video first.
func makeMoov(o mp4Opts, video, audio [][][]byte, offsets []uint64) []byte {
	var parts [][]byte
	parts = append(parts, mvhd(o))
	parts = append(parts, trak(o, true, video, offsets[:len(video)]))
	if o.secondVideo {
		parts = append(parts, trak(o, true, video, offsets[:len(video)]))
	}
	if o.audio {
		parts = append(parts, trak(o, false, audio, offsets[len(video):]))
	}
	if o.metadata {
		parts = append(parts, mkBox("udta", mkBox("\xa9xyz", []byte("GPS 37.7749 -122.4194"))))
		parts = append(parts, mkBox("meta", u32(0), mkBox("ilst", []byte("device=PhoneModelX"))))
	}
	if o.fragmented {
		parts = append(parts, mkBox("mvex", mkBox("trex", u32(0))))
	}
	return mkBox("moov", parts...)
}

func mvhd(o mp4Opts) []byte {
	b := make([]byte, 100)
	binary.BigEndian.PutUint32(b[4:], 0x5F000000) // creation time: not zero
	binary.BigEndian.PutUint32(b[8:], 0x5F000001) // modification time: not zero
	binary.BigEndian.PutUint32(b[12:], 1000)      // timescale: ms
	binary.BigEndian.PutUint32(b[16:], o.durationMs)
	binary.BigEndian.PutUint32(b[20:], 0x00010000) // rate 1.0
	binary.BigEndian.PutUint32(b[96:], 3)          // next track ID
	return fullBox("mvhd", b[4:])
}

// trak returns one track. Video chunks hold two samples, audio chunks one.
func trak(o mp4Opts, isVideo bool, chunks [][][]byte, offsets []uint64) []byte {
	handler, hdr := "soun", fullBox("smhd", make([]byte, 4))
	format := "mp4a"
	entryLen := 36
	if isVideo {
		handler, hdr, format, entryLen = "vide", fullBox("vmhd", make([]byte, 8)), o.videoFormat, 86
	}
	tkhd := tkhdBox(o, isVideo)
	mdhd := fullBox("mdhd", u32(0x5F000000, 0x5F000001, 1000, o.durationMs), []byte{0x55, 0xC4, 0, 0})
	hdlrName := "handler"
	if o.metadata {
		hdlrName = "SECRETNAME-CITY-HALL"
	}
	hdlr := fullBox("hdlr", u32(0), []byte(handler), make([]byte, 12), []byte(hdlrName+"\x00"))
	dinf := mkBox("dinf", fullBox("dref", u32(1), fullBox("url ", nil)))
	stbl := mkBox("stbl", stblBoxes(o, isVideo, format, entryLen, chunks, offsets)...)
	minf := mkBox("minf", hdr, dinf, stbl)
	mdia := mkBox("mdia", mdhd, hdlr, minf)
	parts := [][]byte{tkhd, mdia}
	if o.metadata {
		parts = append(parts, mkBox("udta", mkBox("\xa9xyz", []byte("GPS in track"))))
	}
	return mkBox("trak", parts...)
}

// tkhdBox returns a version-0 tkhd. Width and height sit at payload offsets 76
// and 80 (16.16 fixed point).
func tkhdBox(o mp4Opts, isVideo bool) []byte {
	b := make([]byte, 84)
	binary.BigEndian.PutUint32(b[4:], 0x5F000000)
	binary.BigEndian.PutUint32(b[8:], 0x5F000001)
	binary.BigEndian.PutUint32(b[12:], 1) // track ID
	if isVideo {
		binary.BigEndian.PutUint32(b[76:], o.width<<16)
		binary.BigEndian.PutUint32(b[80:], o.height<<16)
	}
	if o.rotated {
		binary.BigEndian.PutUint32(b[44:], 0x00010000)
		binary.BigEndian.PutUint32(b[52:], 0xFFFF0000)
	}
	return fullBox("tkhd", b[4:])
}

// stblBoxes returns the sample table children, in the order a real file uses.
func stblBoxes(o mp4Opts, isVideo bool, format string, entryLen int, chunks [][][]byte, offsets []uint64) [][]byte {
	n := 0
	var sizes []uint32
	for _, c := range chunks {
		for _, s := range c {
			sizes = append(sizes, uint32(len(s)))
			n++
		}
	}
	fields := make([]byte, entryLen-8)
	setup := mkBox("esds", u32(0))
	if isVideo {
		binary.BigEndian.PutUint16(fields[24:], o.codedWidth)
		copy(fields[42:], o.encoderName)
		setup = append(mkBox("avcC", []byte{1, 66, 0, 30}), o.entryJunk...)
	}
	stsdEntry := mkBox(format, fields, setup)
	delta := o.sampleMs
	if delta == 0 {
		delta = o.durationMs / uint32(n)
	}
	stsc := fullBox("stsc", u32(1), u32(1, uint32(perChunk(isVideo)), 1))
	stsz := fullBox("stsz", u32(0, uint32(n)), u32(sizes...))
	var stco []byte
	if o.co64 {
		var c64 []byte
		for _, off := range offsets {
			c64 = binary.BigEndian.AppendUint64(c64, off)
		}
		stco = fullBox("co64", u32(uint32(len(offsets))), c64)
	} else {
		var c32 []byte
		for _, off := range offsets {
			c32 = append(c32, u32(uint32(off))...)
		}
		stco = fullBox("stco", u32(uint32(len(offsets))), c32)
	}
	return [][]byte{
		fullBox("stsd", u32(1), stsdEntry),
		fullBox("stts", u32(1), u32(uint32(n), delta)),
		stsc,
		stsz,
		stco,
	}
}

func perChunk(isVideo bool) int {
	if isVideo {
		return 2
	}
	return 1
}

// flatMetadataBoxes returns top-level metadata boxes (uuid carrying XMP, free)
// that a real phone file carries and the rewrite must drop.
func flatMetadataBoxes() []byte {
	uuid := mkBox("uuid", []byte("\xbe\x7a\xcf\xcb\x97\xa9\x42\xe8\x9c\x71\x99\x94\x91\xe3\xaf\xac"),
		[]byte("<x:xmpmeta>GPS 37.7749N 122.4194W</x:xmpmeta>"))
	return append(mkBox("free", []byte("padding")), uuid...)
}

// mustNew returns a Processor with DefaultLimits, failing the test if they are
// refused.
func mustNew(t testing.TB) *Processor {
	t.Helper()
	p, err := New(DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// mustProcess runs the Processor with no deadline and fails the test on an
// unexpected error.
func mustProcess(t *testing.T, kind Kind, data []byte) Result {
	t.Helper()
	res, err := mustNew(t).Process(context.Background(), kind, data)
	if err != nil {
		t.Fatalf("%s refused: %v", kind, err)
	}
	return res
}

// wantRefused asserts that data is refused for reason.
func wantRefused(t *testing.T, kind Kind, data []byte, reason string) {
	t.Helper()
	_, err := mustNew(t).Process(context.Background(), kind, data)
	if err == nil {
		t.Fatalf("accepted, want refused %s", reason)
	}
	e, ok := err.(*Error)
	if !ok {
		t.Fatalf("error %v is not *Error, want %s", err, reason)
	}
	if e.Reason != reason {
		t.Fatalf("reason %s, want %s", e.Reason, reason)
	}
}
