// Command mediaclean-wasm is the WebAssembly reactor behind the Java package. It
// exposes clean.Clean to a host that gives the module no filesystem, network,
// environment or clock. Build it with:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -ldflags="-s -w" -o mediaclean.wasm ./cmd/mediaclean-wasm
//
// The host calls, in order for one file:
//
//	mc_alloc(n)            returns the address of an n-byte input buffer; the host writes the file there
//	mc_run(n, flags, ...)  cleans the first n bytes; returns the address of a record (internal/wire)
//	mc_data()              returns the address of the cleaned bytes, whose length the record gives
//
// The cleaned bytes are not copied into the record, so the host copies them
// once. Every address stays valid until the next mc_alloc or mc_run.
package main

import (
	"context"
	"runtime/debug"
	"unsafe"

	"github.com/JoaoCodificacoes/mediaclean/clean"
	"github.com/JoaoCodificacoes/mediaclean/internal/wire"
)

// Flag bits of mc_run.
const (
	flagRemoveHidden     uint32 = 1 << 0
	flagIncludeValues    uint32 = 1 << 1
	flagDropColorProfile uint32 = 1 << 2
)

// in is the input buffer, out the cleaned bytes and meta the record of the last
// mc_run. scratch gives a valid address when there are no bytes.
var (
	in      []byte
	out     []byte
	meta    []byte
	scratch [1]byte
)

// mc_alloc makes an input buffer of n bytes and returns its address.
//
//go:wasmexport mc_alloc
func mcAlloc(n uint32) uint32 {
	in = make([]byte, max(n, 1))
	out, meta = nil, nil
	return addr(in)
}

// mc_run cleans the first n bytes of the input buffer and returns the address of
// the record. Limits of zero mean the library default.
var gcTuned bool

//go:wasmexport mc_run
func mcRun(n, flags uint32, maxInput, maxDecompressed int64, maxEntries, maxDepth uint32, maxPixels int64) uint32 {
	if !gcTuned {
		// Cleaning allocates a few copies of the file per call. The default
		// threshold collects several times per photo; 400 keeps the heap
		// within a small multiple of the file and removes most of that work.
		debug.SetGCPercent(400)
		useHostChecksum()
		useHostScan()
		gcTuned = true
	}
	if int(n) > len(in) {
		n = uint32(len(in))
	}
	opts := clean.Options{
		MaxInputBytes:        maxInput,
		MaxDecompressedBytes: maxDecompressed,
		MaxEntries:           int(maxEntries),
		MaxDepth:             int(maxDepth),
		MaxPixels:            maxPixels,
		RemoveHiddenContent:  flags&flagRemoveHidden != 0,
		IncludeValues:        flags&flagIncludeValues != 0,
		DropColorProfile:     flags&flagDropColorProfile != 0,
	}
	res, err := safeClean(in[:n], opts)
	in = nil
	out = nil
	if err != nil {
		meta = wire.Error(err)
	} else {
		out = res.Data
		meta = wire.Meta(res)
	}
	return addr(meta)
}

// mc_data returns the address of the cleaned bytes of the last mc_run.
//
//go:wasmexport mc_data
func mcData() uint32 {
	if len(out) == 0 {
		return addr(scratch[:])
	}
	return addr(out)
}

// safeClean runs clean.Clean and turns a panic into an error, so the host gets
// a record. The host still discards the instance after any trap.
func safeClean(data []byte, opts clean.Options) (res clean.Result, err error) {
	defer func() {
		if recover() != nil {
			res = clean.Result{}
			err = wire.ErrInternal
		}
	}()
	return clean.Clean(context.Background(), data, opts)
}

func addr(b []byte) uint32 {
	return uint32(uintptr(unsafe.Pointer(&b[0])))
}

func main() {}
