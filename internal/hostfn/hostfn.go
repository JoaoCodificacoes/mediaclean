// Package hostfn holds the hooks a WebAssembly host installs for the cleaner. It is
// internal to this module, so library users cannot set or read them. The wasm entry
// point sets them once, before the first clean.
package hostfn

// ScanFF, when non-nil, returns the offset in p of the first 0xFF that is followed
// by a byte other than 0x00, 0xFF or a restart marker (0xD0 to 0xD7), or len(p).
// The JPEG scan checks each answer before it uses it; see clean/jpeg_host.go.
var ScanFF func(p []byte) int

// ChecksumIEEE, when non-nil, returns the CRC-32 (IEEE) of p. Its answers are not
// checked: a wrong answer changes the output, and the corpus gate is what covers it.
var ChecksumIEEE func(p []byte) uint32
