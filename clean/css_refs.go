package clean

import (
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
)

// A standalone style sheet is a file of its own, so its references are judged
// against the file's place, not against an SVG document. Relative paths, http and
// https URLs and fragments are kept; the file: scheme, other URL schemes, Windows
// drive paths, UNC paths, protocol-relative URLs and absolute paths into a home
// directory are removed. A data: URI is cleaned by the cleaner for its own type
// before the sheet is filtered (see cssDataURIs); a type that cannot be cleaned is
// kept as written and listed.

// valueOK reports whether a CSS value, selector or at-rule prelude may be kept.
// For an SVG style element it is the SVG rule (cssValueLocal). For a standalone
// sheet or a sheet in an EPUB package it is the reference rule above, applied to
// every url(), image(), image-set() and src() argument.
func (e *cssEnv) valueOK(v string) bool {
	if !e.standalone {
		return cssValueLocal(v)
	}
	d := cssDecode(v)
	lower := asciiLower(d)
	if strings.Contains(lower, "expression(") || strings.Contains(lower, "@import") {
		return false
	}
	// The data: URI cleaner reads the text as written. An escaped url( or data:
	// is not cleaned, so it is refused.
	if d != v && strings.Contains(lower, "data:") {
		return false
	}
	// In an EPUB package, @namespace with a string or a URL is refused. A standalone
	// sheet keeps it when its URI is a web address or a package-free reference, as
	// the URI is checked below like any other reference.
	targets := append(urlTargets(d), cssFunctionArgs(d)...)
	if strings.HasPrefix(cssTrim(lower), "@namespace") {
		if e.pkg != nil && strings.ContainsAny(d, "\"':") {
			return false
		}
		targets = append(targets, quotedStrings(d)...)
	}
	for _, t := range targets {
		if !e.standaloneRefOK(t) {
			return false
		}
	}
	return true
}

