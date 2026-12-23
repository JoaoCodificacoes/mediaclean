// Command mediaclean-wasm is the WebAssembly reactor used by the WebAssembly
// spike in java/spike. It exposes clean.Clean to a host that gives the module
// no filesystem, network, environment or clock. Build it with:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -ldflags="-s -w" -o mediaclean.wasm ./cmd/mediaclean-wasm
//
// The host calls mc_alloc, copies the input to the returned address, then calls
// mc_run. mc_run returns the address of a wire record (internal/wire). The
// Java package does not ship this module: the spike measured it and found it
// too slow for photos (see docs/results/java.md).
package main

import (
	"context"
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

// in holds the input of the next mc_run and out its record. Both stay
// referenced, and Go does not move heap objects, so the host can read them.
var (
	in  []byte
	out []byte
)

// mc_alloc makes an input buffer of n bytes and returns its address.
//
//go:wasmexport mc_alloc
func mcAlloc(n uint32) uint32 {
	in = make([]byte, max(n, 1))
	return addr(in)
}

// mc_run cleans the first n bytes of the input buffer and returns the address
// of the wire record. Limits of zero mean the library default.
//
//go:wasmexport mc_run
func mcRun(n, flags uint32, maxInput, maxDecompressed int64, maxEntries, maxDepth uint32, maxPixels int64) uint32 {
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
	if err != nil {
		out = wire.Error(err)
	} else {
		out = wire.Result(res, true)
	}
	in = nil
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
