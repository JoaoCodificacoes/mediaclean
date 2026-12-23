package clean

import (
	"fmt"
)

// Matroska element IDs (Matroska specification, RFC 9559), as they appear in a
// file. Only the IDs the cleaner names are listed.
const (
	mkvEBML           uint32 = 0x1A45DFA3
	mkvSegment        uint32 = 0x18538067
	mkvSeekHead       uint32 = 0x114D9B74
	mkvSeek           uint32 = 0x4DBB
	mkvSeekID         uint32 = 0x53AB
	mkvSeekPosition   uint32 = 0x53AC
	mkvInfo           uint32 = 0x1549A966
	mkvTracks         uint32 = 0x1654AE6B
	mkvCluster        uint32 = 0x1F43B675
	mkvCues           uint32 = 0x1C53BB6B
	mkvChapters       uint32 = 0x1043A770
	mkvTags           uint32 = 0x1254C367
	mkvAttachments    uint32 = 0x1941A469
	mkvAttachedFile   uint32 = 0x61A7
	mkvVoid           uint32 = 0xEC
	mkvCRC32          uint32 = 0xBF
	mkvTrackEntry     uint32 = 0xAE
	mkvTrackNumber    uint32 = 0xD7
	mkvTrackUID       uint32 = 0x73C5
	mkvTrackType      uint32 = 0x83
	mkvCodecID        uint32 = 0x86
	mkvCodecPrivate   uint32 = 0x63A2
	mkvCueRelative    uint32 = 0xF0
	mkvCueClusterPos  uint32 = 0xF1
	mkvCueTrack       uint32 = 0xF7
	mkvCuePoint       uint32 = 0xBB
	mkvCueTime        uint32 = 0xB3
	mkvCueTrackPos    uint32 = 0xB7
	mkvCueReference   uint32 = 0xDB
	mkvCueRefCluster  uint32 = 0x97
	mkvSimpleBlock    uint32 = 0xA3
	mkvBlockGroup     uint32 = 0xA0
	mkvBlock          uint32 = 0xA1
	mkvMuxingApp      uint32 = 0x4D80
	mkvWritingApp     uint32 = 0x5741
	mkvVideo          uint32 = 0xE0
	mkvAudio          uint32 = 0xE1
	mkvContentEncs    uint32 = 0x6D80
	mkvContentEncrypt uint32 = 0x5035
	mkvEncryptedBlock uint32 = 0xAF
	mkvTrackOperation uint32 = 0xE2
	mkvTrackOverlay   uint32 = 0x6FAB
)

// mkvLevelOne lists the IDs that are children of the Segment. An unknown-size
// Cluster ends where one of them starts.
var mkvLevelOne = map[uint32]bool{
	mkvSeekHead: true, mkvInfo: true, mkvTracks: true, mkvCluster: true,
	mkvCues: true, mkvChapters: true, mkvTags: true, mkvAttachments: true,
}

// mkvNode says what to do with one element of a container.
type mkvNode struct {
	// name is the label used in the report, after the container's own label.
	name string
	// kind is the finding kind for a removed element.
	kind Kind
	// drop removes the element and reports it under kind.
	drop bool
	// keep copies the payload unchanged. A non-empty note also records a
	// Kept finding, for data that could hold something private.
	keep bool
	note string
	// kids filters the payload of a container with its own table.
	kids map[uint32]mkvNode
	// special computes the payload. It is used when the value must change or
	// the element must be checked (for example, an encrypted track).
	special func(j *job, body []byte, where string) ([]byte, error)
}

// mkvPlain is a field kept as it is, with no report.
func mkvPlain(name string) mkvNode { return mkvNode{name: name, keep: true} }

// mkvDropped is a field removed and reported under kind.
func mkvDropped(name string, kind Kind) mkvNode {
	return mkvNode{name: name, kind: kind, drop: true}
}

// mkvHeaderKids is the EBML header: the version and document type fields.
func mkvHeaderKids() map[uint32]mkvNode {
	return map[uint32]mkvNode{
		0x4286:   mkvPlain("EBMLVersion"),
		0x42F7:   mkvPlain("EBMLReadVersion"),
		0x42F2:   mkvPlain("EBMLMaxIDLength"),
		0x42F3:   mkvPlain("EBMLMaxSizeLength"),
		0x4282:   mkvPlain("DocType"),
		0x4287:   mkvPlain("DocTypeVersion"),
		0x4285:   mkvPlain("DocTypeReadVersion"),
		0x4281:   mkvDropped("DocTypeExtension", KindStructure),
		mkvVoid:  mkvDropped("Void", KindPadding),
		mkvCRC32: mkvDropped("CRC-32", KindPadding),
	}
}

