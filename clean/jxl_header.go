package clean

import "fmt"

// JPEG XL codestream headers (ISO/IEC 18181-1, laid out as in libjxl's header
// visitors). The header is bit-packed, least significant bit first. The cleaner
// does not rewrite the codestream: it reads the headers of every frame, and the
// table of contents of each, to find where the codestream really ends. A frame
// name, an extra channel name, an ICC profile, a permuted table of contents and
// header extensions are refused rather than guessed at, so a refusal never hides
// a name or a byte that is not part of a frame.

// jxlBits reads a bit-packed header. Bit i of the stream is bit i%8 of byte i/8.
type jxlBits struct {
	b   []byte
	pos uint64
}

// errJXLCut reports a header that ends before the reader is done.
var errJXLCut = fmt.Errorf("%w: JPEG XL codestream header is cut off", ErrMalformed)

// read returns the next n bits as an integer, first bit least significant.
func (r *jxlBits) read(n uint) (uint32, error) {
	if r.pos+uint64(n) > uint64(len(r.b))*8 {
		return 0, errJXLCut
	}
	var v uint32
	for i := uint(0); i < n; i++ {
		bit := r.pos + uint64(i)
		v |= uint32(r.b[bit/8]>>(bit%8)&1) << i
	}
	r.pos += uint64(n)
	return v, nil
}

// skip moves past n bits.
func (r *jxlBits) skip(n uint) error {
	_, err := r.read(n)
	return err
}

// flag reads one bit as a boolean.
func (r *jxlBits) flag() (bool, error) {
	v, err := r.read(1)
	return v == 1, err
}

// align moves to the next byte boundary, as the decoder does before the frames
// and before the table of contents.
func (r *jxlBits) align() {
	if r.pos%8 != 0 {
		r.pos += 8 - r.pos%8
	}
}

// jxlOpt is one choice of a U32 coder: a value with no bits (bits 0) or a
// value in bits bits plus off.
type jxlOpt struct {
	bits uint
	off  uint32
}

// u32 reads a U32 coder: a 2-bit selector picks one of four options.
func (r *jxlBits) u32(o [4]jxlOpt) (uint32, error) {
	sel, err := r.read(2)
	if err != nil {
		return 0, err
	}
	opt := o[sel]
	if opt.bits == 0 {
		return opt.off, nil
	}
	v, err := r.read(opt.bits)
	if err != nil {
		return 0, err
	}
	return v + opt.off, nil
}

// u64 reads the variable-length U64 coder used for flags and extensions.
func (r *jxlBits) u64() (uint64, error) {
	sel, err := r.read(2)
	if err != nil {
		return 0, err
	}
	switch sel {
	case 0:
		return 0, nil
	case 1:
		v, err := r.read(4)
		return 1 + uint64(v), err
	case 2:
		v, err := r.read(8)
		return 17 + uint64(v), err
	}
	first, err := r.read(12)
	if err != nil {
		return 0, err
	}
	result := uint64(first)
	for shift := uint(12); ; shift += 8 {
		more, err := r.flag()
		if err != nil {
			return 0, err
		}
		if !more {
			return result, nil
		}
		if shift >= 60 {
			last, err := r.read(4)
			return result | uint64(last)<<shift, err
		}
		chunk, err := r.read(8)
		if err != nil {
			return 0, err
		}
		result |= uint64(chunk) << shift
	}
}

