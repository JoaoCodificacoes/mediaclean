package clean

import (
	"regexp"
	"strings"
	"testing"
)

// styleIDsDocument uses style ids that start with a digit, and an id with
// digits only after a letter, in the body and in a numbering level. The
// numbering links must keep their references to the renamed styles.
const styleIDsDocument = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
	`<w:p><w:pPr><w:pStyle w:val="1Dash"/></w:pPr><w:r><w:rPr><w:rStyle w:val="3Char"/></w:rPr><w:t>TEXT7731</w:t></w:r></w:p>` +
	`</w:body></w:document>`

const styleIDsStyles = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
	`<w:style w:type="paragraph" w:styleId="1Dash"><w:name w:val="1Dash"/></w:style>` +
	`<w:style w:type="paragraph" w:styleId="1bullet0"><w:name w:val="1bullet0"/></w:style>` +
	`<w:style w:type="paragraph" w:styleId="2"><w:name w:val="2"/></w:style>` +
	`<w:style w:type="character" w:styleId="3Char"><w:name w:val="3Char"/></w:style>` +
	`<w:style w:type="paragraph" w:styleId="4"><w:name w:val="4"/><w:basedOn w:val="1Dash"/><w:next w:val="1bullet0"/><w:link w:val="3Char"/></w:style>` +
	`</w:styles>`

const styleIDsNumbering = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:numbering xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
	`<w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:pStyle w:val="1Dash"/></w:lvl>` +
	`<w:lvl w:ilvl="1"><w:pStyle w:val="1bullet0"/></w:lvl>` +
	`<w:lvl w:ilvl="2"><w:pStyle w:val="2"/></w:lvl></w:abstractNum></w:numbering>`

// TestOOXMLStyleIDsStartingWithDigit checks that every style reference to a style
// whose id starts with a digit is renamed to the output name of that style.
func TestOOXMLStyleIDsStartingWithDigit(t *testing.T) {
	p, ov := docxParts()
	p.put("word/document.xml", styleIDsDocument)
	p.put("word/styles.xml", styleIDsStyles)
	p.put("word/numbering.xml", styleIDsNumbering)
	p.put("word/_rels/document.xml.rels", docxDocRels([4]string{"rId22", relBase + "numbering", "numbering.xml", ""}))
	ov["word/numbering.xml"] = ctXMLWord + "numbering+xml"
	data := p.finish(ov)
	_, out := cleanDOCX(t, data, Options{})
	requireNoCanary(t, out, ooxCanary)
	pkg := readPkg(t, out)
	num := string(pkg["word/numbering.xml"])
	refs := regexp.MustCompile(`w:pStyle w:val="([^"]*)"`).FindAllStringSubmatch(num, -1)
	if len(refs) != 3 {
		t.Fatalf("numbering keeps %d of 3 style links: %s", len(refs), num)
	}
	styles := string(pkg["word/styles.xml"])
	for _, ref := range []string{`w:basedOn w:val="`, `w:next w:val="`, `w:link w:val="`} {
		m := regexp.MustCompile(regexp.QuoteMeta(ref) + `([^"]*)"`).FindStringSubmatch(styles)
		if m == nil || m[1] == "" || !strings.Contains(styles, `w:styleId="`+m[1]+`"`) {
			t.Errorf("%s... does not name a style of the output: %s", ref, styles)
		}
	}
	if doc := string(pkg["word/document.xml"]); !strings.Contains(doc, `w:rStyle w:val="`) {
		t.Error("the character style reference of the body was dropped")
	}
	for _, r := range refs {
		if r[1] == "" || !strings.Contains(styles, `w:styleId="`+r[1]+`"`) {
			t.Errorf("numbering link %q does not name a style of the output", r[1])
		}
	}
}

// TestOOXMLLatentNamesKeepCorpusNames checks that a latent style name the corpus
// uses is kept, including one with parentheses.
func TestOOXMLLatentNamesKeepCorpusNames(t *testing.T) {
	for _, name := range []string{"Normal (Web)", "Normal Indent"} {
		if !ooxLatentNameOK(name) {
			t.Errorf("latent style name %q is refused", name)
		}
	}
}

// TestOOXMLNumbersAcceptVMLFixedPoint checks that a crop value in VML fixed-point
// form (a number and the suffix f, as Office writes it) is kept as a number.
func TestOOXMLNumbersAcceptVMLFixedPoint(t *testing.T) {
	for _, v := range []string{"-65520f", "14003f", "0.5", "NaN"} {
		if !ooxNumberOK(v) {
			t.Errorf("number %q is refused", v)
		}
	}
	for _, v := range []string{"f", "CANARY7731f", "1f2"} {
		if ooxNumberOK(v) {
			t.Errorf("not a number %q is kept", v)
		}
	}
}
