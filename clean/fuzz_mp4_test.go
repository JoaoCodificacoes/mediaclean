package clean

import (
	"encoding/binary"
	"testing"
)

// mfBox makes an ISO box of the given type.
func mfBox(typ string, parts ...[]byte) []byte {
	n := 8
	for _, p := range parts {
		n += len(p)
	}
	out := binary.BigEndian.AppendUint32(nil, uint32(n))
	out = append(out, typ...)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// mfFull makes a full box (version and flags) of the given type.
func mfFull(typ string, version byte, flags uint32, parts ...[]byte) []byte {
	head := []byte{version, byte(flags >> 16), byte(flags >> 8), byte(flags)}
	return mfBox(typ, append([][]byte{head}, parts...)...)
}

func mfU32(v ...uint32) []byte {
	var b []byte
	for _, x := range v {
		b = binary.BigEndian.AppendUint32(b, x)
	}
	return b
}

// mfSEI is an H.264 SEI NAL unit with unregistered user data in a 4-byte
// length prefix, the form MP4 samples use.
func mfSEI(text string) []byte {
	body := append(make([]byte, 16), text...)
	nal := append([]byte{0x06, 0x05, byte(len(body))}, body...)
	nal = append(nal, 0x80)
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(nal))), nal...)
}

// mfVideoEntry is an avc1 sample entry with the compressor name, avcC, colr and
// pasp children. The compressor name is an encoder identity string.
func mfVideoEntry(compressor string) []byte {
	head := make([]byte, 78)
	binary.BigEndian.PutUint16(head[6:], 1)
	binary.BigEndian.PutUint16(head[24:], 1)
	binary.BigEndian.PutUint16(head[26:], 1)
	head[32] = byte(len(compressor))
	copy(head[33:], compressor)
	binary.BigEndian.PutUint16(head[76:], 0x18)
	binary.BigEndian.PutUint16(head[78-2:], 0xFFFF)
	return mfBox("avc1", head,
		mfBox("avcC", []byte{1, 0x42, 0xC0, 0x1E, 0xFF, 0xE0, 0}),
		mfBox("colr", []byte("nclx\x00\x01\x00\x01\x00\x00")),
		mfBox("pasp", mfU32(1, 1)))
}

// mfTrak makes one track with its sample table. offset is the absolute file
// offset of the sample data, handler is the hdlr type and entry the sample
// entry box. extra boxes go inside the trak (edts, tapt, udta and so on).
func mfTrak(id uint32, handler, name string, entry []byte, offset uint32, sampleLen uint32, extra ...[]byte) []byte {
	tkhd := mfFull("tkhd", 0, 3, mfU32(0, 0, id, 0, 0, 0, 0, 0, 0, 0), make([]byte, 2+2+2+2+36+8))
	edts := mfBox("edts", mfFull("elst", 0, 0, mfU32(1, 0, 0xFFFFFFFF, 1<<16)))
	mdhd := mfFull("mdhd", 0, 0, mfU32(0, 0, 1000, 1000), []byte{0x55, 0xC4, 0, 0})
	hdlr := mfFull("hdlr", 0, 0, mfU32(0), []byte(handler), mfU32(0, 0, 0), []byte(name+"\x00"))
	stsd := mfFull("stsd", 0, 0, mfU32(1), entry)
	stts := mfFull("stts", 0, 0, mfU32(1, 1, 1000))
	stsc := mfFull("stsc", 0, 0, mfU32(1, 1, 1, 1))
	stsz := mfFull("stsz", 0, 0, mfU32(0, 1, sampleLen))
	stco := mfFull("stco", 0, 0, mfU32(1, offset))
	stbl := mfBox("stbl", stsd, stts, stsc, stsz, stco)
	minf := mfBox("minf", mfFull("vmhd", 0, 1, make([]byte, 8)), mfBox("dinf", mfFull("dref", 0, 0, mfU32(1), mfFull("url ", 0, 1, nil))), stbl)
	mdia := mfBox("mdia", mdhd, hdlr, minf)
	parts := append([][]byte{tkhd, edts, mdia}, extra...)
	return mfBox("trak", parts...)
}

