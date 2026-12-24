package clean

import (
	"bytes"
	"image"
	"image/color/palette"
	"image/gif"
	"math/rand"
	"testing"
)

// lzwGIF encodes a noisy picture, whose codes reach the largest width and fill the table.
func lzwGIF(t *testing.T, side int) []byte {
	t.Helper()
	img := image.NewPaletted(image.Rect(0, 0, side, side), palette.Plan9)
	rng := rand.New(rand.NewSource(1))
	for i := range img.Pix {
		img.Pix[i] = byte(rng.Intn(1 + i%256))
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{img}, Delay: []int{0}}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestGIFBytesAfterThePictureRemoved(t *testing.T) {
	for _, side := range []int{1, 7, 40, 200} {
		in := lzwGIF(t, side)
		res := mustClean(t, in, Options{})
		if !bytes.Equal(res.Data, in) || countKind(res.Report.Removed, KindTrailing) != 0 {
			t.Fatalf("side %d: a plain GIF changed: %+v", side, res.Report)
		}
		// The file ends with the zero-length sub-block and the trailer.
		cut := len(in) - 2
		planted := append(append(append([]byte{}, in[:cut]...), "\x0ACANARY7731"...), 0, 0x3B)
		res = mustClean(t, planted, Options{})
		if bytes.Contains(res.Data, []byte("CANARY7731")) || countKind(res.Report.Removed, KindTrailing) != 10 {
			t.Errorf("side %d: bytes after the end code kept: %+v", side, res.Report)
		}
		want, _ := gif.Decode(bytes.NewReader(in))
		got, err := gif.Decode(bytes.NewReader(res.Data))
		if err != nil || !bytes.Equal(got.(*image.Paletted).Pix, want.(*image.Paletted).Pix) {
			t.Errorf("side %d: picture changed (%v)", side, err)
		}
	}
}

func TestGIFLZWEnd(t *testing.T) {
	// 2-bit codes: clear, 0, end in 3 bits each; then a file without an end code.
	for _, c := range []struct {
		data   string
		pixels int
		used   int
		ok     bool
	}{
		{"\x44\x01", 1, 2, true},
		{"\x44\x01CANARY", 1, 2, true},
		{"\x04\x00CANARY", 1, 1, true}, // the pixel is complete in the first byte
		{"\x04", 1, 1, true},           // no end code
		{"\x04", 9, 0, false},          // too few pixels
		{"\x3C", 1, 0, false},          // a code that does not exist yet
	} {
		used, ok := gifLZWEnd([]byte(c.data), 2, c.pixels)
		if ok != c.ok || ok && used != c.used {
			t.Errorf("%q: %d %v, want %d %v", c.data, used, ok, c.used, c.ok)
		}
	}
}
