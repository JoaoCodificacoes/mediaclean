package mediaclean

import (
	"context"
	"testing"
)

// checkFuzzed is the property every fuzz target checks. Hostile input may be
// refused, but only as a *Error (never another error, never a panic: a panic
// fails the fuzz run by itself). Output that is accepted must be accepted
// again when processed a second time, so a saved file never becomes unusable.
func checkFuzzed(t *testing.T, kind Kind, data []byte) {
	t.Helper()
	res, err := run(context.Background(), DefaultLimits(), kind, data)
	if err != nil {
		if _, ok := err.(*Error); !ok {
			t.Fatalf("non-refusal error for input: %v", err)
		}
		return
	}
	if _, err := run(context.Background(), DefaultLimits(), kind, res.Data); err != nil {
		t.Fatalf("accepted output refused on reprocess: %v", err)
	}
}

func FuzzPhoto(f *testing.F) {
	f.Add(encodeFuzzJPEG(f))
	f.Add(jpegWithExifSeed(f))
	f.Add(pngWithDimsSeed(f))
	f.Add([]byte("RIFF\x00\x00\x00\x00WEBPVP8L"))
	f.Add([]byte("\x89PNG\r\n\x1a\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		checkFuzzed(t, KindPhoto, data)
	})
}

func FuzzGIF(f *testing.F) {
	f.Add(gifFrames(f, 3, 6, 6, 4))
	f.Add(gifFrames(f, 1, 1, 1, 0))
	f.Add([]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"))
	f.Fuzz(func(t *testing.T, data []byte) {
		checkFuzzed(t, KindGIF, data)
	})
}

func FuzzClip(f *testing.F) {
	f.Add(buildMP4(mp4Opts{}))
	f.Add(buildMP4(mp4Opts{audio: true, metadata: true}))
	f.Add(buildMP4(mp4Opts{audio: true, mdatFirst: true, co64: true}))
	f.Add(buildMP4(mp4Opts{audio: true, splitMdat: true, junkInMdat: []byte("junk")}))
	f.Fuzz(func(t *testing.T, data []byte) {
		checkFuzzed(t, KindClip, data)
	})
}

// The fuzz seeds need testing.TB, so these helpers accept it.
func encodeFuzzJPEG(f *testing.F) []byte {
	f.Helper()
	return encodeJPEG(f, newPattern(8, 8))
}

func jpegWithExifSeed(f *testing.F) []byte {
	f.Helper()
	return jpegWithExif(f, encodeJPEG(f, newPattern(8, 8)), exifSegment(6))
}

func pngWithDimsSeed(f *testing.F) []byte {
	f.Helper()
	return pngWithDims(f, 16, 16)
}
