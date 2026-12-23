package clean

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math/rand"
	"strings"
	"testing"
)

// oggStream lays out packets as pages, one packet per page, with the given
// granule on each page. The first page is beginning-of-stream.
func oggStream(serial uint32, packets [][]byte, granules []uint64) []byte {
	var out []byte
	for i, p := range packets {
		var flags byte
		if i == 0 {
			flags = oggFlagBOS
		}
		out = append(out, oggFile(oggPage{
			flags: flags, granule: granules[i], serial: serial, seq: uint32(i),
			segs: oggLacing(len(p)), body: p,
		}, serial)...)
	}
	return out
}

// oggFile encodes one page for the tests. It does not use the cleaner's
// encoder, so a fault in that encoder shows up as a difference from the input.
func oggFile(pg oggPage, serial uint32) []byte {
	h := []byte("OggS\x00")
	h = append(h, pg.flags)
	h = binary.LittleEndian.AppendUint64(h, pg.granule)
	h = binary.LittleEndian.AppendUint32(h, serial)
	h = binary.LittleEndian.AppendUint32(h, pg.seq)
	h = append(h, 0, 0, 0, 0, byte(len(pg.segs)))
	h = append(h, pg.segs...)
	h = append(h, pg.body...)
	binary.LittleEndian.PutUint32(h[22:], refOggCRC(h))
	return h
}