// mkvNeutralApp is the value written for the muxing and writing application.
// The fields are mandatory, so they cannot be removed; the value says nothing
// about the tool that wrote the file.
const mkvNeutralApp = "mediaclean"

// mkvNeutralAppValue replaces the muxing or writing application name.
func mkvNeutralAppValue(j *job, body []byte, where string) ([]byte, error) {
	if string(body) != mkvNeutralApp {
		j.removeValue(KindSoftware, where, string(body))
	}
	return []byte(mkvNeutralApp), nil
}

// mkvInfoKids is the Segment Info element. Titles, dates and linked segment
// identifiers are removed; the time scale and duration stay, since playback
// needs them.
func mkvInfoKids() map[uint32]mkvNode {
	return map[uint32]mkvNode{
		0x2AD7B1:      mkvPlain("TimecodeScale"),
		0x4489:        mkvPlain("Duration"),
		mkvMuxingApp:  {name: "MuxingApp", special: mkvNeutralAppValue},
		mkvWritingApp: {name: "WritingApp", special: mkvNeutralAppValue},
		0x4461:        mkvDropped("DateUTC", KindDates),
		0x7BA9:        mkvDropped("Title", KindTags),
		0x73A4:        mkvDropped("SegmentUUID", KindProvenance),
		0x7384:        mkvDropped("SegmentFilename", KindProvenance),
		0x3CB923:      mkvDropped("PrevUUID", KindProvenance),
		0x3C83AB:      mkvDropped("PrevFilename", KindProvenance),
		0x3EB923:      mkvDropped("NextUUID", KindProvenance),
		0x3E83BB:      mkvDropped("NextFilename", KindProvenance),
		0x6924:        mkvDropped("ChapterTranslate", KindProvenance),
		mkvVoid:       mkvDropped("Void", KindPadding),
		mkvCRC32:      mkvDropped("CRC-32", KindPadding),
	}
}

// mkvTracksKids is the Tracks element: one TrackEntry per track.
func mkvTracksKids(st *mkvState) map[uint32]mkvNode {
	return map[uint32]mkvNode{
		mkvTrackEntry: {name: "TrackEntry", special: st.trackEntry},
		mkvVoid:       mkvDropped("Void", KindPadding),
		mkvCRC32:      mkvDropped("CRC-32", KindPadding),
	}
}

// mkvTrackKids is the TrackEntry of track number num with codec codecID. Track
// names, codec names and attachment links are removed. The track UID is
// replaced by the track number, which is unique in the file and is the only
// reference that could point to it (Tags and Chapters are removed).
func mkvTrackKids(num uint64, codecID string) map[uint32]mkvNode {
	kids := map[uint32]mkvNode{
		mkvTrackNumber: mkvPlain("TrackNumber"),
		mkvTrackUID: {name: "TrackUID", special: func(j *job, body []byte, where string) ([]byte, error) {
			return ebmlUintBytes(num), nil
		}},
		mkvTrackType:      mkvPlain("TrackType"),
		mkvCodecID:        mkvPlain("CodecID"),
		mkvCodecPrivate:   {name: "CodecPrivate", special: mkvCodecPrivateSpecial(codecID)},
		0xB9:              mkvPlain("FlagEnabled"),
		0x88:              mkvPlain("FlagDefault"),
		0x55AA:            mkvPlain("FlagForced"),
		0x55AB:            mkvPlain("FlagHearingImpaired"),
		0x55AC:            mkvPlain("FlagVisualImpaired"),
		0x55AD:            mkvPlain("FlagTextDescriptions"),
		0x55AE:            mkvPlain("FlagOriginal"),
		0x55AF:            mkvPlain("FlagCommentary"),
		0x9C:              mkvPlain("FlagLacing"),
		0x6DE7:            mkvPlain("MinCache"),
		0x6DF8:            mkvPlain("MaxCache"),
		0x23E383:          mkvPlain("DefaultDuration"),
		0x234E7A:          mkvPlain("DefaultDecodedFieldDuration"),
		0x23314F:          mkvPlain("TrackTimecodeScale"),
		0x537F:            mkvPlain("TrackOffset"),
		0x55EE:            mkvPlain("MaxBlockAdditionID"),
		0x41E4:            {name: "BlockAdditionMapping", kids: mkvBlockAddMappingKids()},
		0x56AA:            mkvPlain("CodecDelay"),
		0x56BB:            mkvPlain("SeekPreRoll"),
		0xAA:              mkvPlain("CodecDecodeAll"),
		0x22B59C:          mkvPlain("Language"),
		0x22B59D:          mkvPlain("LanguageBCP47"),
		mkvVideo:          {name: "Video", kids: mkvVideoKids()},
		mkvAudio:          {name: "Audio", kids: mkvAudioKids()},
		mkvContentEncs:    {name: "ContentEncodings", kids: mkvContentEncodingsKids()},
		0x258688:          mkvDropped("CodecName", KindEncoder),
		0x536E:            mkvDropped("Name", KindTags),
		0x7446:            mkvDropped("AttachmentLink", KindAttachment),
		0x6624:            mkvDropped("TrackTranslate", KindProvenance),
		mkvTrackOperation: {name: "TrackOperation", special: mkvRefuse("track operation (3D or combined tracks)")},
		mkvTrackOverlay:   {name: "TrackOverlay", special: mkvRefuse("track overlay")},
		mkvVoid:           mkvDropped("Void", KindPadding),
		mkvCRC32:          mkvDropped("CRC-32", KindPadding),
	}
	return kids
}

