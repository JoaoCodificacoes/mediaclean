package clean

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
)

// gzipOSUnknown is the OS byte gzip writers use when the platform is not
// recorded. The output always carries it.
const gzipOSUnknown = 255

// cleanGzip rewrites a gzip file as one member with a fixed header. The original
// file name, comment, modification time, extra field and platform byte are
// removed and reported, and so are bytes after the last member. Several members
// are read as one stream and written as one. The content is cleaned as a file of
// its own (a .svgz, a .tar.gz, or any other known format); content of an unknown
// type refuses the file, because the gzip layer would otherwise hide it.
func cleanGzip(j *job, data []byte) ([]byte, error) {
	inner, err := gzipInflateMembers(j, data)
	if err != nil {
		return nil, err
	}
	cleaned, sub, err := cleanEmbedded(j, inner)
	if errors.Is(err, ErrUnsupported) {
		return nil, fmt.Errorf("%w: gzip content is not a known format", ErrUnsupported)
	}
	if err != nil {
		return nil, err
	}
	j.absorb(sub)
	return gzipWrite(cleaned)
}

// gzipInflateMembers reads every member of a gzip file and returns the bytes of
// their content. It reports the header fields it drops and the bytes after the
// last member. The decompressed total is charged to the call's limit.
func gzipInflateMembers(j *job, data []byte) ([]byte, error) {
	var out []byte
	rest := data
	for {
		if err := j.tick(); err != nil {
			return nil, err
		}
		br := bytes.NewReader(rest)
		zr, err := gzip.NewReader(br)
		if err != nil {
			return nil, fmt.Errorf("%w: bad gzip header", ErrMalformed)
		}
		zr.Multistream(false)
		reportGzipHeader(j, zr.Header)
		body, err := io.ReadAll(io.LimitReader(zr, j.opts.MaxDecompressedBytes+1))
		if err != nil {
			return nil, fmt.Errorf("%w: bad gzip stream", ErrMalformed)
		}
		if int64(len(body)) > j.opts.MaxDecompressedBytes {
			return nil, fmt.Errorf("%w: decompressed size exceeds %d bytes", ErrLimit, j.opts.MaxDecompressedBytes)
		}
		if err := j.addDecompressed(int64(len(body))); err != nil {
			return nil, err
		}
		out = append(out, body...)
		rest = rest[len(rest)-br.Len():]
		if len(rest) < 2 || rest[0] != 0x1F || rest[1] != 0x8B {
			break
		}
	}
	if len(rest) > 0 {
		j.remove(KindTrailing, "bytes after the gzip members", len(rest))
	}
	return out, nil
}

// reportGzipHeader lists the header fields of one member that the output drops.
func reportGzipHeader(j *job, h gzip.Header) {
	if h.Name != "" {
		j.remove(KindProvenance, "gzip original file name", 1)
	}
	if h.Comment != "" {
		j.remove(KindComment, "gzip comment", 1)
	}
	if !h.ModTime.IsZero() {
		j.remove(KindDates, "gzip modification time", 1)
	}
	if h.OS != gzipOSUnknown {
		j.remove(KindDevice, "gzip platform byte", 1)
	}
	if len(h.Extra) > 0 {
		j.remove(KindUnknownBlock, "gzip extra field", 1)
	}
}

// gzipWrite compresses plain as one member with an empty name, a zero time and
// the unknown platform byte. Go's compressor is deterministic.
func gzipWrite(plain []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	zw.Header = gzip.Header{OS: gzipOSUnknown}
	if _, err := zw.Write(plain); err != nil {
		return nil, fmt.Errorf("%w: gzip write failed", ErrMalformed)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("%w: gzip write failed", ErrMalformed)
	}
	return buf.Bytes(), nil
}

// detectGzip names a gzip file by its content: SVGZ when the content is SVG, TAR.GZ
// when it is a TAR archive, and GZIP for any other content. The content must be
// readable within the limits.
func detectGzip(data []byte, o Options) (Format, error) {
	j := newJob(context.Background(), o, FormatGZIP)
	inner, err := gzipInflateMembers(j, data)
	if err != nil {
		return "", err
	}
	switch {
	case isSVGText(inner):
		return FormatSVGZ, nil
	case detectTAR(inner):
		return FormatTARGZ, nil
	}
	return FormatGZIP, nil
}
