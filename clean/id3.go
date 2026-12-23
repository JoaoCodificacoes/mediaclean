package clean

import (
	"bytes"
	"fmt"
)

// id3v2Size returns the total size of the ID3v2 tag at the start of data,
// including its header and footer. ok is false when the header is not ID3v2.
func id3v2Size(data []byte) (int, bool) {
	if len(data) < 10 || !bytes.HasPrefix(data, []byte("ID3")) {
		return 0, false
	}
	size := syncsafe(data[6:10])
	total := 10 + size
	if data[3] == 4 && data[5]&0x10 != 0 {
		total += 10 // ID3v2.4 footer
	}
	return total, true
}

// syncsafe decodes a four-byte size whose top bit of each byte is zero.
func syncsafe(b []byte) int {
	return int(b[0]&0x7F)<<21 | int(b[1]&0x7F)<<14 | int(b[2]&0x7F)<<7 | int(b[3]&0x7F)
}

// removeID3v2 lists an ID3v2 tag as removed and says what its frames held. The
// tag is never copied: cover art, comments, authors and dates are all in it,
// and the cleaned audio does not need any of them.
func removeID3v2(j *job, tag []byte) error {
	if len(tag) < 10 {
		return fmt.Errorf("%w: short ID3 tag", ErrMalformed)
	}
	major := tag[3]
	if major != 3 && major != 4 {
		j.remove(KindTags, "ID3v2 tag (version not parsed, whole tag removed)", 1)
		return nil
	}
	flags := tag[5]
	body := tag[10:]
	if major == 4 && flags&0x10 != 0 {
		body = body[:len(body)-10]
	}
	if flags&0x40 != 0 && major == 3 && len(body) >= 4 {
		body = body[4:] // extended header in ID3v2.3 is skipped; its size is not needed
	}
	pos := 0
	for pos+10 <= len(body) {
		if err := j.tick(); err != nil {
			return err
		}
		if body[pos] == 0 {
			break // padding
		}
		id := string(body[pos : pos+4])
		var n int
		if major == 4 {
			n = syncsafe(body[pos+4 : pos+8])
		} else {
			n = int(be32(body, pos+4))
		}
		if n < 0 || pos+10+n > len(body) {
			break
		}
		j.remove(id3FrameKind(id), "ID3v2 frame "+id, 1)
		pos += 10 + n
	}
	return nil
}

// id3FrameKind maps an ID3v2 frame id to the kind it holds.
func id3FrameKind(id string) Kind {
	switch id {
	case "TPE1", "TPE2", "TPE3", "TPE4", "TCOM", "TEXT", "TOPE", "TCOP", "WCOP", "TOWN", "TPUB":
		return KindAuthor
	case "TDRC", "TYER", "TDAT", "TIME", "TDOR", "TORY", "TRDA", "TDEN", "TDRL", "TDTG":
		return KindDates
	case "TENC", "TSSE", "TOOL", "TSOA":
		return KindSoftware
	case "COMM", "USLT", "TIT1", "TIT2", "TIT3":
		return KindComment
	case "APIC", "PIC":
		return KindCoverArt
	case "GEOB", "PRIV", "UFID", "TXXX", "WXXX", "WOAR", "WOAF", "WOAS", "WORS", "WPAY", "WCOM":
		return KindProvenance
	}
	return KindTags
}

// removeTail lists the tags that can follow the audio frames: an ID3v1 block
// (128 bytes starting with "TAG"), an APEv2 tag and a Lyrics3v2 block. It returns
// the offset where the audio ends.
func removeTail(j *job, data []byte, start int) int {
	return removeTailAfter(j, data, start, start)
}

// removeTailAfter is removeTail for a file whose audio ends at floor: a tag is
// looked for only after floor, so bytes of the audio that look like a tag are
// never cut.
func removeTailAfter(j *job, data []byte, start, floor int) int {
	end := len(data)
	if end-floor >= 128 && string(data[end-128:end-125]) == "TAG" {
		j.remove(KindTags, "ID3v1 tag", 1)
		end -= 128
	}
	if end-floor >= 32 && string(data[end-32:end-24]) == "APETAGEX" {
		// The footer size counts the items and the footer, not a header. A
		// header is present when bit 31 of the footer flags is set.
		size := int(le32(data, end-32+12))
		if le32(data, end-32+20)&(1<<31) != 0 {
			size += 32
		}
		if size >= 32 && size <= end-floor {
			j.remove(KindTags, "APEv2 tag", 1)
			end -= size
		}
	}
	if end-floor >= 15 && string(data[end-9:end]) == "LYRICS200" {
		if i := bytes.LastIndex(data[floor:end], []byte("LYRICSBEGIN")); i >= 0 {
			j.remove(KindTags, "Lyrics3v2 block", 1)
			end = floor + i
		}
	}
	return end
}
