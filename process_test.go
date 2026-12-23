package mediaclean

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSniffFormats(t *testing.T) {
	cases := map[string][]byte{
		formatJPEG: {0xFF, 0xD8, 0xFF, 0xE0},
		formatPNG:  []byte("\x89PNG\r\n\x1a\nxxxx"),
		formatWebP: []byte("RIFF\x00\x00\x00\x00WEBPVP8 "),
		formatGIF:  []byte("GIF89a....."),
		formatMP4:  []byte("\x00\x00\x00\x18ftypisom"),
		"":         []byte("<svg></svg>"),
	}
	for want, data := range cases {
		if got := sniff(data); got != want {
			t.Fatalf("sniff(%q) = %q, want %q", data[:4], got, want)
		}
	}
}

func TestPhotoKindRejectsOtherFormats(t *testing.T) {
	gif := gifFrames(t, 1, 4, 4, 1)
	wantRefused(t, KindPhoto, gif, ReasonBadType)
	wantRefused(t, KindGIF, encodeJPEG(t, newPattern(4, 4)), ReasonBadType)
	wantRefused(t, KindClip, encodeJPEG(t, newPattern(4, 4)), ReasonBadType)
}

func TestOneByteOverCapForEachKind(t *testing.T) {
	cases := map[Kind]int64{KindPhoto: DefaultLimits().PhotoBytes, KindGIF: DefaultLimits().GIFBytes, KindClip: DefaultLimits().ClipBytes}
	for kind, max := range cases {
		data := make([]byte, max+1)
		wantRefused(t, kind, data, ReasonTooLarge)
	}
}

func TestUnknownKindIsPlainError(t *testing.T) {
	_, err := mustNew(t).Process(context.Background(), Kind("svg"), []byte("<svg/>"))
	if err == nil {
		t.Fatal("accepted unknown kind")
	}
	if _, ok := err.(*Error); ok {
		t.Fatal("unknown kind reported as a user refusal")
	}
}

func TestSemaphoreWaitRespectsContext(t *testing.T) {
	p := mustNew(t)
	p.slots <- struct{}{}
	p.slots <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := p.Process(ctx, KindPhoto, encodeJPEG(t, newPattern(4, 4)))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v, want deadline exceeded", err)
	}
	<-p.slots
	<-p.slots
}

// TestSlotHeldUntilWorkerReturns: with a budget that is already spent, Process
// returns ErrTimeout at once, but the slot is released only when the worker
// goroutine exits, so no third decoder can start while it runs.
func TestSlotHeldUntilWorkerReturns(t *testing.T) {
	l := DefaultLimits()
	l.TimeBudget = time.Nanosecond
	p, err := New(l)
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Process(context.Background(), KindPhoto, encodeJPEG(t, newPattern(64, 64)))
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("err %v, want a timeout", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(p.slots) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("slot never released after the worker returned")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestProcessorRunsAfterSlotsFree(t *testing.T) {
	p := mustNew(t)
	for i := 0; i < 5; i++ {
		mustProcessWith(t, p, KindPhoto, encodeJPEG(t, newPattern(8, 8)))
	}
}

func mustProcessWith(t *testing.T, p *Processor, kind Kind, data []byte) Result {
	t.Helper()
	res, err := p.Process(context.Background(), kind, data)
	if err != nil {
		t.Fatal(err)
	}
	return res
}
