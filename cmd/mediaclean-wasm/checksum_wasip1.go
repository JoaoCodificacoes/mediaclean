//go:build wasip1

package main

import (
	"unsafe"

	"github.com/JoaoCodificacoes/mediaclean/internal/hostfn"
)

// hostCRC32 is provided by the host: the JVM computes the CRC-32 of n bytes at
// ptr with java.util.zip.CRC32, which is an intrinsic there.
//
//go:wasmimport mediaclean crc32
func hostCRC32(ptr, n uint32) uint32

// useHostChecksum routes PNG and ZIP checksums to the host. It runs on the first
// call, before any file is cleaned.
func useHostChecksum() {
	hostfn.ChecksumIEEE = func(b []byte) uint32 {
		if len(b) == 0 {
			return 0
		}
		return hostCRC32(uint32(uintptr(unsafe.Pointer(&b[0]))), uint32(len(b)))
	}
}

// hostScanFF is provided by the host: it returns the offset from ptr of the first
// 0xFF among the n bytes at ptr that is followed by a byte other than 0x00, 0xFF
// and a restart marker, or n. The host reads the module's memory; the clean package
// checks the answer before it uses it.
//
//go:wasmimport mediaclean scan_ff
func hostScanFF(ptr, n uint32) uint32

// useHostScan routes the JPEG entropy scan's byte search to the host.
func useHostScan() {
	hostfn.ScanFF = func(p []byte) int {
		if len(p) == 0 {
			return 0
		}
		return int(hostScanFF(uint32(uintptr(unsafe.Pointer(&p[0]))), uint32(len(p))))
	}
}
