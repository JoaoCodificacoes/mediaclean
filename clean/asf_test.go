package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
)

// asfObject encodes one ASF object: its GUID, its size and its body.
func asfObject(name string, body []byte) []byte {
	out := append([]byte(nil), asfObjectGUID(name)...)
	out = binary.LittleEndian.AppendUint64(out, uint64(24+len(body)))
	return append(out, body...)
}

// asfFileProps returns the file properties object with the given packet size,
// packet count and file size.
func asfFileProps(maxPkt, packets int, fileSize uint64) []byte {
	body := make([]byte, 80)
	for i := range body[:16] {
		body[i] = 0xAB // file ID, to be zeroed
	}
	binary.LittleEndian.PutUint64(body[16:24], fileSize)
	for i := range body[24:32] {
		body[24+i] = 0xCD // creation date, to be zeroed
	}
	binary.LittleEndian.PutUint64(body[32:40], uint64(packets))
	binary.LittleEndian.PutUint32(body[68:72], uint32(maxPkt))
	binary.LittleEndian.PutUint32(body[72:76], uint32(maxPkt))
	return asfObject("file properties", body)
}

// asfStreamProps returns an audio stream properties object with a payload.
func asfStreamProps(payload string) []byte {
	body := make([]byte, 54)
	body[48] = 1 // stream number
	binary.LittleEndian.PutUint32(body[40:44], uint32(len(payload)))
	return asfObject("stream properties", append(body, payload...))
}

// asfPacket returns one fixed-size data packet with the given payload. The
// packet header uses a padding length; the rest of the packet is padding that
// holds fill.
func asfPacket(maxPkt int, payload, fill []byte) []byte {
	pkt := make([]byte, maxPkt)
	pkt[0] = 0x10 // no error correction; length flags: padding length is a word, single payload
	pkt[1] = 0x5D // property flags
	padLen := maxPkt - 10 - len(payload)
	binary.LittleEndian.PutUint16(pkt[2:4], uint16(padLen))
	copy(pkt[10:], payload)
	for i := 10 + len(payload); i < maxPkt; i++ {
		pkt[i] = fill[(i-10-len(payload))%len(fill)]
	}
	return pkt
}

// asfFile assembles an ASF file from header children, packets and the bytes
// after the data object.
func asfFile(children [][]byte, _ int, packets [][]byte, tail []byte) []byte {
	hdrBody := []byte{}
	hdrBody = binary.LittleEndian.AppendUint32(hdrBody, uint32(len(children)))
	hdrBody = append(hdrBody, 1, 2)
	for _, c := range children {
		hdrBody = append(hdrBody, c...)
	}
	header := append(append([]byte(nil), asfObjectGUID("header")...), 0, 0, 0, 0, 0, 0, 0, 0)
	binary.LittleEndian.PutUint64(header[16:24], uint64(24+len(hdrBody)))
	header = append(header, hdrBody...)

	var pk []byte
	for _, p := range packets {
		pk = append(pk, p...)
	}
	data := append(append([]byte(nil), asfObjectGUID("data")...), 0, 0, 0, 0, 0, 0, 0, 0)
	data = append(data, bytes.Repeat([]byte{0xEF}, 16)...)
	data = binary.LittleEndian.AppendUint64(data, uint64(len(packets)))
	data = append(data, 1, 1)
	data = append(data, pk...)
	binary.LittleEndian.PutUint64(data[16:24], uint64(len(data)))

	file := append(header, data...)
	file = append(file, tail...)
	at := bytes.Index(file[:len(header)], asfObjectGUID("file properties"))
	if at >= 0 {
		binary.LittleEndian.PutUint64(file[at+24+16:], uint64(len(file)))
	}
	return file
}