// Value tables from libjxl's visitors (the option order matches the coders).
var (
	jxlSizeOpts      = [4]jxlOpt{{9, 1}, {13, 1}, {18, 1}, {30, 1}}
	jxlEnumOpts      = [4]jxlOpt{{0, 0}, {0, 1}, {4, 2}, {6, 18}}
	jxlNumExtraOpts  = [4]jxlOpt{{0, 0}, {0, 1}, {4, 2}, {12, 1}}
	jxlNameOpts      = [4]jxlOpt{{0, 0}, {4, 0}, {5, 16}, {10, 48}}
	jxlUpsampleOpts  = [4]jxlOpt{{0, 1}, {0, 2}, {0, 4}, {0, 8}}
	jxlPassOpts      = [4]jxlOpt{{0, 1}, {0, 2}, {0, 3}, {3, 4}}
	jxlDSOpts        = [4]jxlOpt{{0, 0}, {0, 1}, {0, 2}, {1, 3}}
	jxlDCLevelOpts   = [4]jxlOpt{{0, 1}, {0, 2}, {0, 3}, {0, 4}}
	jxlRefOpts       = [4]jxlOpt{{0, 0}, {0, 1}, {0, 2}, {0, 3}}
	jxlBlendOpts     = [4]jxlOpt{{0, 0}, {0, 1}, {0, 2}, {2, 3}}
	jxlBlendAlphaOpt = [4]jxlOpt{{0, 0}, {0, 1}, {0, 2}, {3, 3}}
	jxlDSShiftOpts   = [4]jxlOpt{{0, 0}, {0, 1}, {0, 2}, {3, 0}}
	jxlCustomOpts    = [4]jxlOpt{{8, 0}, {11, 256}, {14, 2304}, {30, 18688}}
	jxlTpsNumOpts    = [4]jxlOpt{{0, 100}, {0, 1000}, {10, 1}, {30, 1}}
	jxlTpsDenOpts    = [4]jxlOpt{{0, 1}, {0, 1001}, {8, 1}, {10, 1}}
	jxlLoopsOpts     = [4]jxlOpt{{0, 0}, {3, 0}, {16, 0}, {32, 0}}
	jxlDurationOpts  = [4]jxlOpt{{0, 0}, {0, 1}, {8, 0}, {32, 0}}
	jxlTocOpts       = [4]jxlOpt{{10, 0}, {14, 1024}, {22, 17408}, {30, 4211712}}
)

// JPEG XL enum values used by the header (ISO/IEC 18181-1, libjxl).
const (
	jxlColorSpaceGray   = 1
	jxlColorSpaceXYB    = 2
	jxlWhitePointCustom = 2
	jxlPrimariesCustom  = 2
	jxlExtraAlpha       = 0
)

// JPEG XL frame types (FrameType in libjxl).
const (
	jxlFrameRegular  = 0
	jxlFrameDC       = 1
	jxlFrameRefOnly  = 2
	jxlFrameSkip     = 3
	jxlBlendReplace  = 0
	jxlBlendBlend    = 2
	jxlBlendAlphaAdd = 3
	jxlBlendMul      = 4
	jxlUseDCFrame    = 32
)

// jxlAspectRatios are the fixed aspect ratios of the size header (ratio 1 to 7).
var jxlAspectRatios = [7][2]uint64{{1, 1}, {12, 10}, {4, 3}, {3, 2}, {16, 9}, {5, 4}, {2, 1}}

// jxlChromaShifts are the subsampling shifts of the three YCbCr channel modes.
var (
	jxlChromaHShift = [4]uint32{0, 1, 1, 0}
	jxlChromaVShift = [4]uint32{0, 1, 0, 1}
)

// jxlAllowedExtra lists the extra channel types whose header fields are read
// here: Alpha, Depth, SelectionMask, Black and Thermal. SpotColor and CFA carry
// extra fields, and reserved or unknown types are not interpreted.
var jxlAllowedExtra = map[uint32]bool{0: true, 1: true, 3: true, 4: true, 6: true}

