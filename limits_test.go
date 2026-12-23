package mediaclean

import (
	"context"
	"errors"
	"testing"
	"time"
)

// processorWith returns a Processor whose limits are DefaultLimits with edit
// applied. It fails the test if New refuses the result.
func processorWith(t *testing.T, edit func(*Limits)) *Processor {
	t.Helper()
	l := DefaultLimits()
	edit(&l)
	p, err := New(l)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p
}

// wantRefusedBy asserts that p refuses data with reason.
func wantRefusedBy(t *testing.T, p *Processor, kind Kind, data []byte, reason string) {
	t.Helper()
	_, err := p.Process(context.Background(), kind, data)
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("err %v, want refusal %s", err, reason)
	}
	if e.Reason != reason {
		t.Fatalf("reason %s, want %s", e.Reason, reason)
	}
}

// wantAcceptedBy asserts that p accepts data and returns the result.
func wantAcceptedBy(t *testing.T, p *Processor, kind Kind, data []byte) Result {
	t.Helper()
	res, err := p.Process(context.Background(), kind, data)
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	return res
}

func TestDefaultLimitsAreTheReleasedValues(t *testing.T) {
	want := Limits{
		MaxConcurrent:    2,
		TimeBudget:       20 * time.Second,
		PhotoBytes:       5_000_000,
		PhotoSide:        4096,
		PhotoPixels:      16_777_216,
		PhotoDecodeBytes: 100_000_000,
		PhotoStoredSide:  2048,
		PhotoJPEGQuality: 85,
		GIFBytes:         5_000_000,
		GIFFrames:        300,
		GIFScreen:        1024,
		GIFArea:          50_000_000,
		GIFDelay:         10 * time.Second,
		GIFStoredBytes:   5_000_000,
		ClipBytes:        5_000_000,
		ClipDuration:     20_500 * time.Millisecond,
		ClipDim:          1920,
	}
	if got := DefaultLimits(); got != want {
		t.Fatalf("DefaultLimits() = %+v, want %+v", got, want)
	}
}

func TestCustomPhotoSideRefused(t *testing.T) {
	p := processorWith(t, func(l *Limits) { l.PhotoSide = 100 })
	wantRefusedBy(t, p, KindPhoto, encodeJPEG(t, newPattern(101, 10)), ReasonTooManyPixels)
	wantAcceptedBy(t, p, KindPhoto, encodeJPEG(t, newPattern(100, 10)))
}

func TestCustomPhotoStoredSideShrinksTo(t *testing.T) {
	p := processorWith(t, func(l *Limits) { l.PhotoStoredSide = 64 })
	res := wantAcceptedBy(t, p, KindPhoto, encodeJPEG(t, newPattern(200, 100)))
	if res.Width != 64 || res.Height != 32 {
		t.Fatalf("size %dx%d, want 64x32", res.Width, res.Height)
	}
}

func TestCustomJPEGQualityChangesSize(t *testing.T) {
	src := encodeJPEG(t, newPattern(256, 256))
	low := processorWith(t, func(l *Limits) { l.PhotoJPEGQuality = 10 })
	high := processorWith(t, func(l *Limits) { l.PhotoJPEGQuality = 95 })
	small := wantAcceptedBy(t, low, KindPhoto, src)
	big := wantAcceptedBy(t, high, KindPhoto, src)
	if len(small.Data) >= len(big.Data) {
		t.Fatalf("quality 10 gave %d bytes, quality 95 gave %d", len(small.Data), len(big.Data))
	}
}

func TestCustomGIFFramesRefused(t *testing.T) {
	p := processorWith(t, func(l *Limits) { l.GIFFrames = 2 })
	wantRefusedBy(t, p, KindGIF, gifFrames(t, 3, 6, 6, 4), ReasonTooManyFrames)
	wantAcceptedBy(t, p, KindGIF, gifFrames(t, 2, 6, 6, 4))
}

func TestCustomGIFDelayRefused(t *testing.T) {
	p := processorWith(t, func(l *Limits) { l.GIFDelay = time.Second })
	wantRefusedBy(t, p, KindGIF, gifFrames(t, 1, 6, 6, 150), ReasonTooLong)
	wantAcceptedBy(t, p, KindGIF, gifFrames(t, 1, 6, 6, 100))
}

func TestCustomClipDurationRefused(t *testing.T) {
	p := processorWith(t, func(l *Limits) { l.ClipDuration = time.Second })
	wantRefusedBy(t, p, KindClip, buildMP4(mp4Opts{durationMs: 2000}), ReasonTooLong)
	wantAcceptedBy(t, p, KindClip, buildMP4(mp4Opts{durationMs: 1000}))
}

