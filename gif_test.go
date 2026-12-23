package mediaclean

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"testing"
	"time"
)

func TestGIFTenThousandFramesRefusedBeforeDecode(t *testing.T) {
	wantRefused(t, KindGIF, gifFrames(t, 10000, 1, 1, 1), ReasonTooManyFrames)
}

func TestGIFFrameCountLimit(t *testing.T) {
	mustProcess(t, KindGIF, gifFrames(t, 300, 1, 1, 1))
	wantRefused(t, KindGIF, gifFrames(t, 301, 1, 1, 1), ReasonTooManyFrames)
}

// TestGIFJustOverTenSecondsRefused: 101 frames of 0.1 s is 10.1 s. Exactly 10 s
// is accepted.
func TestGIFJustOverTenSecondsRefused(t *testing.T) {
	wantRefused(t, KindGIF, gifFrames(t, 101, 4, 4, 10), ReasonTooLong)
	res := mustProcess(t, KindGIF, gifFrames(t, 100, 4, 4, 10))
	if res.DurationMs != 10000 {
		t.Fatalf("duration %d ms, want 10000", res.DurationMs)
	}
}

func TestGIFScreenSizeLimit(t *testing.T) {
	wantRefused(t, KindGIF, gifFrames(t, 1, 1025, 1, 1), ReasonTooManyPixels)
}

// TestGIFAreaLimit: each frame counts the whole screen, so 50 frames of
// 1024 x 1024 is 52 M pixels (refused) and 47 is 49.3 M (accepted). The accepted
// case gets a long time budget: it checks the area limit, and the race detector
// on a busy machine needs more than the default 20 s to decode it.
func TestGIFAreaLimit(t *testing.T) {
	wantRefused(t, KindGIF, gifFrames(t, 50, 1024, 1024, 1), ReasonTooManyPixels)
	l := DefaultLimits()
	l.TimeBudget = 10 * time.Minute
	p, err := New(l)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Process(context.Background(), KindGIF, gifFrames(t, 47, 1024, 1024, 1)); err != nil {
		t.Fatalf("GIF inside the area limit refused: %v", err)
	}
}

func TestGIFZeroScreenRefused(t *testing.T) {
	data := gifFrames(t, 1, 4, 4, 1)
	data[6], data[7] = 0, 0
	wantRefused(t, KindGIF, data, ReasonBadType)
}

func TestGIFFrameOutsideScreenRefused(t *testing.T) {
	data := gifFrames(t, 1, 4, 4, 1)
	// Move the single frame's left edge past the screen: image descriptor at
	// the byte after the header, colour table and extension-free stream.
	pos := frameIntroPos(t, data)
	data[pos+1] = 3 // left = 3, width 4: 7 > 4
	wantRefused(t, KindGIF, data, ReasonBadType)
}

// frameIntroPos finds the image descriptor of a GIF written by gifFrames.
func frameIntroPos(t *testing.T, data []byte) int {
	t.Helper()
	pos, err := skipColorTable(data, 13, data[10])
	if err != nil {
		t.Fatal(err)
	}
	if data[pos] == gifExtIntro { // graphic control extension
		pos += 8
	}
	if data[pos] != gifImageIntro {
		t.Fatalf("no image descriptor at %d", pos)
	}
	return pos
}

func TestGIFMissingTrailerRefused(t *testing.T) {
	data := gifFrames(t, 2, 4, 4, 1)
	wantRefused(t, KindGIF, data[:len(data)-1], ReasonBadType)
}

func TestGIFTrailingDataIgnoredAndDropped(t *testing.T) {
	data := append(gifFrames(t, 2, 4, 4, 1), []byte("<script>secret</script>")...)
	res := mustProcess(t, KindGIF, data)
	if bytes.Contains(res.Data, []byte("secret")) {
		t.Fatal("trailing data survived")
	}
}

func TestGIFLoopDelayDisposalPreserved(t *testing.T) {
	g := &gif.GIF{
		Config:    image.Config{ColorModel: color.Palette(palette.Plan9), Width: 4, Height: 4},
		LoopCount: 3,
	}
	for _, d := range []int{5, 10, 20} {
		g.Image = append(g.Image, image.NewPaletted(image.Rect(0, 0, 4, 4), palette.Plan9))
		g.Delay = append(g.Delay, d)
		g.Disposal = append(g.Disposal, gif.DisposalBackground)
	}
	res := mustProcess(t, KindGIF, encodeGIFOrFail(t, g))
	out, err := gif.DecodeAll(bytes.NewReader(res.Data))
	if err != nil {
		t.Fatal(err)
	}
	if out.LoopCount != 3 || len(out.Delay) != 3 || out.Delay[0] != 5 || out.Delay[2] != 20 {
		t.Fatalf("loop %d delays %v", out.LoopCount, out.Delay)
	}
	if out.Disposal[0] != gif.DisposalBackground {
		t.Fatalf("disposal %v", out.Disposal)
	}
}

func TestGIFCommentExtensionDropped(t *testing.T) {
	data := gifFrames(t, 1, 4, 4, 1)
	pos, err := skipColorTable(data, 13, data[10])
	if err != nil {
		t.Fatal(err)
	}
	comment := []byte{gifExtIntro, 0xFE, 6, 'S', 'E', 'C', 'R', 'E', 'T', 0}
	in := append(append(append([]byte(nil), data[:pos]...), comment...), data[pos:]...)
	res := mustProcess(t, KindGIF, in)
	if bytes.Contains(res.Data, []byte("SECRET")) {
		t.Fatal("comment extension survived")
	}
}

func TestGIFEncodeOutputCap(t *testing.T) {
	g, err := gif.DecodeAll(bytes.NewReader(gifFrames(t, 2, 4, 4, 1)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = encodeGIF(g, 10)
	wantErrReason(t, err, ReasonTooLarge)
}

// TestGIFTruncatedNeverAccepted cuts a valid GIF at every length.
func TestGIFTruncatedNeverAccepted(t *testing.T) {
	full := gifFrames(t, 3, 6, 6, 2)
	for n := 0; n < len(full); n++ {
		_, err := run(context.Background(), DefaultLimits(), KindGIF, full[:n])
		wantErrReason(t, err, ReasonBadType)
	}
}

func wantErrReason(t *testing.T, err error, reason string) {
	t.Helper()
	e, ok := err.(*Error)
	if !ok || e.Reason != reason {
		t.Fatalf("err %v, want reason %s", err, reason)
	}
}