// standaloneRefOK is the one reference rule of the CSS filter. A standalone sheet
// keeps http and https addresses and lists them: a stylesheet on a web site needs
// them, and the cleaner does not fetch them. In an EPUB package (e.pkg set) they
// are refused, and a relative path is kept only when it names a member of that
// package. Any other URL scheme (file: and the rest), a protocol-relative, home or
// drive path is refused in both. A data: URI is left to cssDataURIs, which has
// cleaned it. A fragment is kept. For a standalone sheet a relative path is kept as
// written.
func (e *cssEnv) standaloneRefOK(t string) bool {
	t = cssTrim(t)
	lower := asciiLower(t)
	switch {
	case t == "" || t[0] == '#':
		return true
	case strings.HasPrefix(lower, "data:"):
		return true
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"):
		if e.pkg != nil {
			return false
		}
		e.keep("CSS reference to an http or https address kept and listed (the cleaner does not fetch it)")
		return true
	case strings.HasPrefix(t, `\`), strings.HasPrefix(t, "//"), strings.HasPrefix(t, "~"):
		return false
	case hasHomeOrRootPath(lower):
		return false
	case hasURLScheme(lower):
		return false
	}
	if e.pkg != nil {
		_, ok := linkAllowed(t, e.pkg.dir, e.pkg.pkg)
		return ok
	}
	return true
}

// hasHomeOrRootPath reports whether a target is an absolute path into a user's
// home directory.
func hasHomeOrRootPath(lower string) bool {
	for _, p := range []string{"/home/", "/users/", "/root/"} {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	return false
}

// hasURLScheme reports whether a target starts with a URL scheme (file:, ftp:,
// javascript:, a single letter for a drive path such as C:). A colon after a slash
// belongs to a path, not a scheme.
func hasURLScheme(lower string) bool {
	k := strings.IndexByte(lower, ':')
	if k <= 0 {
		return false
	}
	for i := 0; i < k; i++ {
		c := lower[i]
		alpha := c >= 'a' && c <= 'z'
		if !alpha && !(i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.')) {
			return false
		}
	}
	return true
}

// cssFunctionArgs returns the references that image-set(, image( and src( take
// as bare arguments: each quoted string, or the whole argument when it is not
// quoted. A url() inside these functions is found by urlTargets instead, so it is
// skipped here.
func cssFunctionArgs(s string) []string {
	lower := asciiLower(s)
	var out []string
	for _, name := range []string{"image-set(", "image(", "src("} {
		for i := 0; ; {
			k := strings.Index(lower[i:], name)
			if k < 0 {
				break
			}
			start := i + k + len(name)
			end := strings.IndexByte(s[start:], ')')
			if end < 0 {
				end = len(s) - start
			}
			arg := s[start : start+end]
			i = start + end
			if strings.Contains(asciiLower(arg), "url(") {
				continue
			}
			if q := quotedStrings(arg); len(q) > 0 {
				out = append(out, q...)
			} else if t := cssTrim(arg); t != "" {
				out = append(out, t)
			}
		}
	}
	return out
}

// quotedStrings returns the contents of each "..." or '...' string in s.
func quotedStrings(s string) []string {
	var out []string
	for i := 0; i < len(s); i++ {
		q := s[i]
		if q != '"' && q != '\'' {
			continue
		}
		end := strings.IndexByte(s[i+1:], q)
		if end < 0 {
			return append(out, "file:unterminated-string")
		}
		out = append(out, s[i+1:i+1+end])
		i += end + 1
	}
	return out
}

// cssImportTarget returns the target of an @import prelude: its url(...) or its
// first quoted string.
func cssImportTarget(prelude string) string {
	d := cssDecode(prelude)
	if t := urlTargets(d); len(t) > 0 {
		return t[0]
	}
	if q := quotedStrings(d); len(q) > 0 {
		return q[0]
	}
	return ""
}

// importOK reports whether an @import of a standalone sheet may be kept. A data:
// target is not kept, because the imported sheet would not be cleaned.
func (e *cssEnv) importOK(prelude string) bool {
	t := cssImportTarget(prelude)
	if t == "" || strings.HasPrefix(asciiLower(cssTrim(t)), "data:") {
		return false
	}
	return e.standaloneRefOK(t)
}

// cssDataURIs cleans every data: URI of a standalone sheet with the cleaner for
// its own type, within the job's limits. A cleaned picture is written back as
// base64 of the same type. A type the cleaner does not read (a font, a media type
// with no cleaner) is kept as written and listed. A data: URI that cannot be
// cleaned is replaced by a removed local reference, so the declaration that holds
// it is dropped by the sheet filter.
func cssDataURIs(j *job, s string) (string, error) {
	lower := asciiLower(s)
	var b strings.Builder
	last := 0
	for i := 0; ; {
		k := strings.Index(lower[i:], "url(")
		if k < 0 {
			break
		}
		start := i + k + len("url(")
		end := cssURLEnd(s[start:])
		if end < 0 {
			break
		}
		raw := s[start : start+end]
		target := strings.Trim(raw, " \t\r\n'\"")
		i = start + end + 1
		if !strings.HasPrefix(asciiLower(target), "data:") {
			continue
		}
		repl, err := cssDataURI(j, target)
		if err != nil {
			return "", err
		}
		if repl == "" {
			continue // kept as written
		}
		b.WriteString(s[last:start])
		b.WriteString(`"` + repl + `"`)
		last = start + end
	}
	if last == 0 {
		return s, nil
	}
	b.WriteString(s[last:])
	return b.String(), nil
}

// cssURLEnd returns the index of the ')' that closes a url( whose text starts at
// s, or -1. A quoted target is read to its closing quote first, so a ')' inside
// the quotes (an SVG data URI with rgba(...)) does not end the url.
func cssURLEnd(s string) int {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i < len(s) && (s[i] == '"' || s[i] == '\'') {
		q := s[i]
		close := strings.IndexByte(s[i+1:], q)
		if close < 0 {
			return -1
		}
		i += close + 2
	}
	end := strings.IndexByte(s[i:], ')')
	if end < 0 {
		return -1
	}
	return i + end
}

// cssDataURI returns the replacement for one data: URI, or "" to keep it.
func cssDataURI(j *job, target string) (string, error) {
	comma := strings.IndexByte(target, ',')
	if comma < 0 {
		return removedDataURI(j, "not a data URI"), nil
	}
	head := asciiLower(target[len("data:"):comma])
	mime, params, _ := strings.Cut(head, ";")
	var raw []byte
	if strings.Contains(params, "base64") {
		dec, err := base64.StdEncoding.DecodeString(stripSpace(target[comma+1:]))
		if err != nil {
			return removedDataURI(j, "bad base64"), nil
		}
		raw = dec
	} else {
		dec, err := url.PathUnescape(target[comma+1:])
		if err != nil {
			return removedDataURI(j, "bad percent-encoding"), nil
		}
		raw = []byte(dec)
	}
	cleaned, sub, err := cleanEmbedded(j, raw)
	switch {
	case err == nil:
		mergeMemberReport(j, "CSS data URI ("+mime+")", sub.report())
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(cleaned), nil
	case errors.Is(err, ErrUnsupported):
		j.keep(KindUnknownBlock, "CSS data URI kept without cleaning (type not supported): "+mime, 1)
		return "", nil
	case errors.Is(err, ErrMalformed), errors.Is(err, ErrEncrypted):
		return removedDataURI(j, err.Error()), nil
	default:
		return "", err
	}
}

// removedDataURI reports a data: URI that is removed and returns the local
// target that replaces it, so the sheet filter drops the declaration.
func removedDataURI(j *job, why string) string {
	j.remove(KindUnknownBlock, "CSS data URI removed: "+why, 1)
	return "file:removed-data-uri"
}