// mkvRefuse returns a payload function that refuses the file. It is used for
// structures that link tracks to each other, which this version does not handle.
func mkvRefuse(what string) func(j *job, body []byte, where string) ([]byte, error) {
	return func(j *job, body []byte, where string) ([]byte, error) {
		return nil, fmt.Errorf("%w: Matroska %s", ErrUnsupported, what)
	}
}

// mkvRefuseEncrypted returns a payload function that refuses encrypted content
// with ErrEncrypted, because it cannot be checked.
func mkvRefuseEncrypted(what string) func(j *job, body []byte, where string) ([]byte, error) {
	return func(j *job, body []byte, where string) ([]byte, error) {
		return nil, fmt.Errorf("%w: Matroska %s", ErrEncrypted, what)
	}
}

// mkvBlockAddMappingKids keeps the block addition type and its data, and drops
// the name.
func mkvBlockAddMappingKids() map[uint32]mkvNode {
	return map[uint32]mkvNode{
		0x41F0: mkvPlain("BlockAddIDValue"),
		0x41E7: mkvPlain("BlockAddIDType"),
		0x41ED: {name: "BlockAddIDExtraData", keep: true, note: "block addition mapping data kept"},
		0x41A4: mkvDropped("BlockAddIDName", KindTags),
	}
}

// mkvVideoKids is the Video element: pixel size, display and colour fields.
// The projection private data is kept and listed.
func mkvVideoKids() map[uint32]mkvNode {
	kids := map[uint32]mkvNode{
		0x9A: mkvPlain("FlagInterlaced"), 0x9D: mkvPlain("FieldOrder"),
		0x53B8: mkvPlain("StereoMode"), 0x53B9: mkvPlain("OldStereoMode"),
		0x53C0: mkvPlain("AlphaMode"), 0xB0: mkvPlain("PixelWidth"),
		0xBA: mkvPlain("PixelHeight"), 0x54AA: mkvPlain("PixelCropBottom"),
		0x54BB: mkvPlain("PixelCropTop"), 0x54CC: mkvPlain("PixelCropLeft"),
		0x54DD: mkvPlain("PixelCropRight"), 0x54B0: mkvPlain("DisplayWidth"),
		0x54BA: mkvPlain("DisplayHeight"), 0x54B2: mkvPlain("DisplayUnit"),
		0x54B3: mkvPlain("AspectRatioType"), 0x2EB524: mkvPlain("ColourSpace"),
		0x2FB523: mkvPlain("GammaValue"), 0x2383E3: mkvPlain("FrameRate"),
		0x55B0:   {name: "Colour", kids: mkvColourKids()},
		0x7670:   {name: "Projection", kids: mkvProjectionKids()},
		mkvVoid:  mkvDropped("Void", KindPadding),
		mkvCRC32: mkvDropped("CRC-32", KindPadding),
	}
	return kids
}

// mkvColourKids keeps the colour description and its HDR mastering values.
func mkvColourKids() map[uint32]mkvNode {
	kids := map[uint32]mkvNode{}
	for _, id := range []uint32{0x55B1, 0x55B2, 0x55B3, 0x55B4, 0x55B5, 0x55B6, 0x55B7,
		0x55B8, 0x55B9, 0x55BA, 0x55BB, 0x55BC, 0x55BD} {
		kids[id] = mkvPlain("Colour value")
	}
	kids[0x55D0] = mkvNode{name: "MasteringMetadata", kids: mkvMasteringKids()}
	return kids
}

