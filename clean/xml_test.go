package clean

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
)

// The XML tests read the output with encoding/xml (the standard library parser),
// so expected names and text never come from this package's own parser.

// xmlNames returns the element and attribute local names of a document, read by
// encoding/xml, and fails if the document is not well-formed.
func xmlNames(t *testing.T, data []byte) []string {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	var names []string
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return names
		}
		if err != nil {
			t.Fatalf("output is not well-formed: %v\n%s", err, data)
		}
		if se, ok := tok.(xml.StartElement); ok {
			names = append(names, se.Name.Local)
		}
	}
}

// TestXMLMetadataRemovedAtEveryLevel plants a canary in a metadata vocabulary
// (Dublin Core, XMP, RDF) at the root, a child and a grandchild: as an element,
// an attribute, a namespace declaration, text and a comment, and in processing
// instructions. None may survive, and the unknown content around it must.
func TestXMLMetadataRemovedAtEveryLevel(t *testing.T) {
	in := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!-- CANARY7731 comment at the top -->
<?app CANARY7731 pi?>
<doc xmlns="urn:example:doc" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:x="adobe:ns:meta/" dc:title="CANARY7731 root attr" x:xmptk="CANARY7731 tool">
  <dc:creator>CANARY7731 creator</dc:creator>
  <meta xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
    <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
      <rdf:Description rdf:about="CANARY7731 about">CANARY7731 rdf text</rdf:Description>
    </rdf:RDF>
    <!-- CANARY7731 nested comment -->
    <body>
      <section>
        <note>keep this text</note>
        <dc:rights xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:rights>CANARY7731 deep rights</dc:rights></dc:rights>
      </section>
    </body>
  </meta>
  <payload data="kept">visible content</payload>
</doc>
`)
	res := mustClean(t, in, Options{})
	if res.Format != FormatXML {
		t.Fatalf("format = %s, want XML", res.Format)
	}
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("a planted canary survived:\n%s", res.Data)
	}
	for _, want := range []string{"keep this text", "visible content", "payload", "note"} {
		if !bytes.Contains(res.Data, []byte(want)) {
			t.Fatalf("unknown content %q was dropped:\n%s", want, res.Data)
		}
	}
	names := xmlNames(t, res.Data)
	for _, bad := range []string{"RDF", "Description", "creator", "rights"} {
		for _, n := range names {
			if n == bad {
				t.Fatalf("metadata element %s kept:\n%s", bad, res.Data)
			}
		}
	}
	if _, ok := findKind(res.Report.Removed, KindXMP); !ok {
		t.Fatal("metadata removal not reported")
	}
}

// TestXMLUnknownVocabularyKept checks element and attribute content of a
// vocabulary this package does not know is kept, and listed under Kept.
func TestXMLUnknownVocabularyKept(t *testing.T) {
	in := []byte(`<r xmlns:v="urn:example:vocab"><v:item v:code="CANARY7731attr">CANARY7731 content</v:item></r>`)
	res := mustClean(t, in, Options{})
	if !bytes.Contains(res.Data, []byte("CANARY7731 content")) || !bytes.Contains(res.Data, []byte("CANARY7731attr")) {
		t.Fatalf("unknown vocabulary content was not kept:\n%s", res.Data)
	}
	if _, ok := findKind(res.Report.Kept, KindStructure); !ok {
		t.Fatal("unknown vocabulary content is not listed under Kept")
	}
}

// TestXMLInkscapeRemoved checks editor metadata (Inkscape and Sodipodi) is
// removed like the SVG cleaner removes it, in a generic XML file.
func TestXMLInkscapeRemoved(t *testing.T) {
	in := []byte(`<r xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape" xmlns:sodipodi="http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd">
<inkscape:label>CANARY7731 label</inkscape:label>
<sodipodi:namedview inkscape:cx="CANARY7731 cx"/>
<item inkscape:label="CANARY7731 attr">ok</item>
</r>`)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("editor metadata survived:\n%s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte(">ok<")) {
		t.Fatal("ordinary content dropped")
	}
}

// TestXMLEntityDTDRefused checks a DTD that declares entities, or an internal
// subset, is refused: its declarations would change the text.
func TestXMLEntityDTDRefused(t *testing.T) {
	cases := []string{
		`<!DOCTYPE r [<!ENTITY e "CANARY7731">]><r>&e;</r>`,
		`<!DOCTYPE r [<!ATTLIST r a CDATA "CANARY7731">]><r/>`,
	}
	for _, in := range cases {
		if _, err := Clean(context.Background(), []byte(in), Options{}); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("%s: err = %v, want ErrUnsupported", in, err)
		}
	}
}

// TestXMLProcessingInstructions checks an xml-stylesheet with a relative target is
// kept and one with an external target is dropped, and other processing
// instructions are dropped.
func TestXMLProcessingInstructions(t *testing.T) {
	in := []byte(`<?xml-stylesheet href="local.xsl" type="text/xsl"?>
<?xml-stylesheet href="http://example.com/CANARY7731.xsl"?>
<?other CANARY7731?>
<r/>`)
	res := mustClean(t, in, Options{})
	if bytes.Contains(res.Data, []byte("CANARY7731")) {
		t.Fatalf("external stylesheet or processing instruction survived:\n%s", res.Data)
	}
	if !bytes.Contains(res.Data, []byte(`href="local.xsl"`)) {
		t.Fatal("relative stylesheet was dropped")
	}
}

// TestXMLNonUTF8Refused checks a declared non-UTF-8 encoding is refused, because
// the rewrite would not reproduce the bytes.
func TestXMLNonUTF8Refused(t *testing.T) {
	in := []byte(`<?xml version="1.0" encoding="ISO-8859-1"?><r>caf` + "\xe9" + `</r>`)
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestXMLMalformedRefused checks broken XML and a second root element are refused.
func TestXMLMalformedRefused(t *testing.T) {
	for _, in := range []string{`<a><b></a>`, `<a/><b/>`, `<a/>CANARY7731 trailing`} {
		if _, err := Clean(context.Background(), []byte(in), Options{}); err == nil {
			t.Fatalf("%q: accepted", in)
		} else if !errors.Is(err, ErrMalformed) && !errors.Is(err, ErrUnsupported) {
			t.Fatalf("%q: untyped error %v", in, err)
		}
	}
}

// TestXMLIdempotent checks Clean(Clean(x)) == Clean(x), and the second report
// removes nothing.
func TestXMLIdempotent(t *testing.T) {
	in := []byte(`<?xml version="1.0"?><!-- c --><r xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:x>CANARY7731</dc:x><v xmlns="urn:v">keep</v></r>`)
	first := mustClean(t, in, Options{})
	second := mustClean(t, first.Data, Options{})
	if !bytes.Equal(first.Data, second.Data) {
		t.Fatalf("second clean changed the output:\n%s\n%s", first.Data, second.Data)
	}
	if len(second.Report.Removed) != 0 {
		t.Fatalf("second clean removed %+v", second.Report.Removed)
	}
	if strings.Contains(string(first.Data), "CANARY7731") {
		t.Fatal("canary survived")
	}
}

// TestXMLMetadataRootRefused checks a document whose root element is a metadata
// element is refused: removing the root would leave no XML at all.
func TestXMLMetadataRootRefused(t *testing.T) {
	in := []byte(`<rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="CANARY7731"/></rdf:RDF>`)
	if _, err := Clean(context.Background(), in, Options{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestXMLEntityWordInIdentifierAccepted checks a DOCTYPE with only a public
// identifier is accepted even when the identifier contains the word ENTITY: the
// DOCTYPE is dropped, nothing is declared.
func TestXMLEntityWordInIdentifierAccepted(t *testing.T) {
	in := `<!DOCTYPE html PUBLIC "-//W3C//ENTITY set//EN" "http://example.com/a.dtd"><html><body>kept</body></html>`
	res, err := Clean(context.Background(), []byte(in), Options{})
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	if !bytes.Contains(res.Data, []byte("<body>kept</body>")) {
		t.Fatalf("the body was lost:\n%s", res.Data)
	}
	if bytes.Contains(res.Data, []byte("DOCTYPE")) {
		t.Fatalf("the DOCTYPE was kept:\n%s", res.Data)
	}
}

// TestSVGInternalSubsetRefused checks an SVG with an internal DTD subset is
// refused, as XML is, rather than having the subset dropped silently. An ATTLIST
// default could change how the picture renders.
func TestSVGInternalSubsetRefused(t *testing.T) {
	in := `<?xml version="1.0"?><!DOCTYPE svg [ <!ATTLIST rect width CDATA "9"> ]><svg xmlns="http://www.w3.org/2000/svg"><rect height="1"/></svg>`
	_, err := Clean(context.Background(), []byte(in), Options{})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}

// TestUndeclaredPrefixRefused checks a name with a prefix no element declares is
// refused, in XML and in SVG. Written without its prefix, the name would be an
// invalid name (a digit first) or a different attribute.
func TestUndeclaredPrefixRefused(t *testing.T) {
	for _, in := range []string{
		`<r A:0=""></r>`,
		`<r A:x="1"/>`,
	} {
		_, err := Clean(context.Background(), []byte(in), Options{})
		if !errors.Is(err, ErrMalformed) {
			t.Fatalf("%q: err = %v, want ErrMalformed", in, err)
		}
	}
}
