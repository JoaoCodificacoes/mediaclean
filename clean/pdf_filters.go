package clean

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
)

// Stream filters the cleaner must look inside: object streams, cross-reference
// streams, content streams and ICC profiles. Image data is never decoded, so
// DCT stays with the JPEG cleaner. Output size is charged to the job's
// decompression budget, so a bomb stops at Options.MaxDecompressedBytes.

// pdfFilterStep is one filter of a chain with its decode parameters.
type pdfFilterStep struct {
	name  pdfName
	parms *pdfDict
}

// pdfFilterChain reads the Filter and DecodeParms entries of a stream dictionary.
// The chain is empty when the stream is not filtered.
func pdfFilterChain(d *pdfDict) ([]pdfFilterStep, error) {
	fv, ok := d.get("Filter")
	if !ok {
		return nil, nil
	}
	var names []pdfName
	switch f := fv.(type) {
	case pdfName:
		names = []pdfName{f}
	case pdfArray:
		for _, e := range f {
			n, ok := e.(pdfName)
			if !ok {
				return nil, fmt.Errorf("%w: filter entry is not a name", ErrMalformed)
			}
			names = append(names, n)
		}
	default:
		return nil, fmt.Errorf("%w: filter is not a name or array", ErrMalformed)
	}
	var parms []pdfObj
	pv, _ := d.get("DecodeParms")
	switch p := pv.(type) {
	case *pdfDict:
		parms = []pdfObj{p}
	case pdfArray:
		parms = p
	}
	steps := make([]pdfFilterStep, len(names))
	for i, n := range names {
		steps[i].name = n
		if i < len(parms) {
			steps[i].parms = dictOf(parms[i])
		}
	}
	return steps, nil
}

// pdfDecodeStream decodes raw through every filter in the chain. Image codecs
// (DCT, JPX, JBIG2, CCITT) are refused here: callers that need them handle
// them before calling this.
func pdfDecodeStream(j *job, d *pdfDict, raw []byte) ([]byte, error) {
	steps, err := pdfFilterChain(d)
	if err != nil {
		return nil, err
	}
	data := raw
	for _, s := range steps {
		data, err = pdfDecodeStep(j, s, data)
		if err != nil {
			return nil, err
		}
	}
	return data, nil
}

// pdfDecodeStep applies one filter.
func pdfDecodeStep(j *job, s pdfFilterStep, in []byte) ([]byte, error) {
	if j.shared.limit != nil {
		return nil, j.shared.limit
	}
	// Each decoder stops one step past what the call may still decompress, and the
	// charge below then refuses the file.
	left := j.opts.MaxDecompressedBytes - j.shared.decompressed
	var out []byte
	var err error
	switch s.name {
	case "FlateDecode", "Fl":
		out, err = pdfInflate(j, in) // charges what it reads
		if err != nil {
			return nil, err
		}
		return pdfPredict(s.parms, out)
	case "LZWDecode", "LZW":
		early := 1
		if s.parms != nil {
			if v, ok := s.parms.int("EarlyChange"); ok {
				early = pdfClamp(v)
			}
		}
		out, err = pdfLZW(in, early, left)
		if err == nil && int64(len(out)) <= left {
			out, err = pdfPredict(s.parms, out)
		}
	case "ASCII85Decode", "A85":
		out, err = pdfASCII85(in, left)
	case "ASCIIHexDecode", "AHx":
		out, err = pdfASCIIHex(in)
	case "RunLengthDecode", "RL":
		out = pdfRunLength(in, left)
	case "Crypt":
		out = in
	default:
		return nil, fmt.Errorf("%w: filter %s cannot be read", ErrUnsupported, s.name)
	}
	if err != nil {
		return nil, err
	}
	if err := j.addDecompressed(int64(len(out))); err != nil {
		return nil, err
	}
	return out, nil
}

// pdfInflate inflates zlib data. A stream cut short (or with a damaged
// checksum after complete data) keeps what was read: many producers write
// such files and their viewers show them. The bytes read are charged to the job.
func pdfInflate(j *job, in []byte) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(in))
	var r io.Reader
	if err != nil {
		// Some writers omit the zlib header; try raw deflate.
		r = flate.NewReader(bytes.NewReader(in))
	} else {
		r = zr
	}
	out, err := j.readDecompressed(r)
	if err := j.stopped(); err != nil {
		return nil, err
	}
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !isFlateChecksum(err) {
		if len(out) == 0 {
			return nil, fmt.Errorf("%w: bad Flate stream", ErrMalformed)
		}
	}
	return out, nil
}

