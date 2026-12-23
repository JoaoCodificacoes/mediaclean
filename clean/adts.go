package clean

import (
	"fmt"
)

// cleanADTS is not supported in v0.2.0: AAC frames can carry an encoder name in
// fill elements, and finding those needs a full AAC syntax parser. The format is
// refused rather than passed through with that name in it.
func cleanADTS(j *job, data []byte) ([]byte, error) {
	return nil, fmt.Errorf("%w: raw ADTS AAC (encoder names can sit in AAC fill elements)", ErrUnsupported)
}
