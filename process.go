// Package mediaclean turns the raw bytes of an upload into a safe file or a
// typed refusal. It is pure: no HTTP, no database, no object storage. Every
// byte it reads is hostile, so each step checks its limits before it
// allocates or decodes.
//
// Accepted photos are re-encoded as JPEG, GIFs are re-encoded, and MP4 clips
// are rewritten with only the boxes a player needs. Nothing is transcoded, so
// the clip's video and audio bytes are copied as they are.
package mediaclean

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"time"
)

// Kind is the kind of upload the caller declares.
type Kind string

// The upload kinds.
const (
	KindPhoto Kind = "photo"
	KindGIF   Kind = "gif"
	KindClip  Kind = "clip"
)

// Reasons a file is refused. They are stable values a caller can show.
const (
	ReasonTooLarge      = "too_large"
	ReasonBadType       = "bad_type"
	ReasonTooLong       = "too_long"
	ReasonTooManyPixels = "too_many_pixels"
	ReasonTooManyFrames = "too_many_frames"
)

// Error is a refusal of the input. It never contains file contents.
type Error struct {
	Reason string
}

func (e *Error) Error() string { return "mediaclean: refused: " + e.Reason }

// Result is a processed file, ready to store.
type Result struct {
	Data        []byte
	ContentType string
	Width       int32
	Height      int32
	DurationMs  int32 // 0 for photos
}

// ErrTimeout is returned when a file takes longer than the time budget. It is
// not a refusal of the file's content, so a caller can map it separately.
var ErrTimeout = errors.New("mediaclean: time budget exceeded")

// ErrInvalidLimits is wrapped by the error New returns for a Limits value it
// refuses. The message says which field is out of range.
var ErrInvalidLimits = errors.New("mediaclean: invalid limits")

// errKind is returned for a Kind this package does not know. Callers pass the
// Kind constants, so this is a programming error, not user input.
var errKind = errors.New("mediaclean: unknown kind")

// errInternal is returned when a processing step panicked. A panic is a bug
// in this package; the caller gets a plain error and the program keeps running.
var errInternal = errors.New("mediaclean: internal error")

// Limits are the caps a Processor enforces. Start from DefaultLimits and change
// only the fields you need; New refuses any value outside the ranges below.
type Limits struct {
	// MaxConcurrent is how many files one Processor works on at once. Each
	// decoded photo can hold tens of MB of pixels, so keep it small.
	MaxConcurrent int
	// TimeBudget bounds the processing time of one file.
	TimeBudget time.Duration

	// PhotoBytes is the size cap of a photo, checked before parsing.
	PhotoBytes int64
	// PhotoSide is the cap on each side of a photo as stored in its header.
	PhotoSide int
	// PhotoPixels is the cap on width times height of a photo.
	PhotoPixels int64
	// PhotoDecodeBytes bounds the memory one photo decoder may take. It is
	// estimated from the header, so a photo that needs more is refused before
	// it is decoded.
	PhotoDecodeBytes int64
	// PhotoStoredSide is the longer side of the stored JPEG. Larger photos are
	// shrunk to it. The shrink uses a bilinear scaler that samples two source
	// pixels per output pixel per axis, so it reads every source pixel only
	// while PhotoSide is at most twice PhotoStoredSide. Above that ratio the
	// output is still valid but skips source pixels, so it can alias. This is
	// documented, not refused, because the code still produces a valid JPEG.
	PhotoStoredSide int
	// PhotoJPEGQuality is the JPEG quality of the stored photo, 1 to 100.
	PhotoJPEGQuality int

	// GIFBytes is the size cap of a GIF, checked before parsing.
	GIFBytes int64
	// GIFFrames caps the number of frames.
	GIFFrames int
	// GIFScreen caps the width and height of the logical screen.
	GIFScreen int
	// GIFArea caps the screen pixels summed over all frames.
	GIFArea int64
	// GIFDelay caps the total delay of all frames. Delays are stored in
	// centiseconds, so the effective precision is 10 ms.
	GIFDelay time.Duration
	// GIFStoredBytes caps the size of the re-encoded GIF.
	GIFStoredBytes int64

	// ClipBytes is the size cap of an MP4 clip, checked before parsing.
	ClipBytes int64
	// ClipDuration caps the length of a clip, measured from its sample tables.
	ClipDuration time.Duration
	// ClipDim caps the width and height a clip's video track is shown at.
	ClipDim int
}

