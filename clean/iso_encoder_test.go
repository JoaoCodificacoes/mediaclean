package clean

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// seiUnregistered builds an H.264 SEI NAL unit (header byte 0x06) holding one
// user_data_unregistered message: payload type 5, a 16-byte UUID and text.
func seiUnregistered(text string) []byte {
	body := append(bytes.Repeat([]byte{0x2A}, 16), text...)
	msg := append([]byte{5, byte(len(body))}, body...)
	return append(append([]byte{0x06}, msg...), 0x80)
}

// lengthPrefixed writes one NAL unit with a 4-byte length, as AVC samples hold it.
func lengthPrefixed(nal ...[]byte) []byte {
	var out []byte
	for _, n := range nal {
		out = binary.BigEndian.AppendUint32(out, uint32(len(n)))
		out = append(out, n...)
	}
	return out
}

// nalSample is a 4-byte length prefix followed by one NAL unit of n bytes: the
// header byte, then n-1 bytes of fill.
func nalSample(header, fill byte, n int) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(n))
	out = append(out, header)
	return append(out, bytes.Repeat([]byte{fill}, n-1)...)
}

// avcCBox is an avcC box with one SPS and one PPS and a 4-byte length size.
func avcCBox() []byte {
	sps := []byte{0x67, 0x64, 0x00, 0x1F, 0xAC}
	pps := []byte{0x68, 0xEB, 0xE3, 0xCB}
	p := []byte{1, 0x64, 0x00, 0x1F, 0xFF, 0xE1}
	p = binary.BigEndian.AppendUint16(p, uint16(len(sps)))
	p = append(p, sps...)
	p = append(p, 1)
	p = binary.BigEndian.AppendUint16(p, uint16(len(pps)))
	p = append(p, pps...)
	return testBox("avcC", p)
}

// TestMP4ClearsCompressorName: the 32-byte compressor name of a visual sample
// entry is what encoders write ("Lavc60.31.102 libx264"). It is zeroed.
func TestMP4ClearsCompressorName(t *testing.T) {
	payload := make([]byte, 70)
	copy(payload[34:], "Lavc60.31.102 libx264")
	file := buildMP4("vide", "avc1", append(payload, avcCBox()...), nil, nil).file
	res := mustClean(t, file, Options{})
	if bytes.Contains(res.Data, []byte("Lavc60")) || bytes.Contains(res.Data, []byte("libx264")) {
		t.Fatal("compressor name survived")
	}
	if _, ok := findKind(res.Report.Removed, KindEncoder); !ok {
		t.Fatal("compressor name not reported")
	}
}

// TestMP4SEIUserDataIsNeutralisedInPlace: an H.264 SEI NAL that holds only
// user_data_unregistered (where x264 writes its settings) is replaced by a filler
// NAL unit of the same length. The sample keeps its size; the text is gone.
func TestMP4SEIUserDataIsNeutralisedInPlace(t *testing.T) {
	sei := seiUnregistered("x264 - core 164 CANARY7731 settings")
	slice := append([]byte{0x65}, bytes.Repeat([]byte{0x44}, 20)...)
	sample := lengthPrefixed(sei, slice)
	file := buildMP4Tracks([]testTrack{
		{id: 1, handler: "vide", entry: "avc1", entryPayload: append(make([]byte, 70), avcCBox()...),
			samples: [][]byte{sample}},
	})
	res := mustClean(t, file, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) || bytes.Contains(res.Data, []byte("x264")) {
		t.Fatal("SEI user data survived")
	}
	filler := append(binary.BigEndian.AppendUint32(nil, uint32(len(sei))), 0x0C)
	if !bytes.Contains(res.Data, filler) {
		t.Fatal("SEI NAL unit was not replaced by a filler NAL of the same length")
	}
	if !bytes.Contains(res.Data, slice) {
		t.Fatal("slice NAL unit changed")
	}
	if _, ok := findKind(res.Report.Removed, KindEncoder); !ok {
		t.Fatal("SEI user data not reported as encoder text")
	}
}

// TestMP4SEIWithCaptionsIsKept: an SEI message that carries ATSC captions (ITU-T
// T.35, country 0xB5, provider 0x0031) is needed for playback and is kept.
func TestMP4SEIWithCaptionsIsKept(t *testing.T) {
	t35 := []byte{0xB5, 0x00, 0x31, 'G', 'A', '9', '4', 0x03, 0x01, 'x', 0xFF, 0x80}
	msg := append([]byte{4, byte(len(t35))}, t35...)
	sei := append(append([]byte{0x06}, msg...), 0x80)
	sample := lengthPrefixed(sei, []byte{0x65, 0x44, 0x44})
	file := buildMP4Tracks([]testTrack{
		{id: 1, handler: "vide", entry: "avc1", entryPayload: append(make([]byte, 70), avcCBox()...),
			samples: [][]byte{sample}},
	})
	res := mustClean(t, file, Options{})
	if !bytes.Contains(res.Data, sei) {
		t.Fatal("caption SEI was removed")
	}
	if _, ok := findKind(res.Report.Kept, KindStructure); !ok {
		t.Fatal("caption SEI not listed under Kept")
	}
}

// TestHEVCParameterArraySEIIsNeutralised: an hvcC parameter array may hold a
// prefix SEI (type 39). Its user data is neutralised in the box too.
func TestHEVCParameterArraySEIIsNeutralised(t *testing.T) {
	sei := []byte{0x4E, 0x01}
	sei = append(sei, seiUnregistered("CANARY7731 hevc")[1:]...) // drop the H.264 header byte
	hv := make([]byte, 23)
	hv[21] = 0x03               // lengthSizeMinusOne = 3
	hv[22] = 1                  // one array
	hv = append(hv, 0x27, 0, 1) // array type 39, one NAL unit
	hv = binary.BigEndian.AppendUint16(hv, uint16(len(sei)))
	hv = append(hv, sei...)
	hvcC := testBox("hvcC", hv)
	slice := []byte{0x26, 0x01, 0x44, 0x44}
	file := buildMP4Tracks([]testTrack{
		{id: 1, handler: "vide", entry: "hvc1", entryPayload: append(make([]byte, 70), hvcC...),
			samples: [][]byte{lengthPrefixed(slice)}},
	})
	res := mustClean(t, file, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("SEI user data in hvcC survived")
	}
}

// TestAACTrackIsListedAsKeptEncoderText: AAC fill elements can carry an encoder
// name, which this package does not parse. Each AAC track is kept and listed.
func TestAACTrackIsListedAsKeptEncoderText(t *testing.T) {
	fx := buildMP4("soun", "mp4a", make([]byte, 28), nil, nil)
	res := mustClean(t, fx.file, Options{})
	if f, ok := findKind(res.Report.Kept, KindEncoder); !ok || f.Count != 1 {
		t.Fatalf("AAC track not listed under Kept as encoder text: %+v", res.Report.Kept)
	}
}
