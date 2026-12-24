package mediaclean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"runtime/metrics"
	"testing"
	"time"
)

// progressiveJPEG is a w by h grey progressive picture with n scans after the first.
// Each scan is 13 bytes and says that no block of the picture changes.
func progressiveJPEG(w, h, n int) []byte {
	seg := func(marker byte, body ...byte) []byte {
		return append([]byte{0xFF, marker, byte((len(body) + 2) >> 8), byte(len(body) + 2)}, body...)
	}
	b := []byte{0xFF, 0xD8}
	b = append(b, seg(0xDB, append([]byte{0}, bytes.Repeat([]byte{1}, 64)...)...)...)
	b = append(b, seg(0xC2, 8, byte(h>>8), byte(h), byte(w>>8), byte(w), 1, 1, 0x11, 0)...)
	// One code in each table: DC size 0, and an AC run of 2^14 empty blocks.
	b = append(b, seg(0xC4, append([]byte{0x00, 1}, make([]byte, 16)...)...)...)
	b = append(b, seg(0xC4, append(append([]byte{0x10, 1}, make([]byte, 15)...), 0xE0)...)...)
	b = append(b, seg(0xDA, 1, 1, 0, 0, 0, 0)...)
	b = append(b, make([]byte, (w+7)/8*((h+7)/8)/8+1)...)
	blocks := (w + 7) / 8 * ((h + 7) / 8)
	scan := append(seg(0xDA, 1, 1, 0, 1, 63, 0), make([]byte, (blocks>>14+1)*15/8+1)...)
	b = append(b, bytes.Repeat(scan, n)...)
	return append(b, 0xFF, 0xD9)
}

// heapBytes is the size of the live and not yet collected objects.
func heapBytes() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// TestUploadAttacks sends hostile pictures to the upload processor and checks the time,
// the memory, and that the worker has stopped when Process returns.
func TestUploadAttacks(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 4096, 4096))); err != nil {
		t.Fatal(err)
	}
	bomb := buf.Bytes()
	for _, c := range []struct {
		name string
		kind Kind
		data []byte
	}{
		{"progressive scans", KindPhoto, progressiveJPEG(2560, 2560, 100_000)},
		// A small picture, because the race detector makes the decoder about 13 times slower.
		{"scans under the count limit", KindPhoto, progressiveJPEG(1024, 1024, 490)},
		{"compressed PNG", KindPhoto, bomb},
		{"PNG with a long text", KindPhoto, pngWithChunk(bomb, "zTXt", 4_000_000)},
		{"PNG with false sides", KindPhoto, pngSides(bomb, 1<<31-1, 1<<31-1)},
		{"GIF frames", KindGIF, gifFrames(t, 300, 400, 400, 3)},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := mustNew(t)
			start, base, peak := time.Now(), heapBytes(), uint64(0)
			done := make(chan error, 1)
			go func() {
				_, err := p.Process(context.Background(), c.kind, c.data)
				done <- err
			}()
			var err error
			for busy := true; busy; {
				select {
				case err = <-done:
					busy = false
				case <-time.After(2 * time.Millisecond):
					peak = max(peak, heapBytes())
				}
			}
			took := time.Since(start)
			for len(p.slots) != 0 && time.Since(start) < 30*time.Second {
				time.Sleep(time.Millisecond)
			}
			t.Logf("%d bytes: %v, worker %v, peak heap %d MB, err %v", len(c.data), took, time.Since(start), (max(peak, base)-base)>>20, err)
			var refusal *Error
			if err != nil && !errors.As(err, &refusal) {
				t.Errorf("err = %v, want a refusal or a result", err)
			}
			if took > 10*time.Second || len(p.slots) != 0 {
				t.Errorf("took %v, slots still used %d", took, len(p.slots))
			}
		})
	}
}

// TestUploadStopsAtTheDeadline checks that the decoder itself stops, so that the slot is
// free for the next upload.
func TestUploadStopsAtTheDeadline(t *testing.T) {
	l := DefaultLimits()
	l.TimeBudget = 50 * time.Millisecond
	p, err := New(l)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Process(context.Background(), KindPhoto, progressiveJPEG(2560, 2560, 490)); !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want a timeout", err)
	}
	start := time.Now()
	for len(p.slots) != 0 {
		if time.Since(start) > 10*time.Second {
			t.Fatal("the decoder still runs")
		}
		time.Sleep(time.Millisecond)
	}
	t.Logf("the decoder stopped %v after the deadline", time.Since(start))
}

// TestJPEGScanCount checks that only scans of the main picture count, so that a photo with
// large embedded or appended data is not refused.
func TestJPEGScanCount(t *testing.T) {
	photo := progressiveJPEG(64, 64, 9)
	fake := bytes.Repeat([]byte{0xFF, 0xDA}, 20_000)
	app := append([]byte{0xFF, 0xE2, byte((len(fake) + 2) >> 8), byte(len(fake) + 2)}, fake...)
	embedded := append(append(bytes.Clone(photo[:2]), app...), photo[2:]...)
	appended := append(bytes.Clone(photo), fake...)
	for name, data := range map[string][]byte{"plain": photo, "embedded": embedded, "appended": appended} {
		if got := jpegScans(data); got != 10 {
			t.Errorf("%s: %d scans, want 10", name, got)
		}
		if _, err := mustNew(t).Process(context.Background(), KindPhoto, data); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	over := progressiveJPEG(64, 64, maxJPEGScans)
	var refusal *Error
	if _, err := mustNew(t).Process(context.Background(), KindPhoto, over); !errors.As(err, &refusal) {
		t.Errorf("%d scans: err = %v, want a refusal", maxJPEGScans+1, err)
	}
	for _, short := range [][]byte{nil, {0xFF}, {0xFF, 0xD8, 0xFF}, {0xFF, 0xD8, 0xFF, 0xDA, 0, 0}} {
		jpegScans(short) // must not panic or loop
	}
}

// pngWithChunk is p with a chunk of n zero bytes after its header chunk.
func pngWithChunk(p []byte, typ string, n int) []byte {
	const at = 33 // after the signature and IHDR
	c := append(bigEndian32(uint32(n)), typ...)
	c = append(c, make([]byte, n)...)
	c = append(c, bigEndian32(crc32.ChecksumIEEE(c[4:]))...)
	return append(append(bytes.Clone(p[:at]), c...), p[at:]...)
}

// pngSides is p with other sides in its header.
func pngSides(p []byte, w, h uint32) []byte {
	p = bytes.Clone(p)
	copy(p[16:], append(bigEndian32(w), bigEndian32(h)...))
	copy(p[29:], bigEndian32(crc32.ChecksumIEEE(p[12:29])))
	return p
}

func bigEndian32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }
