package clean

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"
)

// cleanCSS filters a standalone style sheet with the rules the SVG cleaner uses:
// comments are removed (licence comments, /*! ... */, are removed too and
// reported as such, and so is any sourceMappingURL in them), and any rule,
// declaration or @import with a non-local url() target is dropped and reported.
// The sheet itself is rendered by the same rules as in an SVG style element.
func cleanCSS(j *job, data []byte) ([]byte, error) {
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("%w: CSS is not UTF-8", ErrUnsupported)
	}
	text := string(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}))
	env := &cssEnv{allVars: true, standalone: true}
	out, err := cssSheet(text, env)
	if err != nil {
		return nil, fmt.Errorf("%w: CSS is malformed", ErrMalformed)
	}
	for _, d := range env.drops {
		j.remove(d.kind, "CSS "+d.reason, 1)
	}
	for _, k := range env.keeps {
		j.keep(KindStructure, k, 1)
	}
	return []byte(out), nil
}

// detectCSS reports whether data is a style sheet: valid UTF-8, no markup, at
// least one rule block, and a sheet that the CSS parser accepts without error.
// Plain text that happens to contain braces is also read as a sheet; the
// known limit is that such text is cleaned as CSS.
func detectCSS(data []byte) bool {
	s := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(s)) == 0 || !utf8.Valid(s) || bytes.IndexByte(s, '<') >= 0 {
		return false
	}
	if bytes.IndexByte(s, '{') < 0 || bytes.IndexByte(s, '}') < 0 {
		return false
	}
	_, err := cssSheet(string(s), &cssEnv{allVars: true})
	return err == nil && !strings.Contains(string(s), "\x00")
}
