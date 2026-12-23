package clean

import "github.com/JoaoCodificacoes/mediaclean/internal/hostfn"

// nextScanCandidate returns the index of the next possible end of a JPEG
// entropy-coded scan at or after i: a 0xFF followed by a byte that is neither 0x00,
// 0xFF nor a restart marker. It asks the host (hostfn.ScanFF) when one is installed,
// and falls back to nextFF when the answer fails the check below.
//
// What the check covers. It rejects an answer that is out of range, or that points
// at a byte which is not such a 0xFF. It does not reject an answer that skips a real
// marker and points at a later one: that answer passes, and the bytes in between are
// copied as picture data. The host code ships in the same jar as the module, so its
// answers are trusted in that sense. Correctness rests on the shared golden vectors
// (clean/testdata/scan_ff_vectors.txt, which the Java test also runs against its
// ScanFinder) and on the corpus gate.
func nextScanCandidate(data []byte, i int) int {
	if f := hostfn.ScanFF; f != nil && i < len(data) {
		k := f(data[i:])
		if k >= 0 && k <= len(data)-i {
			j := i + k
			if j == len(data) || isScanCandidate(data, j) {
				return j
			}
		}
	}
	return nextFF(data, i)
}

// isScanCandidate reports whether data[j] is 0xFF followed by a byte that is not
// 0x00, not 0xFF and not a restart marker. A 0xFF 0xFF pair is not a candidate: the
// scan loop would skip the first 0xFF and test the second one, which gives the same end.
func isScanCandidate(data []byte, j int) bool {
	if data[j] != 0xFF || j+1 >= len(data) {
		return false
	}
	n := data[j+1]
	return n != 0x00 && n != 0xFF && !(n >= 0xD0 && n <= 0xD7)
}
