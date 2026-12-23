package clean

import "fmt"

// cleanEPUB is a placeholder until the EPUB cleaner is written.
func cleanEPUB(j *job, data []byte) ([]byte, error) {
	return nil, fmt.Errorf("%w: EPUB not yet implemented", ErrUnsupported)
}
