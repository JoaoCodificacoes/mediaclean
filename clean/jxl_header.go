package clean

import "fmt"

// JPEG XL codestream header (ISO/IEC 18181-1, as laid out by libjxl's header
// visitors). The header is bit-packed, least significant bit first. The cleaner
// does not rewrite the codestream: it only reads the header far enough to find
// metadata that cannot be removed without re-encoding (frame names, extra
// channel names, ICC profiles, extensions). Anything the reader does not cover
// is refused rather than guessed at, so a refusal never hides a name.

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

// align moves to the next byte boundary, as the decoder does before the frames.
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

// Value tables from libjxl's visitors.
var (
	jxlSizeOpts = [4]jxlOpt{{9, 1}, {13, 1}, {18, 1}, {30, 1}}
	jxlEnumOpts = [4]jxlOpt{{0, 0}, {0, 1}, {4, 2}, {6, 18}}
	jxlNameOpts = [4]jxlOpt{{0, 0}, {4, 0}, {5, 16}, {10, 48}}
)

// JPEG XL enum values used by the header (ISO/IEC 18181-1, libjxl).
const (
	jxlColorSpaceGray   = 1
	jxlColorSpaceXYB    = 2
	jxlWhitePointCustom = 2
	jxlPrimariesCustom  = 2
	jxlExtraAlpha       = 0
)

// jxlAllowedExtra lists the extra channel types whose header fields are read
// here: Alpha, Depth, SelectionMask, Black and Thermal. SpotColor and CFA carry
// extra fields, and reserved or unknown types are not interpreted.
var jxlAllowedExtra = map[uint32]bool{0: true, 1: true, 3: true, 4: true, 6: true}

