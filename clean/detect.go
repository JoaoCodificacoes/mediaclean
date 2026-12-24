package clean

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
)

// detect names the format of data from its bytes. The file name and any
// declared type are never consulted. Signatures are checked in order from the
// most specific to the least; an ID3 tag is skipped before audio is recognised.
func detect(j *job, data []byte) (Format, error) {
	format, err := detectFormat(j, data)
	// A detector that only says yes or no cannot say that it reached a limit.
	if limit := j.shared.probe.limit; limit != nil {
		return "", j.shared.reach(limit)
	}
	if err := j.ctx.Err(); err != nil {
		return "", err
	}
	return format, err
}

// detectFormat is detect without the check of the limits.
func detectFormat(j *job, data []byte) (Format, error) {
	if err := rareAudioRefusal(data); err != nil {
		return "", err
	}
	switch {
	case bytes.HasPrefix(data, oleMagic):
		return "", oleError(data)
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return FormatJPEG, nil
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return FormatPNG, nil
	case bytes.HasPrefix(data, []byte("\x00\x00\x00\x0cjP  \x0d\x0a\x87\x0a")):
		return FormatJP2, nil
	case bytes.HasPrefix(data, []byte{0xFF, 0x4F, 0xFF, 0x51}):
		return FormatJ2K, nil
	case bytes.HasPrefix(data, jxlSignatureBox), bytes.HasPrefix(data, jxlNakedSignature):
		return FormatJXL, nil
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return FormatGIF, nil
	case len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return FormatWebP, nil
	case len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "AVI ":
		return FormatAVI, nil
	case len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WAVE":
		return FormatWAV, nil
	case len(data) >= 12 && string(data[0:4]) == "FORM" && (string(data[8:12]) == "AIFF" || string(data[8:12]) == "AIFC"):
		return FormatAIFF, nil
	case bytes.HasPrefix(data, []byte("fLaC")):
		return FormatFLAC, nil
	case detectASF(data):
		return FormatASF, nil
	case bytes.HasPrefix(data, []byte("OggS")):
		return detectOgg(j.detection(FormatOGG), data)
	case bytes.HasPrefix(data, []byte{0x1A, 0x45, 0xDF, 0xA3}):
		return detectMatroska(j.detection(FormatMKV), data)
	case bytes.HasPrefix(data, []byte("FUJIFILMCCD-RAW")):
		return "", fmt.Errorf("%w: Fujifilm RAF camera raw file is not cleaned: its raw data and embedded JPEG are not checked", ErrUnsupported)
	case isTIFF(data):
		return FormatTIFF, nil
	case bytes.HasPrefix(data, []byte("8BPS\x00\x01")), bytes.HasPrefix(data, []byte("8BPS\x00\x02")):
		return FormatPSD, nil
	case isBMP(data):
		return FormatBMP, nil
	case isPNM(data):
		return FormatPNM, nil
	case len(data) >= 2 && data[0] == 0x1F && data[1] == 0x8B:
		return detectGzip(j.detection(FormatGZIP), data)
	case len(data) >= 12 && string(data[4:8]) == "ftyp" && string(data[8:12]) == "crx ":
		return FormatCR3, nil
	case isHEIFBrand(data):
		return detectHEIF(data), nil
	case isISOBMFF(data):
		return detectISOBMFF(data), nil
	case bytes.HasPrefix(data, []byte("PK\x03\x04")), bytes.HasPrefix(data, []byte("PK\x05\x06")):
		return detectZIPPackage(data), nil
	case bytes.HasPrefix(data, []byte("%PDF-")):
		return FormatPDF, nil
	case bytes.HasPrefix(data, []byte("ID3")):
		return detectAfterID3(data)
	case isAudioFrame(data):
		// Checked before TAR: an MPEG frame can hold a ustar marker at offset 257
		// (the cleaned output of an ID3-tagged MP3 starts with the frame).
		f, _ := detectAudioFrame(data)
		return f, nil
	case isSVGText(data):
		return FormatSVG, nil
	case detectXML(j.detection(FormatXML), data):
		return FormatXML, nil
	case detectTorrent(data):
		return FormatTorrent, nil
	case detectTAR(data):
		return FormatTAR, nil
	case bytes.HasPrefix(data, []byte("BZh")) && len(data) > 3 && isDigit(data[3]):
		return "", fmt.Errorf("%w: bzip2 (.bz2, .tar.bz2) is not supported: the standard library cannot write it", ErrUnsupported)
	case bytes.HasPrefix(data, []byte("\xFD7zXZ\x00")):
		return "", fmt.Errorf("%w: xz (.xz, .tar.xz) is not supported: the standard library cannot write it", ErrUnsupported)
	}
	if f, ok := detectAudioFrame(data); ok {
		return f, nil
	}
	// A PDF may have bytes before its header; the header must be near the start.
	if i := bytes.Index(data[:min(len(data), 1024)], []byte("%PDF-")); i > 0 {
		return FormatPDF, nil
	}
	if detectCSS(j.detection(FormatCSS), data) {
		return FormatCSS, nil
	}
	return "", fmt.Errorf("%w: no known signature", ErrUnsupported)
}

