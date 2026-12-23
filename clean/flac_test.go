package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
)

// flacWith builds a FLAC file with six channels of metadata blocks and stereo
// frames; the walker does not compare the channel counts.
func flacWith(channels int, typ int, body []byte) []byte {
	in := append([]byte("fLaC"), flacMetaBlock(0, false, flacTestStreamInfo(44100, channels, 16))...)
	in = append(in, flacMetaBlock(byte(typ), true, body)...)
	for _, f := range stereoFrames(2) {
		in = append(in, f...)
	}
	return in
}

func flacTestComments(vendor string, comments ...string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(vendor)))
	b = append(b, vendor...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(comments)))
	for _, c := range comments {
		b = binary.LittleEndian.AppendUint32(b, uint32(len(c)))
		b = append(b, c...)
	}
	return b
}

// The speaker layout is a playback setting stored among the tags. Only its
// number is kept, and only when it fits the channel count.
func TestFLACChannelMask(t *testing.T) {
	const tag = "WAVEFORMATEXTENSIBLE_CHANNEL_MASK="
	for _, c := range []struct {
		comment string
		want    string
	}{
		{tag + "0x3f", tag + "0x3f"},
		{"waveformatextensible_channel_mask=0x003F", tag + "0x3f"},
		{tag + "0x3", ""},          // two speakers for six channels
		{tag + "0xFC000000", ""},   // bits with no speaker
		{tag + "0x3f CANARY", ""},  // not a number
		{tag + "0x3f\x00CANA", ""}, // not a number
	} {
		in := flacWith(6, 4, flacTestComments("CANARY-vendor", "ARTIST=CANARY-artist", c.comment, c.comment+"9"))
		res := mustClean(t, in, Options{})
		if bytes.Contains(res.Data, []byte("CANA")) || bytes.Contains(res.Data, []byte("ARTIST")) {
			t.Errorf("%q: tag text survives", c.comment)
		}
		if got := bytes.Contains(res.Data, []byte("CHANNEL_MASK")); got != (c.want != "") {
			t.Errorf("%q: mask kept = %v", c.comment, got)
		}
		if c.want != "" && !bytes.Contains(res.Data, flacTestComments("", c.want)) {
			t.Errorf("%q: output lacks the block with only %q", c.comment, c.want)
		}
		again, err := Clean(context.Background(), res.Data, Options{})
		if err != nil || !bytes.Equal(again.Data, res.Data) || len(again.Report.Removed) != 0 {
			t.Errorf("%q: not idempotent: %v %+v", c.comment, err, again.Report.Removed)
		}
	}
}

// flacTestCue is a cue sheet with two tracks. fill goes into every field that
// is not a number.
func flacTestCue(fill byte) []byte {
	b := bytes.Repeat([]byte{fill}, 128)
	b = binary.BigEndian.AppendUint64(b, 88200)
	b = append(b, 0x80|fill&0x7F)
	b = append(b, bytes.Repeat([]byte{fill}, 258)...)
	b = append(b, 2)
	for _, tr := range []struct {
		off    uint64
		num, n byte
	}{{0, 1, 1}, {588, 170, 0}} {
		b = binary.BigEndian.AppendUint64(b, tr.off)
		b = append(b, tr.num)
		b = append(b, bytes.Repeat([]byte{fill}, 12)...)
		b = append(b, 0x40|fill&0x3F)
		b = append(b, bytes.Repeat([]byte{fill}, 13)...)
		b = append(b, tr.n)
		for i := byte(0); i < tr.n; i++ {
			b = binary.BigEndian.AppendUint64(b, 294)
			b = append(b, 1, fill, fill, fill)
		}
	}
	return b
}

// A cue sheet names the recording by catalogue number and ISRC. The positions
// stay, everything else is zeroed; one that does not parse is dropped.
func TestFLACCueSheetIdentifiersRemoved(t *testing.T) {
	res := mustClean(t, flacWith(2, 5, flacTestCue('Q')), Options{})
	if bytes.Contains(res.Data, []byte("QQQ")) {
		t.Error("identifier text survives")
	}
	if !bytes.Contains(res.Data, flacTestCue(0)) {
		t.Error("the numbers of the cue sheet changed")
	}
	if countKind(res.Report.Removed, KindProvenance) == 0 {
		t.Error("the identifiers are not reported")
	}
	for name, bad := range map[string][]byte{
		"cut":   flacTestCue('Q')[:420],
		"extra": append(flacTestCue(0), "CANARY"...),
	} {
		res := mustClean(t, flacWith(2, 5, bad), Options{})
		if bytes.Contains(res.Data, bad[:40]) || bytes.Contains(res.Data, []byte("CANARY")) {
			t.Errorf("%s cue sheet kept", name)
		}
		if countKind(res.Report.Removed, KindUnknownBlock) == 0 {
			t.Errorf("%s cue sheet not reported", name)
		}
	}
}

// FuzzFLAC: any input is refused with a typed error, or cleaned to a file that
// cleans again to itself with nothing left to remove.
func FuzzFLAC(f *testing.F) {
	f.Add(flacWith(6, 4, flacTestComments("v", "WAVEFORMATEXTENSIBLE_CHANNEL_MASK=0x3f", "A=b")))
	f.Add(flacWith(2, 5, flacTestCue('Q')))
	f.Add(flacWith(2, 3, make([]byte, 36)))
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatFLAC)
	})
}
