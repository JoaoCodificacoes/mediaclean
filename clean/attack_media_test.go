package clean

import (
	"bytes"
	"encoding/binary"
	"math"
)

var be = binary.BigEndian

// atkTrak is a track with the given sample table boxes.
func atkTrak(id uint32, entry string, tables ...[]byte) []byte {
	body := make([]byte, 28)
	handler, media := "soun", testBox("smhd", make([]byte, 8))
	if entry == "avc1" {
		handler, media = "vide", testBox("vmhd", beU32(1), make([]byte, 8))
		body = mp4AVCEntry()
	}
	stbl := [][]byte{testBox("stsd", beU32(0, 1), testBox(entry, make([]byte, 8), body)), testBox("stts", beU32(0, 1, 1, 1000))}
	stbl = append(stbl, tables...)
	return testBox("trak", testBox("tkhd", beU32(0, 0, 0, id, 0, 3000), make([]byte, 60)),
		testBox("mdia", testBox("mdhd", beU32(0, 0, 0, 1000, 3000), []byte{0x55, 0xC4, 0, 0}),
			testBox("hdlr", beU32(0), []byte("mhlr"), []byte(handler), make([]byte, 13)),
			testBox("minf", media, testBox("dinf", testBox("dref", beU32(0, 1), testBox("url ", beU32(1)))),
				testBox("stbl", stbl...))))
}

// atkMP4 puts mdat before moov, so the chunk offsets do not depend on the moov
// size: the media data starts at byte 24.
func atkMP4(mdat []byte, moov ...[]byte) []byte {
	b := append(testBox("ftyp", []byte("isom"), beU32(0)), testBox("mdat", mdat)...)
	return append(b, testBox("moov", append([][]byte{testBox("mvhd", beU32(0, 0, 0, 1000, 3000), make([]byte, 80))}, moov...)...)...)
}

const atkMdat = 24 // file offset of the media data in atkMP4

// mp4UniformSizes: n tracks whose size table claims 8 million samples of one byte.
func mp4UniformSizes(n int) []byte {
	const count = 8 << 20
	var traks [][]byte
	for i := range n {
		traks = append(traks, atkTrak(uint32(i+1), "mp4a", testBox("stsc", beU32(0, 1, 1, count, 1)),
			testBox("stsz", beU32(0, 1, count)), testBox("stco", beU32(0, 1, atkMdat))))
	}
	return atkMP4(make([]byte, count), traks...)
}

// mp4OverlappingChunks: n chunks that all name the same megabyte, one byte apart.
func mp4OverlappingChunks(n int) []byte {
	const size = 1 << 20
	offs := beU32(0, uint32(n))
	for i := range n {
		offs = be.AppendUint32(offs, uint32(atkMdat+i))
	}
	return atkMP4(make([]byte, size+n), atkTrak(1, "mp4a", testBox("stsc", beU32(0, 1, 1, 1, 1)),
		testBox("stsz", beU32(0, size, uint32(n))), testBox("stco", offs)))
}

// mp4ManyMdats: n mdat boxes of one byte, and a chunk in each.
func mp4ManyMdats(n int) []byte {
	build := func(base int) []byte {
		offs := beU32(0, uint32(n))
		for i := range n {
			offs = be.AppendUint32(offs, uint32(base+9*i+8))
		}
		return atkMP4(nil, atkTrak(1, "mp4a", testBox("stsc", beU32(0, 1, 1, 1, 1)),
			testBox("stsz", beU32(0, 1, uint32(n))), testBox("stco", offs)))
	}
	b := build(len(build(0)))
	return append(b, bytes.Repeat(testBox("mdat", []byte{0}), n)...)
}

// mp4DeepBoxes: container boxes nested n deep.
func mp4DeepBoxes(n int) []byte {
	b := make([]byte, 0, 8*n)
	for i := range n {
		b = append(be.AppendUint32(b, uint32(8*(n-i))), "trak"...)
	}
	return atkMP4(make([]byte, 64), b)
}

func mp4ManyBoxes(n int) []byte {
	return append(atkMP4(make([]byte, 64)), bytes.Repeat([]byte{0, 0, 0, 8, 'f', 'r', 'e', 'e'}, n)...)
}