// DefaultLimits returns the limits this package was first released with.
func DefaultLimits() Limits {
	return Limits{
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
}

// Validate reports whether every field is in its range. New calls it.
func (l Limits) Validate() error {
	checks := []struct {
		ok   bool
		what string
	}{
		{l.MaxConcurrent >= 1 && l.MaxConcurrent <= 1024, "MaxConcurrent must be 1 to 1024"},
		{l.TimeBudget > 0 && l.TimeBudget <= time.Hour, "TimeBudget must be above 0 and at most 1h"},
		{inBytes(l.PhotoBytes), "PhotoBytes must be 1 to MaxInt32"},
		{inSide(l.PhotoSide), "PhotoSide must be 1 to 65535"},
		{l.PhotoPixels >= 1 && l.PhotoPixels <= 1<<32, "PhotoPixels must be 1 to 2^32"},
		{l.PhotoDecodeBytes >= 1 && l.PhotoDecodeBytes <= 1<<32, "PhotoDecodeBytes must be 1 to 2^32"},
		{inSide(l.PhotoStoredSide), "PhotoStoredSide must be 1 to 65535"},
		{l.PhotoJPEGQuality >= 1 && l.PhotoJPEGQuality <= 100, "PhotoJPEGQuality must be 1 to 100"},
		{inBytes(l.GIFBytes), "GIFBytes must be 1 to MaxInt32"},
		{l.GIFFrames >= 1 && l.GIFFrames <= 65535, "GIFFrames must be 1 to 65535"},
		{inSide(l.GIFScreen), "GIFScreen must be 1 to 65535"},
		{l.GIFArea >= 1 && l.GIFArea <= 1<<40, "GIFArea must be 1 to 2^40"},
		{l.GIFDelay >= 10*time.Millisecond && l.GIFDelay <= time.Hour, "GIFDelay must be 10ms to 1h"},
		{inBytes(l.GIFStoredBytes), "GIFStoredBytes must be 1 to MaxInt32"},
		{inBytes(l.ClipBytes), "ClipBytes must be 1 to MaxInt32"},
		{l.ClipDuration >= time.Millisecond && l.ClipDuration <= time.Hour, "ClipDuration must be 1ms to 1h"},
		{inSide(l.ClipDim), "ClipDim must be 1 to 65535"},
	}
	for _, c := range checks {
		if !c.ok {
			return fmt.Errorf("%w: %s", ErrInvalidLimits, c.what)
		}
	}
	return nil
}

// inBytes reports whether n is a byte cap that fits an int on every platform.
func inBytes(n int64) bool { return n >= 1 && n <= math.MaxInt32 }

// inSide reports whether n is a pixel side that fits the 16-bit fields of the
// formats read here (GIF screen, WebP, JPEG and MP4 track sizes).
func inSide(n int) bool { return n >= 1 && n <= 65535 }

// Processor checks and rewrites uploads. It runs at most Limits.MaxConcurrent
// files at once and bounds each one by Limits.TimeBudget.
type Processor struct {
	limits Limits
	slots  chan struct{}
}

// New returns a Processor that enforces l. It refuses l when a field is out of
// range, and the error wraps ErrInvalidLimits.
func New(l Limits) (*Processor, error) {
	if err := l.Validate(); err != nil {
		return nil, err
	}
	return &Processor{limits: l, slots: make(chan struct{}, l.MaxConcurrent)}, nil
}

// Process checks and rewrites data as a file of kind. It waits for a free
// slot (giving up when ctx ends), then works under the time budget.
//
// A slot is released only when the worker goroutine has actually returned,
// not when Process returns. Go decoders cannot be interrupted, so after a
// timeout the worker may keep running until its next ctx check; holding the
// slot until then keeps the number of running decoders at MaxConcurrent.
func (p *Processor) Process(ctx context.Context, kind Kind, data []byte) (Result, error) {
	select {
	case p.slots <- struct{}{}:
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	wctx, cancel := context.WithTimeout(ctx, p.limits.TimeBudget)
	done := make(chan outcome, 1)
	go func() {
		defer func() {
			cancel()
			<-p.slots
		}()
		res, err := safeRun(wctx, p.limits, kind, data)
		done <- outcome{res, err}
	}()
	select {
	case o := <-done:
		return o.res, timeoutErr(ctx, o.err)
	case <-wctx.Done():
		// The worker sends its result before it cancels wctx, so a result that
		// arrived in time is always here to take. Without this, a finished
		// file could be reported as a timeout.
		select {
		case o := <-done:
			return o.res, timeoutErr(ctx, o.err)
		default:
		}
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		return Result{}, ErrTimeout
	}
}

// timeoutErr turns the worker's own "deadline exceeded" into ErrTimeout when
// the budget ran out rather than the caller's context.
func timeoutErr(ctx context.Context, err error) error {
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return ErrTimeout
	}
	return err
}

type outcome struct {
	res Result
	err error
}

// safeRun is run with a recover, so a bug in one decoder becomes an error
// instead of killing the program. A library must not be less careful than the
// program that imports it.
func safeRun(ctx context.Context, l Limits, kind Kind, data []byte) (res Result, err error) {
	defer func() {
		if recover() != nil {
			res, err = Result{}, errInternal
		}
	}()
	return run(ctx, l, kind, data)
}

// run applies the size cap, detects the type from magic bytes and dispatches.
// It does not apply the time budget; Process does.
func run(ctx context.Context, l Limits, kind Kind, data []byte) (Result, error) {
	max, ok := maxBytes(l, kind)
	if !ok {
		return Result{}, errKind
	}
	if int64(len(data)) > max {
		return Result{}, refuse(ReasonTooLarge)
	}
	format := sniff(data)
	if !formatMatches(kind, format) {
		return Result{}, refuse(ReasonBadType)
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	switch kind {
	case KindPhoto:
		return processPhoto(ctx, l, format, data)
	case KindGIF:
		return processGIF(ctx, l, data)
	case KindClip:
		return processClip(ctx, l, data)
	}
	return Result{}, errKind
}

func refuse(reason string) error { return &Error{Reason: reason} }

// maxBytes is the size cap for kind.
func maxBytes(l Limits, kind Kind) (int64, bool) {
	switch kind {
	case KindPhoto:
		return l.PhotoBytes, true
	case KindGIF:
		return l.GIFBytes, true
	case KindClip:
		return l.ClipBytes, true
	}
	return 0, false
}

// Format names returned by sniff.
const (
	formatUnknown = ""
	formatJPEG    = "jpeg"
	formatPNG     = "png"
	formatWebP    = "webp"
	formatGIF     = "gif"
	formatMP4     = "mp4"
)

// sniff returns the format named by the file's leading bytes. The file name
// and any declared content type are never consulted: SVG, HTML and polyglots
// fail here because their first bytes are not a known signature.
func sniff(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return formatJPEG
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return formatPNG
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return formatWebP
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return formatGIF
	case len(data) >= 8 && bytes.Equal(data[4:8], []byte("ftyp")):
		return formatMP4
	}
	return formatUnknown
}

// formatMatches reports whether a detected format is one kind accepts. WebM
// and HEVC are not accepted: WebM has no signature here (it is refused as
// unknown) and HEVC is refused by the MP4 codec check.
func formatMatches(kind Kind, format string) bool {
	switch kind {
	case KindPhoto:
		return format == formatJPEG || format == formatPNG || format == formatWebP
	case KindGIF:
		return format == formatGIF
	case KindClip:
		return format == formatMP4
	}
	return false
}

// checkCtx returns ctx's error, if any. Steps call it between work units.
func checkCtx(ctx context.Context) error {
	return ctx.Err()
}