func isFlateChecksum(err error) bool {
	return errors.Is(err, zlib.ErrChecksum) || errors.Is(err, zlib.ErrHeader)
}

// pdfPredict undoes a PNG (10 to 15) or TIFF (2) predictor from DecodeParms.
func pdfPredict(parms *pdfDict, data []byte) ([]byte, error) {
	if parms == nil {
		return data, nil
	}
	pred, ok := parms.int("Predictor")
	if !ok || pred <= 1 {
		return data, nil
	}
	colors, _ := parms.int("Colors")
	bpc, _ := parms.int("BitsPerComponent")
	cols, _ := parms.int("Columns")
	if colors == 0 {
		colors = 1
	}
	if bpc == 0 {
		bpc = 8
	}
	if cols == 0 {
		cols = 1
	}
	if colors < 1 || colors > 32 || cols < 1 || cols > 1<<24 || (bpc != 1 && bpc != 2 && bpc != 4 && bpc != 8 && bpc != 16) {
		return nil, fmt.Errorf("%w: predictor parameters out of range", ErrMalformed)
	}
	rowBytes := int((colors*bpc*cols + 7) / 8)
	bpp := int((colors*bpc + 7) / 8)
	// A row longer than the data is one short row; capping keeps the rows from
	// allocating far more memory than the input holds.
	if rowBytes > len(data) {
		rowBytes = len(data)
	}
	if rowBytes < 1 {
		return data, nil
	}
	if pred == 2 {
		if bpc != 8 {
			return nil, fmt.Errorf("%w: TIFF predictor with %d bits", ErrUnsupported, bpc)
		}
		out := append([]byte(nil), data...)
		for row := 0; row+rowBytes <= len(out); row += rowBytes {
			for i := bpp; i < rowBytes; i++ {
				out[row+i] += out[row+i-bpp]
			}
		}
		return out, nil
	}
	if pred < 10 {
		return nil, fmt.Errorf("%w: predictor %d", ErrUnsupported, pred)
	}
	// PNG predictors: each row starts with a filter type byte.
	rows := (len(data) + rowBytes) / (rowBytes + 1)
	out := make([]byte, 0, rows*rowBytes)
	prev := make([]byte, rowBytes)
	for pos := 0; pos < len(data); {
		ft := data[pos]
		pos++
		row := make([]byte, rowBytes)
		n := copy(row, data[pos:])
		pos += rowBytes
		if n < rowBytes {
			// A short last row is kept as far as it goes.
			row = row[:n]
			if ft > 4 {
				return nil, fmt.Errorf("%w: PNG filter type %d", ErrMalformed, ft)
			}
		}
		if err := pngUnfilter(ft, row, prev, bpp); err != nil {
			return nil, err
		}
		out = append(out, row...)
		copy(prev, row)
		if n < rowBytes {
			break
		}
	}
	return out, nil
}

