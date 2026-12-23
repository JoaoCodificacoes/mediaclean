package clean

import (
	"bytes"
	"fmt"
)

// rareAudio lists lossless and lossy audio formats that this cleaner does not
// parse. Their frames and tags cannot be walked completely, so a file that starts
// with one of these signatures is refused with the reason, rather than handled by
// a generic detector or passed through.
var rareAudio = []struct {
	magic  string
	name   string
	reason string
}{
	{"MAC ", "APE (Monkey's Audio)",
		"the frames, the stored WAV header and the terminating data are not parsed, so tags at either end cannot be removed safely"},
	{"tBaK", "TAK",
		"the frames and their metadata frames (encoder information, pictures, simple wave data) are not parsed"},
	{"MP+", "Musepack SV7",
		"the frames and the tags are not parsed"},
	{"wvpk", "WavPack",
		"the blocks (RIFF header and trailer, encoder information, configuration and unknown optional data) are not parsed, so text in them cannot be checked"},
	{"MPCK", "Musepack SV8",
		"the packets (encoder information, replay gain, chapters) are not parsed"},
}

// rareAudioRefusal returns the refusal for data that starts with a rare audio
// signature, or nothing when data starts with none.
func rareAudioRefusal(data []byte) error {
	for _, r := range rareAudio {
		if bytes.HasPrefix(data, []byte(r.magic)) {
			return fmt.Errorf("%w: %s is not cleaned: %s", ErrUnsupported, r.name, r.reason)
		}
	}
	return nil
}