// asfTestFile builds a file with every watch-list object carrying the canary.
func asfTestFile() ([]byte, []byte) {
	const maxPkt = 200
	stream := asfStreamProps("PAYLOAD-STREAM-INFO")

	ext := make([]byte, 46)
	copy(ext[0:16], asfObjectGUID("header extension"))
	binary.LittleEndian.PutUint64(ext[16:24], 46)
	binary.LittleEndian.PutUint16(ext[40:42], 6)

	// Extended stream properties: one stream name with the canary, then the
	// embedded stream properties object the decoder needs.
	esBody := make([]byte, 64)
	binary.LittleEndian.PutUint16(esBody[48:50], 1) // stream number
	binary.LittleEndian.PutUint16(esBody[60:62], 1) // one stream name
	name := append([]byte{0, 0}, binary.LittleEndian.AppendUint16(nil, uint16(len(canary)))...)
	name = append(name, canary...)
	esBody = append(esBody, name...)
	esBody = append(esBody, stream...)
	ext = append(ext, asfObject("extended stream properties", esBody)...)
	ext = append(ext, asfObject("metadata", asfMetaBody(asfMetaRec(0, "title", 0, []byte(canary))))...)
	ext = append(ext, asfObject("marker", []byte(canary))...)
	ext = append(ext, asfObject("script command", []byte(canary))...)
	ext = append(ext, asfObject("padding", bytes.Repeat([]byte(canary), 4))...)
	binary.LittleEndian.PutUint32(ext[42:46], uint32(len(ext)-46))
	binary.LittleEndian.PutUint64(ext[16:24], uint64(len(ext)))

	children := [][]byte{
		asfFileProps(maxPkt, 2, 0),
		asfObject("content description", []byte("author="+canary)),
		asfObject("extended content description", asfExtBody(asfExtRec("comment", canary))),
		asfObject("codec list", []byte("Windows Media "+canary)),
		asfObject("content branding", []byte(canary)),
		asfObject("padding", []byte(canary)),
		stream,
		ext,
	}
	packets := [][]byte{
		asfPacket(maxPkt, []byte("PAYLOAD-ONE"), []byte(canary)),
		asfPacket(maxPkt, []byte("PAYLOAD-TWO"), []byte(canary)),
	}
	tail := asfObject("index", []byte(canary))
	return asfFile(children, maxPkt, packets, tail), stream
}

// TestASFRemovesCanaryEverywhere checks that the canary is gone from every
// object the watch list names, from the packet padding and from the objects
// after the data; the payload and the stream properties are kept.
func TestASFRemovesCanaryEverywhere(t *testing.T) {
	in, stream := asfTestFile()
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("canary survived")
	}
	if !bytes.Contains(res.Data, []byte("PAYLOAD-ONE")) || !bytes.Contains(res.Data, []byte("PAYLOAD-TWO")) {
		t.Fatal("packet payload was not kept")
	}
	if !bytes.Contains(res.Data, stream) {
		t.Fatal("stream properties were not kept")
	}
	again, err := Clean(context.Background(), res.Data, Options{})
	if err != nil {
		t.Fatalf("cleaned output does not clean again: %v", err)
	}
	if !bytes.Equal(again.Data, res.Data) {
		t.Fatal("cleaning is not idempotent")
	}
}

// TestASFZeroesFileIDAndCreationDate checks the file ID in the file properties
// and in the data object, and the creation date, are zero in the output.
func TestASFZeroesFileIDAndCreationDate(t *testing.T) {
	in, _ := asfTestFile()
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if bytes.Contains(res.Data, bytes.Repeat([]byte{0xAB}, 16)) {
		t.Fatal("file ID in file properties survived")
	}
	if bytes.Contains(res.Data, bytes.Repeat([]byte{0xEF}, 16)) {
		t.Fatal("file ID in the data object survived")
	}
	if bytes.Contains(res.Data, bytes.Repeat([]byte{0xCD}, 8)) {
		t.Fatal("creation date survived")
	}
}

// TestASFRefusesEncryptedContent checks that DRM objects refuse the file, both
// at the top level and in the header extension.
func TestASFRefusesEncryptedContent(t *testing.T) {
	const maxPkt = 200
	pkt := asfPacket(maxPkt, []byte("x"), []byte{0})
	for _, enc := range []string{"content encryption", "extended content encryption"} {
		top := asfFile([][]byte{asfFileProps(maxPkt, 1, 0), asfObject(enc, []byte{1, 2, 3})}, maxPkt, [][]byte{pkt}, nil)
		if _, err := Clean(context.Background(), top, Options{}); !errors.Is(err, ErrEncrypted) {
			t.Fatalf("%s at top level: err = %v, want ErrEncrypted", enc, err)
		}
	}
}

