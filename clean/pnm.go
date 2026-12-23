package clean

import (
	"bytes"
	"fmt"
	"strconv"
)

// cleanPNM rewrites a Netpbm image (P1 to P7). The header is rebuilt from its
// values, so comments are dropped. Binary raster data (P4, P5, P6, P7) is copied
// byte for byte, and text rasters (P1, P2, P3) are re-emitted as the same
// values. Bytes after the raster are dropped.
func cleanPNM(j *job, data []byte) ([]byte, error) {
	if len(data) < 3 {
		return nil, fmt.Errorf("%w: PNM header is too short", ErrMalformed)
	}
	kind := data[1]
	p := &pnmParser{j: j, data: data, pos: 2}
	switch kind {
	case '7':
		return p.cleanPAM()
	case '1', '2', '3', '4', '5', '6':
		return p.cleanClassic(kind)
	}
	return nil, fmt.Errorf("%w: unknown PNM type", ErrUnsupported)
}

// pnmParser reads header tokens, skipping white space and comments. Comments
// are listed in the job and not copied.
type pnmParser struct {
	j    *job
	data []byte
	pos  int
}

// token returns the next white-space-separated token. Comments that start with
// '#' and run to the end of the line are skipped and counted.
func (p *pnmParser) token() (string, error) {
	for p.pos < len(p.data) {
		if err := p.j.tick(); err != nil {
			return "", err
		}
		c := p.data[p.pos]
		switch {
		case c == '#':
			p.j.remove(KindComment, "PNM comment", 1)
			for p.pos < len(p.data) && p.data[p.pos] != '\n' && p.data[p.pos] != '\r' {
				p.pos++
			}
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			p.pos++
		default:
			start := p.pos
			for p.pos < len(p.data) && !isPNMSpace(p.data[p.pos]) && p.data[p.pos] != '#' {
				p.pos++
			}
			return string(p.data[start:p.pos]), nil
		}
	}
	return "", fmt.Errorf("%w: PNM header ends early", ErrMalformed)
}

// number returns the next token as a non-negative integer no larger than max.
func (p *pnmParser) number(max int64) (int64, error) {
	t, err := p.token()
	if err != nil {
		return 0, err
	}
	v, err := strconv.ParseInt(t, 10, 64)
	if err != nil || v < 0 || v > max {
		return 0, fmt.Errorf("%w: bad PNM number", ErrMalformed)
	}
	return v, nil
}

// isPNMSpace reports the white space bytes that separate PNM tokens.
func isPNMSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

// checkPixels refuses an image larger than the pixel limit.
func (p *pnmParser) checkPixels(w, h int64) error {
	if w <= 0 || h <= 0 || w*h > p.j.opts.MaxPixels {
		return fmt.Errorf("%w: PNM has more than %d pixels", ErrLimit, p.j.opts.MaxPixels)
	}
	return nil
}

// cleanClassic handles P2, P3, P4, P5 and P6: width, height and (for the grey
// and colour types) the maximum value, then the raster. P1 (text bitmap, digits
// may run together without separators) is refused rather than guessed at.
func (p *pnmParser) cleanClassic(kind byte) ([]byte, error) {
	if kind == '1' {
		return nil, fmt.Errorf("%w: PBM text bitmaps are not supported", ErrUnsupported)
	}
	w, err := p.number(1 << 31)
	if err != nil {
		return nil, err
	}
	h, err := p.number(1 << 31)
	if err != nil {
		return nil, err
	}
	if err := p.checkPixels(w, h); err != nil {
		return nil, err
	}
	if kind == '4' {
		out := []byte(fmt.Sprintf("P4\n%d %d\n", w, h))
		return p.binaryRawRaster(out, ((w+7)/8)*h, true)
	}
	maxval, err := p.number(65535)
	if err != nil {
		return nil, err
	}
	samples := int64(1)
	if kind == '3' || kind == '6' {
		samples = 3
	}
	out := []byte(fmt.Sprintf("P%c\n%d %d\n%d\n", kind, w, h, maxval))
	if kind == '2' || kind == '3' {
		return p.asciiRaster(out, w*h*samples)
	}
	bytesPer := int64(1)
	if maxval > 255 {
		bytesPer = 2
	}
	return p.binaryRawRaster(out, w*h*samples*bytesPer, true)
}

// binaryRawRaster copies exactly n bytes of raster after the header. When
// skipSep is set, the single white-space byte that ends the header is consumed
// first; PAM headers end with ENDHDR and a line break that is already read, so
// they pass false. Anything after the raster is dropped and reported.
func (p *pnmParser) binaryRawRaster(out []byte, n int64, skipSep bool) ([]byte, error) {
	if skipSep && p.pos < len(p.data) && isPNMSpace(p.data[p.pos]) {
		p.pos++
	}
	if n < 0 || n > int64(len(p.data)-p.pos) {
		return nil, fmt.Errorf("%w: PNM raster runs past the file", ErrMalformed)
	}
	end := p.pos + int(n)
	if rest := len(p.data) - end; rest > 0 {
		p.j.remove(KindTrailing, "after the PNM raster", rest)
	}
	out = append(out, p.data[p.pos:end]...)
	p.j.keep(KindStructure, "PNM header values and raster", 1)
	return out, nil
}

