package clean

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"testing"
)

// profileHeader returns the 128-byte ICC header found in data by its signature.
func profileHeader(t *testing.T, data []byte) []byte {
	t.Helper()
	i := bytes.Index(data, []byte("acsp"))
	if i < 36 || i+92 > len(data) {
		t.Fatal("no ICC header in the output")
	}
	return data[i-36 : i-36+128]
}

// zlibBytes compresses b as a zlib stream, the form iCCP uses.
func zlibBytes(b []byte) []byte {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	_, _ = w.Write(b)
	_ = w.Close()
	return buf.Bytes()
}

// extractICCP returns the inflated profile of the iCCP chunk in a PNG.
func extractICCP(t *testing.T, png []byte) []byte {
	t.Helper()
	i := bytes.Index(png, []byte("iCCP"))
	if i < 4 {
		t.Fatal("no iCCP chunk in the output")
	}
	n := int(binary.BigEndian.Uint32(png[i-4:]))
	body := png[i+4 : i+4+n]
	z := body[bytes.IndexByte(body, 0)+2:]
	r, err := zlib.NewReader(bytes.NewReader(z))
	if err != nil {
		t.Fatalf("iCCP stream does not inflate: %v", err)
	}
	var out bytes.Buffer
	if _, err := out.ReadFrom(r); err != nil {
		t.Fatalf("iCCP stream does not inflate: %v", err)
	}
	return out.Bytes()
}

// testICC builds a small colour profile: a header with a device manufacturer and
// a creation date, and three tags. desc names the profile (kept), dmnd names the
// device maker (removed), A2B0 is colour data (kept, must be byte-identical).
func testICC(manufacturer string) []byte {
	desc := []byte("desc\x00\x00\x00\x00Display profile\x00")
	dmnd := []byte("dmnd\x00\x00\x00\x00" + manufacturer + "\x00")
	lut := []byte("mft2\x00\x00\x00\x00LUT-BYTES-KEEP")
	tags := [][]byte{desc, dmnd, lut}
	const tableStart = 132
	dataStart := tableStart + 12*len(tags)
	var data []byte
	offsets := make([]int, len(tags))
	for i, t := range tags {
		for len(data)%4 != 0 {
			data = append(data, 0)
		}
		offsets[i] = dataStart + len(data)
		data = append(data, t...)
	}
	header := make([]byte, 128)
	size := 128 + 4 + 12*len(tags) + len(data)
	binary.BigEndian.PutUint32(header[0:], uint32(size))
	copy(header[4:], "lcms")
	copy(header[12:], "mntr")
	copy(header[16:], "RGB ")
	copy(header[20:], "XYZ ")
	binary.BigEndian.PutUint16(header[24:], 2019) // creation year
	copy(header[36:], "acsp")
	copy(header[48:], "ABCD") // device manufacturer
	copy(header[80:], "HP  ") // profile creator
	for i := 40; i < 44; i++ {
		header[i] = 0x55 // platform, not identifying; kept
	}
	out := append(header, make([]byte, 4)...)
	binary.BigEndian.PutUint32(out[128:], uint32(len(tags)))
	sigs := []string{"desc", "dmnd", "A2B0"}
	for i := range tags {
		e := make([]byte, 12)
		copy(e, sigs[i])
		binary.BigEndian.PutUint32(e[4:], uint32(offsets[i]))
		binary.BigEndian.PutUint32(e[8:], uint32(len(tags[i])))
		out = append(out, e...)
	}
	return append(out, data...)
}

func TestJPEGScrubsICCIdentityKeepsColourData(t *testing.T) {
	prof := testICC("JANE-DEVICE-MFR")
	body := append([]byte("ICC_PROFILE\x00\x01\x01"), prof...)
	in := insertAfterSOI(encodeJPEG(t), jpegSegment(0xE2, body))
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("JANE-DEVICE-MFR")) {
		t.Fatal("device manufacturer text survived in the profile")
	}
	if !bytes.Contains(res.Data, []byte("LUT-BYTES-KEEP")) {
		t.Fatal("colour data was not kept")
	}
	if !bytes.Contains(res.Data, []byte("Display profile")) {
		t.Fatal("profile description was not kept")
	}
	h := profileHeader(t, res.Data)
	if !bytes.Equal(h[48:52], make([]byte, 4)) || !bytes.Equal(h[80:84], make([]byte, 4)) {
		t.Fatal("device manufacturer or profile creator survived in the header")
	}
	if !bytes.Equal(h[24:36], make([]byte, 12)) {
		t.Fatal("profile creation date survived in the header")
	}
	if _, ok := findKind(res.Report.Removed, KindDevice); !ok {
		t.Fatal("removed device text not reported")
	}
}

func TestICCUnparseableProfileIsDropped(t *testing.T) {
	prof := testICC("X")
	// Claim a tag that runs past the end of the profile.
	binary.BigEndian.PutUint32(prof[128+4+12+8:], 1<<20)
	body := append([]byte("ICC_PROFILE\x00\x01\x01"), prof...)
	in := insertAfterSOI(encodeJPEG(t), jpegSegment(0xE2, body))
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("Display profile")) {
		t.Fatal("unparseable profile was kept")
	}
	if _, ok := findKind(res.Report.Removed, KindColorProfile); !ok {
		t.Fatal("dropped profile not reported")
	}
}

func TestPNGScrubsICCInsideiCCP(t *testing.T) {
	// iCCP: name, zero byte, compression method 0, then a zlib stream of the profile.
	prof := testICC("JANE-PNG-MFR")
	z := zlibBytes(prof)
	body := append([]byte("sRGB-ish\x00\x00"), z...)
	in := insertBeforeIEND(encodePNG(t), pngChunk("iCCP", body))
	res := mustClean(t, in, Options{})
	got := extractICCP(t, res.Data)
	if bytes.Contains(got, []byte("JANE-PNG-MFR")) {
		t.Fatal("device manufacturer survived inside iCCP")
	}
	if !bytes.Contains(got, []byte("LUT-BYTES-KEEP")) {
		t.Fatal("colour data lost inside iCCP")
	}
}