// mfFile builds a plain MP4 with a video track (SEI in the sample, encoder
// name in the sample entry, colr and pasp), an audio track, a timed-metadata
// track, udta with a track role and a name, tapt, and a top-level uuid box.
func mfFile(sei []byte, withTapt bool) []byte {
	if !withTapt {
		return mfFileParts(sei, nil)
	}
	return mfFileParts(sei, mfBox("tapt", mfFull("clef", 0, 0, mfU32(1<<16, 0)), mfFull("prof", 0, 0, mfU32(1<<16, 0)), mfFull("enof", 0, 0, mfU32(1<<16, 0))))
}

// mfFileWithAperture is mfFile with the given boxes inside tapt.
func mfFileWithAperture(items ...[]byte) []byte { return mfFileParts(nil, mfBox("tapt", items...)) }

func mfFileParts(sei, tapt []byte) []byte {
	ftyp := mfBox("ftyp", []byte("isom\x00\x00\x02\x00isomavc1"))
	sample := append(append([]byte{}, sei...), 0, 0, 0, 2, 0x65, 0x88)
	kind := mfFull("kind", 0, 0, []byte("urn:mpeg:dash:role:2011\x00main\x00"))
	name := mfBox("\xa9nam", []byte("CANARY-MP4-NAME"))
	udta := mfBox("udta", kind, name, mfFull("meta", 0, 0, mfFull("hdlr", 0, 0, mfU32(0), []byte("mdir"), make([]byte, 9)), mfBox("ilst", mfBox("\xa9ART", []byte("CANARY-MP4-ARTIST")))))
	audioSample := []byte{1, 2, 3, 4}
	timedSample := []byte("meta")
	mvhd := mfFull("mvhd", 0, 0, mfU32(0, 0, 1000, 0), make([]byte, 80))
	uuid := mfBox("uuid", []byte("\xbe\x7a\xcf\xcb\x97\xa9\x42\xe8\x9c\x71\x99\x94\x91\xe3\xaf\xac"), []byte("CANARY-MP4-XMP"))
	build := func(base uint32) []byte {
		video := mfTrak(1, "vide", "CANARY-MP4-HANDLER", mfVideoEntry("Lavc60.31.102 libx264"), base, uint32(len(sample)), tapt, udta)
		audio := mfTrak(2, "soun", "CANARY-MP4-AUDIO", mfBox("mp4a", make([]byte, 28)), base+uint32(len(sample)), uint32(len(audioSample)))
		timed := mfTrak(3, "meta", "CANARY-MP4-TIMED", mfBox("mett", make([]byte, 8)), base+uint32(len(sample)+len(audioSample)), uint32(len(timedSample)))
		return mfBox("moov", mvhd, video, audio, timed, udta)
	}
	moovLen := len(build(0))
	moov := build(uint32(len(ftyp) + moovLen + 8))
	out := append(append([]byte{}, ftyp...), moov...)
	mdat := append(append(append([]byte{}, sample...), audioSample...), timedSample...)
	out = append(out, mfBox("mdat", mdat)...)
	return append(out, uuid...)
}

// mfSeeds: plain files with and without tapt and SEI, a file with a bare
// sample entry, a file with trailing bytes after the last box, and fragmented
// files (from the existing builder, with absolute and relative base offsets).
func mfSeeds() [][]byte {
	file, _ := buildFragmented(false)
	fileAbs, _ := buildFragmented(true)
	return [][]byte{
		mfFile(mfSEI("x264 - core CANARY-MP4-SEI"), false),
		mfFile(mfSEI("x264 - core CANARY-MP4-SEI"), true),
		mfFile(nil, false),
		append(mfFile(nil, false), []byte("CANARY-MP4-TAIL")...),
		file,
		fileAbs,
	}
}

func FuzzMP4(f *testing.F) {
	for _, s := range mfSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		checkTypedAndIdempotent(t, data, FormatMP4)
		checkCanary(t, data, "CANARY-MP4")
	})
}

func TestFuzzMP4SeedsAccepted(t *testing.T) {
	// The trailing-bytes seed is refused by design (a box-shaped gap); the rest must be accepted.
	seeds := mfSeeds()
	coreSeedsAccepted(t, append(seeds[:3:3], seeds[4:]...), FormatMP4)
}