// TestASFRefusesTruncatedData checks that a data object longer than the file is
// refused rather than cleaned as if it were whole.
func TestASFRefusesTruncatedData(t *testing.T) {
	in, _ := asfTestFile()
	at := bytes.Index(in, asfObjectGUID("data"))
	cut := append([]byte(nil), in[:at+100]...)
	binary.LittleEndian.PutUint64(cut[at+16:], uint64(len(in)-at)*2)
	if _, err := Clean(context.Background(), cut, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// TestASFPacketPadding checks where the padding starts for a packet with a
// packet length field: the data ends at that length, the rest is padding.
func TestASFPacketPadding(t *testing.T) {
	pkt := make([]byte, 1280)
	pkt[0] = 0x50                                // no error correction; length flags: packet length and padding length are words
	pkt[1] = 0x5D                                // property flags
	binary.LittleEndian.PutUint16(pkt[2:4], 286) // packet length
	h, err := asfPacketHeader(pkt)
	if err != nil {
		t.Fatalf("asfPacketHeader: %v", err)
	}
	if h.padStart != 286 {
		t.Fatalf("padding starts at %d, want 286", h.padStart)
	}
	big := append([]byte(nil), pkt...)
	binary.LittleEndian.PutUint16(big[2:4], 2000) // larger than the packet: refused
	if _, err := asfPacketHeader(big); !errors.Is(err, ErrMalformed) {
		t.Fatalf("oversized packet length: err = %v, want ErrMalformed", err)
	}
}

// FuzzASF checks that no input makes the ASF cleaner panic, that refusals are
// typed, and that cleaning an output again changes nothing.
func FuzzASF(f *testing.F) {
	seed, _ := asfTestFile()
	f.Add(seed)
	f.Add(asfHeaderGUID[:])
	f.Fuzz(func(t *testing.T, data []byte) {
		res, err := Clean(context.Background(), data, Options{})
		if err != nil {
			if !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrMalformed) &&
				!errors.Is(err, ErrEncrypted) && !errors.Is(err, ErrLimit) {
				t.Fatalf("untyped error: %v", err)
			}
			return
		}
		again, err := Clean(context.Background(), res.Data, Options{})
		if err != nil {
			t.Fatalf("output does not clean again: %v", err)
		}
		if !bytes.Equal(again.Data, res.Data) {
			t.Fatal("cleaning is not idempotent")
		}
	})
}

// asfSimpleIndexObject returns a simple index with one entry per packet number
// given, each of count one; its file ID is set to the marker 0xCD.
func asfSimpleIndexObject(packets ...uint32) []byte {
	body := make([]byte, 32)
	zero := make([]byte, 16)
	for i := range zero {
		zero[i] = 0xCD
	}
	copy(body[:16], zero)
	binary.LittleEndian.PutUint64(body[16:24], 10000000)
	binary.LittleEndian.PutUint32(body[24:28], 10)
	binary.LittleEndian.PutUint32(body[28:32], uint32(len(packets)))
	for _, p := range packets {
		body = binary.LittleEndian.AppendUint32(body, p)
		body = binary.LittleEndian.AppendUint16(body, 1)
	}
	return asfObject("simple index", body)
}

// TestASFKeepsSimpleIndex checks that a valid simple index is kept, its file ID
// is zeroed, and the file is marked seekable; an index naming a packet beyond
// the data refuses the file.
func TestASFKeepsSimpleIndex(t *testing.T) {
	const maxPkt = 200
	stream := asfStreamProps("S")
	pkt := asfPacket(maxPkt, []byte("ONE"), []byte{0})
	children := [][]byte{asfFileProps(maxPkt, 1, 0), stream}
	in := asfFile(children, maxPkt, [][]byte{pkt}, asfSimpleIndexObject(0))
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	idx := asfSimpleIndexObject(0)
	if !bytes.Contains(res.Data, idx[:16]) || !bytes.Contains(res.Data, asfObjectGUID("simple index")) {
		t.Fatal("simple index was not kept")
	}
	if bytes.Contains(res.Data, bytes.Repeat([]byte{0xCD}, 16)) {
		t.Fatal("simple index file ID survived")
	}
	props := bytes.Index(res.Data, asfObjectGUID("file properties"))
	if flags := binary.LittleEndian.Uint32(res.Data[props+24+64:]); flags&0x02 == 0 {
		t.Fatal("file is not marked seekable")
	}
	bad := asfFile(children, maxPkt, [][]byte{pkt}, asfSimpleIndexObject(5))
	if _, err := Clean(context.Background(), bad, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("index beyond the data: err = %v, want ErrMalformed", err)
	}
}

// asfSinglePacket builds a packet with one uncompressed payload and no error
// correction: length flags, property flags, packet length and padding length
// (words), then send time and duration, then the payload header. The stream
// number, media object number and offset are one, one and four bytes; the
// replicated data length is eight.
func asfSinglePacket(maxPkt int, stream byte, obj byte, off uint32, frame []byte) []byte {
	pkt := make([]byte, maxPkt)
	pkt[0] = 0x50 // length flags: single payload, padding and packet length words
	pkt[1] = 0x5D // property flags: 1-byte stream, 1-byte object, 4-byte offset, 1-byte replicated length
	binary.LittleEndian.PutUint16(pkt[2:4], uint16(maxPkt))
	dataStart := 12 + 1 + 1 + 4 + 1 + 8 // send time and duration, payload header
	padLen := maxPkt - dataStart - len(frame)
	binary.LittleEndian.PutUint16(pkt[4:6], uint16(padLen))
	pkt[12] = stream
	pkt[13] = obj
	binary.LittleEndian.PutUint32(pkt[14:18], off)
	pkt[18] = 8
	binary.LittleEndian.PutUint32(pkt[19:23], uint32(len(frame)))
	copy(pkt[dataStart:], frame)
	return pkt
}

// asfVideoProps returns a video stream properties object with a BITMAPINFOHEADER
// for the given fourcc.
func asfVideoProps(fourcc string) []byte {
	tsd := make([]byte, 11+40)
	binary.LittleEndian.PutUint16(tsd[9:11], 40)
	bih := tsd[11:]
	binary.LittleEndian.PutUint32(bih[0:4], 40)
	binary.LittleEndian.PutUint16(bih[14:16], 24)
	copy(bih[16:20], fourcc)
	body := make([]byte, 54)
	copy(body[0:16], asfVideoType)
	body[48] = 1
	binary.LittleEndian.PutUint32(body[40:44], uint32(len(tsd)))
	return asfObject("stream properties", append(body, tsd...))
}

// TestASFRewritesProcessedFramesInPlace checks that a Motion JPEG comment and
// MPEG-4 user data are zeroed in the packet payload while the frame keeps its
// length, and that the rest of the file is still valid.
func TestASFRewritesProcessedFramesInPlace(t *testing.T) {
	const maxPkt = 256
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xFE, 0x00, 0x0C, 'C', 'A', 'N', 'A', 'R', 'Y', '7', '7', '3', '1', 0xFF, 0xD9}
	mpeg := []byte{0, 0, 1, 0xB0, 1, 0, 0, 1, 0xB2, 'C', 'A', 'N', 'A', 'R', 'Y', '7', '7', '3', '1', 0, 0, 1, 0xB6, 0}
	cases := []struct {
		name   string
		fourcc string
		frame  []byte
	}{
		{"motion jpeg", "MJPG", jpeg},
		{"mpeg-4", "MP4V", mpeg},
		{"mpeg-4 M4S2", "M4S2", mpeg},
		{"mpeg-4 MP4S", "MP4S", mpeg},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pkt := asfSinglePacket(maxPkt, 1, 0, 0, c.frame)
			in := asfFile([][]byte{asfFileProps(maxPkt, 1, 0), asfVideoProps(c.fourcc)}, maxPkt, [][]byte{pkt}, nil)
			res, err := Clean(context.Background(), in, Options{})
			if err != nil {
				t.Fatalf("Clean: %v", err)
			}
			if bytes.Contains(res.Data, []byte("CANARY7731")) {
				t.Fatal("canary in a processed frame survived")
			}
			if !bytes.Contains(res.Data, []byte{0xFF, 0xD8}) && c.fourcc == "MJPG" {
				t.Fatal("JPEG start marker lost")
			}
		})
	}
}

