package clean

import "hash/crc32"

// checksumIEEE computes the CRC-32 that PNG chunks and ZIP entries carry. The
// WebAssembly build replaces it with a call to the host, because a software CRC
// is a per-byte loop, and under the JVM's WebAssembly runtime that loop costs
// more than the rest of a PNG clean. Other builds keep hash/crc32.
var checksumIEEE = crc32.ChecksumIEEE

// SetChecksumIEEE replaces the CRC-32 implementation. It is called once, before
// any clean, by builds that have a faster CRC-32 available.
func SetChecksumIEEE(f func([]byte) uint32) {
	checksumIEEE = f
}
