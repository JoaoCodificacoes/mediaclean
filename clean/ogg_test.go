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
		if i == len(packets)-1 {
			flags |= oggFlagEOS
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
		in := oggPagesOf(t, src)
		out := oggPagesOf(t, res.Data)
		// Audio pages (granule set) keep their bytes; only the sequence number,
		// serial number and CRC change.
		var inAudio, outAudio []oggPage
		for _, p := range in {
			if p.granule != 0 {
				inAudio = append(inAudio, p)
			}
		}
		for _, p := range out {
			if p.granule != 0 {
				outAudio = append(outAudio, p)
			}
		}
		if len(inAudio) != len(outAudio) {
			t.Fatalf("%s: audio pages %d -> %d", codec, len(inAudio), len(outAudio))
		}
		for i := range inAudio {
			a, b := inAudio[i], outAudio[i]
			if a.granule != b.granule || a.flags != b.flags || !bytes.Equal(a.body, b.body) || !bytes.Equal(a.segs, b.segs) {
				t.Fatalf("%s: audio page %d changed", codec, i)
			}
		}
		ip := oggPacketsOf(t, src)
		op := oggPacketsOf(t, res.Data)
		if len(ip) != len(op) {
			t.Fatalf("%s: packet count %d -> %d", codec, len(ip), len(op))
		}
		for i := range ip {
			if i == 1 {
				continue // the comment packet changes by design
			}
			if !bytes.Equal(ip[i].data, op[i].data) {
				t.Fatalf("%s: packet %d changed", codec, i)
			}
		}
	}
}

// oggPagesOf returns the pages of a file, failing the test on error.
func oggPagesOf(t *testing.T, data []byte) []oggPage {
	t.Helper()
	pages, _, err := oggReadPages(newJob(context.Background(), Options{}.withDefaults(), FormatOGG), data)
	if err != nil {
		t.Fatal(err)
	}
	return pages
}

// oggPacketsOf returns the packets of the first link of a file.
func oggPacketsOf(t *testing.T, data []byte) []oggPacket {
	t.Helper()
	j := newJob(context.Background(), Options{}.withDefaults(), FormatOGG)
	pages, _, err := oggReadPages(j, data)
	if err != nil {
		t.Fatal(err)
	}
	links, err := oggLinks(j, pages)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) == 0 {
		t.Fatal("no links")
	}
	return links[0].packets
}
func TestOggSerialNumbersAreRenumbered(t *testing.T) {
	src := oggMake("opus", 0xDEADBEEF)
	res, err := Clean(context.Background(), src, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range oggPagesOf(t, res.Data) {
		if p.serial != 1 {
			t.Fatalf("serial %d, want 1", p.serial)
		}
	}
}

// TestOggCommentSpanningPagesIsCleaned checks a comment packet over several
// pages (cover art in the comments): it is replaced and the pages are re-laid.
func TestOggCommentSpanningPagesIsCleaned(t *testing.T) {
	pk := oggCodecStreams(canary)["opus"]
	entry := bytes.Repeat([]byte("TITLE=CANARY7731 "), 40)
	comment := []byte("OpusTags\x0b\x00\x00\x00libopus 1.3\x01\x00\x00\x00")
	comment = binary.LittleEndian.AppendUint32(comment, uint32(len(entry)))
	comment = append(comment, entry...)
	var src []byte
	src = append(src, oggFile(oggPage{flags: oggFlagBOS, serial: 7, seq: 0, segs: oggLacing(len(pk[0])), body: pk[0]}, 7)...)
	src = append(src, oggFile(oggPage{serial: 7, seq: 1, segs: []byte{255}, body: comment[:255]}, 7)...)
	src = append(src, oggFile(oggPage{flags: oggFlagCont, serial: 7, seq: 2, segs: oggLacing(len(comment) - 255), body: comment[255:]}, 7)...)
	src = append(src, oggFile(oggPage{flags: oggFlagEOS, granule: 5, serial: 7, seq: 3, segs: oggLacing(len(pk[2])), body: pk[2]}, 7)...)
	res, err := Clean(context.Background(), src, Options{})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("canary in a multi-page comment survived")
	}
	if got := oggPacketsOf(t, res.Data); len(got) != 3 || !bytes.Equal(got[2].data, pk[2]) {
		t.Fatal("audio packet after the headers changed")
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

// oggFLACLink builds an Ogg FLAC link: a mapping packet with STREAMINFO, a
// Vorbis comment block with the canary, a padding block, and two audio packets.
func oggFLACLink(serial uint32) [][]byte {
	block := func(typ byte, last bool, body []byte) []byte {
		h := typ
		if last {
			h |= 0x80
		}
		return append([]byte{h, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}, body...)
	}
	streamInfo := make([]byte, 34)
	streamInfo[12], streamInfo[13] = 0x0A, 0xC4 // 44.1 kHz, 16 bit, mono
	mapping := []byte("\x7fFLAC\x01\x00\x00\x02fLaC")
	mapping = append(mapping, block(0, false, streamInfo)...)
	vc := binary.LittleEndian.AppendUint32(nil, uint32(len("Xiph.Org")))
	vc = append(vc, "Xiph.Org"...)
	vc = binary.LittleEndian.AppendUint32(vc, 1)
	entry := "TITLE=" + canary
	vc = binary.LittleEndian.AppendUint32(vc, uint32(len(entry)))
	vc = append(vc, entry...)
	return [][]byte{
		mapping,
		block(4, false, vc),
		block(1, true, make([]byte, 16)),
		bytes.Repeat([]byte{0xFF, 0xF8}, 40),
		bytes.Repeat([]byte{0xFF, 0xF9}, 40),
	}
}

func TestOggFLACInOggMetadataIsFiltered(t *testing.T) {
	pk := oggFLACLink(11)
	gr := make([]uint64, len(pk))
	gr[len(pk)-1] = 4096
	src := oggStream(11, pk, gr)
	res, err := Clean(context.Background(), src, Options{})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("canary in FLAC comment block survived")
	}
	got := oggPacketsOf(t, res.Data)
	// The mapping packet and two audio packets remain. Comment and padding
	// blocks are dropped, so the mapping packet declares no further headers.
	if len(got) != 3 {
		t.Fatalf("packets = %d, want 3", len(got))
	}
	if n := binary.BigEndian.Uint16(got[0].data[7:9]); n != 0 {
		t.Fatalf("header count = %d, want 0", n)
	}
}

func TestOggChainedLinksAreCleaned(t *testing.T) {
	pk := oggCodecStreams(canary)["opus"]
	gr := []uint64{0, 0, 0, 0, 960}
	first := oggStream(9, pk, gr)
	second := oggStream(9, pk, gr)
	src := append(first, second...)
	res, err := Clean(context.Background(), src, Options{})
	if err != nil {
		t.Fatalf("chained: %v", err)
	}
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("canary in a chained link survived")
	}
	links, err := oggLinks(newJob(context.Background(), Options{}.withDefaults(), FormatOGG), oggPagesOf(t, res.Data))
	if err != nil {
		t.Fatalf("output: %v", err)
	}
	if len(links) != 2 {
		t.Fatalf("links = %d, want 2", len(links))
	}
}

