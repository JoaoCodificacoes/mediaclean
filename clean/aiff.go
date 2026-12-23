package clean

import (
	"encoding/binary"
	"fmt"
)

// aiffChunk is one chunk of an IFF FORM: a four-letter id and its data. IFF
// chunks are big-endian and padded to an even length.
type aiffChunk struct {
	id   string
	body []byte
}

// readAIFFChunks splits the payload of a FORM into chunks, checking every size
// against the payload.
func readAIFFChunks(j *job, payload []byte) ([]aiffChunk, error) {
	var chunks []aiffChunk
	pos := 0
	for pos < len(payload) {
		if err := j.tick(); err != nil {
			return nil, err
		}
		if len(payload)-pos < 8 {
			return nil, fmt.Errorf("%w: short AIFF chunk header", ErrMalformed)
		}
		n := int(be32(payload, pos+4))
		if n < 0 || n > len(payload)-pos-8 {
			return nil, fmt.Errorf("%w: AIFF chunk size is wrong", ErrMalformed)
		}
		chunks = append(chunks, aiffChunk{id: string(payload[pos : pos+4]), body: payload[pos+8 : pos+8+n]})
		pos += 8 + n + n%2
	}
	return chunks, nil
}

// appendAIFFChunk writes one chunk, padded to an even length.
func appendAIFFChunk(out []byte, id string, body []byte) []byte {
	out = append(out, id...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(body)))
	out = append(out, body...)
	if len(body)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

// cleanAIFF rebuilds an AIFF or AIFF-C file. The common and sound chunks and the
// markers and instruments are copied unchanged. Names, authors, annotations,
// comments with dates, ID3 tags and application chunks are dropped. Bytes after
// the FORM are dropped.
// aifcKnownCompression lists the AIFC compression types accepted in v0.2.0. A
// type is listed only when a corpus file of that type decodes with ffmpeg and
// its packets survive cleaning unchanged. Other types are refused.
var aifcKnownCompression = map[string]bool{
	"NONE": true, "twos": true, "sowt": true, "raw ": true,
	"fl32": true, "FL32": true, "ulaw": true, "ULAW": true, "alaw": true, "ALAW": true,
	"G726": true,
}

func cleanAIFF(j *job, data []byte) ([]byte, error) {
	if len(data) < 12 || string(data[0:4]) != "FORM" {
		return nil, fmt.Errorf("%w: missing FORM header", ErrMalformed)
	}
	formSize := int(be32(data, 4)) + 8
	if formSize < 12 || formSize > len(data) {
		return nil, fmt.Errorf("%w: FORM size does not match the file", ErrMalformed)
	}
	if formSize < len(data) {
		j.remove(KindTrailing, "after the FORM", len(data)-formSize)
	}
	form := string(data[8:12])
	chunks, err := readAIFFChunks(j, data[12:formSize])
	if err != nil {
		return nil, err
	}
	var body []byte
	sawCommon, sawSound := false, false
	for _, c := range chunks {
		switch c.id {
		case "COMM":
			sawCommon = true
			// An AIFC sound in a compression type we do not list cannot be checked
			// by decoding the output, so it is refused rather than passed through.
			if form == "AIFC" && len(c.body) >= 22 {
				if comp := string(c.body[18:22]); !aifcKnownCompression[comp] {
					return nil, fmt.Errorf("%w: AIFC compression %q", ErrUnsupported, comp)
				}
			}
			// The fields a player reads are fixed. An AIFC then has a name of the
			// compression as free text, which is written empty.
			comm := c.body
			if form == "AIFC" && len(comm) >= 22 {
				if len(comm) > 23 && comm[22] != 0 {
					j.remove(KindComment, "AIFC compression name", 1)
				}
				comm = append(comm[:22:22], 0, 0)
			} else if len(comm) > 18 {
				j.remove(KindUnknownBlock, "after the AIFF COMM fields", len(comm)-18)
				comm = comm[:18]
			}
			body = appendAIFFChunk(body, c.id, comm)
		case "SSND":
			sawSound = true
			body = appendAIFFChunk(body, c.id, c.body)
		case "MARK":
			marks, err := scrubMARK(j, c.body)
			if err != nil {
				return nil, err
			}
			body = appendAIFFChunk(body, c.id, marks)
		case "INST", "FVER", "CHAN":
			body = appendAIFFChunk(body, c.id, c.body)
		case "NAME":
			j.remove(KindComment, "AIFF NAME text", 1)
		case "AUTH", "(c) ":
			j.remove(KindAuthor, "AIFF "+c.id+" text", 1)
		case "ANNO":
			j.remove(KindComment, "AIFF ANNO annotation", 1)
		case "COMT":
			j.remove(KindDates, "AIFF COMT comments with dates", 1)
		case "ID3 ":
			j.remove(KindTags, "AIFF ID3 chunk", 1)
		case "APPL":
			j.remove(KindProvenance, "AIFF APPL application chunk", 1)
		default:
			j.remove(KindUnknownBlock, "AIFF chunk "+c.id, 1)
		}
	}
	if !sawCommon || !sawSound {
		return nil, fmt.Errorf("%w: AIFF has no COMM or SSND chunk", ErrMalformed)
	}
	out := make([]byte, 0, len(body)+12)
	out = append(out, "FORM"...)
	out = binary.BigEndian.AppendUint32(out, uint32(4+len(body)))
	out = append(out, form...)
	j.keep(KindStructure, "AIFF COMM and SSND chunks", 1)
	return append(out, body...), nil
}

// scrubMARK keeps the marker ids and positions, which INST loops refer to, and
// empties the marker names, which are text. Each name is a Pascal string padded
// to an even length; an empty one is two zero bytes.
func scrubMARK(j *job, body []byte) ([]byte, error) {
	if len(body) < 2 {
		return nil, fmt.Errorf("%w: short AIFF MARK chunk", ErrMalformed)
	}
	n := int(binary.BigEndian.Uint16(body[0:2]))
	out := []byte{body[0], body[1]}
	pos := 2
	for i := 0; i < n; i++ {
		if pos+7 > len(body) {
			return nil, fmt.Errorf("%w: AIFF MARK table runs past the chunk", ErrMalformed)
		}
		nameLen := int(body[pos+6])
		padded := 1 + nameLen
		if padded%2 == 1 {
			padded++
		}
		end := pos + 6 + padded
		if end > len(body) {
			return nil, fmt.Errorf("%w: AIFF MARK name runs past the chunk", ErrMalformed)
		}
		out = append(out, body[pos:pos+6]...)
		out = append(out, 0, 0)
		if nameLen > 0 {
			j.remove(KindComment, "AIFF MARK name", 1)
		}
		pos = end
	}
	if pos < len(body) {
		j.remove(KindTrailing, "after the AIFF MARK table", len(body)-pos)
	}
	return out, nil
}
