// Package wire encodes a clean result or refusal as a binary record. The Java
// package and any other host read this record, so its layout is a contract.
//
// Every integer is a little-endian uint32. A string or byte slice is a uint32
// length followed by that many bytes. A record starts with its total length,
// including those four bytes:
//
//	total    u32
//	status   u32   0 ok, 1 unsupported, 2 malformed, 3 encrypted, 4 limit, 5 internal, 6 timeout
//	ok:      format str, data bytes, removed findings, kept findings
//	error:   message str
//
// A finding is kind str, location str, count u32, value str. A findings list is
// a count u32 followed by that many findings. The data of an inspect call is
// empty. The message never contains file contents.
package wire

import (
	"context"
	"encoding/binary"
	"errors"

	"github.com/JoaoCodificacoes/mediaclean/clean"
)

// Status values. They are part of the contract with the Java package.
const (
	StatusOK          uint32 = 0
	StatusUnsupported uint32 = 1
	StatusMalformed   uint32 = 2
	StatusEncrypted   uint32 = 3
	StatusLimit       uint32 = 4
	StatusInternal    uint32 = 5
	StatusTimeout     uint32 = 6
)

// ErrInternal is the error for a panic inside the cleaner. A panic is a bug;
// the caller gets a record instead of a crash.
var ErrInternal = errors.New("mediaclean: internal error")

// StatusOf maps an error from clean.Clean to a status value.
func StatusOf(err error) uint32 {
	switch {
	case errors.Is(err, clean.ErrUnsupported):
		return StatusUnsupported
	case errors.Is(err, clean.ErrMalformed):
		return StatusMalformed
	case errors.Is(err, clean.ErrEncrypted):
		return StatusEncrypted
	case errors.Is(err, clean.ErrLimit):
		return StatusLimit
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return StatusTimeout
	}
	return StatusInternal
}

// Error returns the record for a refusal or failure.
func Error(err error) []byte {
	var r record
	r.u32(StatusOf(err))
	r.str(err.Error())
	return r.finish()
}

// Result returns the record for a successful clean. When withData is false the
// cleaned bytes are left out, as for an inspect call.
func Result(res clean.Result, withData bool) []byte {
	var r record
	r.u32(StatusOK)
	r.str(string(res.Format))
	if withData {
		r.bytes(res.Data)
	} else {
		r.bytes(nil)
	}
	findings(&r, res.Report.Removed)
	findings(&r, res.Report.Kept)
	return r.finish()
}

type record struct{ b []byte }

func (r *record) u32(v uint32) { r.b = binary.LittleEndian.AppendUint32(r.b, v) }

func (r *record) str(s string) {
	r.u32(uint32(len(s)))
	r.b = append(r.b, s...)
}

func (r *record) bytes(p []byte) {
	r.u32(uint32(len(p)))
	r.b = append(r.b, p...)
}

func (r *record) finish() []byte {
	out := binary.LittleEndian.AppendUint32(make([]byte, 0, len(r.b)+4), uint32(len(r.b)+4))
	return append(out, r.b...)
}

func findings(r *record, fs []clean.Finding) {
	r.u32(uint32(len(fs)))
	for _, f := range fs {
		r.str(string(f.Kind))
		r.str(f.Location)
		r.u32(uint32(f.Count))
		r.str(f.Value)
	}
}

// Meta returns the record for a successful clean without the cleaned bytes. The
// in-process host reads the bytes from the address the module reports for them,
// so they are not copied into the record. The record carries their length:
//
//	status u32 (0), format str, dataLen u32, removed findings, kept findings
func Meta(res clean.Result) []byte {
	var r record
	r.u32(StatusOK)
	r.str(string(res.Format))
	r.u32(uint32(len(res.Data)))
	findings(&r, res.Report.Removed)
	findings(&r, res.Report.Kept)
	return r.finish()
}
