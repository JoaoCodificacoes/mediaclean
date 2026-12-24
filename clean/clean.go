// Package clean removes hidden data from files: GPS, device and author
// details, dates, edit history, comments, embedded thumbnails, and anything
// else the file carries that its content does not need.
//
// It works from the bytes of the file, never from its name. Each format has an
// allow-list of structures that are kept; everything else is dropped and
// reported. Input that cannot be parsed is refused, never passed through.
// Audio, video and image pixel data are copied byte for byte, so the content
// a viewer or listener sees does not change.
//
// Clean returns the cleaned bytes and a Report that says what was removed and
// what was kept on purpose. Inspect returns only the Report.
package clean

import (
	"context"
	"errors"
	"fmt"
)

// Format names a file format this package recognises.
type Format string

// The formats handled in v0.2.0.
const (
	FormatJPEG  Format = "JPEG"
	FormatPNG   Format = "PNG"
	FormatGIF   Format = "GIF"
	FormatWebP  Format = "WEBP"
	FormatBMP   Format = "BMP"
	FormatPNM   Format = "PNM"
	FormatSVG   Format = "SVG"
	FormatSVGZ  Format = "SVGZ"
	FormatMP4   Format = "MP4"
	FormatMOV   Format = "MOV"
	FormatM4A   Format = "M4A"
	FormatM4V   Format = "M4V"
	FormatM4B   Format = "M4B"
	Format3GP   Format = "3GP"
	FormatF4V   Format = "F4V"
	FormatMP3   Format = "MP3"
	FormatAAC   Format = "AAC"
	FormatWAV   Format = "WAV"
	FormatAVI   Format = "AVI"
	FormatASF   Format = "ASF"
	FormatAIFF  Format = "AIFF"
	FormatFLAC  Format = "FLAC"
	FormatZIP   Format = "ZIP"
	FormatODF   Format = "ODF"
	FormatEPUB  Format = "EPUB"
	FormatGZIP  Format = "GZIP"
	FormatTARGZ Format = "TAR.GZ"
	// Office Open XML documents: the ZIP cleaner reports them under these names.
	FormatDOCX Format = "DOCX"
	FormatDOCM Format = "DOCM"
	FormatDOTX Format = "DOTX"
	FormatXLSX Format = "XLSX"
	FormatXLSM Format = "XLSM"
	FormatXLTX Format = "XLTX"
	FormatPPTX Format = "PPTX"
	FormatPPTM Format = "PPTM"
	FormatPPSX Format = "PPSX"
	FormatPOTX Format = "POTX"

	FormatTorrent Format = "TORRENT"
	FormatTAR     Format = "TAR"
	FormatXML     Format = "XML"
	FormatCSS     Format = "CSS"
	FormatJP2     Format = "JP2"
	FormatJ2K     Format = "J2K"
	FormatJXL     Format = "JPEG XL"
	FormatPDF     Format = "PDF"
	FormatMKV     Format = "MKV"
	FormatMKA     Format = "MKA"
	FormatWebM    Format = "WEBM"
	FormatOGG     Format = "OGG"
	FormatTIFF    Format = "TIFF"
	FormatPSD     Format = "PSD"
	FormatHEIC    Format = "HEIC"
	FormatAVIF    Format = "AVIF"
	FormatCR3     Format = "CR3"
)

// Kind says what a removed or kept item is. The values are stable: callers may
// store them and show them to people.
type Kind string

// The kinds of finding.
const (
	KindGPS          Kind = "gps"
	KindDevice       Kind = "device"
	KindAuthor       Kind = "author"
	KindDates        Kind = "dates"
	KindSoftware     Kind = "software"
	KindComment      Kind = "comment"
	KindThumbnail    Kind = "thumbnail"
	KindHistory      Kind = "history"
	KindTags         Kind = "tags"
	KindProvenance   Kind = "provenance"
	KindAttachment   Kind = "attachment"
	KindScript       Kind = "script"
	KindUnknownBlock Kind = "unknown_block"
	KindCoverArt     Kind = "cover_art"
	KindXMP          Kind = "xmp"
	KindIPTC         Kind = "iptc"
	KindUserData     Kind = "user_data"
	KindTrailing     Kind = "trailing_data"
	KindPadding      Kind = "padding"
	KindEncoder      Kind = "encoder_text"
	KindColorProfile Kind = "color_profile"
	KindOrientation  Kind = "orientation"
	KindStructure    Kind = "structure"
	KindSignature    Kind = "signature"
	KindHidden       Kind = "hidden_content"
	KindAuxiliary    Kind = "auxiliary_image"
)

// Finding is one group of items of one kind in one place in the file.
type Finding struct {
	Kind     Kind
	Location string
	Count    int
	// Value is the removed text. It is set only when Options.IncludeValues is
	// true, because it is private data.
	Value string
}