// jxlSizeHeader reads the image size and returns its width and height.
func jxlSizeHeader(r *jxlBits) (uint32, uint32, error) {
	small, err := r.flag()
	if err != nil {
		return 0, 0, err
	}
	var ysize uint32
	if small {
		v, err := r.read(5)
		if err != nil {
			return 0, 0, err
		}
		ysize = (v + 1) * 8
	} else if ysize, err = r.u32(jxlSizeOpts); err != nil {
		return 0, 0, err
	}
	ratio, err := r.read(3)
	if err != nil {
		return 0, 0, err
	}
	var xsize uint32
	switch {
	case ratio != 0:
		ar := jxlAspectRatios[ratio-1]
		xsize = uint32(uint64(ysize) * ar[0] / ar[1])
	case small:
		v, err := r.read(5)
		if err != nil {
			return 0, 0, err
		}
		xsize = (v + 1) * 8
	default:
		xsize, err = r.u32(jxlSizeOpts)
		if err != nil {
			return 0, 0, err
		}
	}
	if xsize == 0 || ysize == 0 {
		return 0, 0, fmt.Errorf("%w: JPEG XL image has an empty size", ErrMalformed)
	}
	return xsize, ysize, nil
}

// jxlBitDepth skips a bit depth bundle.
func jxlBitDepth(r *jxlBits) error {
	flt, err := r.flag()
	if err != nil {
		return err
	}
	if !flt {
		_, err = r.u32([4]jxlOpt{{0, 8}, {0, 10}, {0, 12}, {6, 1}})
		return err
	}
	if _, err = r.u32([4]jxlOpt{{0, 32}, {0, 16}, {0, 24}, {6, 1}}); err != nil {
		return err
	}
	return r.skip(3)
}

// jxlName reads a length-prefixed name and reports whether it is non-empty.
func jxlName(r *jxlBits) (bool, error) {
	n, err := r.u32(jxlNameOpts)
	if err != nil {
		return false, err
	}
	return n > 0, r.skip(uint(n) * 8)
}

// jxlColour skips the colour encoding. An embedded ICC profile and custom white
// points or primaries are refused: their fields are not read here.
func jxlColour(r *jxlBits) error {
	allDefault, err := r.flag()
	if err != nil || allDefault {
		return err
	}
	wantICC, err := r.flag()
	if err != nil {
		return err
	}
	if wantICC {
		return fmt.Errorf("%w: an ICC profile inside a JPEG XL codestream is not supported", ErrUnsupported)
	}
	cs, err := r.u32(jxlEnumOpts)
	if err != nil {
		return err
	}
	if cs != jxlColorSpaceXYB {
		wp, err := r.u32(jxlEnumOpts)
		if err != nil {
			return err
		}
		if wp == jxlWhitePointCustom {
			return fmt.Errorf("%w: a custom white point in a JPEG XL codestream is not supported", ErrUnsupported)
		}
	}
	if cs != jxlColorSpaceXYB && cs != jxlColorSpaceGray {
		prim, err := r.u32(jxlEnumOpts)
		if err != nil {
			return err
		}
		if prim == jxlPrimariesCustom {
			return fmt.Errorf("%w: custom primaries in a JPEG XL codestream are not supported", ErrUnsupported)
		}
	}
	if cs != jxlColorSpaceXYB {
		haveGamma, err := r.flag()
		if err != nil {
			return err
		}
		if haveGamma {
			err = r.skip(24)
		} else {
			_, err = r.u32(jxlEnumOpts)
		}
		if err != nil {
			return err
		}
	}
	_, err = r.u32(jxlEnumOpts)
	return err
}

// jxlImage is what the frame headers need from the file header.
type jxlImage struct {
	xsize, ysize uint32
	numExtra     uint32
	xyb          bool
	animation    bool
	timecodes    bool
}