// detectMatroska names a Matroska or WebM file from its EBML document type. A
// Matroska file with no video track is labelled MKA.
func detectMatroska(j *job, data []byte) (Format, error) {
	doc, err := mkvParse(j, data)
	if err != nil {
		return "", err
	}
	docType := ""
	kids, err := mkvChildren(j, doc.header.body, 0)
	if err != nil {
		return "", err
	}
	for _, k := range kids {
		if k.id == 0x4282 {
			docType = string(k.body)
		}
	}
	switch docType {
	case "webm":
		return FormatWebM, nil
	case "matroska":
	default:
		return "", fmt.Errorf("%w: EBML document type %q", ErrUnsupported, docType)
	}
	st := newMKVState(j, doc)
	if err := st.scanTracks(doc); err != nil {
		return "", err
	}
	for _, t := range st.tracks {
		if t.typ == 1 {
			return FormatMKV, nil
		}
	}
	return FormatMKA, nil
}

// isTIFF checks the byte-order mark and the version: 42 for classic TIFF, 43
// for BigTIFF. The camera raw formats that use other magic numbers (CR2, RW2,
// ORF) are recognised by cleanTIFF, which refuses them.
func isTIFF(data []byte) bool {
	if len(data) < 8 {
		return false
	}
	switch string(data[0:4]) {
	case "IIRO", "IIRS", "MMOR", "IIU\x00": // camera raw magic numbers, refused by cleanTIFF
		return true
	}
	switch string(data[0:2]) {
	case "II":
		return data[2] == 42 && data[3] == 0 || data[2] == 43 && data[3] == 0
	case "MM":
		return data[2] == 0 && data[3] == 42 || data[2] == 0 && data[3] == 43
	}
	return false
}

// isBMP checks the BITMAPFILEHEADER and the size of the DIB header that follows
// it. Only the size values from the BMP specification are accepted, so random
// data starting with "BM" is not taken for a bitmap.
func isBMP(data []byte) bool {
	if len(data) < 18 || data[0] != 'B' || data[1] != 'M' {
		return false
	}
	switch le32(data, 14) {
	case 12, 16, 40, 52, 56, 64, 108, 124:
		return true
	}
	return false
}

// isPNM accepts the Netpbm magic numbers P1 to P7 followed by white space.
func isPNM(data []byte) bool {
	if len(data) < 3 || data[0] != 'P' || data[1] < '1' || data[1] > '7' {
		return false
	}
	switch data[2] {
	case ' ', '\t', '\r', '\n':
		return true
	}
	return false
}

// isISOBMFF checks for an ISO base media file: an ftyp box, or a QuickTime file
// that starts with moov, mdat, wide, free or skip. A box size of 0 or 1 is
// allowed for those first boxes.
func isISOBMFF(data []byte) bool {
	if len(data) < 8 {
		return false
	}
	switch string(data[4:8]) {
	case "ftyp", "moov", "mdat", "wide", "free", "skip":
		return true
	}
	return false
}

// isHEIFBrand reports whether an ftyp box names a HEIF or AVIF brand, as the
// major brand or in the compatible list.
func isHEIFBrand(data []byte) bool {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return false
	}
	size := int(be32(data, 0))
	if size < 16 || size > len(data) {
		size = len(data)
	}
	return detectHEIF(data[:size]) != "" || string(data[8:12]) == "mif1" || string(data[8:12]) == "msf1"
}

// detectHEIF names the HEIF family of a file: AVIF when the brands say so, HEIC
// for the other HEIF brands. It returns "" when no HEIF brand is present.
func detectHEIF(data []byte) Format {
	if len(data) < 16 || string(data[4:8]) != "ftyp" {
		return ""
	}
	brands := []string{string(data[8:12])}
	size := int(be32(data, 0))
	if size > len(data) {
		size = len(data)
	}
	for p := 16; p+4 <= size; p += 4 {
		brands = append(brands, string(data[p:p+4]))
	}
	heif := false
	for _, b := range brands {
		switch b {
		case "avif", "avis":
			return FormatAVIF
		case "heic", "heix", "hevc", "heim", "heis", "hevm", "hevs", "mif1", "mif2", "mif3", "msf1":
			heif = true
		}
	}
	if heif {
		return FormatHEIC
	}
	return ""
}

// detectISOBMFF picks the format name from the major brand. The choice only
// affects the label in the report: all ISO base files go through one cleaner.
func detectISOBMFF(data []byte) Format {
	if string(data[4:8]) != "ftyp" || len(data) < 12 {
		return FormatMOV
	}
	switch string(data[8:12]) {
	case "M4A ":
		return FormatM4A
	case "M4B ":
		return FormatM4B
	case "M4V ":
		return FormatM4V
	case "3gp4", "3gp5", "3gp6", "3gp7", "3ge6", "3gg6", "3gr6", "3gs6", "3g2a", "3g2b", "3g2c", "3gp1", "3gp2", "3gp3":
		return Format3GP
	case "f4v ":
		return FormatF4V
	case "qt  ":
		return FormatMOV
	}
	return FormatMP4
}