// asciiRaster re-emits n text samples. Each sample is a token of digits. The
// output has one sample per token, separated by a space.
func (p *pnmParser) asciiRaster(out []byte, n int64) ([]byte, error) {
	if n < 0 || n > int64(len(p.data)) {
		return nil, fmt.Errorf("%w: PNM raster is too large", ErrLimit)
	}
	var vals bytes.Buffer
	for i := int64(0); i < n; i++ {
		t, err := p.token()
		if err != nil {
			return nil, err
		}
		v, err := strconv.ParseInt(t, 10, 64)
		if err != nil || v < 0 {
			return nil, fmt.Errorf("%w: bad PNM sample", ErrMalformed)
		}
		if i > 0 {
			vals.WriteByte(' ')
		}
		vals.WriteString(strconv.FormatInt(v, 10))
	}
	if rest := p.trailingBytes(); rest > 0 {
		p.j.remove(KindTrailing, "after the PNM raster", rest)
	}
	out = append(out, vals.Bytes()...)
	out = append(out, '\n')
	p.j.keep(KindStructure, "PNM header values and raster", 1)
	return out, nil
}

// trailingBytes counts the non-white-space bytes left after the raster. Such
// bytes are not part of the picture and are dropped.
func (p *pnmParser) trailingBytes() int {
	rest := 0
	for p.pos < len(p.data) {
		if !isPNMSpace(p.data[p.pos]) {
			rest++
		}
		p.pos++
	}
	return rest
}

// cleanPAM handles P7 files: a header of "KEYWORD value" lines ending with
// ENDHDR, then a raster of width * height * depth samples. Only the keywords the
// format needs are written back. Comments and other keywords are dropped.
func (p *pnmParser) cleanPAM() ([]byte, error) {
	var width, height, depth, maxval int64
	var tupltype []string
	seenEnd := false
	for !seenEnd {
		line, err := p.line()
		if err != nil {
			return nil, err
		}
		key, value := splitPAMLine(line)
		switch key {
		case "WIDTH":
			width, err = parsePAMInt(value, 1<<31)
		case "HEIGHT":
			height, err = parsePAMInt(value, 1<<31)
		case "DEPTH":
			depth, err = parsePAMInt(value, 1<<16)
		case "MAXVAL":
			maxval, err = parsePAMInt(value, 65535)
		case "TUPLTYPE":
			tupltype = append(tupltype, value)
		case "ENDHDR":
			seenEnd = true
		default:
			p.j.remove(KindUnknownBlock, "PAM header keyword", 1)
		}
		if err != nil {
			return nil, err
		}
	}
	if err := p.checkPixels(width, height); err != nil {
		return nil, err
	}
	if depth <= 0 {
		return nil, fmt.Errorf("%w: PAM depth is missing", ErrMalformed)
	}
	bytesPer := int64(1)
	if maxval > 255 {
		bytesPer = 2
	}
	out := []byte(fmt.Sprintf("P7\nWIDTH %d\nHEIGHT %d\nDEPTH %d\nMAXVAL %d\n", width, height, depth, maxval))
	for _, t := range tupltype {
		out = append(out, "TUPLTYPE "+t+"\n"...)
	}
	out = append(out, "ENDHDR\n"...)
	return p.binaryRawRaster(out, width*height*depth*bytesPer, false)
}

// line returns the next header line without its line break. Comment lines are
// counted and skipped.
func (p *pnmParser) line() (string, error) {
	for p.pos < len(p.data) {
		if err := p.j.tick(); err != nil {
			return "", err
		}
		start := p.pos
		for p.pos < len(p.data) && p.data[p.pos] != '\n' {
			p.pos++
		}
		if p.pos >= len(p.data) {
			return "", fmt.Errorf("%w: PAM header ends early", ErrMalformed)
		}
		text := string(bytes.TrimRight(p.data[start:p.pos], "\r"))
		p.pos++
		if len(text) > 0 && text[0] == '#' {
			p.j.remove(KindComment, "PNM comment", 1)
			continue
		}
		if text == "" {
			continue
		}
		return text, nil
	}
	return "", fmt.Errorf("%w: PAM header ends early", ErrMalformed)
}

// splitPAMLine splits "KEY value" at the first space.
func splitPAMLine(line string) (string, string) {
	for i := 0; i < len(line); i++ {
		if line[i] == ' ' || line[i] == '\t' {
			return line[:i], line[i+1:]
		}
	}
	return line, ""
}

// parsePAMInt reads a non-negative PAM header integer no larger than max.
func parsePAMInt(s string, max int64) (int64, error) {
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 || v > max {
		return 0, fmt.Errorf("%w: bad PAM value", ErrMalformed)
	}
	return v, nil
}