// jxlImageHeader reads the file header up to the end of the image metadata.
// A preview or an intrinsic size is refused; an animation header is read.
func jxlImageHeader(r *jxlBits) (jxlImage, error) {
	var img jxlImage
	var err error
	img.xsize, img.ysize, err = jxlSizeHeader(r)
	if err != nil {
		return img, err
	}
	allDefault, err := r.flag()
	if err != nil {
		return img, err
	}
	if allDefault {
		img.xyb = true
		return img, nil
	}
	extraFields, err := r.flag()
	if err != nil {
		return img, err
	}
	if extraFields {
		if err := r.skip(3); err != nil {
			return img, err
		}
		for _, what := range []string{"intrinsic size", "preview"} {
			present, err := r.flag()
			if err != nil {
				return img, err
			}
			if present {
				return img, fmt.Errorf("%w: a JPEG XL %s header is not supported", ErrUnsupported, what)
			}
		}
		img.animation, err = r.flag()
		if err != nil {
			return img, err
		}
		if img.animation {
			if img.timecodes, err = jxlAnimationHeader(r); err != nil {
				return img, err
			}
		}
	}
	if err := jxlBitDepth(r); err != nil {
		return img, err
	}
	if err := r.skip(1); err != nil {
		return img, err
	}
	img.numExtra, err = r.u32(jxlNumExtraOpts)
	if err != nil {
		return img, err
	}
	for i := uint32(0); i < img.numExtra; i++ {
		if err := jxlExtraChannel(r); err != nil {
			return img, err
		}
	}
	img.xyb, err = r.flag()
	if err != nil {
		return img, err
	}
	if err := jxlColour(r); err != nil {
		return img, err
	}
	if extraFields {
		if err := jxlToneMapping(r); err != nil {
			return img, err
		}
	}
	ext, err := r.u64()
	if err != nil {
		return img, err
	}
	if ext != 0 {
		return img, fmt.Errorf("%w: JPEG XL header extensions are not supported", ErrUnsupported)
	}
	return img, nil
}

// jxlTransformData skips the transform data bundle that follows the image
// header and precedes the byte alignment: an opsin inverse matrix (XYB images
// only) and the custom upsampling and loop filter weights. Every F16 field is
// 16 bits.
func jxlTransformData(r *jxlBits, xyb bool) error {
	allDefault, err := r.flag()
	if err != nil || allDefault {
		return err
	}
	if xyb {
		matrixDefault, err := r.flag()
		if err != nil {
			return err
		}
		if !matrixDefault {
			// 9 inverse matrix entries, 3 opsin biases, 4 quant biases.
			if err := r.skip(16 * 16); err != nil {
				return err
			}
		}
	}
	mask, err := r.read(3)
	if err != nil {
		return err
	}
	if mask&1 != 0 {
		if err := r.skip(15 * 16); err != nil {
			return err
		}
	}
	if mask&2 != 0 {
		if err := r.skip(55 * 16); err != nil {
			return err
		}
	}
	if mask&4 != 0 {
		return r.skip(210 * 16)
	}
	return nil
}

// jxlAnimationHeader skips the animation bundle (tick rate, loop count) and
// returns whether frames carry timecodes.
func jxlAnimationHeader(r *jxlBits) (bool, error) {
	if _, err := r.u32(jxlTpsNumOpts); err != nil {
		return false, err
	}
	if _, err := r.u32(jxlTpsDenOpts); err != nil {
		return false, err
	}
	if _, err := r.u32(jxlLoopsOpts); err != nil {
		return false, err
	}
	return r.flag()
}

// jxlExtraChannel reads one extra channel description and refuses a name.
func jxlExtraChannel(r *jxlBits) error {
	allDefault, err := r.flag()
	if err != nil || allDefault {
		return err
	}
	typ, err := r.u32(jxlEnumOpts)
	if err != nil {
		return err
	}
	if !jxlAllowedExtra[typ] {
		return fmt.Errorf("%w: JPEG XL extra channel type %d is not supported", ErrUnsupported, typ)
	}
	if err := jxlBitDepth(r); err != nil {
		return err
	}
	if _, err := r.u32([4]jxlOpt{{0, 0}, {0, 3}, {0, 4}, {3, 1}}); err != nil {
		return err
	}
	named, err := jxlName(r)
	if err != nil {
		return err
	}
	if named {
		return fmt.Errorf("%w: a JPEG XL extra channel name is stored in the codestream and cannot be removed", ErrUnsupported)
	}
	if typ == jxlExtraAlpha {
		return r.skip(1)
	}
	return nil
}

