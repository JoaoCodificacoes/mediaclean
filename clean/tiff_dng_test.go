package clean

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// tiffDNGFile builds a one-page DNG with a serial number carrying the canary,
// a raw-data unique ID, the make and model, and the tags a decoder needs.
func tiffDNGFile(extra ...tifEnt) []byte {
	enc := tifEncoder(false, false)
	ents := []tifEnt{
		enc.long(50706, 0x01040000),
		tifASCII(271, "TestMake"),
		tifASCII(272, "TestModel"),
		tifBytes(50735, 2, []byte(canary+"\x00")),      // CameraSerialNumber
		tifBytes(50781, 2, []byte("UNIQUEID-XYZ\x00")), // RawDataUniqueID
		tifASCII(305, "Software "+canary),              // Software
	}
	ents = append(ents, extra...)
	return tifFile(tifSpec{pages: []tifPage{{w: 8, h: 8, spp: 1, bps: 8, compression: 1,
		blobs: tifStrips(tifPixels(8, 8, 1), 8, 8, 1, 8), rps: 8, extra: ents}}})
}

// TestTIFFDNGCleaned checks that a DNG is cleaned rather than refused: the serial
// number, the unique ID and the software are removed; the make, the model and the
// DNG version are kept; the second pass removes nothing.
func TestTIFFDNGCleaned(t *testing.T) {
	data := tiffDNGFile()
	res, err := Clean(context.Background(), data, Options{IncludeValues: true})
	if err != nil {
		t.Fatalf("DNG refused: %v", err)
	}
	if bytes.Contains(res.Data, []byte(canary)) {
		t.Fatal("serial number or software survives")
	}
	if bytes.Contains(res.Data, []byte("UNIQUEID-XYZ")) {
		t.Fatal("raw data unique ID survives")
	}
	if !bytes.Contains(res.Data, []byte("TestMake")) || !bytes.Contains(res.Data, []byte("TestModel")) {
		t.Fatal("make or model was removed; it is kept for a DNG")
	}
	again, err := Clean(context.Background(), res.Data, Options{})
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if len(again.Report.Removed) != 0 {
		t.Fatalf("second pass removed %d findings, want 0", len(again.Report.Removed))
	}
}

// TestTIFFCFAWithoutDNGStillRefused checks that a CFA sensor file without a DNG
// version (for example a raw file of a camera maker) is still refused.
func TestTIFFCFAWithoutDNGStillRefused(t *testing.T) {
	data := tifFile(tifSpec{pages: []tifPage{{w: 8, h: 8, spp: 1, bps: 8, compression: 1,
		blobs: tifStrips(tifPixels(8, 8, 1), 8, 8, 1, 8), rps: 8,
		extra: []tifEnt{tifBytes(33422, 1, []byte{0, 1, 1, 2})}}}})
	if _, err := Clean(context.Background(), data, Options{}); err == nil {
		t.Fatal("CFA file without a DNG version was cleaned")
	}
}

// TestTIFFCFARefusedBeforeJPEGStrip checks that a CFA sensor file whose strip is
// old-style JPEG (the shape of a Pentax PEF) is refused as a camera raw file, not
// as a JPEG strip, so the reason names the raw file.
func TestTIFFCFARefusedBeforeJPEGStrip(t *testing.T) {
	data := tifFile(tifSpec{pages: []tifPage{{w: 8, h: 8, spp: 1, bps: 8, compression: 6,
		blobs: tifStrips(tifPixels(8, 8, 1), 8, 8, 1, 8), rps: 8,
		extra: []tifEnt{tifBytes(33422, 1, []byte{0, 1, 1, 2})}}}})
	_, err := Clean(context.Background(), data, Options{})
	if err == nil || !strings.Contains(err.Error(), "sensor (CFA)") {
		t.Fatalf("CFA with JPEG strip: want the CFA refusal, got %v", err)
	}
}
