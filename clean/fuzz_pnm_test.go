package clean

import "testing"

// pmSeeds covers cleanPNM: P1 and P4 (bitmap), P2 and P5 (greymap), P3 and P6
// (pixmap), P7 (PAM with each header field, TUPLTYPE and ENDHDR), comments in
// the header and between values, and trailing bytes after the raster.
func pmSeeds() [][]byte {
	return [][]byte{
		[]byte("P1\n# CANARY-PNM-COMMENT\n2 2\n10\n01\n10\n"),
		append([]byte("P4\n8 1\n"), 0x80),
		[]byte("P2\n# CANARY-PNM-COMMENT\n2 1\n255\n0 255\n"),
		append([]byte("P5\n2 1 # CANARY-PNM-COMMENT\n255\n"), 1, 2),
		[]byte("P3\n1 1\n255\n1 2 3\n"),
		append([]byte("P6\n1 1\n255\n"), 1, 2, 3),
		append([]byte("P7\nWIDTH 1\nHEIGHT 1\nDEPTH 3\nMAXVAL 255\nTUPLTYPE RGB\n# CANARY-PNM-COMMENT\nENDHDR\n"), 1, 2, 3),
		[]byte("P6\n1 1\n255\n\x01\x02\x03CANARY-PNM-TAIL"),
	}
}

func FuzzPNM(f *testing.F) {
	for _, s := range pmSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatPNM)
		checkCanary(t, data, "CANARY-PNM")
	})
}

func TestFuzzPNMSeedsAccepted(t *testing.T) {
	// P1 (ASCII bitmap) is refused by design; the others must be accepted.
	seeds := pmSeeds()
	coreSeedsAccepted(t, seeds[1:], FormatPNM)
}
