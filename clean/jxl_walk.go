package clean

import "fmt"

// jxlMaxTOCEntries bounds the table of contents; libjxl refuses more.
const jxlMaxTOCEntries = 65536

// jxlWalk reads every frame header and table of contents of a bare JPEG XL
// codestream and returns the byte offset just past the last frame. Each frame
// is followed by the next one, byte aligned, and the frame with is_last set
// ends the codestream. Bytes after that offset belong to no frame.
func jxlWalk(cs []byte) (int, error) {
	r, err := jxlStart(cs)
	if err != nil {
		return 0, err
	}
	img, err := jxlImageHeader(r)
	if err != nil {
		return 0, err
	}
	if err := jxlTransformData(r, img.xyb); err != nil {
		return 0, err
	}
	r.align()
	for {
		f, err := jxlFrameHeader(r, img)
		if err != nil {
			return 0, err
		}
		if f.named {
			return 0, fmt.Errorf("%w: a JPEG XL frame name is stored in the codestream and cannot be removed", ErrUnsupported)
		}
		entries, err := jxlTOCEntries(f)
		if err != nil {
			return 0, err
		}
		permuted, err := r.flag()
		if err != nil {
			return 0, err
		}
		if permuted {
			return 0, fmt.Errorf("%w: a JPEG XL table of contents with a permuted order is not supported (its permutation is entropy coded)", ErrUnsupported)
		}
		r.align()
		var total uint64
		for i := uint64(0); i < entries; i++ {
			size, err := r.u32(jxlTocOpts)
			if err != nil {
				return 0, err
			}
			total += uint64(size)
		}
		r.align()
		end := r.pos/8 + total
		if end > uint64(len(r.b)) {
			return 0, fmt.Errorf("%w: JPEG XL frame layout could not be walked to the end of the codestream (a custom-size frame, a permuted table of contents or a damaged file)", ErrUnsupported)
		}
		if f.isLast {
			return int(end) + 2, nil
		}
		r.pos = end * 8
	}
}

// jxlTOCEntries returns the number of table of contents entries of a frame:
// one for a single group and pass, otherwise the LF global section, the LF
// groups, the HF global section, then one entry per group and pass.
func jxlTOCEntries(f jxlFrame) (uint64, error) {
	w, h := uint64(f.xsize), uint64(f.ysize)
	if f.dcLevel != 0 {
		shift := 3 * uint(f.dcLevel)
		w = ceilDiv(w, 1<<shift)
		h = ceilDiv(h, 1<<shift)
	}
	// The group grid is laid out on the frame size before upsampling.
	w = ceilDiv(w, uint64(f.upsampling))
	h = ceilDiv(h, uint64(f.upsampling))
	const blockDim, groupDimBase = 8, 128
	groupDim := uint64(groupDimBase) << f.groupShift
	hs, vs := uint(f.hshift), uint(f.vshift)
	xBlocks := ceilDiv(w, blockDim<<hs) << hs
	yBlocks := ceilDiv(h, blockDim<<vs) << vs
	numGroups := ceilDiv(w, groupDim) * ceilDiv(h, groupDim)
	numDCGroups := ceilDiv(xBlocks, groupDim) * ceilDiv(yBlocks, groupDim)
	passes := uint64(f.passes)
	var entries uint64
	if numGroups == 1 && passes == 1 {
		entries = 1
	} else {
		entries = 2 + numDCGroups + numGroups*passes
	}
	if entries > jxlMaxTOCEntries {
		return 0, fmt.Errorf("%w: JPEG XL table of contents has too many entries", ErrLimit)
	}
	return entries, nil
}

// ceilDiv returns a divided by b rounded up. b is never zero here.
func ceilDiv(a, b uint64) uint64 {
	return (a + b - 1) / b
}

// jxlCheckCodestream refuses a codestream whose frames cannot be walked.
func jxlCheckCodestream(cs []byte) error {
	_, err := jxlWalk(cs)
	return err
}
