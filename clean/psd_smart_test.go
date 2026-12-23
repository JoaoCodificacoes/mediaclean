package clean

import (
	"context"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

// psdDescriptorBytes builds a version-16 descriptor with an empty name and class
// and one LONG item per key. A four-character key uses the four-byte form.
func psdDescriptorBytes(keys []string) []byte {
	b := binary.BigEndian.AppendUint32(nil, 16)
	b = append(b, 0, 0, 0, 0)                     // name: no characters
	b = append(b, 0, 0, 0, 0, 'n', 'u', 'l', 'l') // class: four-byte key
	b = binary.BigEndian.AppendUint32(b, uint32(len(keys)))
	for _, k := range keys {
		if len(k) == 4 {
			b = append(b, 0, 0, 0, 0) // four-byte key form
		} else {
			b = binary.BigEndian.AppendUint32(b, uint32(len(k)))
		}
		b = append(b, k...)
		b = append(b, 'l', 'o', 'n', 'g')
		b = binary.BigEndian.AppendUint32(b, 1)
	}
	return b
}

// psdSmartBlock builds an soLD version 4 block with the given descriptor keys.
func psdSmartBlock(keys []string) []byte {
	b := append([]byte("soLD"), 0, 0, 0, 4)
	return append(b, psdDescriptorBytes(keys)...)
}

// psdPlacedBlock builds a plcL version 3 block with the given warp keys.
func psdPlacedBlock(keys []string) []byte {
	b := append([]byte("plcL"), 0, 0, 0, 3)
	uuid := "fe5608a6-d2b4-3344-8959-a42156defed2"
	b = append(b, byte(len(uuid)))
	b = append(b, uuid...)
	b = append(b, make([]byte, 16+64+4)...) // page..type, transform, warp version
	return append(b, psdDescriptorBytes(keys)...)
}

// psdCheckedFile is a PSD whose document level holds one tagged block.
func psdCheckedFile(key string, data []byte) []byte {
	return buildPSD(psdSpec{
		blocks: []psdBlock{{key: key, data: data}},
		merged: psdRawMerged(),
	})
}

func TestPSDSmartObjectDescriptorKept(t *testing.T) {
	blk := psdSmartBlock([]string{"Idnt", "placed", "Trnf", "Sz  "})
	res, err := Clean(context.Background(), psdCheckedFile("SoLd", blk), Options{})
	if err != nil {
		t.Fatalf("Clean: %v", err)
	}
	if !strings.Contains(string(res.Data), string(blk)) {
		t.Fatal("smart object block with allowed keys was not kept unchanged")
	}
}

func TestPSDSmartObjectUnknownKeyRefused(t *testing.T) {
	blk := psdSmartBlock([]string{"Idnt", "Nm  "})
	_, err := Clean(context.Background(), psdCheckedFile("SoLd", blk), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unknown key: want ErrUnsupported, got %v", err)
	}
	if !strings.Contains(err.Error(), "Nm  ") {
		t.Fatalf("error does not name the key: %v", err)
	}
}

func TestPSDPlacedLayerWarpKeys(t *testing.T) {
	ok := psdPlacedBlock([]string{"warpStyle", "bounds"})
	if _, err := Clean(context.Background(), psdCheckedFile("PlLd", ok), Options{}); err != nil {
		t.Fatalf("placed layer with allowed warp keys: %v", err)
	}
	bad := psdPlacedBlock([]string{"warpStyle", "fileName"})
	_, err := Clean(context.Background(), psdCheckedFile("PlLd", bad), Options{})
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "fileName") {
		t.Fatalf("unknown warp key: want ErrUnsupported naming it, got %v", err)
	}
}

func TestPSDContentGeneratorKeys(t *testing.T) {
	ok := psdDescriptorBytes([]string{"Brgh", "Cntr", "Vrsn"})
	if _, err := Clean(context.Background(), psdCheckedFile("CgEd", ok), Options{}); err != nil {
		t.Fatalf("content generator with allowed keys: %v", err)
	}
	bad := psdDescriptorBytes([]string{"Brgh", "Path"})
	if _, err := Clean(context.Background(), psdCheckedFile("CgEd", bad), Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unknown content generator key: want ErrUnsupported, got %v", err)
	}
}

func TestPSDSmartObjectTrailingDataRefused(t *testing.T) {
	blk := append(psdSmartBlock([]string{"Idnt"}), 'x', 'y')
	_, err := Clean(context.Background(), psdCheckedFile("SoLd", blk), Options{})
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("data after descriptor: want ErrMalformed, got %v", err)
	}
}