// mp4HugeTables: tables that claim 2^32-1 entries.
func mp4HugeTables(int) []byte {
	return atkMP4(make([]byte, 64), atkTrak(1, "mp4a", testBox("stsc", beU32(0, math.MaxUint32, 1, 1, 1)),
		testBox("stsz", beU32(0, 0, math.MaxUint32)), testBox("co64", beU32(0, math.MaxUint32))))
}

// atkFragmented is a file with one video track in fragments: n track runs that all
// name the same region of size bytes, with the given base data offset.
func atkFragmented(n int, base uint64, size int) []byte {
	trak := atkTrak(1, "avc1", testBox("stsc", beU32(0, 0)), testBox("stsz", beU32(0, 0, 0)), testBox("stco", beU32(0, 0)))
	mvex := testBox("mvex", testBox("trex", beU32(0, 1, 1, 0, 0, 0)))
	sample := append(beU32(uint32(size-4)), 0x41)
	sample = append(sample, make([]byte, size-5)...)
	head := atkMP4(sample, trak, mvex)
	// tfhd: base data offset present; trun: data offset and sample sizes present.
	tfhd := testBox("tfhd", beU32(1, 1), be.AppendUint64(nil, base))
	trun := testBox("trun", beU32(0x201, 1, 0, uint32(size)))
	traf := testBox("traf", tfhd, bytes.Repeat(trun, n))
	return append(head, testBox("moof", testBox("mfhd", beU32(0, 1)), traf)...)
}

func mp4SharedRuns(n int) []byte { return atkFragmented(n, atkMdat, 1<<20) }

func mp4RunOffsetOverflow(int) []byte { return atkFragmented(1, math.MaxInt64-10, 64) }

// atkHEIF is a picture file with one item whose iloc is raw.
func atkHEIF(iloc []byte, refs []tRef, items int, data []byte) []byte {
	f := richHEIF()
	if items > 0 {
		for i := range items {
			f.items = append(f.items, tItem{id: uint32(1000 + i), typ: "hvc1", data: lenPrefixed(nal(19, []byte("S"))), props: []tAssoc{{prop: 1, essential: true}}})
		}
	}
	f.refs = append(f.refs, refs...)
	f.iloc = iloc
	f.mdatGap = data
	return f.bytes()
}

// heifExtents: a picture that is n extents of the same megabyte.
func heifExtents(n int) []byte {
	const size = 1 << 20
	b := []byte{0x44, 0x00, 0, 1, 0, 1, 0, 0}
	b = be.AppendUint16(b, uint16(n))
	for range n {
		b = append(b, beU32(uint32(1024+12*n), size)...)
	}
	f := richHEIF()
	f.items, f.refs, f.groups = f.items[:1], nil, nil
	f.iloc, f.mdatGap = tFull("iloc", 0, 0, b), make([]byte, size+4096+12*n)
	return f.bytes()
}

// heifRefChain: n items that each refer to the next one, listed last first, so a
// pass over the list finds one new item at a time.
func heifRefChain(n int) []byte {
	var refs []tRef
	for i := range n - 1 {
		refs = append(refs, tRef{typ: "dimg", from: uint32(1000 + i + 1), to: []uint32{uint32(1000 + i)}})
	}
	refs = append(refs, tRef{typ: "dimg", from: 1, to: []uint32{uint32(1000 + n - 1)}})
	return atkHEIF(nil, refs, n, nil)
}

// mkvFile wraps segment children in a file.
func mkvFile(kids ...[]byte) []byte {
	head := mkvEl(mkvEBML, mkvCat(mkvU(0x4286, 1), mkvS(0x4282, "matroska"), mkvU(0x4287, 4), mkvU(0x4285, 2)))
	track := mkvEl(mkvTracks, mkvEl(mkvTrackEntry, mkvCat(mkvU(mkvTrackNumber, 1), mkvU(mkvTrackUID, 7), mkvU(mkvTrackType, 1),
		mkvS(mkvCodecID, "V_VP8"), mkvEl(0xE0, mkvCat(mkvU(0xB0, 16), mkvU(0xBA, 16))))))
	info := mkvEl(mkvInfo, mkvU(0x2AD7B1, 1000000))
	return append(head, mkvEl(mkvSegment, mkvCat(append([][]byte{info, track}, kids...)...))...)
}