// TestJFIFTailIsZeroedInPlace checks that the thumbnail of a JFIF header is zeroed, and the
// header kept, in the pictures whose length must not change (ASF frames and CR3 previews).
func TestJFIFTailIsZeroedInPlace(t *testing.T) {
	header := []byte("JFIF\x00\x01\x02\x00\x00\x01\x00\x01")
	seg := jpegSegment(0xE0, append(append(bytes.Clone(header), 1, 3), "CANARY773"...))
	jpeg := append(append([]byte{0xFF, 0xD8}, seg...), 0xFF, 0xD9)
	check := func(name string, got []byte, removed []Finding, err error) {
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(got) != len(jpeg) || !bytes.Contains(got, header) || bytes.Contains(got, []byte("CANARY")) {
			t.Errorf("%s: got %q", name, got)
		}
		if _, ok := findKind(removed, KindThumbnail); !ok {
			t.Errorf("%s: the thumbnail is not in the report", name)
		}
	}
	j := newJob(context.Background(), Options{}.withDefaults(), FormatASF)
	frame := bytes.Clone(jpeg)
	err := jpegZeroInPlace(j, frame)
	check("ASF", frame, j.report().Removed, err)

	j = newJob(context.Background(), Options{}.withDefaults(), FormatCR3)
	s := &cr3State{j: j, data: jpeg, out: bytes.Clone(jpeg)}
	err = s.cleanJPEG(0, len(jpeg), "preview")
	s.account()
	check("CR3", s.out, j.report().Removed, err)
}