// Report lists what Clean removed and what it kept on purpose. Nothing is left
// behind silently: a structure is either removed (and listed) or kept (and
// listed).
type Report struct {
	Format  Format
	Removed []Finding
	Kept    []Finding
}

// Result is a cleaned file.
type Result struct {
	Data   []byte
	Format Format
	Report Report
}

// Options control a Clean or Inspect call. The zero value is a safe default:
// every limit uses its default, colour profiles are kept, and hidden content
// (comments, notes, tracked changes, hidden sheets) is kept and reported.
type Options struct {
	// MaxInputBytes caps the size of the input. Zero means 256 MiB.
	MaxInputBytes int64
	// MaxDecompressedBytes caps decompressed data (SVGZ). Zero means 64 MiB.
	MaxDecompressedBytes int64
	// MaxEntries caps the number of boxes, chunks, segments, or entries a
	// parser will walk. Zero means 100000.
	MaxEntries int
	// MaxDepth caps nesting depth. Zero means 32.
	MaxDepth int
	// MaxPixels caps the pixel count of an image. Zero means 100 million.
	MaxPixels int64

	// DropColorProfile removes embedded ICC profiles. By default they are kept,
	// because without them some colours display differently.
	DropColorProfile bool
	// RemoveHiddenContent removes comments, notes, tracked changes and hidden
	// sheets, slides or text. These change what a document shows, so by default
	// they are kept and listed under Kept.
	RemoveHiddenContent bool
	// IncludeValues puts the removed text into Finding.Value. Off by default
	// because the values are private data.
	IncludeValues bool
}

// Error sentinels. Use errors.Is to test them; the wrapped message says only
// what structure failed, never the bytes of the file.
var (
	// ErrUnsupported means the bytes are not a format this package handles.
	ErrUnsupported = errors.New("clean: unsupported format")
	// ErrMalformed means the file claims a format but its structure is broken.
	ErrMalformed = errors.New("clean: malformed file")
	// ErrEncrypted means the content is encrypted and cannot be checked.
	ErrEncrypted = errors.New("clean: encrypted content")
	// ErrLimit means the file exceeds one of the Options limits.
	ErrLimit = errors.New("clean: limit exceeded")
)

// Clean checks data, removes hidden data and returns the cleaned file with a
// report. The input is never modified. An error means nothing is returned:
// data that cannot be cleaned completely is refused.
func Clean(ctx context.Context, data []byte, opts Options) (res Result, err error) {
	defer func() {
		// A hostile file that finds a bug must not stop the program that called. The
		// file is refused, and the tests let the panic through so the bug is seen.
		if r := recover(); r != nil {
			if panicsEscape {
				panic(r)
			}
			res, err = Result{}, fmt.Errorf("%w: internal error while reading the file", ErrMalformed)
		}
	}()
	o := opts.withDefaults()
	if int64(len(data)) > o.MaxInputBytes {
		return Result{}, fmt.Errorf("%w: input is %d bytes, limit is %d", ErrLimit, len(data), o.MaxInputBytes)
	}
	data, converted := decodeUTF16Text(data)
	j := newJob(ctx, o, "")
	j.shared.input, j.shared.probe.input = int64(len(data)), int64(len(data))
	format, err := detect(j, data)
	if err != nil {
		return Result{}, err
	}
	j.format = format
	if converted {
		j.keep(KindStructure, "UTF-16 text converted to UTF-8 (the encoding declaration is rewritten)", 1)
	}
	out, err := runFormat(j, data)
	if err != nil {
		return Result{}, err
	}
	if j.shared.limit != nil {
		return Result{}, j.shared.limit
	}
	if err := ctx.Err(); err != nil {
		// A cleaner that did not notice the deadline must not report success after it.
		return Result{}, err
	}
	res = Result{Data: out, Format: j.format, Report: j.report()}
	return res, nil
}

// panicsEscape is set by the tests, so that a panic fails them.
var panicsEscape = false

// Inspect reports what Clean would remove and keep, without returning the
// cleaned bytes.
func Inspect(ctx context.Context, data []byte, opts Options) (Report, error) {
	res, err := Clean(ctx, data, opts)
	if err != nil {
		return Report{}, err
	}
	return res.Report, nil
}

// withDefaults fills in the zero limits. Each default is far above what a
// normal file needs and low enough that a hostile file cannot exhaust memory.
func (o Options) withDefaults() Options {
	if o.MaxInputBytes <= 0 {
		o.MaxInputBytes = 256 << 20
	}
	if o.MaxDecompressedBytes <= 0 {
		o.MaxDecompressedBytes = 64 << 20
	}
	if o.MaxEntries <= 0 {
		o.MaxEntries = 100000
	}
	if o.MaxDepth <= 0 {
		o.MaxDepth = 32
	}
	if o.MaxPixels <= 0 {
		o.MaxPixels = 100_000_000
	}
	return o
}
