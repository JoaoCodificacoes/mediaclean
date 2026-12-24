package clean

import "testing"

// jfSeg makes one marker segment with its length field.
func jfSeg(marker byte, body []byte) []byte {
	n := len(body) + 2
	return append([]byte{0xFF, marker, byte(n >> 8), byte(n)}, body...)
}

// jfExif makes a little-endian TIFF block with one IFD0 entry, the Orientation tag.
func jfExif(orient uint16) []byte {
	b := []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00")
	b = append(b, 1, 0)                                // one entry
	b = append(b, 0x12, 0x01, 3, 0, 1, 0, 0, 0)        // tag 0x0112 SHORT count 1
	b = append(b, byte(orient), byte(orient>>8), 0, 0) // value
	b = append(b, 0, 0, 0, 0)                          // next IFD
	return b
}

// jfSeeds covers every marker branch in handleSegment: SOF, DHT, DQT, DNL and
// DRI, APP0 JFIF and JFXX, APP1 Exif and XMP, APP2 ICC and MPF, APP13, APP14
// (Adobe and other), an unknown APPn, COM, and a scan with a restart marker.
func jfSeeds() [][]byte {
	soi := []byte{0xFF, 0xD8}
	eoi := []byte{0xFF, 0xD9}
	sof := jfSeg(0xC0, []byte{8, 0, 1, 0, 1, 1, 1, 0x11, 0})
	sos := jfSeg(0xDA, []byte{1, 1, 0, 0, 63, 0})
	scan := []byte{0x00, 0xFF, 0xD0, 0x00, 0xFF, 0x00, 0x7F}
	dqt := jfSeg(0xDB, append([]byte{0}, make([]byte, 64)...))
	dht := jfSeg(0xC4, append([]byte{0x00}, make([]byte, 17)...))
	dri := jfSeg(0xDD, []byte{0, 4})
	jfif := jfSeg(0xE0, []byte("JFIF\x00\x01\x02\x01\x00\x48\x00\x48\x00\x00"))
	jfxx := jfSeg(0xE0, []byte("JFXX\x00\x10\x00\x00"))
	exif := jfSeg(0xE1, jfExif(6))
	xmp := jfSeg(0xE1, []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta>CANARY-JPEG-XMP</x:xmpmeta>"))
	icc := jfSeg(0xE2, append([]byte("ICC_PROFILE\x00\x01\x01"), testICC("CANARY")...))
	mpf := jfSeg(0xE2, []byte("MPF\x00\x00\x00\x00\x00"))
	iptc := jfSeg(0xED, []byte("Photoshop 3.0\x008BIM"))
	adobe := jfSeg(0xEE, []byte("Adobe\x00\x64\x00\x00\x00\x00\x01"))
	nonAdobe := jfSeg(0xEE, []byte("other"))
	appN := jfSeg(0xEA, []byte("CANARY-JPEG-APPN"))
	com := jfSeg(0xFE, []byte("CANARY-JPEG-COM"))
	frame := func(parts ...[]byte) []byte {
		out := append([]byte{}, soi...)
		for _, p := range parts {
			out = append(out, p...)
		}
		return append(out, eoi...)
	}
	full := append(append(append([]byte{}, sof...), dht...), dqt...)
	return [][]byte{
		frame(jfif, dqt, sof, dht, sos, scan),
		frame(jfxx, dqt, sof, sos, scan),
		frame(exif, xmp, sof, sos, scan),
		frame(icc, mpf, sof, sos, scan),
		frame(iptc, adobe, sof, sos, scan),
		frame(nonAdobe, appN, com, sof, sos, scan),
		frame(dri, full, sos, scan),
		frame(jfif, sof, sos, scan, sos, scan),
		frame(jfSeg(0xE1, jfExif(1)), sof, sos, scan),
		frame(exif, jfSeg(0xE1, jfExif(3)), sof, sos, scan),
		frame(jfSeg(0xE2, append([]byte("ICC_PROFILE\x00\x01\x02"), testICC("A")[:40]...)), jfSeg(0xE2, append([]byte("ICC_PROFILE\x00\x02\x02"), testICC("A")[40:]...)), sof, sos, scan),
		frame(jfSeg(0xE2, []byte("ICC_PROFILE\x00\x01\x01junk")), sof, sos, scan),
	}
}

func FuzzJPEG(f *testing.F) {
	for _, s := range jfSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatJPEG)
		checkCanary(t, data, "CANARY-JPEG")
	})
}

func TestFuzzJPEGSeedsAccepted(t *testing.T) {
	coreSeedsAccepted(t, jfSeeds(), FormatJPEG)
}