func TestOggTrailingBytesAfterEOSAreDropped(t *testing.T) {
	src := append(oggMake("opus", 4), []byte("trailing junk with CANARY7731")...)
	res, err := Clean(context.Background(), src, Options{})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if bytes.Contains(res.Data, []byte("junk")) {
		t.Fatal("trailing bytes were kept")
	}
	found := false
	for _, f := range res.Report.Removed {
		if f.Kind == KindTrailing {
			found = true
		}
	}
	if !found {
		t.Fatal("trailing bytes were not reported")
	}
}

func TestOggTrailingBytesBeforeEOSAreRefused(t *testing.T) {
	pk := oggCodecStreams(canary)["opus"]
	gr := []uint64{0, 0, 0, 0, 960}
	full := oggStream(9, pk, gr)
	// Drop the EOS page: the last link never ends, so trailing bytes are not allowed.
	cut := full[:len(full)-oggPageLen(full)]
	_, err := Clean(context.Background(), append(cut, []byte("junk")...), Options{})
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("err = %v, want ErrMalformed", err)
	}
}

// oggPageLen returns the length of the last page of a file.
func oggPageLen(data []byte) int {
	pg, n, err := oggParsePage(data[len(data)-maxOggPageLen(data):])
	_ = pg
	if err != nil {
		return 0
	}
	return n
}

// maxOggPageLen finds the start of the last page by searching backwards.
func maxOggPageLen(data []byte) int {
	for n := 27; n <= len(data); n++ {
		if bytes.HasPrefix(data[len(data)-n:], []byte("OggS")) {
			if _, m, err := oggParsePage(data[len(data)-n:]); err == nil && m == n {
				return n
			}
		}
	}
	return len(data)
}

func TestOggOpusTrailingAfterTagsIsDropped(t *testing.T) {
	pk := oggCodecStreams(canary)["opus"]
	pk[1] = append(pk[1], []byte("binary tail")...)
	src := oggStream(6, pk, []uint64{0, 0, 0, 0, 960})
	res, err := Clean(context.Background(), src, Options{})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(string(res.Data), "binary tail") {
		t.Fatal("bytes after OpusTags survived")
	}
}

// TestOggOldFLACLayoutIsFiltered covers the FLAC-in-Ogg layout that starts with a
// bare "fLaC" packet, one metadata block per packet.
func TestOggOldFLACLayoutIsFiltered(t *testing.T) {
	block := func(typ byte, last bool, body []byte) []byte {
		h := typ
		if last {
			h |= 0x80
		}
		return append([]byte{h, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}, body...)
	}
	streamInfo := make([]byte, 34)
	streamInfo[12], streamInfo[13] = 0x0A, 0xC4
	vc := binary.LittleEndian.AppendUint32(nil, 8)
	vc = append(vc, "Xiph.Org"...)
	vc = binary.LittleEndian.AppendUint32(vc, 1)
	entry := "TITLE=" + canary
	vc = binary.LittleEndian.AppendUint32(vc, uint32(len(entry)))
	vc = append(vc, entry...)
	pk := [][]byte{
		[]byte("fLaC"),
		block(0, false, streamInfo),
		block(4, true, vc),
		bytes.Repeat([]byte{0xFF, 0xF8}, 40),
	}
	src := oggStream(12, pk, []uint64{0, 0, 0, 4096})
	res, err := Clean(context.Background(), src, Options{})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("canary in the old-layout comment block survived")
	}
	got := oggPacketsOf(t, res.Data)
	if len(got) != 3 || string(got[0].data) != "fLaC" {
		t.Fatalf("packets = %d, want marker, STREAMINFO and one audio packet", len(got))
	}
	if got[1].data[0]&0x80 == 0 {
		t.Fatal("STREAMINFO is the last kept block but has no last-block flag")
	}
}
