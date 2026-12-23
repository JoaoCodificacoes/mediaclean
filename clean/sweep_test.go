package clean

import (
	"context"
	"strings"
	"testing"
)

// sweepMarker is in every injected string, so the output can be searched for it.
const sweepMarker = "INJ7731"

// injectMarkup adds an unknown namespace declaration, an unknown attribute, a
// data-* attribute, an unknown element with text, a comment and a processing
// instruction to an XML document. The root and the first three element starts
// that follow it get the markup, so it sits at several depths. The XML
// declaration, DOCTYPE and existing comments and processing instructions are
// left in place.
func injectMarkup(t testing.TB, data []byte) []byte {
	t.Helper()
	s := string(data)
	payload := `<foo:inj xmlns:foo="urn:foo" foo:a="` + sweepMarker + `-a" data-x="` + sweepMarker + `-d">` +
		`<!--` + sweepMarker + `-c--><?` + sweepMarker + `-p x?>` +
		`<foo:deep><foo:deeper foo:b="` + sweepMarker + `-b">` + sweepMarker + `-t</foo:deeper></foo:deep></foo:inj>`
	attrs := ` xmlns:foo="urn:foo" foo:z="` + sweepMarker + `-z" data-q="` + sweepMarker + `-q"`
	var b strings.Builder
	starts := 0
	i := 0
	for i < len(s) {
		lt := strings.IndexByte(s[i:], '<')
		if lt < 0 {
			break
		}
		lt += i
		if lt+1 >= len(s) {
			break
		}
		c := s[lt+1]
		if c == '?' || c == '!' || c == '/' || !isNameStart(c) {
			b.WriteString(s[i : lt+1])
			i = lt + 1
			continue
		}
		gt := strings.IndexByte(s[lt:], '>')
		if gt < 0 {
			break
		}
		gt += lt
		selfClosing := s[gt-1] == '/'
		head := s[lt : gt+1]
		if starts < 3 && !selfClosing {
			starts++
			// The name ends at the first space, slash or '>'.
			end := strings.IndexAny(head[1:], " \t\r\n/>")
			name := head[:end+1]
			ins := ` foo:z="` + sweepMarker + `-z" data-q="` + sweepMarker + `-q"`
			if starts == 1 {
				ins = attrs
			}
			b.WriteString(s[i:lt])
			b.WriteString(name)
			b.WriteString(ins)
			b.WriteString(head[end+1:])
			b.WriteString(payload)
		} else {
			b.WriteString(s[i : gt+1])
		}
		i = gt + 1
	}
	b.WriteString(s[i:])
	out := b.String()
	if !strings.Contains(out, sweepMarker) {
		t.Fatalf("no markup was injected into %q", s[:min(len(s), 60)])
	}
	return []byte(out)
}

// isNameStart reports whether c can start an element name.
func isNameStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

// assertNoSweepMarkup fails if any XML member of the output still holds the
// injected namespace, attribute, data attribute, element, comment or processing
// instruction.
func assertNoSweepMarkup(t *testing.T, out []byte, what string, skipPrefixes ...string) {
	t.Helper()
	for name, data := range unzipAll(t, out) {
		skip := false
		for _, p := range skipPrefixes {
			skip = skip || strings.HasPrefix(name, p)
		}
		if skip {
			continue
		}
		if !strings.HasSuffix(name, ".xml") && !strings.HasSuffix(name, ".opf") &&
			!strings.HasSuffix(name, ".ncx") && !strings.HasSuffix(name, ".xhtml") && !strings.HasSuffix(name, ".smil") {
			continue
		}
		s := string(data)
		for _, bad := range []string{sweepMarker, "urn:foo", "<!--"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s: %s still holds %q", what, name, bad)
			}
		}
		if strings.Contains(strings.ReplaceAll(s, "<?xml", ""), "<?") {
			t.Errorf("%s: %s still holds a processing instruction", what, name)
		}
	}
}

// Every XML part of an OpenDocument package gets the injected markup. None of
// it may survive, at any depth. Macros under Basic/ and Scripts/ are the one
// exception: they are code, kept byte for byte and listed as kept unless
// RemoveHiddenContent is set, so they are not part of the sweep.
func TestODFSweepInjectedMarkup(t *testing.T) {
	files, order := odfTestFiles(t, odtMIME)
	for name, data := range files {
		if strings.HasPrefix(name, "META-INF/") || strings.HasPrefix(name, "Basic/") ||
			strings.HasPrefix(name, "Scripts/") || !strings.HasSuffix(name, ".xml") {
			continue
		}
		files[name] = injectMarkup(t, data)
	}
	res, err := Clean(context.Background(), odfPackage(t, files, order, false), Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	assertNoSweepMarkup(t, res.Data, "ODF", "Basic/", "Scripts/")
}

// Every XML member of an EPUB gets the injected markup: the package document,
// the NCX, the content documents and the container.
func TestEPUBSweepInjectedMarkup(t *testing.T) {
	files, order := epubTestFiles(t)
	for name, data := range files {
		if name == "mimetype" || strings.HasPrefix(name, "META-INF/rights") {
			continue
		}
		if strings.HasSuffix(name, ".opf") || strings.HasSuffix(name, ".ncx") ||
			strings.HasSuffix(name, ".xhtml") || name == "META-INF/container.xml" {
			files[name] = injectMarkup(t, data)
		}
	}
	res, err := Clean(context.Background(), epubPackage(t, files, order), Options{})
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	assertNoSweepMarkup(t, res.Data, "EPUB")
}