// jxlToneMapping skips the tone mapping bundle (two 16-bit floats, a flag and
// a 16-bit float, unless every field is default).
func jxlToneMapping(r *jxlBits) error {
	allDefault, err := r.flag()
	if err != nil || allDefault {
		return err
	}
	return r.skip(16 + 16 + 1 + 16)
}

// jxlLayout gives bit positions in the codestream after its 2-byte signature.
// frameStart is where a frame header begins, nameStart is where its name field
// begins, and headerEnd is the bit after the frame header (loop filter and
// extensions included). named reports a non-empty frame name.
type jxlLayout struct {
	frameStart, nameStart, headerEnd uint64
	named                            bool
}

// jxlFrame is one frame header, with the fields the table of contents needs.
type jxlFrame struct {
	jxlLayout
	frameType      uint32
	modular        bool
	passes         uint32
	groupShift     uint32
	dcLevel        uint32
	upsampling     uint32
	hshift, vshift uint32
	isLast         bool
	xsize, ysize   uint32
}

// jxlFrameHeader reads one frame header through its extensions, following
// libjxl's field order: regular and skip-progressive frames carry blending,
// animation and is_last; DC and reference-only frames do not.
func jxlFrameHeader(r *jxlBits, img jxlImage) (jxlFrame, error) {
	f := jxlFrame{
		jxlLayout:  jxlLayout{frameStart: r.pos},
		frameType:  jxlFrameRegular,
		passes:     1,
		groupShift: 1,
		upsampling: 1,
		isLast:     true,
		xsize:      img.xsize,
		ysize:      img.ysize,
	}
	allDefault, err := r.flag()
	if err != nil {
		return f, err
	}
	if allDefault {
		f.nameStart, f.headerEnd = r.pos, r.pos
		return f, nil
	}
	if f.frameType, err = r.read(2); err != nil {
		return f, err
	}
	if f.modular, err = r.flag(); err != nil {
		return f, err
	}
	flags, err := r.u64()
	if err != nil {
		return f, err
	}
	useDC := flags&jxlUseDCFrame != 0
	alt := false
	if !img.xyb {
		if alt, err = r.flag(); err != nil {
			return f, err
		}
	}
	if alt && !useDC {
		for c := 0; c < 3; c++ {
			mode, err := r.read(2)
			if err != nil {
				return f, err
			}
			f.hshift = max(f.hshift, jxlChromaHShift[mode])
			f.vshift = max(f.vshift, jxlChromaVShift[mode])
		}
	}
	if !useDC {
		if f.upsampling, err = r.u32(jxlUpsampleOpts); err != nil {
			return f, err
		}
		for i := uint32(0); i < img.numExtra; i++ {
			if _, err := r.u32(jxlUpsampleOpts); err != nil {
				return f, err
			}
		}
	}
	if f.modular {
		if f.groupShift, err = r.read(2); err != nil {
			return f, err
		}
	} else if img.xyb {
		// x_qm_scale and b_qm_scale, 3 bits each.
		if err := r.skip(6); err != nil {
			return f, err
		}
	}
	if f.frameType != jxlFrameRefOnly {
		if f.passes, err = r.u32(jxlPassOpts); err != nil {
			return f, err
		}
		if f.passes != 1 {
			if err := jxlPassesDownsample(r, f.passes); err != nil {
				return f, err
			}
		}
	}
	if f.frameType == jxlFrameDC {
		if f.dcLevel, err = r.u32(jxlDCLevelOpts); err != nil {
			return f, err
		}
	}
	regular := f.frameType == jxlFrameRegular || f.frameType == jxlFrameSkip
	isPartial := false
	if f.frameType != jxlFrameDC {
		custom, err := r.flag()
		if err != nil {
			return f, err
		}
		if custom {
			var x0, y0 int64
			if regular {
				ux, err := r.u32(jxlCustomOpts)
				if err != nil {
					return f, err
				}
				uy, err := r.u32(jxlCustomOpts)
				if err != nil {
					return f, err
				}
				x0, y0 = jxlUnpackSigned(ux), jxlUnpackSigned(uy)
			}
			if f.xsize, err = r.u32(jxlCustomOpts); err != nil {
				return f, err
			}
			if f.ysize, err = r.u32(jxlCustomOpts); err != nil {
				return f, err
			}
			if f.xsize == 0 || f.ysize == 0 {
				return f, fmt.Errorf("%w: JPEG XL frame has an empty size", ErrMalformed)
			}
			if regular {
				isPartial = x0 > 0 || y0 > 0 ||
					int64(f.xsize)+x0 < int64(img.xsize) || int64(f.ysize)+y0 < int64(img.ysize)
			}
		}
	}
	blendMode := uint32(jxlBlendReplace)
	if regular {
		for i := uint32(0); i <= img.numExtra; i++ {
			mode, err := jxlBlending(r, img.numExtra, isPartial)
			if err != nil {
				return f, err
			}
			if i == 0 {
				blendMode = mode
			}
		}
		var duration uint32
		if img.animation {
			if duration, err = r.u32(jxlDurationOpts); err != nil {
				return f, err
			}
			if img.timecodes {
				if err := r.skip(32); err != nil {
					return f, err
				}
			}
		}
		if f.isLast, err = r.flag(); err != nil {
			return f, err
		}
		if err := jxlSaveFields(r, &f, duration, blendMode, isPartial); err != nil {
			return f, err
		}
	} else {
		// DC and reference-only frames have no is_last bit and are never last.
		f.isLast = false
		if err := jxlSaveFields(r, &f, 0, blendMode, isPartial); err != nil {
			return f, err
		}
	}
	f.nameStart = r.pos
	if f.named, err = jxlName(r); err != nil {
		return f, err
	}
	if err := jxlLoopFilter(r, f.modular); err != nil {
		return f, err
	}
	ext, err := r.u64()
	if err != nil {
		return f, err
	}
	if ext != 0 {
		return f, fmt.Errorf("%w: JPEG XL frame extensions are not supported", ErrUnsupported)
	}
	f.headerEnd = r.pos
	return f, nil
}

