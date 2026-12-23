package mediaclean

import (
	"bytes"
	"context"
	"testing"
)

// payloadOf returns the bytes every track's chunks reference, in track order.
// Two files with the same payload carry the same samples, whatever their boxes.
func payloadOf(t *testing.T, data []byte) []byte {
	t.Helper()
	c, err := parseClip(DefaultLimits(), data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var out []byte
	for _, tr := range c.tracks {
		for _, s := range tr.spans {
			out = append(out, data[s.off:s.off+s.n]...)
		}
	}
	return out
}

// samplesPayload is the expected payload of a default clip: video then audio.
func samplesPayload(o mp4Opts) []byte {
	o = defaults(o)
	var out []byte
	for _, s := range o.videoSamples {
		out = append(out, s...)
	}
	if o.audio {
		for _, s := range o.audioSamples {
			out = append(out, s...)
		}
	}
	return out
}

// wantClipRefused asserts that an MP4 is refused for reason.
func wantClipRefused(t *testing.T, data []byte, reason string) {
	t.Helper()
	wantRefused(t, KindClip, data, reason)
}

func TestClipHappyPathRewritesAndKeepsSamples(t *testing.T) {
	in := buildMP4(mp4Opts{})
	res := mustProcess(t, KindClip, in)
	if res.ContentType != "video/mp4" || res.Width != 320 || res.Height != 240 || res.DurationMs != 1000 {
		t.Fatalf("result %+v", res)
	}
	if got := payloadOf(t, res.Data); !bytes.Equal(got, samplesPayload(mp4Opts{})) {
		t.Fatal("sample bytes changed")
	}
	if bytes.Contains(res.Data, []byte{0x5F, 0, 0, 0}) {
		t.Fatal("creation or modification time survived")
	}
}

func TestClipMetadataGoneSamplesIdentical(t *testing.T) {
	o := mp4Opts{metadata: true, audio: true}
	in := buildMP4(o)
	if !bytes.Contains(in, []byte("GPS")) {
		t.Fatal("fixture has no metadata to remove")
	}
	res := mustProcess(t, KindClip, in)
	for _, leak := range []string{"GPS", "SECRETNAME", "PhoneModel", "xmpmeta", "uuid", "udta", "meta", "free", "ilst"} {
		if bytes.Contains(res.Data, []byte(leak)) {
			t.Fatalf("output still contains %q", leak)
		}
	}
	if got := payloadOf(t, res.Data); !bytes.Equal(got, samplesPayload(o)) {
		t.Fatal("sample bytes changed")
	}
}

func TestClipMdatBeforeMoovOutputsMoovFirst(t *testing.T) {
	o := mp4Opts{mdatFirst: true, audio: true}
	in := buildMP4(o)
	if bytes.Index(in, []byte("mdat")) > bytes.Index(in, []byte("moov")) {
		t.Fatal("fixture is not mdat-first")
	}
	res := mustProcess(t, KindClip, in)
	if bytes.Index(res.Data, []byte("moov")) > bytes.Index(res.Data, []byte("mdat")) {
		t.Fatal("output has mdat before moov")
	}
	if got := payloadOf(t, res.Data); !bytes.Equal(got, samplesPayload(o)) {
		t.Fatal("sample bytes changed")
	}
}

func TestClipUnreferencedMdatBytesDropped(t *testing.T) {
	o := mp4Opts{audio: true, junkInMdat: []byte("HIDDEN-LOCATION-DATA-NOT-REFERENCED")}
	in := buildMP4(o)
	res := mustProcess(t, KindClip, in)
	if bytes.Contains(res.Data, []byte("HIDDEN-LOCATION")) {
		t.Fatal("bytes no sample references survived")
	}
	if got := payloadOf(t, res.Data); !bytes.Equal(got, samplesPayload(o)) {
		t.Fatal("sample bytes changed")
	}
}

func TestClipTwoMdatBoxesMerged(t *testing.T) {
	o := mp4Opts{audio: true, splitMdat: true}
	res := mustProcess(t, KindClip, buildMP4(o))
	if n := bytes.Count(res.Data, []byte("mdat")); n != 1 {
		t.Fatalf("output has %d mdat boxes, want 1", n)
	}
	if got := payloadOf(t, res.Data); !bytes.Equal(got, samplesPayload(o)) {
		t.Fatal("sample bytes changed")
	}
}

func TestClipCo64Offsets(t *testing.T) {
	o := mp4Opts{audio: true, co64: true, mdatFirst: true, metadata: true}
	res := mustProcess(t, KindClip, buildMP4(o))
	if got := payloadOf(t, res.Data); !bytes.Equal(got, samplesPayload(o)) {
		t.Fatal("sample bytes changed")
	}
}

func TestClipDurationLimit(t *testing.T) {
	mustProcess(t, KindClip, buildMP4(mp4Opts{durationMs: 20000}))
	wantClipRefused(t, buildMP4(mp4Opts{durationMs: 21000}), ReasonTooLong)
}

func TestClipDimensionLimit(t *testing.T) {
	mustProcess(t, KindClip, buildMP4(mp4Opts{width: 1920, height: 1920}))
	wantClipRefused(t, buildMP4(mp4Opts{width: 1921, height: 240}), ReasonTooManyPixels)
}

func TestClipHEVCRefused(t *testing.T) {
	wantClipRefused(t, buildMP4(mp4Opts{videoFormat: "hvc1"}), ReasonBadType)
}

func TestClipWebMRefused(t *testing.T) {
	webm := append([]byte{0x1A, 0x45, 0xDF, 0xA3}, make([]byte, 200)...)
	wantClipRefused(t, webm, ReasonBadType)
}

func TestClipFragmentedRefused(t *testing.T) {
	wantClipRefused(t, buildMP4(mp4Opts{fragmented: true}), ReasonBadType)
}

func TestClipSecondVideoRefused(t *testing.T) {
	wantClipRefused(t, buildMP4(mp4Opts{secondVideo: true}), ReasonBadType)
}

func TestClipOneByteOverCap(t *testing.T) {
	data := buildMP4(mp4Opts{})
	data = append(data, make([]byte, int(DefaultLimits().ClipBytes)+1-len(data))...)
	wantRefused(t, KindClip, data, ReasonTooLarge)
}

// TestClipTruncatedNeverAccepted cuts a valid clip at every length. Each cut
// must be refused as a *Error, and none may panic.
func TestClipTruncatedNeverAccepted(t *testing.T) {
	full := buildMP4(mp4Opts{audio: true, metadata: true})
	for n := 0; n < len(full); n++ {
		_, err := run(context.Background(), DefaultLimits(), KindClip, full[:n])
		if _, ok := err.(*Error); !ok {
			t.Fatalf("length %d: err %v, want *Error", n, err)
		}
	}
}

func TestClipRandomBytesNeverPanic(t *testing.T) {
	seed := buildMP4(mp4Opts{audio: true})
	for i := 0; i < 2000; i++ {
		data := append([]byte(nil), seed...)
		data[(i*37)%len(data)] ^= byte(i + 1)
		_, _ = run(context.Background(), DefaultLimits(), KindClip, data)
	}
}

// TestClipLengthComesFromSamples: a header may claim any duration, so the sample
// times decide.
func TestClipLengthComesFromSamples(t *testing.T) {
	wantClipRefused(t, buildMP4(mp4Opts{durationMs: 1000, sampleMs: 60_000}), ReasonTooLong)
	// AAC padding: a clip cut to 20 s can carry a slightly longer track.
	mustProcess(t, KindClip, buildMP4(mp4Opts{durationMs: 20_050}))
}

func TestClipRotatedSizeIsAsShown(t *testing.T) {
	res := mustProcess(t, KindClip, buildMP4(mp4Opts{width: 1920, height: 1080, rotated: true}))
	if res.Width != 1080 || res.Height != 1920 {
		t.Fatalf("size %dx%d, want 1080x1920", res.Width, res.Height)
	}
}

func TestClipCodedSizeLimit(t *testing.T) {
	wantClipRefused(t, buildMP4(mp4Opts{codedWidth: 8192}), ReasonTooManyPixels)
}

func TestClipSampleEntryTextDropped(t *testing.T) {
	in := buildMP4(mp4Opts{encoderName: "\x0dPhoneModelCam", entryJunk: mkBox("uuid", []byte("GPS in entry"))})
	in = bytes.Replace(in, []byte("isomavc1"), []byte("isomLEAK"), 1)
	res := mustProcess(t, KindClip, in)
	for _, leak := range []string{"PhoneModel", "GPS", "uuid", "LEAK"} {
		if bytes.Contains(res.Data, []byte(leak)) {
			t.Errorf("output still contains %q", leak)
		}
	}
	if !bytes.Contains(res.Data, []byte("avcC")) {
		t.Error("decoder setup was dropped")
	}
}