// pngUnfilter reverses one PNG row filter in place. prev is the previous
// unfiltered row (zeros for the first row).
func pngUnfilter(ft byte, row, prev []byte, bpp int) error {
	switch ft {
	case 0:
	case 1:
		for i := bpp; i < len(row); i++ {
			row[i] += row[i-bpp]
		}
	case 2:
		for i := range row {
			row[i] += prev[i]
		}
	case 3:
		for i := range row {
			var left byte
			if i >= bpp {
				left = row[i-bpp]
			}
			row[i] += byte((int(left) + int(prev[i])) / 2)
		}
	case 4:
		for i := range row {
			var a, c byte
			if i >= bpp {
				a = row[i-bpp]
				c = prev[i-bpp]
			}
			row[i] += paeth(a, prev[i], c)
		}
	default:
		return fmt.Errorf("%w: PNG filter type %d", ErrMalformed, ft)
	}
	return nil
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	switch {
	case pa <= pb && pa <= pc:
		return a
	case pb <= pc:
		return b
	}
	return c
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// pdfLZW decodes LZW with 9 to 12 bit codes. early is the EarlyChange value. It stops
// when the output is longer than limit.
func pdfLZW(in []byte, early int, limit int64) ([]byte, error) {
	type entry struct {
		prefix int
		b      byte
		length int
	}
	table := make([]entry, 258, 4096)
	for i := 0; i < 256; i++ {
		table[i] = entry{prefix: -1, b: byte(i), length: 1}
	}
	var out []byte
	width := 9
	var bitBuf uint32
	nbits := 0
	pos := 0
	prev := -1
	for {
		for nbits < width {
			if pos >= len(in) {
				return out, nil
			}
			bitBuf = bitBuf<<8 | uint32(in[pos])
			pos++
			nbits += 8
		}
		code := int(bitBuf>>(nbits-width)) & (1<<width - 1)
		nbits -= width
		switch {
		case code == 256:
			table = table[:258]
			width = 9
			prev = -1
			continue
		case code == 257:
			return out, nil
		}
		var first byte
		if code < len(table) {
			// emit the string for code
			n := table[code].length
			start := len(out)
			out = append(out, make([]byte, n)...)
			c := code
			for k := n - 1; k >= 0; k-- {
				out[start+k] = table[c].b
				c = table[c].prefix
			}
			first = out[start]
		} else if code == len(table) && prev >= 0 {
			// the KwKwK case: the new string is prev's string plus its first byte
			n := table[prev].length
			start := len(out)
			out = append(out, make([]byte, n+1)...)
			c := prev
			for k := n - 1; k >= 0; k-- {
				out[start+k] = table[c].b
				c = table[c].prefix
			}
			out[start+n] = out[start]
			first = out[start]
		} else {
			return nil, fmt.Errorf("%w: LZW code out of range", ErrMalformed)
		}
		if prev >= 0 && len(table) < 4096 {
			table = append(table, entry{prefix: prev, b: first, length: table[prev].length + 1})
		}
		prev = code
		if len(table)+early >= 1<<width && width < 12 {
			width++
		}
		if int64(len(out)) > limit {
			return out, nil
		}
	}
}

// pdfASCII85 decodes ASCII base-85 up to the ~> end marker. It stops when the output is
// longer than limit: one "z" stands for four bytes.
func pdfASCII85(in []byte, limit int64) ([]byte, error) {
	var out []byte
	var group [5]byte
	n := 0
	for i := 0; i < len(in) && int64(len(out)) <= limit; i++ {
		c := in[i]
		switch {
		case pdfWhite(c):
			continue
		case c == '~':
			goto flush
		case c == 'z' && n == 0:
			out = append(out, 0, 0, 0, 0)
			continue
		case c < '!' || c > 'u':
			return nil, fmt.Errorf("%w: bad ASCII85 character", ErrMalformed)
		}
		group[n] = c - '!'
		n++
		if n == 5 {
			var v uint32
			for _, g := range group {
				v = v*85 + uint32(g)
			}
			out = append(out, byte(v>>24), byte(v>>16), byte(v>>8), byte(v))
			n = 0
		}
	}
flush:
	if n > 1 {
		for k := n; k < 5; k++ {
			group[k] = 84
		}
		var v uint32
		for _, g := range group {
			v = v*85 + uint32(g)
		}
		b := []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
		out = append(out, b[:n-1]...)
	}
	return out, nil
}

// pdfASCIIHex decodes hexadecimal text up to the > end marker.
func pdfASCIIHex(in []byte) ([]byte, error) {
	var out []byte
	hi, have := byte(0), false
	for _, c := range in {
		if c == '>' {
			break
		}
		if pdfWhite(c) {
			continue
		}
		v, ok := hexVal(c)
		if !ok {
			return nil, fmt.Errorf("%w: bad ASCIIHex character", ErrMalformed)
		}
		if have {
			out = append(out, hi<<4|v)
			have = false
		} else {
			hi, have = v, true
		}
	}
	if have {
		out = append(out, hi<<4)
	}
	return out, nil
}

// pdfRunLength decodes RunLength data up to the 128 end marker. It stops when the
// output is longer than limit: two bytes can stand for 128.
func pdfRunLength(in []byte, limit int64) []byte {
	var out []byte
	for i := 0; i < len(in) && int64(len(out)) <= limit; {
		n := in[i]
		i++
		switch {
		case n == 128:
			return out
		case n < 128:
			end := i + int(n) + 1
			if end > len(in) {
				return out
			}
			out = append(out, in[i:end]...)
			i = end
		default:
			if i >= len(in) {
				return out
			}
			for k := 0; k < 257-int(n); k++ {
				out = append(out, in[i])
			}
			i++
		}
	}
	return out
}

// pdfFlate compresses data with zlib at the best level. Go's compressor is
// deterministic, so the same input always gives the same bytes.
func pdfFlate(j *job, data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	if err != nil {
		return nil, err
	}
	if err := j.compress(zw, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
