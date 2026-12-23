//go:build wasip1

package main

import (
	"unsafe"

	"github.com/JoaoCodificacoes/mediaclean/clean"
)

// hostCRC32 is provided by the host: the JVM computes the CRC-32 of n bytes at
// ptr with java.util.zip.CRC32, which is an intrinsic there.
//
//go:wasmimport mediaclean crc32
func hostCRC32(ptr, n uint32) uint32

// useHostChecksum routes PNG and ZIP checksums to the host. It runs on the first
// call, before any file is cleaned.
func useHostChecksum() {
	clean.SetChecksumIEEE(func(b []byte) uint32 {
		if len(b) == 0 {
			return 0
		}
		return hostCRC32(uint32(uintptr(unsafe.Pointer(&b[0]))), uint32(len(b)))
	})
}