// detectAfterID3 looks past an ID3v2 tag for the audio format that follows it.
func detectAfterID3(data []byte) (Format, error) {
	n, ok := id3v2Size(data)
	if !ok || n > len(data) {
		return "", fmt.Errorf("%w: bad ID3 tag size", ErrMalformed)
	}
	rest := data[n:]
	if err := rareAudioRefusal(rest); err != nil {
		return "", err
	}
	if bytes.HasPrefix(rest, []byte("fLaC")) {
		return FormatFLAC, nil
	}
	if f, ok := detectAudioFrame(rest); ok {
		return f, nil
	}
	return "", fmt.Errorf("%w: no audio after ID3 tag", ErrUnsupported)
}

// isAudioFrame reports whether data starts with an MPEG audio or ADTS frame sync.
func isAudioFrame(data []byte) bool {
	_, ok := detectAudioFrame(data)
	return ok
}

// detectAudioFrame recognises an MPEG audio frame (MP3, layer III) or an ADTS
// AAC frame from the frame sync bits at the start of data.
func detectAudioFrame(data []byte) (Format, bool) {
	if len(data) < 2 || data[0] != 0xFF || data[1]&0xE0 != 0xE0 {
		return "", false
	}
	layer := (data[1] >> 1) & 3
	if layer == 0 && data[1]&0xF0 == 0xF0 {
		return FormatAAC, true // ADTS: sync 0xFFF with layer bits 00
	}
	if layer == 1 {
		return FormatMP3, true
	}
	return "", false
}

// isSVGText reports whether data is or looks like an SVG document: its root element
// is svg, with any prefix, in any case and after any length of comments, or an <svg
// element appears near the start. The SVG cleaner refuses what is not SVG after all.
// Missing one would be worse: the XML cleaner keeps scripts as the user's data.
func isSVGText(data []byte) bool {
	s := skipBOMSpace(data)
	if len(s) == 0 || s[0] != '<' {
		return false
	}
	head := s
	if len(head) > 4096 {
		head = head[:4096]
	}
	return bytes.Contains(head, []byte("<svg")) || strings.EqualFold(xmlRootName(s), "svg")
}

// xmlRootName returns the local name of the first element, or "" when the text
// before it is not XML.
func xmlRootName(s []byte) string {
	if xmlTagTooLong(s, maxTagAttrs) {
		return ""
	}
	dec := xml.NewDecoder(bytes.NewReader(s))
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if t, ok := tok.(xml.StartElement); ok {
			return t.Name.Local
		}
	}
}

// skipBOMSpace drops a UTF-8 byte order mark and leading white space.
func skipBOMSpace(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	return bytes.TrimLeft(data, " \t\r\n")
}

// detectZIPPackage names a ZIP archive that is an OpenDocument or EPUB package.
// Both must start with a stored member named mimetype whose content is the
// media type. When the local header carries a data descriptor, its sizes are
// zero, so the content ends at the next signature instead. Any other archive is
// a plain ZIP, and the ZIP cleaner decides about its document markers.
func detectZIPPackage(data []byte) Format {
	if len(data) < 38 || le16(data, 8) != 0 || le16(data, 26) != 8 || string(data[30:38]) != "mimetype" {
		return FormatZIP
	}
	start := 30 + 8 + int(le16(data, 28))
	if start > len(data) {
		return FormatZIP
	}
	size := int(le32(data, 18))
	if le16(data, 6)&8 != 0 {
		end := bytes.Index(data[start:], []byte("PK\x07\x08"))
		if end < 0 {
			end = bytes.Index(data[start:], []byte("PK\x03\x04"))
		}
		if end < 0 {
			return FormatZIP
		}
		size = end
	}
	if size < 0 || start > len(data) || size > len(data)-start {
		return FormatZIP
	}
	mime := string(data[start : start+size])
	switch {
	case mime == "application/epub+zip":
		return FormatEPUB
	case odfMIME[mime]:
		return FormatODF
	}
	return FormatZIP
}

// oleMagic starts every OLE compound file (the container of legacy Office
// documents and of encrypted Office Open XML).
var oleMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// oleError explains why an OLE compound file cannot be cleaned. An encrypted
// Office file has an EncryptionInfo stream, whose name is stored as UTF-16LE in
// the directory. Other OLE files (legacy Word, Excel, PowerPoint) are not cleaned.
func oleError(data []byte) error {
	name := make([]byte, 0, 2*len("EncryptionInfo"))
	for _, r := range "EncryptionInfo" {
		name = append(name, byte(r), 0)
	}
	if bytes.Contains(data, name) {
		return fmt.Errorf("%w: Office file is encrypted", ErrEncrypted)
	}
	return fmt.Errorf("%w: OLE compound file (legacy Office format)", ErrUnsupported)
}