// jxlSaveFields reads save_as_reference and save_before_color_transform. Both
// depend on is_last, the animation duration and the blend mode, so they follow
// the frame's blending and is_last fields.
func jxlSaveFields(r *jxlBits, f *jxlFrame, duration, blendMode uint32, isPartial bool) error {
	if f.frameType == jxlFrameDC {
		return nil
	}
	var saveAsRef uint32
	if !f.isLast {
		var err error
		if saveAsRef, err = r.u32(jxlRefOpts); err != nil {
			return err
		}
	}
	canBeReferenced := !f.isLast && (duration == 0 || saveAsRef != 0)
	regular := f.frameType == jxlFrameRegular || f.frameType == jxlFrameSkip
	if canBeReferenced && blendMode == jxlBlendReplace && !isPartial && regular {
		return r.skip(1)
	}
	if f.frameType == jxlFrameRefOnly {
		return r.skip(1)
	}
	return nil
}

// jxlPassesDownsample skips the pass shift and downsampling fields of a frame
// with more than one pass.
func jxlPassesDownsample(r *jxlBits, passes uint32) error {
	numDS, err := r.u32(jxlDSOpts)
	if err != nil {
		return err
	}
	if err := r.skip(uint(passes-1) * 2); err != nil {
		return err
	}
	for i := uint32(0); i < numDS; i++ {
		if _, err := r.u32(jxlUpsampleOpts); err != nil {
			return err
		}
	}
	for i := uint32(0); i < numDS; i++ {
		if _, err := r.u32(jxlDSShiftOpts); err != nil {
			return err
		}
	}
	return nil
}

// jxlUnpackSigned reverses libjxl's signed packing of frame origins.
func jxlUnpackSigned(u uint32) int64 {
	if u%2 == 1 {
		return -int64(u+1) / 2
	}
	return int64(u) / 2
}