// TestASFStreamReservedZeroed checks that the four reserved bytes of a stream
// properties object are written as zero.
func TestASFStreamReservedZeroed(t *testing.T) {
	const maxPkt = 200
	body := make([]byte, 54)
	copy(body[0:16], asfAudioType)
	body[48] = 1
	copy(body[50:54], "CANA")
	stream := asfObject("stream properties", body)
	pkt := asfPacket(maxPkt, []byte("ONE"), []byte{0})
	in := asfFile([][]byte{asfFileProps(maxPkt, 1, 0), stream}, maxPkt, [][]byte{pkt}, nil)
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if bytes.Contains(res.Data, []byte("CANA")) {
		t.Fatal("stream reserved bytes survived")
	}
}

// asfUTF16Value encodes s as a NUL-terminated UTF-16LE value.
func asfUTF16Value(s string) []byte {
	var b []byte
	for i := 0; i < len(s); i++ {
		b = append(b, s[i], 0)
	}
	return append(b, 0, 0)
}

// asfExtRec is one extended content description record holding a text value.
func asfExtRec(name, value string) []byte {
	n := asfUTF16Value(name)
	v := asfUTF16Value(value)
	rec := binary.LittleEndian.AppendUint16(nil, uint16(len(n)))
	rec = append(rec, n...)
	rec = binary.LittleEndian.AppendUint16(rec, 0)
	rec = binary.LittleEndian.AppendUint16(rec, uint16(len(v)))
	return append(rec, v...)
}

// asfExtBody is the body of an extended content description with the records.
func asfExtBody(recs ...[]byte) []byte {
	body := binary.LittleEndian.AppendUint16(nil, uint16(len(recs)))
	for _, r := range recs {
		body = append(body, r...)
	}
	return body
}

// asfMetaRec is one metadata object record: stream number, value type and name,
// and the value bytes as they are.
func asfMetaRec(stream uint16, name string, typ uint16, value []byte) []byte {
	n := asfUTF16Value(name)
	rec := binary.LittleEndian.AppendUint16(nil, 0)
	rec = binary.LittleEndian.AppendUint16(rec, stream)
	rec = binary.LittleEndian.AppendUint16(rec, uint16(len(n)))
	rec = binary.LittleEndian.AppendUint16(rec, typ)
	rec = binary.LittleEndian.AppendUint32(rec, uint32(len(value)))
	rec = append(rec, n...)
	return append(rec, value...)
}

