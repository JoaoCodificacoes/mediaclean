package clean

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

// The frames below are built by hand from the FLAC format specification. The
// CRCs are computed bit by bit here, not with the table the cleaner uses, so a
// bug in the cleaner's CRC cannot make its own test pass.

// bitWriter writes big-endian bit fields.
type bitWriter struct {
	out  []byte
	bits int
}

func (w *bitWriter) put(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		if w.bits%8 == 0 {
			w.out = append(w.out, 0)
		}
		if (v>>uint(i))&1 == 1 {
			w.out[len(w.out)-1] |= 0x80 >> uint(w.bits%8)
		}
		w.bits++
	}
}

// alignZero pads with zero bits to a byte boundary.
func (w *bitWriter) alignZero() {
	for w.bits%8 != 0 {
		w.put(0, 1)
	}
}

// crc8Bitwise is CRC-8 with polynomial 0x07, computed one bit at a time.
func crc8Bitwise(b []byte) byte {
	var c byte
	for _, x := range b {
		c ^= x
		for k := 0; k < 8; k++ {
			if c&0x80 != 0 {
				c = c<<1 ^ 0x07
			} else {
				c <<= 1
			}
		}
	}
	return c
}

// crc16Bitwise is CRC-16 with polynomial 0x8005 (init 0, no reflection), one bit
// at a time.
func crc16Bitwise(b []byte) uint16 {
	var c uint16
	for _, x := range b {
		c ^= uint16(x) << 8
		for k := 0; k < 8; k++ {
			if c&0x8000 != 0 {
				c = c<<1 ^ 0x8005
			} else {
				c <<= 1
			}
		}
	}
	return c
}

// flacTestStreamInfo returns a 34-byte STREAMINFO body with the given sample
// rate, channel count and bits per sample. Totals and MD5 are zero.
func flacTestStreamInfo(rate, channels, bps int) []byte {
	b := make([]byte, 34)
	b[10] = byte(rate >> 12)
	b[11] = byte(rate >> 4)
	b[12] = byte(rate&0xF)<<4 | byte(channels-1)<<1 | byte(bps-1)>>4
	b[13] = byte(bps-1) << 4
	return b
}

// flacTestFrame builds one frame of blockSize samples (at most 256) with
// channels subframes of bps bits. Each subframe is CONSTANT when constant is
// true (sample value value), otherwise FIXED order 1 with a Rice residual of
// zeros, so the residual path is exercised too.
func flacTestFrame(frameNumber byte, blockSize, channels, bps int, value uint32, constant bool) []byte {
	return flacTestFrameSS(frameNumber, blockSize, channels, bps, value, constant, 0)
}

// flacTestFrameSS is flacTestFrame with the frame header's sample size code set
// by the caller (0 means "from STREAMINFO").
func flacTestFrameSS(frameNumber byte, blockSize, channels, bps int, value uint32, constant bool, sizeCode byte) []byte {
	// Header: sync, block size code 6 (8-bit blockSize-1), sample rate code 0,
	// channel code channels-1, sample size code, reserved 0.
	hdr := []byte{0xFF, 0xF8, 0x60, byte((channels-1)<<4) | sizeCode<<1, frameNumber, byte(blockSize - 1)}
	hdr = append(hdr, crc8Bitwise(hdr))
	w := &bitWriter{}
	for ch := 0; ch < channels; ch++ {
		if constant {
			w.put(0, 1) // zero padding
			w.put(0, 6) // CONSTANT
			w.put(0, 1) // no wasted bits
			w.put(value, bps)
			continue
		}
		w.put(0, 1) // zero padding
		w.put(9, 6) // FIXED order 1
		w.put(0, 1) // no wasted bits
		w.put(value, bps)
		w.put(0, 2) // Rice coding, 4-bit parameter
		w.put(0, 4) // partition order 0
		w.put(0, 4) // parameter 0
		for s := 1; s < blockSize; s++ {
			w.put(1, 1) // quotient 0, then zero remainder bits
		}
	}
	w.alignZero()
	frame := append(hdr, w.out...)
	crc := crc16Bitwise(frame)
	return append(frame, byte(crc>>8), byte(crc))
}

// flacTestFile builds fLaC, a STREAMINFO block and a Vorbis comment block with
// one tag and a vendor string, then the frames.
func flacTestFile(frames ...[]byte) []byte {
	vendor := []byte("reference libFLAC")
	var comments []byte
	comments = append(comments, byte(len(vendor)), 0, 0, 0)
	comments = append(comments, vendor...)
	comments = append(comments, 0, 0, 0, 0)
	in := append([]byte("fLaC"), flacMetaBlock(0, false, flacTestStreamInfo(44100, 2, 16))...)
	in = append(in, flacMetaBlock(4, true, comments)...)
	for _, f := range frames {
		in = append(in, f...)
	}
	return in
}

// stereoFrames returns n constant stereo frames of 64 samples.
func stereoFrames(n int) [][]byte {
	var out [][]byte
	for i := 0; i < n; i++ {
		out = append(out, flacTestFrame(byte(i), 64, 2, 16, uint32(100+i), true))
	}
	return out
}