// refOggCRC is the Ogg CRC computed bit by bit, independent of the table in ogg.go.
func refOggCRC(b []byte) uint32 {
	var crc uint32
	for _, x := range b {
		crc ^= uint32(x) << 24
		for k := 0; k < 8; k++ {
			if crc&0x80000000 != 0 {
				crc = crc<<1 ^ 0x04C11DB7
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// oggCodecStreams returns, per codec, the packets of a small stream whose
// comment packet holds CANARY7731 in a comment, the vendor string and nothing else.
func oggCodecStreams(canary string) map[string][][]byte {
	u32 := func(v int) []byte { return binary.LittleEndian.AppendUint32(nil, uint32(v)) }
	comment := func(prefix string, framed bool, vendor string, entries ...string) []byte {
		out := []byte(prefix)
		out = append(out, u32(len(vendor))...)
		out = append(out, vendor...)
		out = append(out, u32(len(entries))...)
		for _, e := range entries {
			out = append(out, u32(len(e))...)
			out = append(out, e...)
		}
		if framed {
			out = append(out, 1)
		}
		return out
	}
	audio := func(n int) [][]byte {
		var out [][]byte
		for i := 0; i < n; i++ {
			out = append(out, bytes.Repeat([]byte{byte(i + 1)}, 100+i*37))
		}
		return out
	}
	vorbisID := append([]byte("\x01vorbis\x00\x00\x00\x00\x01"), make([]byte, 22)...)
	opusHead := append([]byte("OpusHead\x01\x01\x00\x00"), make([]byte, 11)...)
	speexHead := append([]byte("Speex   "), make([]byte, 72)...)
	theoraID := append([]byte("\x80theora"), make([]byte, 35)...)
	entry := "TITLE=" + canary
	out := map[string][][]byte{}
	out["vorbis"] = append(append([][]byte{vorbisID,
		comment("\x03vorbis", true, "Xiph.Org libVorbis I 1.3", entry, "ARTIST="+canary)},
		[]byte("\x05vorbis setup")), audio(3)...)
	out["opus"] = append([][]byte{opusHead, comment("OpusTags", false, "libopus 1.3", entry)}, audio(3)...)
	out["speex"] = append([][]byte{speexHead, comment("", false, "Speex 1.2", entry)}, audio(3)...)
	out["theora"] = append([][]byte{theoraID, comment("\x81theora", false, "libtheora 1.1", entry),
		[]byte("\x82theora setup")}, audio(3)...)
	return out
}

// oggMake builds a file with one stream per codec, each with its own serial.
func oggMake(codec string, serial uint32) []byte {
	pk := oggCodecStreams(canary)[codec]
	gr := make([]uint64, len(pk))
	for i := range gr {
		if i >= len(pk)-3 {
			gr[i] = uint64(1000 * (i - (len(pk) - 3) + 1))
		}
	}
	return oggStream(serial, pk, gr)
}

func TestOggRemovesCanaryInEachCodec(t *testing.T) {
	for _, codec := range []string{"vorbis", "opus", "speex", "theora"} {
		src := oggMake(codec, 0x1234)
		if !strings.Contains(string(src), canary) {
			t.Fatalf("%s: fixture lost its canary", codec)
		}
		res, err := Clean(context.Background(), src, Options{})
		if err != nil {
			t.Fatalf("%s: %v", codec, err)
		}
		if res.Format != FormatOGG {
			t.Fatalf("%s: format %s", codec, res.Format)
		}
		if strings.Contains(string(res.Data), canary) {
			t.Fatalf("%s: canary survived", codec)
		}
	}
}

func TestOggKeepsPagesGranulesAndAudio(t *testing.T) {
	for _, codec := range []string{"vorbis", "opus", "speex", "theora"} {
		src := oggMake(codec, 0x1234)
		res, err := Clean(context.Background(), src, Options{})
		if err != nil {
			t.Fatalf("%s: %v", codec, err)
		}
		inPages, err := oggReadPages(newJob(context.Background(), Options{}.withDefaults(), FormatOGG), src)
		if err != nil {
			t.Fatal(err)
		}
		outPages, err := oggReadPages(newJob(context.Background(), Options{}.withDefaults(), FormatOGG), res.Data)
		if err != nil {
			t.Fatalf("%s: output is not valid Ogg: %v", codec, err)
		}
		if len(inPages) != len(outPages) {
			t.Fatalf("%s: page count %d -> %d", codec, len(inPages), len(outPages))
		}
		for i := range inPages {
			if inPages[i].granule != outPages[i].granule || inPages[i].seq != outPages[i].seq || inPages[i].flags != outPages[i].flags {
				t.Fatalf("%s: page %d header changed", codec, i)
			}
		}
		ip := oggPacketsOf(t, src)
		op := oggPacketsOf(t, res.Data)
		if len(ip) != len(op) {
			t.Fatalf("%s: packet count %d -> %d", codec, len(ip), len(op))
		}
		for i := range ip {
			if ip[i].index == 1 {
				continue // the comment packet changes by design
			}
			if !bytes.Equal(ip[i].data, op[i].data) {
				t.Fatalf("%s: packet %d changed", codec, i)
			}
		}
	}
}

// oggPacketsOf returns the packets of a file, failing the test on error.
func oggPacketsOf(t *testing.T, data []byte) []oggPacket {
	t.Helper()
	j := newJob(context.Background(), Options{}.withDefaults(), FormatOGG)
	pages, err := oggReadPages(j, data)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := oggPackets(j, pages)
	if err != nil {
		t.Fatal(err)
	}
	return pk
}

func TestOggSerialNumbersAreRenumbered(t *testing.T) {
	src := oggMake("opus", 0xDEADBEEF)
	res, err := Clean(context.Background(), src, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(res.Data, binary.LittleEndian.AppendUint32(nil, 0xDEADBEEF)) {
		t.Fatal("original serial number survived")
	}
	for _, p := range oggPacketsOf(t, res.Data) {
		if p.serial != 1 {
			t.Fatalf("serial %d, want 1", p.serial)
		}
	}
}

func TestOggCommentSpanningPagesIsRefused(t *testing.T) {
	pk := oggCodecStreams(canary)["opus"]
	// A comment of 680 bytes, cut after its first 255 bytes: the packet spans two pages.
	comment := append([]byte("OpusTags\x0a\x00\x00\x00libopus 1.3\x01\x00\x00\x00"), bytes.Repeat([]byte("TITLE=CANARY7731 "), 40)...)
	var out []byte
	out = append(out, oggFile(oggPage{flags: oggFlagBOS, serial: 7, seq: 0, segs: oggLacing(len(pk[0])), body: pk[0]}, 7)...)
	out = append(out, oggFile(oggPage{serial: 7, seq: 1, segs: []byte{255}, body: comment[:255]}, 7)...)
	out = append(out, oggFile(oggPage{flags: oggFlagCont, serial: 7, seq: 2, segs: oggLacing(len(comment) - 255), body: comment[255:]}, 7)...)
	_, err := Clean(context.Background(), out, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

func TestOggUnknownCodecIsRefused(t *testing.T) {
	src := oggStream(3, [][]byte{[]byte("\x7fFLAC\x01\x00"), []byte("fLaC")}, []uint64{0, 0})
	_, err := Clean(context.Background(), src, Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Clean: err = %v, want ErrUnsupported", err)
	}
	// The cleaner refuses the stream on its own too, not only at detection.
	_, err = cleanOgg(newJob(context.Background(), Options{}.withDefaults(), FormatOGG), src)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("cleanOgg: err = %v, want ErrUnsupported", err)
	}
}

func TestOggCleanIsIdempotent(t *testing.T) {
	for _, codec := range []string{"vorbis", "opus", "speex", "theora"} {
		once, err := Clean(context.Background(), oggMake(codec, 5), Options{})
		if err != nil {
			t.Fatal(err)
		}
		twice, err := Clean(context.Background(), once.Data, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(once.Data, twice.Data) {
			t.Fatalf("%s: second clean changed the file", codec)
		}
	}
}

func TestOggHostileInput(t *testing.T) {
	base := oggMake("vorbis", 9)
	for n := 0; n < len(base); n++ {
		_, _ = Clean(context.Background(), base[:n], Options{})
	}
	rng := rand.New(rand.NewSource(7731))
	for i := 0; i < 2000; i++ {
		b := append([]byte(nil), base...)
		for k := 0; k < 1+rng.Intn(4); k++ {
			b[rng.Intn(len(b))] ^= byte(1 << rng.Intn(8))
		}
		_, _ = Clean(context.Background(), b, Options{})
	}
	_, _ = Clean(context.Background(), bytes.Repeat([]byte("OggS"), 300), Options{})
}

func FuzzOgg(f *testing.F) {
	for _, codec := range []string{"vorbis", "opus", "speex", "theora"} {
		f.Add(oggMake(codec, 3))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = Clean(context.Background(), data, Options{})
	})
}
