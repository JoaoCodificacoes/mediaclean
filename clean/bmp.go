package clean

import (
	"encoding/binary"
	"fmt"
)

// cleanBMP rebuilds a bitmap with the headers, the palette or colour masks and
// the pixel rows, and nothing between them. Pixel rows are copied byte for byte.
// Bytes after the pixel rows and any gap before them are dropped and reported.
// A BITMAPV5 header with an embedded colour profile is kept only when the
// profile is dropped (by option); otherwise the file is unsupported, because
// moving the profile safely is not implemented.
func cleanBMP(j *job, data []byte) ([]byte, error) {
	if len(data) < 18 {
		return nil, fmt.Errorf("%w: BMP header is too short", ErrMalformed)
	}
	hdrSize := int(le32(data, 14))
	if hdrSize > len(data)-14 || hdrSize < 12 {
		return nil, fmt.Errorf("%w: BMP info header runs past the file", ErrMalformed)
	}
	dib := data[14 : 14+hdrSize]
	width, height, bpp, compression, colorsUsed, err := bmpInfo(dib)
	if err != nil {
		return nil, err
	}
	if int64(width)*absInt64(height) > j.opts.MaxPixels {
		return nil, fmt.Errorf("%w: BMP has more than %d pixels", ErrLimit, j.opts.MaxPixels)
	}
	// A BITMAPV5HEADER stores its embedded colour profile at offset 112 (with
	// its size at 116) inside the info header. The profile is copied nowhere, so
	// its fields are cleared when the profile is dropped, and the file is refused
	// when the profile is kept.
	dib = append([]byte(nil), dib...)
	if hdrSize >= 124 && le32(dib, 112) != 0 {
		if !j.opts.DropColorProfile {
			return nil, fmt.Errorf("%w: BMP embedded colour profile is not supported", ErrUnsupported)
		}
		j.remove(KindColorProfile, "BMP embedded colour profile (dropped by option)", 1)
		binary.LittleEndian.PutUint32(dib[112:116], 0)
		binary.LittleEndian.PutUint32(dib[116:120], 0)
	}
	// The pixel offset in the file header says where the pixel rows start. The
	// bytes between the info header and that offset are the palette or colour
	// masks; decoders read them from there, so they are kept as they are. The
	// palette size the header implies is only a sanity bound.
	offPixels := int(le32(data, 10))
	if offPixels < 14+hdrSize || offPixels > len(data) {
		return nil, fmt.Errorf("%w: BMP pixel offset is wrong", ErrMalformed)
	}
	if _, err := bmpPaletteSize(hdrSize, bpp, compression, colorsUsed); err != nil {
		return nil, err
	}
	pixelStart := 14 + hdrSize
	if offPixels-pixelStart > 0 && hdrSize >= 40 {
		// A palette longer than the header implies is kept, not dropped.
		j.keep(KindStructure, "BMP palette or colour masks (taken up to the pixel offset)", 1)
	}
	var sizeImage uint32
	if hdrSize >= 40 {
		sizeImage = le32(dib, 20)
	}
	pixelLen, err := bmpPixelBytes(width, height, bpp, compression, sizeImage, len(data)-offPixels)
	if err != nil {
		return nil, err
	}
	if rest := len(data) - offPixels - pixelLen; rest > 0 {
		j.remove(KindTrailing, "after the BMP pixel rows", rest)
	}
	paletteBytes := data[14+hdrSize : offPixels]
	out := make([]byte, 0, offPixels+pixelLen)
	out = append(out, data[:14]...)
	out = append(out, dib...)
	out = append(out, paletteBytes...)
	out = append(out, data[offPixels:offPixels+pixelLen]...)
	binary.LittleEndian.PutUint32(out[2:6], uint32(len(out)))
	binary.LittleEndian.PutUint32(out[10:14], uint32(offPixels))
	j.keep(KindStructure, "BMP headers, palette and pixel rows", 1)
	return out, nil
}

// bmpInfo reads the fields the cleaner needs from a DIB header: width, height,
// bits per pixel, compression, and the number of palette colours used.
func bmpInfo(dib []byte) (width int64, height int64, bpp uint16, compression uint32, colorsUsed uint32, err error) {
	if len(dib) == 12 {
		// OS/2 BITMAPCOREHEADER: 16-bit width and height.
		return int64(le16(dib, 4)), int64(le16(dib, 6)), le16(dib, 10), 0, 0, nil
	}
	if len(dib) < 40 {
		return 0, 0, 0, 0, 0, fmt.Errorf("%w: unsupported BMP header size", ErrUnsupported)
	}
	w := int64(int32(le32(dib, 4)))
	h := int64(int32(le32(dib, 8)))
	if w <= 0 {
		return 0, 0, 0, 0, 0, fmt.Errorf("%w: BMP width is not positive", ErrMalformed)
	}
	return w, h, le16(dib, 14), le32(dib, 16), le32(dib, 32), nil
}

// bmpPaletteSize returns the bytes between the info header and the pixel rows
// that belong to the palette or colour masks.
func bmpPaletteSize(hdrSize int, bpp uint16, compression uint32, colorsUsed uint32) (int, error) {
	// OS/2 headers (12 bytes, and the 64-byte BITMAPINFOHEADER2) store the
	// palette as three-byte RGB triples; Windows headers use four bytes.
	entry := 4
	if hdrSize == 12 || hdrSize == 64 {
		entry = 3
	}
	if hdrSize == 12 {
		colors := 0
		if bpp <= 8 {
			colors = 1 << bpp
		}
		return colors * entry, nil
	}
	masks := 0
	if hdrSize == 40 {
		switch compression {
		case 3: // BI_BITFIELDS
			masks = 12
		case 6: // BI_ALPHABITFIELDS
			masks = 16
		}
	}
	colors := int(colorsUsed)
	if colors == 0 && bpp <= 8 {
		colors = 1 << bpp
	}
	if colors > 256 {
		return 0, fmt.Errorf("%w: BMP palette is too large", ErrMalformed)
	}
	return masks + colors*entry, nil
}

// bmpPixelBytes returns the length of the pixel rows. It uses the declared image
// size when one is given and the row stride otherwise. The length is checked
// against the bytes left in the file.
func bmpPixelBytes(width, height int64, bpp uint16, compression uint32, sizeImage uint32, avail int) (int, error) {
	h := absInt64(height)
	var n int64
	if sizeImage != 0 && (compression == 1 || compression == 2 || int64(sizeImage) <= int64(avail)) {
		n = int64(sizeImage)
	} else {
		stride := ((width*int64(bpp) + 31) / 32) * 4
		n = stride * h
	}
	if n < 0 || n > int64(avail) {
		return 0, fmt.Errorf("%w: BMP pixel rows run past the file", ErrMalformed)
	}
	return int(n), nil
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
