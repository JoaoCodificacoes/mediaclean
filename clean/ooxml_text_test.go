package clean

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"testing"
)

// The free-text tests run over real files named in a list, and are skipped
// unless OOXML_SURVEY_LIST is set. They never commit values: the survey output
// (OOXML_SURVEY_OUT) holds real values and stays outside the repository.

// surveyPaths reads the list of files, one path per line.
func surveyPaths(t *testing.T) []string {
	t.Helper()
	list := os.Getenv("OOXML_SURVEY_LIST")
	if list == "" {
		t.Skip("set OOXML_SURVEY_LIST to a list of OOXML files")
	}
	f, err := os.Open(list)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if p := strings.TrimSpace(sc.Text()); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// partsOf returns the parsed XML parts of a package.
func partsOf(data []byte) map[string]*xmlNode {
	out := map[string]*xmlNode{}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return out
	}
	for _, zf := range zr.File {
		if !strings.HasSuffix(strings.ToLower(zf.Name), ".xml") {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			continue
		}
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, rc)
		rc.Close()
		if root, _, err := parseXMLSafe(testJob(), buf.Bytes(), 1<<22); err == nil {
			out[zf.Name] = root
		}
	}
	return out
}

// freeTextAttrs calls fn for each attribute of a known namespace that is in the
// name lists and whose value fails the grammar.
func ooxmlFreeTextAttrs(root *xmlNode, fn func(e *xmlNode, a xmlAttr)) {
	declared := ooxDeclaredPrefixes(root)
	root.walk(func(e *xmlNode) {
		if e.space == "" || !ooxKnownNS[e.space] {
			return
		}
		for _, a := range e.attrs {
			if a.prefix == "xmlns" || a.space == "" && a.local == "xmlns" {
				continue
			}
			if !ooxAttributeListed(a.local) || ooxValueOK(a.local, a.value, declared) {
				continue
			}
			fn(e, a)
		}
	})
}

// TestOOXMLFreeTextInputsHaveDecisions: every free-text pair in the real input
// has a row in the reviewed table.
func TestOOXMLFreeTextInputsHaveDecisions(t *testing.T) {
	missing := map[string]int{}
	for _, path := range surveyPaths(t) {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, root := range partsOf(data) {
			ooxmlFreeTextAttrs(root, func(e *xmlNode, a xmlAttr) {
				if ooxReview(e.local, a.local) == "" {
					missing[e.local+"@"+a.local]++
				}
			})
		}
	}
	if len(missing) > 0 {
		t.Errorf("free-text pairs with no reviewed decision: %v", missing)
	}
}

// TestOOXMLSurvivingFreeTextIsListed: the free text that survives cleaning is
// listed under kept or neutralised. A removed pair must not survive at all.
func TestOOXMLSurvivingFreeTextIsListed(t *testing.T) {
	survivors := map[string]int{}
	for _, path := range surveyPaths(t) {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		res, err := Clean(context.Background(), data, Options{})
		if err != nil {
			continue
		}
		for _, root := range partsOf(res.Data) {
			ooxmlFreeTextAttrs(root, func(e *xmlNode, a xmlAttr) {
				survivors[e.local+"@"+a.local]++
			})
		}
	}
	var bad []string
	for key := range survivors {
		parts := strings.SplitN(key, "@", 2)
		switch ooxReview(parts[0], parts[1]) {
		case "kept", "neutralised":
		default:
			bad = append(bad, key)
		}
	}
	sort.Strings(bad)
	if len(bad) > 0 {
		t.Errorf("free text survived without a kept or neutralised decision: %v", bad)
	}
	if out := os.Getenv("OOXML_SURVEY_OUT"); out != "" {
		f, err := os.Create(out)
		if err == nil {
			defer f.Close()
			keys := make([]string, 0, len(survivors))
			for k := range survivors {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Fprintf(f, "%s\t%d\n", k, survivors[k])
			}
		}
	}
}
