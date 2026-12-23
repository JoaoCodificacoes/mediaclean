package clean

// Adobe DNG is a TIFF file with a DNGVersion tag (50706). It is cleaned, not
// refused, so long as the tags a decoder needs are kept and the rest of the
// file is cleaned as TIFF. The keep list is an allow-list: a DNG tag that is not
// here is removed. The proof is in scripts/gates/dng_libraw.py, which decodes the
// original and the cleaned file with LibRaw and compares the sensor values,
// levels, colour matrices, white balance and rendered output.
//
// Make (271) and Model (272) are kept and listed, as the picture depends on the
// camera model for its colour data. The serial number, the raw file name and
// data, the preview software and the vendor private block are removed.

// tiffTagDNGUniqueModel is UniqueCameraModel, kept with Make and Model.
const tiffTagDNGUniqueModel = 50708

// tiffTagModel is Model (272), kept in a DNG.
const tiffTagModel = 272

// tiffDNGKeepTags are the DNG tags a decoder needs to produce the picture.
var tiffDNGKeepTags = keySet([]uint16{
	50706, // DNGVersion
	50707, // DNGBackwardVersion
	50708, // UniqueCameraModel (the model name)
	50710, // CFAPlaneColor
	50711, // CFALayout
	50712, // LinearizationTable
	50713, // BlackLevelRepeatDim
	50714, // BlackLevel
	50715, // BlackLevelDeltaH
	50716, // BlackLevelDeltaV
	50717, // WhiteLevel
	50718, // DefaultScale
	50719, // DefaultCropOrigin
	50720, // DefaultCropSize
	50721, // ColorMatrix1
	50722, // ColorMatrix2
	50723, // CameraCalibration1 (changes the matrices, so the white balance)
	50724, // CameraCalibration2
	50727, // AnalogBalance
	50728, // AsShotNeutral
	50730, // BaselineExposure
	50733, // BayerGreenSplit
	50778, // CalibrationIlluminant1
	50779, // CalibrationIlluminant2
	50829, // ActiveArea
	50830, // MaskedAreas
	50964, // ForwardMatrix1
	50965, // ForwardMatrix2
	50974, // SubTileBlockSize
	50975, // RowInterleaveFactor
	51008, // OpcodeList1
	51009, // OpcodeList2
	51022, // OpcodeList3
	33421, // CFARepeatPatternDim
	33422, // CFAPattern
})

// tiffDNGDrop names the DNG tags that are removed and what each one identifies.
type tiffDNGDrop struct {
	tag  uint16
	kind Kind
	name string
}

// tiffDNGDrops are the DNG tags removed by name. Any other DNG tag that is not
// in tiffDNGKeepTags is removed too, as an unknown tag.
var tiffDNGDrops = []tiffDNGDrop{
	{50709, KindDevice, "LocalizedCameraModel"},
	{50735, KindDevice, "CameraSerialNumber"},
	{50740, KindProvenance, "DNGPrivateData (vendor block, may hold maker notes)"},
	{50781, KindProvenance, "RawDataUniqueID"},
	{50784, KindProvenance, "AliasLayerMetadata"},
	{50827, KindProvenance, "OriginalRawFileName"},
	{50828, KindProvenance, "OriginalRawFileData (the original raw file)"},
	{50966, KindSoftware, "PreviewApplicationName"},
	{50967, KindSoftware, "PreviewApplicationVersion"},
	{50968, KindSoftware, "PreviewSettingsName"},
	{50969, KindProvenance, "PreviewSettingsDigest"},
	{50971, KindDates, "PreviewDateTime"},
	{50973, KindProvenance, "OriginalRawFileDigest"},
}

// dngEntry handles one tag of a page in a DNG file. It returns true when the tag
// is decided here (kept or removed), false when the generic rules apply.
func (r *tiffRebuild) dngEntry(n *tiffIFD, e tiffRaw, out *tiffOut) bool {
	if e.tag == tiffTagMake || e.tag == tiffTagModel || e.tag == tiffTagDNGUniqueModel {
		r.j.keep(KindDevice, n.where+" camera model tag "+tiffTagName(e.tag), 1)
		out.ents = append(out.ents, rawOut(e))
		return true
	}
	if tiffDNGKeepTags[e.tag] {
		out.ents = append(out.ents, rawOut(e))
		return true
	}
	for _, d := range tiffDNGDrops {
		if d.tag == e.tag {
			r.j.remove(d.kind, n.where+" "+d.name, 1)
			return true
		}
	}
	return false
}

// tiffTagName names the camera model tags for the report.
func tiffTagName(tag uint16) string {
	switch tag {
	case tiffTagMake:
		return "Make"
	case tiffTagModel:
		return "Model"
	}
	return "UniqueCameraModel"
}
