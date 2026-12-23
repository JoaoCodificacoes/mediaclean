package clean

// hostScanFF, when set, finds the next candidate of a JPEG entropy-coded scan on
// the host. The WebAssembly build sets it. The host answers with the offset in p
// of the first 0xFF that is followed by a byte other than 0x00 and a restart
// marker, or len(p) if there is none.
var hostScanFF func(p []byte) int

// SetHostScanFF installs the host search used by the JPEG scan. Its answers are
// checked before they are used, so a wrong or out-of-range answer falls back to
// the Go search rather than breaking the clean.
func SetHostScanFF(f func(p []byte) int) {
	hostScanFF = f
}

// nextScanCandidate returns the index of the next 0xFF at or after i, from the
// host when it is installed and its answer checks out, otherwise from nextFF.
// The caller handles the byte after the 0xFF exactly as it handles nextFF's answer.
func nextScanCandidate(data []byte, i int) int {
	if hostScanFF != nil && i < len(data) {
		k := hostScanFF(data[i:])
		if k >= 0 && k <= len(data)-i {
			j := i + k
			if j == len(data) || isScanCandidate(data, j) {
				return j
			}
		}
	}
	return nextFF(data, i)
}

// isScanCandidate reports whether data[j] is 0xFF followed by a byte that is
// neither 0x00 nor a restart marker.
func isScanCandidate(data []byte, j int) bool {
	if data[j] != 0xFF || j+1 >= len(data) {
		return false
	}
	n := data[j+1]
	return n != 0x00 && !(n >= 0xD0 && n <= 0xD7)
}
