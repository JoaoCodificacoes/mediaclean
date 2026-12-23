package clean

import (
	"encoding/binary"
	"fmt"
)

// cleanWAV rebuilds a RIFF/WAVE file. The format, sample data and the timing
// and loop chunks are copied byte for byte. Broadcast metadata (bext, iXML),
// INFO and adtl lists, ID3 tags, padding and unknown chunks are dropped. Bytes
// after the RIFF container are dropped. RF64 files are refused.
func cleanWAV(j *job, data []byte) ([]byte, error) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, fmt.Errorf("%w: missing WAVE header", ErrMalformed)
	}
	riffSize := int(le32(data, 4)) + 8
	if riffSize < 12 || riffSize > len(data) {
		return nil, fmt.Errorf("%w: RIFF size does not match the file", ErrMalformed)
	}
	if riffSize < len(data) {
		j.remove(KindTrailing, "after the RIFF container", len(data)-riffSize)
	}
	chunks, err := readRIFFChunks(j, data[12:riffSize])
	if err != nil {
		return nil, err
	}
	var body []byte
	sawFmt, sawData := false, false
	for _, c := range chunks {
		switch c.typ {
		case "fmt ":
			sawFmt = true
			body = appendRIFFChunk(body, c.typ, c.body)
		case "data":
			sawData = true
			body = appendRIFFChunk(body, c.typ, c.body)
		case "fact", "cue ", "smpl", "inst", "ds64", "chna":
			if c.typ == "ds64" {
				return nil, fmt.Errorf("%w: RF64 files are not supported", ErrUnsupported)
			}
			if c.typ == "chna" {
				// chna maps tracks to channels for multichannel playback. Its ids
				// only point at the ADM XML, which is removed; they name no person.
				j.keep(KindStructure, "WAV chna channel allocation (playback routing)", 1)
			}
			body = appendRIFFChunk(body, c.typ, c.body)
		case "LIST":
			wavList(j, c.body)
		case "bext":
			j.remove(KindProvenance, "bext broadcast description and origin", 1)
		case "iXML", "axml":
			j.remove(KindProvenance, "WAV "+c.typ+" XML metadata", 1)
		case "id3 ", "ID3 ":
			j.remove(KindTags, "WAV ID3 chunk", 1)
		case "junk", "JUNK", "PAD ":
			j.remove(KindPadding, "WAV "+c.typ+" padding", 1)
		default:
			j.remove(KindUnknownBlock, "WAV chunk "+c.typ, 1)
		}
	}
	if !sawFmt || !sawData {
		return nil, fmt.Errorf("%w: WAVE has no fmt or data chunk", ErrMalformed)
	}
	out := make([]byte, 0, len(body)+12)
	out = append(out, "RIFF"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(4+len(body)))
	out = append(out, "WAVE"...)
	j.keep(KindStructure, "WAVE fmt and data chunks", 1)
	return append(out, body...), nil
}

// wavList handles a LIST chunk. INFO lists hold tags such as artist, software
// and comments, and adtl lists hold labels and notes. Both are removed and
// listed by item. Any other list type is removed as unknown.
func wavList(j *job, list []byte) {
	if len(list) < 4 {
		j.remove(KindUnknownBlock, "WAV LIST chunk too short", 1)
		return
	}
	switch string(list[:4]) {
	case "INFO":
		items, _ := readRIFFChunks(j, list[4:])
		for _, it := range items {
			j.remove(infoKind(it.typ), "WAV LIST INFO "+it.typ, 1)
		}
	case "adtl":
		items, _ := readRIFFChunks(j, list[4:])
		for range items {
			j.remove(KindComment, "WAV LIST adtl label or note", 1)
		}
	default:
		j.remove(KindUnknownBlock, "WAV LIST of unknown type", 1)
	}
}

// infoKind maps a RIFF INFO item id to the kind of data it holds.
func infoKind(id string) Kind {
	switch id {
	case "IART", "ICMS", "ICPY", "IENG", "IPRD", "ITCH":
		return KindAuthor
	case "ICRD", "IDIT":
		return KindDates
	case "ISFT", "ISRC", "ISRF":
		return KindSoftware
	case "ICMT", "IKEY", "INAM", "ISBJ", "IGNR", "IPRO":
		return KindComment
	}
	return KindUserData
}
