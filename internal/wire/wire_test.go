package wire

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"

	"github.com/JoaoCodificacoes/mediaclean/clean"
)

func TestErrorRecordHasLengthAndStatus(t *testing.T) {
	cases := []struct {
		err  error
		want uint32
	}{
		{fmt.Errorf("x: %w", clean.ErrUnsupported), StatusUnsupported},
		{fmt.Errorf("x: %w", clean.ErrMalformed), StatusMalformed},
		{fmt.Errorf("x: %w", clean.ErrEncrypted), StatusEncrypted},
		{fmt.Errorf("x: %w", clean.ErrLimit), StatusLimit},
		{context.DeadlineExceeded, StatusTimeout},
		{ErrInternal, StatusInternal},
	}
	for _, c := range cases {
		rec := Error(c.err)
		if got := binary.LittleEndian.Uint32(rec[4:8]); got != c.want {
			t.Errorf("status for %v = %d, want %d", c.err, got, c.want)
		}
		if int(binary.LittleEndian.Uint32(rec[:4])) != len(rec) {
			t.Errorf("length field for %v does not match", c.err)
		}
	}
}

func TestResultWithoutDataHasEmptyData(t *testing.T) {
	res := clean.Result{Format: clean.FormatPNG, Data: []byte("payload")}
	rec := Result(res, false)
	// status(4) + format length(4) + "PNG"(3) = offset of data length
	off := 4 + 4 + 4 + len(res.Format)
	if got := binary.LittleEndian.Uint32(rec[off : off+4]); got != 0 {
		t.Fatalf("data length = %d, want 0 for inspect", got)
	}
}

func TestStatusOfUnknownErrorIsInternal(t *testing.T) {
	if got := StatusOf(errors.New("other")); got != StatusInternal {
		t.Fatalf("status = %d, want internal", got)
	}
}