func TestCustomClipDimRefused(t *testing.T) {
	p := processorWith(t, func(l *Limits) { l.ClipDim = 640 })
	wantRefusedBy(t, p, KindClip, buildMP4(mp4Opts{width: 1280, height: 720}), ReasonTooManyPixels)
	wantAcceptedBy(t, p, KindClip, buildMP4(mp4Opts{width: 640, height: 360}))
}

func TestCustomByteCapRefused(t *testing.T) {
	data := buildMP4(mp4Opts{})
	p := processorWith(t, func(l *Limits) { l.ClipBytes = int64(len(data)) - 1 })
	wantRefusedBy(t, p, KindClip, data, ReasonTooLarge)
}

// TestInvalidLimitsRefused: each field out of range is refused by New, and the
// error wraps ErrInvalidLimits so callers can tell it apart from other errors.
func TestInvalidLimitsRefused(t *testing.T) {
	cases := map[string]func(*Limits){
		"MaxConcurrent zero":        func(l *Limits) { l.MaxConcurrent = 0 },
		"MaxConcurrent huge":        func(l *Limits) { l.MaxConcurrent = 1025 },
		"TimeBudget zero":           func(l *Limits) { l.TimeBudget = 0 },
		"TimeBudget over an hour":   func(l *Limits) { l.TimeBudget = 2 * time.Hour },
		"PhotoBytes zero":           func(l *Limits) { l.PhotoBytes = 0 },
		"PhotoBytes past int32":     func(l *Limits) { l.PhotoBytes = 1 << 31 },
		"PhotoSide zero":            func(l *Limits) { l.PhotoSide = 0 },
		"PhotoSide past 16 bits":    func(l *Limits) { l.PhotoSide = 65536 },
		"PhotoPixels zero":          func(l *Limits) { l.PhotoPixels = 0 },
		"PhotoPixels past 2^32":     func(l *Limits) { l.PhotoPixels = 1 << 33 },
		"PhotoDecodeBytes zero":     func(l *Limits) { l.PhotoDecodeBytes = 0 },
		"PhotoDecodeBytes huge":     func(l *Limits) { l.PhotoDecodeBytes = 1 << 40 },
		"PhotoStoredSide zero":      func(l *Limits) { l.PhotoStoredSide = 0 },
		"PhotoJPEGQuality zero":     func(l *Limits) { l.PhotoJPEGQuality = 0 },
		"PhotoJPEGQuality over 100": func(l *Limits) { l.PhotoJPEGQuality = 101 },
		"GIFBytes zero":             func(l *Limits) { l.GIFBytes = 0 },
		"GIFFrames zero":            func(l *Limits) { l.GIFFrames = 0 },
		"GIFFrames past 16 bits":    func(l *Limits) { l.GIFFrames = 65536 },
		"GIFScreen zero":            func(l *Limits) { l.GIFScreen = 0 },
		"GIFScreen past 16 bits":    func(l *Limits) { l.GIFScreen = 65536 },
		"GIFArea zero":              func(l *Limits) { l.GIFArea = 0 },
		"GIFArea huge":              func(l *Limits) { l.GIFArea = 1 << 41 },
		"GIFDelay zero":             func(l *Limits) { l.GIFDelay = 0 },
		"GIFDelay below 10ms":       func(l *Limits) { l.GIFDelay = 5 * time.Millisecond },
		"GIFDelay over an hour":     func(l *Limits) { l.GIFDelay = 2 * time.Hour },
		"GIFStoredBytes zero":       func(l *Limits) { l.GIFStoredBytes = 0 },
		"ClipBytes zero":            func(l *Limits) { l.ClipBytes = 0 },
		"ClipBytes past int32":      func(l *Limits) { l.ClipBytes = 1 << 31 },
		"ClipDuration zero":         func(l *Limits) { l.ClipDuration = 0 },
		"ClipDuration over an hour": func(l *Limits) { l.ClipDuration = 2 * time.Hour },
		"ClipDim zero":              func(l *Limits) { l.ClipDim = 0 },
		"ClipDim past 16 bits":      func(l *Limits) { l.ClipDim = 65536 },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			l := DefaultLimits()
			edit(&l)
			p, err := New(l)
			if p != nil || !errors.Is(err, ErrInvalidLimits) {
				t.Fatalf("New = (%v, %v), want ErrInvalidLimits", p, err)
			}
		})
	}
}

func BenchmarkProcessPhoto(b *testing.B) {
	p, err := New(DefaultLimits())
	if err != nil {
		b.Fatal(err)
	}
	src := encodeJPEG(b, newPattern(1024, 768))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := p.Process(context.Background(), KindPhoto, src); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkProcessClip(b *testing.B) {
	p, err := New(DefaultLimits())
	if err != nil {
		b.Fatal(err)
	}
	src := buildMP4(mp4Opts{audio: true, metadata: true})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := p.Process(context.Background(), KindClip, src); err != nil {
			b.Fatal(err)
		}
	}
}
