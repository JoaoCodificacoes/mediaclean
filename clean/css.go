package clean

import (
	"bytes"
	"errors"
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
	text, err := cssDataURIs(j, text)
	if err != nil {
		return nil, err
	}
	out, err := cssSheetFiltered(j, text, nil)
	if err != nil {
		return nil, err
	}
	if !detectCSS(j, []byte(out)) {
		// The output must still read back as a sheet. It does not when no rule is
		// left, or when dropping the first rules leaves a '<' at the start.
		return nil, fmt.Errorf("%w: what is left after cleaning is not a style sheet", ErrUnsupported)
	}
	return []byte(out), nil
}

// cssSheetFiltered is the one sheet filter. It runs on a standalone CSS file
// (lr nil) and on the CSS of an EPUB package (lr set: references must name a
// member of the package). Every removal and kept reference is reported on j.
func cssSheetFiltered(j *job, text string, lr *linkRules) (string, error) {
	env := &cssEnv{count: j.countCSS, allVars: true, standalone: true, pkg: lr}
	out, err := cssSheetChecked(text, env)
	if err := j.stopped(); err != nil {
		return "", err
	}
	if errors.Is(err, errCSSDepth) {
		return "", fmt.Errorf("%w: CSS nested more than %d levels", ErrLimit, cssMaxDepth)
	}
	if err != nil {
		return "", fmt.Errorf("%w: CSS is malformed", ErrMalformed)
	}
	reportCSSEnv(j, env)
	return out, nil
}

// reportCSSEnv records the removals and the kept references of one filtering call.
func reportCSSEnv(j *job, env *cssEnv) {
	for _, d := range env.drops {
		j.remove(d.kind, "CSS "+d.reason, 1)
	}
	for _, k := range env.keeps {
		j.keep(KindStructure, k, 1)
	}
}

// detectCSS reports whether data is a style sheet: valid UTF-8, not markup (its
// first token is not '<'), at least one rule block, and a sheet that the CSS
// parser accepts without error. Plain text that happens to contain braces is also
// read as a sheet; the known limit is that such text is cleaned as CSS.
func detectCSS(j *job, data []byte) bool {
	s := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(s)) == 0 || !utf8.Valid(s) || startsWithMarkup(s) {
		return false
	}
	if bytes.IndexByte(s, '{') < 0 || bytes.IndexByte(s, '}') < 0 {
		return false
	}
	_, err := cssSheet(string(s), &cssEnv{count: j.countCSS, allVars: true})
	// A sheet nested too deeply is still a sheet: cleanCSS refuses it by name.
	return (err == nil || errors.Is(err, errCSSDepth)) && !strings.Contains(string(s), "\x00")
}

// startsWithMarkup reports whether the first token, after white space and
// comments, is a '<'. A '<' inside a comment, a string or a rule does not count.
func startsWithMarkup(s []byte) bool {
	for {
		s = bytes.TrimLeft(s, " \t\r\n\f")
		if bytes.HasPrefix(s, []byte("/*")) {
			end := bytes.Index(s[2:], []byte("*/"))
			if end < 0 {
				return false
			}
			s = s[2+end+2:]
			continue
		}
		return len(s) > 0 && s[0] == '<'
	}
}