func mkvManyVoids(n int) []byte { return mkvFile(bytes.Repeat([]byte{0xEC, 0x80}, n)) }

func mkvManyClusters(n int) []byte {
	return mkvFile(bytes.Repeat(mkvEl(0x1F43B675, mkvCat(mkvU(0xE7, 0), mkvEl(mkvSimpleBlock, []byte{0x81, 0, 0, 0x80, 1}))), n))
}

// mkvDeep: block groups nested n deep.
func mkvDeep(n int) []byte {
	b := []byte{}
	for range min(n, 4000) {
		b = mkvEl(mkvBlockGroup, b)
	}
	return mkvFile(mkvEl(0x1F43B675, b))
}

// mkvLacing: a block that says it holds 256 frames with EBML sizes that go negative.
func mkvLacing(n int) []byte {
	block := append([]byte{0x81, 0, 0, 0x86, 255, 0x81}, bytes.Repeat([]byte{0x80}, 300)...)
	return mkvFile(mkvEl(0x1F43B675, mkvCat(mkvU(0xE7, 0), bytes.Repeat(mkvEl(mkvSimpleBlock, block), n))))
}

func aviManyFrames(n int) []byte {
	return aviMake(noTB{}, "c", n).file
}

func aviManyJunk(n int) []byte {
	b := aviMake(noTB{}, "c", 3).file
	b = append(b, bytes.Repeat(aviChunkBytes("JUNK", nil), n)...)
	le.PutUint32(b[4:], uint32(len(b)-8))
	return b
}

func aviDeepLists(n int) []byte {
	b := []byte{}
	for range n {
		h := le.AppendUint32([]byte("LIST"), uint32(len(b)+4))
		b = append(append(h, "strl"...), b...)
	}
	f := aviMake(noTB{}, "c", 3).file
	f = append(f, b...)
	le.PutUint32(f[4:], uint32(len(f)-8))
	return f
}

func wavFalseSize(int) []byte {
	b := riffContainer("WAVE", riffPart("fmt ", make([]byte, 16)), riffPart("data", make([]byte, 64)))
	le.PutUint32(b[4:], 0xFFFFFFFF)
	return b
}

func wavManyChunks(n int) []byte {
	return riffContainer("WAVE", riffPart("fmt ", make([]byte, 16)), riffPart("data", make([]byte, 64)), bytes.Repeat(riffPart("LIST", []byte("INFO")), n))
}

func aiffManyChunks(n int) []byte {
	return iffContainer("AIFF", iffPart("COMM", make([]byte, 18)), iffPart("SSND", make([]byte, 64)), bytes.Repeat(iffPart("NAME", nil), n))
}

// oggManyPages: n empty pages after a normal stream.
func oggManyPages(n int) []byte {
	b := oggMake("opus", 1)
	page := append([]byte("OggS\x00\x00"), make([]byte, 21)...)
	return append(b, bytes.Repeat(page, n)...)
}

// oggManyStreams: n streams with different serial numbers.
func oggManyStreams(n int) []byte {
	var b []byte
	for i := range n {
		b = append(b, oggMake("opus", uint32(i+1))...)
	}
	return b
}

// oggLongPacket: an audio packet spread over n pages of one segment.
func oggLongPacket(n int) []byte {
	b := oggMake("opus", 1)
	last := bytes.LastIndex(b, []byte("OggS"))
	page := oggPage{serial: 1, segs: []byte{255}, body: make([]byte, 255)}
	var mid []byte
	for i := range n {
		page.seq, page.flags = uint32(1000+i), oggFlagCont
		if i == 0 {
			page.flags = 0
		}
		mid = append(mid, oggFile(page, 1)...)
	}
	page.flags, page.segs, page.body = oggFlagCont, []byte{0}, nil
	mid = append(mid, oggFile(page, 1)...)
	return append(append(append([]byte(nil), b[:last]...), mid...), b[last:]...)
}

func flacManyBlocks(n int) []byte {
	b := flacTestFile()
	head, rest := b[:4], b[4:]
	out := append([]byte(nil), head...)
	first := 4 + int(rest[1])<<16 + int(rest[2])<<8 + int(rest[3])
	si := append([]byte(nil), rest[:first]...)
	si[0] &^= 0x80
	out = append(out, si...)
	out = append(out, bytes.Repeat([]byte{1, 0, 0, 0}, n)...)
	return append(append(out, 0x81, 0, 0, 0), bytes.Join(stereoFrames(3), nil)...)
}