// mkvMasteringKids keeps the mastering display values of a colour description.
func mkvMasteringKids() map[uint32]mkvNode {
	kids := map[uint32]mkvNode{}
	for id := uint32(0x55D1); id <= 0x55DA; id++ {
		kids[id] = mkvPlain("MasteringMetadata value")
	}
	return kids
}

// mkvProjectionKids keeps the projection type and pose. ProjectionPrivate is
// data a 360-degree player needs, so it is kept and listed.
func mkvProjectionKids() map[uint32]mkvNode {
	return map[uint32]mkvNode{
		0x7671: mkvPlain("ProjectionType"),
		0x7672: {name: "ProjectionPrivate", keep: true, note: "projection private data kept"},
		0x7673: mkvPlain("ProjectionPoseYaw"),
		0x7674: mkvPlain("ProjectionPosePitch"),
		0x7675: mkvPlain("ProjectionPoseRoll"),
	}
}

// mkvAudioKids is the Audio element: sampling rate, channels and bit depth.
func mkvAudioKids() map[uint32]mkvNode {
	return map[uint32]mkvNode{
		0xB5: mkvPlain("SamplingFrequency"), 0x78B5: mkvPlain("OutputSamplingFrequency"),
		0x9F: mkvPlain("Channels"), 0x7D7B: mkvPlain("ChannelPositions"),
		0x6264: mkvPlain("BitDepth"),
	}
}

// mkvContentEncodingsKids keeps the compression settings of a track. An
// encrypted track cannot be checked, so it is refused.
func mkvContentEncodingsKids() map[uint32]mkvNode {
	return map[uint32]mkvNode{
		0x6240: {name: "ContentEncoding", kids: map[uint32]mkvNode{
			0x5031: mkvPlain("ContentEncodingOrder"),
			0x5032: mkvPlain("ContentEncodingScope"),
			0x5033: mkvPlain("ContentEncodingType"),
			0x5034: {name: "ContentCompression", kids: map[uint32]mkvNode{
				0x4254: mkvPlain("ContentCompAlgo"),
				0x4255: {name: "ContentCompSettings", keep: true, note: "track compression settings kept"},
			}},
			mkvContentEncrypt: {name: "ContentEncryption", special: mkvRefuseEncrypted("encrypted track")},
		}},
	}
}

// mkvClusterKids is the Cluster element. Blocks are copied byte for byte; the
// block callbacks let the state count frames and neutralise video SEI.
func mkvClusterKids(st *mkvState) map[uint32]mkvNode {
	blockGroup := map[uint32]mkvNode{
		mkvBlock: {name: "Block", special: st.block},
		0x9B:     mkvPlain("BlockDuration"),
		0xFA:     mkvPlain("ReferencePriority"),
		0xFB:     mkvPlain("ReferenceBlock"),
		0xFD:     mkvPlain("ReferenceVirtual"),
		0xA4:     mkvPlain("CodecState"),
		0x75A2:   mkvPlain("DiscardPadding"),
		0x75A1: {name: "BlockAdditions", kids: map[uint32]mkvNode{
			0xA6: {name: "BlockMore", kids: map[uint32]mkvNode{
				0xEE: mkvPlain("BlockAddID"),
				0xA5: {name: "BlockAdditional", keep: true, note: "block additions (side data) kept"},
			}},
		}},
		0xA2:     mkvDropped("BlockVirtual", KindStructure),
		0x8E:     mkvDropped("Slices", KindStructure),
		mkvVoid:  mkvDropped("Void", KindPadding),
		mkvCRC32: mkvDropped("CRC-32", KindPadding),
	}
	return map[uint32]mkvNode{
		0xE7:              mkvPlain("Timecode"),
		mkvSimpleBlock:    {name: "SimpleBlock", special: st.block},
		mkvBlockGroup:     {name: "BlockGroup", kids: blockGroup},
		mkvEncryptedBlock: {name: "EncryptedBlock", special: mkvRefuseEncrypted("encrypted block")},
		0xA7:              mkvDropped("Position", KindStructure),
		0xAB:              mkvDropped("PrevSize", KindStructure),
		0x5854:            {name: "SilentTracks", kids: map[uint32]mkvNode{0x58D7: mkvPlain("SilentTrackNumber")}},
		mkvVoid:           mkvDropped("Void", KindPadding),
		mkvCRC32:          mkvDropped("CRC-32", KindPadding),
	}
}