// jxlLoopFilter skips the loop filter bundle. Its F16 fields are 16 bits each.
// A non-default bundle ends with its own extension selector (libjxl's
// LoopFilter::VisitFields), which must be zero.
func jxlLoopFilter(r *jxlBits, isModular bool) error {
	allDefault, err := r.flag()
	if err != nil || allDefault {
		return err
	}
	gab, err := r.flag()
	if err != nil {
		return err
	}
	if gab {
		custom, err := r.flag()
		if err != nil {
			return err
		}
		if custom {
			if err := r.skip(6 * 16); err != nil {
				return err
			}
		}
	}
	epfIters, err := r.read(2)
	if err != nil {
		return err
	}
	if epfIters > 0 {
		if err := jxlEdgePreserving(r, isModular); err != nil {
			return err
		}
	}
	ext, err := r.u64()
	if err != nil {
		return err
	}
	if ext != 0 {
		return fmt.Errorf("%w: JPEG XL loop filter extensions are not supported", ErrUnsupported)
	}
	return nil
}

// jxlEdgePreserving skips the edge-preserving filter fields of a loop filter
// with at least one iteration. The modular sigma is only present for modular
// frames.
func jxlEdgePreserving(r *jxlBits, isModular bool) error {
	if !isModular {
		sharp, err := r.flag()
		if err != nil {
			return err
		}
		if sharp {
			if err := r.skip(8 * 16); err != nil {
				return err
			}
		}
	}
	weights, err := r.flag()
	if err != nil {
		return err
	}
	if weights {
		if err := r.skip(5 * 16); err != nil {
			return err
		}
	}
	sigma, err := r.flag()
	if err != nil {
		return err
	}
	if sigma {
		n := uint(3 * 16)
		if !isModular {
			n += 16
		}
		if err := r.skip(n); err != nil {
			return err
		}
	}
	if isModular {
		return r.skip(16)
	}
	return nil
}

// jxlBlending reads one blending bundle: mode, alpha channel, clamp and source.
// It returns the blend mode, which decides whether the frame can be referenced.
func jxlBlending(r *jxlBits, numExtra uint32, partial bool) (uint32, error) {
	mode, err := r.u32(jxlBlendOpts)
	if err != nil {
		return 0, err
	}
	if mode > jxlBlendMul {
		return 0, fmt.Errorf("%w: JPEG XL blend mode %d is not valid", ErrMalformed, mode)
	}
	usesAlpha := mode == jxlBlendBlend || mode == jxlBlendAlphaAdd
	if numExtra > 0 && usesAlpha {
		if _, err := r.u32(jxlBlendAlphaOpt); err != nil {
			return 0, err
		}
	}
	if (numExtra > 0 && usesAlpha) || mode == jxlBlendMul {
		if err := r.skip(1); err != nil {
			return 0, err
		}
	}
	if mode != jxlBlendReplace || partial {
		if err := r.skip(2); err != nil {
			return 0, err
		}
	}
	return mode, nil
}

// jxlStart checks the bare codestream signature and returns a reader after it.
func jxlStart(cs []byte) (*jxlBits, error) {
	if len(cs) < 2 || cs[0] != 0xFF || cs[1] != 0x0A {
		return nil, fmt.Errorf("%w: JPEG XL codestream signature is missing", ErrMalformed)
	}
	return &jxlBits{b: cs[2:]}, nil
}

// jxlLocateFrame reads the codestream header and the first frame header and
// returns the first frame's bit positions. It refuses headers it cannot read.
func jxlLocateFrame(cs []byte) (jxlLayout, error) {
	r, err := jxlStart(cs)
	if err != nil {
		return jxlLayout{}, err
	}
	img, err := jxlImageHeader(r)
	if err != nil {
		return jxlLayout{}, err
	}
	if err := jxlTransformData(r, img.xyb); err != nil {
		return jxlLayout{}, err
	}
	r.align()
	f, err := jxlFrameHeader(r, img)
	return f.jxlLayout, err
}