// flacSyncs: a frame area full of frame sync codes, each a possible frame start.
func flacSyncs(n int) []byte {
	return append(flacTestFile(stereoFrames(3)...), bytes.Repeat([]byte{0xFF, 0xF8, 0xC9, 0x18, 0, 0xC2}, n)...)
}

// mp3HugeTag: an ID3v2 tag that claims 256 MiB.
func mp3HugeTag(int) []byte {
	return append([]byte("ID3\x03\x00\x80\x7F\x7F\x7F\x7F"), make([]byte, 4096)...)
}

func mp3ManyTags(n int) []byte {
	return append(append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), bytes.Repeat(atkMP3Frame(), 4)...), bytes.Repeat([]byte("TAG"), n)...)
}

func atkMP3Frame() []byte { return append([]byte{0xFF, 0xFB, 0x90, 0x00}, make([]byte, 413)...) }

func mp3ManyFrames(n int) []byte { return bytes.Repeat(atkMP3Frame(), n) }

// asfPacketCount: a file whose packet count claims 2^62.
func asfPacketCount(int) []byte {
	f, _ := asfTestFile()
	at := bytes.Index(f, asfObjectGUID("file properties"))
	le.PutUint64(f[at+24+32:], 1<<62)
	at = bytes.Index(f, asfObjectGUID("data"))
	le.PutUint64(f[at+40:], 1<<62)
	return f
}

func asfManyObjects(n int) []byte {
	kids := [][]byte{asfFileProps(200, 1, 0), asfStreamProps("x")}
	for range n {
		kids = append(kids, asfObject("padding", nil))
	}
	return asfFile(kids, 200, [][]byte{asfPacket(200, []byte("P"), []byte("c"))}, nil)
}

func mediaAttacks() []attack {
	return []attack{
		{name: "mp4-uniform-sizes", n: 60, build: mp4UniformSizes},
		{name: "mp4-overlapping-chunks", n: 3000, build: mp4OverlappingChunks},
		{name: "mp4-many-mdats", n: 90000, build: mp4ManyMdats},
		{name: "mp4-deep-boxes", n: 50000, build: mp4DeepBoxes},
		{name: "mp4-many-boxes", n: 90000, build: mp4ManyBoxes},
		{name: "mp4-huge-tables", build: mp4HugeTables, refuse: ErrMalformed},
		{name: "mp4-shared-runs", n: 20000, build: mp4SharedRuns},
		{name: "mp4-run-offset-overflow", build: mp4RunOffsetOverflow},
		{name: "heif-extents", n: 30000, build: heifExtents},
		{name: "heif-ref-chain", n: 8000, build: heifRefChain},
		{name: "mkv-many-voids", n: 90000, build: mkvManyVoids},
		{name: "mkv-many-clusters", n: 30000, build: mkvManyClusters},
		{name: "mkv-deep", n: 4000, build: mkvDeep},
		{name: "mkv-lacing", n: 5000, build: mkvLacing},
		{name: "avi-many-frames", n: 1000, build: aviManyFrames},
		{name: "avi-many-junk", n: 90000, build: aviManyJunk},
		{name: "avi-deep-lists", n: 3000, build: aviDeepLists},
		{name: "wav-false-size", build: wavFalseSize},
		{name: "wav-many-chunks", n: 90000, build: wavManyChunks},
		{name: "aiff-many-chunks", n: 90000, build: aiffManyChunks},
		{name: "ogg-many-pages", n: 90000, build: oggManyPages},
		{name: "ogg-many-streams", n: 5000, build: oggManyStreams},
		{name: "ogg-long-packet", n: 30000, build: oggLongPacket},
		{name: "flac-many-blocks", n: 90000, build: flacManyBlocks},
		{name: "flac-syncs", n: 200000, build: flacSyncs},
		{name: "mp3-huge-tag", build: mp3HugeTag},
		{name: "mp3-many-tags", n: 90000, build: mp3ManyTags},
		{name: "mp3-many-frames", n: 90000, build: mp3ManyFrames},
		{name: "asf-packet-count", build: asfPacketCount},
		{name: "asf-many-objects", n: 60000, build: asfManyObjects},
	}
}