// jxlSizeHeader skips the image size header.
func jxlSizeHeader(r *jxlBits) error {
	small, err := r.flag()
	if err != nil {
		return err
	}
	if small {
		err = r.skip(5)
	} else {
		_, err = r.u32(jxlSizeOpts)
	}
	if err != nil {
		return err
	}
	ratio, err := r.read(3)
	if err != nil || ratio != 0 {
		return err
	}
	if small {
		return r.skip(5)
	}
	_, err = r.u32(jxlSizeOpts)
	return err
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

// jxlImageMetadata reads the file header up to the end of the image metadata.
// It returns the extra channel count and whether the image is XYB encoded.
func jxlImageMetadata(r *jxlBits) (uint32, bool, error) {
	allDefault, err := r.flag()
	if err != nil {
		return 0, false, err
	}
	if allDefault {
		return 0, true, nil
	}
	extraFields, err := r.flag()
	if err != nil {
		return 0, false, err
	}
	if extraFields {
		if err := r.skip(3); err != nil {
			return 0, false, err
		}
		for _, what := range []string{"intrinsic size", "preview", "animation"} {
			present, err := r.flag()
			if err != nil {
				return 0, false, err
			}
			if present {
				return 0, false, fmt.Errorf("%w: a JPEG XL %s header is not supported", ErrUnsupported, what)
			}
		}
	}
	if err := jxlBitDepth(r); err != nil {
		return 0, false, err
	}
	if err := r.skip(1); err != nil {
		return 0, false, err
	}
	numExtra, err := r.u32(jxlEnumOpts)
	if err != nil {
		return 0, false, err
	}
	for i := uint32(0); i < numExtra; i++ {
		if err := jxlExtraChannel(r); err != nil {
			return 0, false, err
		}
	}
	xyb, err := r.flag()
	if err != nil {
		return 0, false, err
	}
	if err := jxlColour(r); err != nil {
		return 0, false, err
	}
	if extraFields {
		if err := jxlToneMapping(r); err != nil {
			return 0, false, err
		}
	}
	ext, err := r.u64()
	if err != nil {
		return 0, false, err
	}
	if ext != 0 {
		return 0, false, fmt.Errorf("%w: JPEG XL header extensions are not supported", ErrUnsupported)
	}
	return numExtra, xyb, nil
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
// frameStart is where the first frame header begins (byte aligned), nameStart is
// where its name field begins, and headerEnd is the bit after the frame header
// (loop filter and extensions included). named reports a non-empty frame name.
type jxlLayout struct {
	frameStart, nameStart, headerEnd uint64
	named                            bool
}

// jxlFrameHeader reads the first frame header through its extensions. A
// codestream with more than one frame, a cropped or offset frame, a DC or
// reference frame, or a frame extension is refused: the frames after the first
// are not walked, and extension bits are not interpreted.
func jxlFrameHeader(r *jxlBits, numExtra uint32, xyb bool) (jxlLayout, error) {
	lay := jxlLayout{frameStart: r.pos}
	allDefault, err := r.flag()
	if err != nil {
		return lay, err
	}
	if allDefault {
		lay.nameStart, lay.headerEnd = r.pos, r.pos
		return lay, nil
	}
	ftype, err := r.read(2)
	if err != nil {
		return lay, err
	}
	const regular, skipProgressive = 0, 3
	if ftype != regular && ftype != skipProgressive {
		return lay, fmt.Errorf("%w: JPEG XL frame type %d is not supported", ErrUnsupported, ftype)
	}
	isModular, err := r.flag()
	if err != nil {
		return lay, err
	}
	flags, err := r.u64()
	if err != nil {
		return lay, err
	}
	const useDCFrame = 32
	if flags&useDCFrame != 0 {
		return lay, fmt.Errorf("%w: a JPEG XL frame that uses a DC frame is not supported", ErrUnsupported)
	}
	if !xyb {
		alt, err := r.flag()
		if err != nil {
			return lay, err
		}
		if alt {
			// Three 2-bit chroma subsampling modes (YCbCrChromaSubsampling).
			if err := r.skip(6); err != nil {
				return lay, err
			}
		}
	}
	upsampling := [4]jxlOpt{{0, 1}, {0, 2}, {0, 4}, {0, 8}}
	if _, err := r.u32(upsampling); err != nil {
		return lay, err
	}
	for i := uint32(0); i < numExtra; i++ {
		if _, err := r.u32(upsampling); err != nil {
			return lay, err
		}
	}
	if isModular {
		if err := r.skip(2); err != nil {
			return lay, err
		}
	} else if xyb {
		if err := r.skip(6); err != nil {
			return lay, err
		}
	}
	numPasses, err := r.u32([4]jxlOpt{{0, 1}, {0, 2}, {0, 3}, {3, 4}})
	if err != nil {
		return lay, err
	}
	if numPasses != 1 {
		numDS, err := r.u32([4]jxlOpt{{0, 0}, {0, 1}, {0, 2}, {1, 3}})
		if err != nil {
			return lay, err
		}
		if err := r.skip(uint(numPasses-1) * 2); err != nil {
			return lay, err
		}
		for i := uint32(0); i < numDS; i++ {
			if _, err := r.u32(upsampling); err != nil {
				return lay, err
			}
		}
		for i := uint32(0); i < numDS; i++ {
			if _, err := r.u32([4]jxlOpt{{0, 0}, {0, 1}, {0, 2}, {3, 0}}); err != nil {
				return lay, err
			}
		}
	}
	custom, err := r.flag()
	if err != nil {
		return lay, err
	}
	if custom {
		return lay, fmt.Errorf("%w: a cropped or offset JPEG XL frame is not supported", ErrUnsupported)
	}
	for i := uint32(0); i <= numExtra; i++ {
		if err := jxlBlending(r, numExtra); err != nil {
			return lay, err
		}
	}
	isLast, err := r.flag()
	if err != nil {
		return lay, err
	}
	if !isLast {
		return lay, fmt.Errorf("%w: a JPEG XL codestream with more than one frame is not supported", ErrUnsupported)
	}
	lay.nameStart = r.pos
	lay.named, err = jxlName(r)
	if err != nil {
		return lay, err
	}
	if err := jxlLoopFilter(r, isModular); err != nil {
		return lay, err
	}
	ext, err := r.u64()
	if err != nil {
		return lay, err
	}
	if ext != 0 {
		return lay, fmt.Errorf("%w: JPEG XL frame extensions are not supported", ErrUnsupported)
	}
	lay.headerEnd = r.pos
	return lay, nil
}

// jxlLoopFilter skips the loop filter bundle. Its F16 fields are 16 bits each.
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
	if err != nil || epfIters == 0 {
		return err
	}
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

// jxlBlending reads one blending bundle for a full-frame regular or
// skip-progressive frame: mode, alpha channel, clamp and source.
func jxlBlending(r *jxlBits, numExtra uint32) error {
	mode, err := r.u32([4]jxlOpt{{0, 0}, {0, 1}, {0, 2}, {2, 3}})
	if err != nil {
		return err
	}
	const replace, blend, alphaWeightedAdd, mul = 0, 2, 3, 4
	if mode > mul {
		return fmt.Errorf("%w: JPEG XL blend mode %d is not valid", ErrMalformed, mode)
	}
	usesAlpha := mode == blend || mode == alphaWeightedAdd
	if numExtra > 0 && usesAlpha {
		if _, err := r.u32([4]jxlOpt{{0, 0}, {0, 1}, {0, 2}, {3, 3}}); err != nil {
			return err
		}
	}
	if (numExtra > 0 && usesAlpha) || mode == mul {
		if err := r.skip(1); err != nil {
			return err
		}
	}
	if mode != replace {
		return r.skip(2)
	}
	return nil
}

// jxlLocateFrame reads the codestream header and the first frame header and
// returns their bit positions. It refuses headers it cannot read.
func jxlLocateFrame(cs []byte) (jxlLayout, error) {
	if len(cs) < 2 || cs[0] != 0xFF || cs[1] != 0x0A {
		return jxlLayout{}, fmt.Errorf("%w: JPEG XL codestream signature is missing", ErrMalformed)
	}
	r := &jxlBits{b: cs[2:]}
	if err := jxlSizeHeader(r); err != nil {
		return jxlLayout{}, err
	}
	numExtra, xyb, err := jxlImageMetadata(r)
	if err != nil {
		return jxlLayout{}, err
	}
	r.align()
	return jxlFrameHeader(r, numExtra, xyb)
}

// jxlCheckCodestream refuses a codestream whose frame carries a name, which
// would need re-encoding of the header to remove. Extra channel names and ICC
// profiles are refused where they are read.
func jxlCheckCodestream(cs []byte) error {
	lay, err := jxlLocateFrame(cs)
	if err != nil {
		return err
	}
	if lay.named {
		return fmt.Errorf("%w: a JPEG XL frame name is stored in the codestream and cannot be removed", ErrUnsupported)
	}
	return nil
}