func TestFLACTestFrameIsRecognised(t *testing.T) {
	// The builder must produce frames the walker accepts, or every other test
	// here proves nothing. The length is known from the layout: 6 header bytes,
	// 1 CRC-8, the subframe bits rounded up, and 2 CRC-16 bytes.
	f := flacTestFrame(0, 64, 2, 16, 7, false)
	n, _, ok := flacFrameLen(f, 0, flacStream{bps: 16})
	if !ok || n != len(f) {
		t.Fatalf("frame length %d ok %v, want %d true", n, ok, len(f))
	}
}

// TestFLACCanaryAfterLastFrameIsRemoved: text appended after the last frame used
// to survive with a success result. It is now removed and reported as trailing
// data.
func TestFLACCanaryAfterLastFrameIsRemoved(t *testing.T) {
	frames := stereoFrames(3)
	var audio []byte
	for _, f := range frames {
		audio = append(audio, f...)
	}
	in := append(flacTestFile(frames...), []byte("CANARY7731")...)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("text after the last FLAC frame survived")
	}
	if _, ok := findKind(res.Report.Removed, KindTrailing); !ok {
		t.Fatalf("trailing bytes not reported: %+v", res.Report.Removed)
	}
	if !bytes.HasSuffix(res.Data, audio) {
		t.Fatal("audio frames changed")
	}
}

// TestFLACID3v1TailIsNamed: an ID3v1 tag after the last frame is named as tags,
// not as trailing data, and the frames are kept.
func TestFLACID3v1TailIsNamed(t *testing.T) {
	frames := stereoFrames(2)
	tag := make([]byte, 128)
	copy(tag, "TAG")
	copy(tag[3:], "Jane Example")
	in := append(flacTestFile(frames...), tag...)
	res := mustClean(t, in, Options{IncludeValues: true})
	if bytes.Contains(res.Data, []byte("Jane Example")) {
		t.Fatal("ID3v1 title survived")
	}
	if _, ok := findKind(res.Report.Removed, KindTags); !ok {
		t.Fatalf("ID3v1 tag not reported: %+v", res.Report.Removed)
	}
}

// TestFLACBytesBeforeFirstFrameAreRemoved: bytes between the metadata and the
// first frame are not audio. They are removed and reported.
func TestFLACBytesBeforeFirstFrameAreRemoved(t *testing.T) {
	frames := stereoFrames(2)
	in := flacTestFile(append([][]byte{[]byte("CANARY7731")}, frames...)...)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatal("bytes before the first frame survived")
	}
	if _, ok := findKind(res.Report.Removed, KindUnknownBlock); !ok {
		t.Fatalf("bytes before the first frame not reported: %+v", res.Report.Removed)
	}
}

// TestFLACGapBetweenFramesIsRefused: a valid frame after a gap means audio is
// hidden in the gap. The file is refused, never passed through.
func TestFLACGapBetweenFramesIsRefused(t *testing.T) {
	frames := stereoFrames(3)
	in := flacTestFile(frames[0], []byte("CANARY7731"), frames[1], frames[2])
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// TestFLACDamagedLastFrameIsRefused: a frame with a bad footer CRC is not
// dropped as trailing data; the file is refused.
func TestFLACDamagedLastFrameIsRefused(t *testing.T) {
	frames := stereoFrames(2)
	bad := append([]byte(nil), frames[1]...)
	bad[len(bad)-1] ^= 0x01
	in := flacTestFile(frames[0], bad)
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// TestFLACFixedAndConstantFramesWalk: a mix of FIXED subframes (with residual)
// and CONSTANT subframes is walked to the end, so nothing is dropped.
func TestFLACFixedAndConstantFramesWalk(t *testing.T) {
	var audio []byte
	frames := [][]byte{
		flacTestFrame(0, 64, 2, 16, 5, false),
		flacTestFrame(1, 64, 2, 16, 9, true),
		flacTestFrame(2, 32, 1, 16, 1, false),
	}
	for _, f := range frames {
		audio = append(audio, f...)
	}
	res := mustClean(t, flacTestFile(frames...), Options{})
	if !bytes.HasSuffix(res.Data, audio) {
		t.Fatal("audio frames changed")
	}
	if _, ok := findKind(res.Report.Removed, KindTrailing); ok {
		t.Fatal("frames reported as trailing data")
	}
}

// TestFLACNoValidFrameIsRefused: metadata with no audio at all is refused.
func TestFLACNoValidFrameIsRefused(t *testing.T) {
	if _, err := Clean(context.Background(), flacTestFile(), Options{}); !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// TestFLACThirtyTwoBitSampleCodeIsAccepted: sample size code 7 is 32 bits in
// libFLAC 1.4 and later (ffmpeg writes it for 32-bit streams, and flac -t
// accepts them). A walker that rejects it refuses valid files.
func TestFLACThirtyTwoBitSampleCodeIsAccepted(t *testing.T) {
	f := flacTestFrameSS(0, 64, 1, 32, 0x12345678, true, 7)
	n, _, ok := flacFrameLen(f, 0, flacStream{bps: 16})
	if !ok || n != len(f) {
		t.Fatalf("32-bit frame: length %d ok %v, want %d true", n, ok, len(f))
	}
}