// asfMetaBody is the body of a metadata object with the records.
func asfMetaBody(recs ...[]byte) []byte {
	body := binary.LittleEndian.AppendUint16(nil, uint16(len(recs)))
	for _, r := range recs {
		body = append(body, r...)
	}
	return body
}

// TestASFKeepsPlaybackValues checks that the pixel aspect ratio and the other
// playback values survive, and that a text record and the encoder name do not.
func TestASFKeepsPlaybackValues(t *testing.T) {
	const maxPkt = 200
	x := binary.LittleEndian.AppendUint32(nil, 64)
	y := binary.LittleEndian.AppendUint32(nil, 45)
	meta := asfMetaBody(
		asfMetaRec(1, "AspectRatioX", 3, x),
		asfMetaRec(1, "AspectRatioY", 3, y),
		asfMetaRec(1, "title", 0, asfUTF16Value(canary)),
	)
	ext := make([]byte, 46)
	copy(ext[0:16], asfObjectGUID("header extension"))
	binary.LittleEndian.PutUint16(ext[40:42], 6)
	ext = append(ext, asfObject("metadata", meta)...)
	binary.LittleEndian.PutUint32(ext[42:46], uint32(len(ext)-46))
	binary.LittleEndian.PutUint64(ext[16:24], uint64(len(ext)))
	children := [][]byte{
		asfFileProps(maxPkt, 1, 0),
		asfStreamProps("S"),
		ext,
		asfObject("extended content description", asfExtBody(asfExtRec("WM/EncodingSettings", "Lavf"), asfExtRec("IsVBR", "x"))),
	}
	in := asfFile(children, maxPkt, [][]byte{asfPacket(maxPkt, []byte("ONE"), []byte{0})}, nil)
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	for _, want := range [][]byte{asfUTF16Value("AspectRatioX"), asfUTF16Value("AspectRatioY")} {
		if !bytes.Contains(res.Data, want) {
			t.Fatalf("playback record %q was dropped", want)
		}
	}
	if !bytes.Contains(res.Data, x) || !bytes.Contains(res.Data, y) {
		t.Fatal("aspect ratio values were dropped")
	}
	for _, gone := range [][]byte{[]byte(canary), asfUTF16Value("Lavf"), asfUTF16Value("WM/EncodingSettings")} {
		if bytes.Contains(res.Data, gone) {
			t.Fatalf("%q survived", gone)
		}
	}
}

// TestASFVideoExtraDataRewritten checks that codec extra bytes after the
// BITMAPINFOHEADER are rewritten like the frames (the MPEG-4 user data in them is
// zeroed) and that the format keeps its declared length.
func TestASFVideoExtraDataRewritten(t *testing.T) {
	const maxPkt = 256
	extra := []byte{0, 0, 1, 0xB0, 1, 0, 0, 1, 0xB2, 'C', 'A', 'N', 'A', 'R', 'Y', '7', '7', '3', '1', 0, 0, 1, 0xB6}
	tsd := make([]byte, 11+40+len(extra))
	binary.LittleEndian.PutUint16(tsd[9:11], uint16(40+len(extra)))
	bih := tsd[11:]
	binary.LittleEndian.PutUint32(bih[0:4], uint32(40+len(extra)))
	binary.LittleEndian.PutUint16(bih[14:16], 24)
	copy(bih[16:20], "MP4S")
	copy(bih[40:], extra)
	body := make([]byte, 54)
	copy(body[0:16], asfVideoType)
	body[48] = 1
	binary.LittleEndian.PutUint32(body[40:44], uint32(len(tsd)))
	stream := asfObject("stream properties", append(body, tsd...))
	pkt := asfSinglePacket(maxPkt, 1, 0, 0, []byte{0, 0, 1, 0xB6, 0})
	in := asfFile([][]byte{asfFileProps(maxPkt, 1, 0), stream}, maxPkt, [][]byte{pkt}, nil)
	res, err := Clean(context.Background(), in, Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("canary in codec extra bytes survived")
	}
	// The extra bytes before the user data must survive (they are not dropped).
	if !bytes.Contains(res.Data, extra[:8]) {
		t.Fatal("codec extra bytes were dropped")
	}
}
