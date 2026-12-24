package mediaclean

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

// processPhoto checks the header, decodes, applies the EXIF orientation,
// flattens transparency onto black, shrinks and re-encodes as JPEG. Re-encoding
// drops every metadata segment (GPS, device, XMP) and anything appended after
// the image, so polyglot files survive only as the image they contain.
func processPhoto(ctx context.Context, l Limits, format string, data []byte) (Result, error) {
	cfg, err := decodeConfig(format, data)
	if err != nil {
		return Result{}, refuse(ReasonBadType)
	}
	if err := checkPhotoDims(l, cfg.Width, cfg.Height); err != nil {
		return Result{}, err
	}
	if int64(cfg.Width)*int64(cfg.Height)*decodeCost(format, data, cfg.ColorModel) > l.PhotoDecodeBytes {
		return Result{}, refuse(ReasonTooManyPixels)
	}
	if err := checkCtx(ctx); err != nil {
		return Result{}, err
	}
	if format == formatJPEG && bytes.Count(data, []byte{0xFF, 0xDA}) > maxJPEGScans {
		return Result{}, refuse(ReasonBadType)
	}
	src, decodeErr := decodeImage(format, ctxReader{ctx, bytes.NewReader(data)})
	if err := checkCtx(ctx); err != nil {
		return Result{}, err
	}
	if decodeErr != nil {
		return Result{}, refuse(ReasonBadType)
	}
	scaled := shrinkOnBlack(l, src)
	if err := checkCtx(ctx); err != nil {
		return Result{}, err
	}
	// Orientation is applied after shrinking: the long side is the same either
	// way, and rotating the small image costs far less than rotating the full one.
	out := orient(scaled, jpegOrientation(format, data))
	if err := checkCtx(ctx); err != nil {
		return Result{}, err
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: l.PhotoJPEGQuality}); err != nil {
		return Result{}, refuse(ReasonBadType)
	}
	b := out.Bounds()
	return Result{
		Data:        buf.Bytes(),
		ContentType: "image/jpeg",
		Width:       int32(b.Dx()),
		Height:      int32(b.Dy()),
	}, nil
}

// maxJPEGScans is the most scans a JPEG may have. Encoders write about ten. A scan of a
// few bytes makes the decoder visit the whole picture again.
const maxJPEGScans = 500

// ctxReader fails when its context is done, so that a decoder stops at its next read.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// decodeCost is the most bytes per pixel that decoding this photo allocates.
func decodeCost(format string, data []byte, model color.Model) int64 {
	switch format {
	case formatJPEG:
		// CMYK needs four planes and a converted copy.
		planes, pixel := int64(3), int64(3)
		if model == color.CMYKModel {
			planes, pixel = 4, 8
		}
		if jpegIsBaseline(data) {
			return pixel
		}
		return pixel + 4*planes // one int32 coefficient per sample
	case formatPNG:
		switch model {
		case color.NRGBA64Model, color.RGBA64Model:
			return 8
		}
	}
	return 4
}

// checkPhotoDims applies the side and pixel caps. It runs on the header only,
// before any pixel is allocated, so a tiny file claiming 100000 x 100000 is
// refused without decoding.
func checkPhotoDims(l Limits, w, h int) error {
	if w < 1 || h < 1 {
		return refuse(ReasonBadType)
	}
	if w > l.PhotoSide || h > l.PhotoSide {
		return refuse(ReasonTooManyPixels)
	}
	if int64(w)*int64(h) > l.PhotoPixels {
		return refuse(ReasonTooManyPixels)
	}
	return nil
}

// decodeConfig reads the header of a photo in the named format.
func decodeConfig(format string, data []byte) (image.Config, error) {
	r := bytes.NewReader(data)
	switch format {
	case formatJPEG:
		return jpeg.DecodeConfig(r)
	case formatPNG:
		return png.DecodeConfig(r)
	case formatWebP:
		return webp.DecodeConfig(r)
	}
	return image.Config{}, errKind
}

// decodeImage decodes the full photo in the named format.
func decodeImage(format string, r io.Reader) (image.Image, error) {
	switch format {
	case formatJPEG:
		return jpeg.Decode(r)
	case formatPNG:
		return png.Decode(r)
	case formatWebP:
		return webp.Decode(r)
	}
	return nil, errKind
}

// shrinkOnBlack returns src as an opaque RGBA image whose long side is at most
// l.PhotoStoredSide. Transparent pixels become black, since JPEG has no alpha.
//
// It draws straight from src, so no full-size copy is made. The scaler is
// ApproxBiLinear because CatmullRom keeps 32 bytes per pixel of scratch space
// (over 250 MB at the default sizes). Its quality depends on the ratio between
// the source side and the stored side: the source side is capped at PhotoSide,
// so keep PhotoSide at most twice PhotoStoredSide. Within that ratio two
// samples per axis still read every source pixel; above it, output can alias.
func shrinkOnBlack(l Limits, src image.Image) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if long := max(w, h); long > l.PhotoStoredSide {
		w, h = scaleSide(w, long, l.PhotoStoredSide), scaleSide(h, long, l.PhotoStoredSide)
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.Black, image.Point{}, draw.Src)
	if w == b.Dx() && h == b.Dy() {
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	} else {
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	}
	return dst
}

// scaleSide returns side scaled by stored/long, never below 1. The product is
// computed in int64 so it cannot overflow a 32-bit int.
func scaleSide(side, long, stored int) int {
	s := int64(side) * int64(stored) / int64(long)
	if s < 1 {
		return 1
	}
	return int(s)
}

// orient returns img turned or mirrored as the EXIF orientation says, so the
// stored pixels display the way the photographer saw them. Orientations 1-8
// are the EXIF values; anything else is treated as 1.
func orient(img *image.RGBA, o int) *image.RGBA {
	if o == 1 {
		return img
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	swap := o >= 5
	dw, dh := w, h
	if swap {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := orientedPoint(o, x, y, w, h)
			copyPixel(dst, dx, dy, img, x, y)
		}
	}
	return dst
}

// orientedPoint maps source pixel (x, y) of a w x h image to its position in
// the oriented image.
func orientedPoint(o, x, y, w, h int) (int, int) {
	switch o {
	case 2:
		return w - 1 - x, y
	case 3:
		return w - 1 - x, h - 1 - y
	case 4:
		return x, h - 1 - y
	case 5:
		return y, x
	case 6:
		return h - 1 - y, x
	case 7:
		return h - 1 - y, w - 1 - x
	case 8:
		return y, w - 1 - x
	}
	return x, y
}

// copyPixel copies one pixel between two RGBA images; both are opaque here.
func copyPixel(dst *image.RGBA, dx, dy int, src *image.RGBA, sx, sy int) {
	si := src.PixOffset(src.Rect.Min.X+sx, src.Rect.Min.Y+sy)
	di := dst.PixOffset(dst.Rect.Min.X+dx, dst.Rect.Min.Y+dy)
	copy(dst.Pix[di:di+4], src.Pix[si:si+4])
}
