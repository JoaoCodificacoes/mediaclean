package clean

import (
	"hash/crc32"

	"github.com/JoaoCodificacoes/mediaclean/internal/hostfn"
)

// checksumIEEE computes the CRC-32 that PNG chunks and ZIP entries carry. The
// WebAssembly build installs hostfn.ChecksumIEEE, because a software CRC is a
// per-byte loop, and under the JVM's WebAssembly runtime that loop costs more than
// the rest of a PNG clean. Other builds use hash/crc32.
func checksumIEEE(p []byte) uint32 {
	if f := hostfn.ChecksumIEEE; f != nil {
		return f(p)
	}
	return crc32.ChecksumIEEE(p)
}
