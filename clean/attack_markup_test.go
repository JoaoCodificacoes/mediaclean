package clean

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf16"
)

func atkSVG(head, body string) []byte {
	return []byte(head + `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" width="9" height="9">` + body + `</svg>`)
}

// xmlLaughs: n levels of entities, each ten of the one below.
func xmlLaughs(n int) string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE svg [<!ENTITY a0 \"lol\">")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "<!ENTITY a%d \"%s\">", i, strings.Repeat(fmt.Sprintf("&a%d;", i-1), 10))
	}
	b.WriteString("]>")
	return b.String()
}

func svgLaughs(n int) []byte { return atkSVG(xmlLaughs(n), fmt.Sprintf("<text>&a%d;</text>", n)) }

// svgQuadratic: one long entity used n times.
func svgQuadratic(n int) []byte {
	return atkSVG(`<!DOCTYPE svg [<!ENTITY a "`+strings.Repeat("x", n)+`">]>`, "<text>"+strings.Repeat("&a;", n)+"</text>")
}

func svgExternalEntity(int) []byte {
	return atkSVG(`<!DOCTYPE svg [<!ENTITY a SYSTEM "file:///etc/hostname"><!ENTITY % p SYSTEM "http://127.0.0.1:9/x.dtd">%p;]>`, "<text>&a;</text>")
}

func svgDeep(n int) []byte { return atkSVG("", strings.Repeat("<g>", n)+strings.Repeat("</g>", n)) }

func svgManyAttributes(n int) []byte {
	var b strings.Builder
	b.WriteString("<g")
	for i := range n {
		fmt.Fprintf(&b, " a%d='1'", i)
	}
	return atkSVG("", b.String()+"/>")
}

func svgManyNamespaces(n int) []byte {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "<g xmlns:n%d='u%d'>", i, i)
	}
	return atkSVG("", b.String()+strings.Repeat("</g>", n))
}

// xmlPrefixes: 2000 prefixes on the root and n elements in it, each with a name that
// needs its prefix looked up.
func xmlPrefixes(root, rest string, n int) string {
	var b strings.Builder
	b.WriteString("<" + root)
	for i := range 2000 {
		fmt.Fprintf(&b, " xmlns:p%d='urn:%d'", i, i)
	}
	b.WriteString(rest + ">" + strings.Repeat("<p0:a p0:b='1'/>", n))
	return b.String()
}

func svgPrefixes(n int) []byte {
	return []byte(xmlPrefixes("svg", ` xmlns="http://www.w3.org/2000/svg"`, n) + "</svg>")
}

func xmlManyPrefixes(n int) []byte { return []byte(xmlPrefixes("r", "", n) + "</r>") }

// svgzAttributes: one element with n empty attributes, compressed.
func svgzAttributes(n int) []byte { return atkGzip(atkSVG("", "<g"+strings.Repeat(" a=''", n)+"/>")) }

// svgRounds: a sheet whose custom properties are dropped one per pass, with n pictures
// that each inflate 16 MiB.
func svgRounds(n int) []byte {
	png := `<image href="data:image/png;base64,` + atkBase64(pngManyProfiles(1)) + `"/>`
	var b strings.Builder
	for i := range 12 {
		fmt.Fprintf(&b, ".a{--v%d:var(--v%d)}", i, i-1)
	}
	return atkSVG("", "<style>"+b.String()+"</style>"+strings.Repeat(png, n))
}

// zipOfSVG: n members of 45000 empty elements each.
func zipOfSVG(n int) []byte {
	svg := atkSVG("", strings.Repeat("<a/>", 45000))
	return atkZIP(n, func(i int) (string, []byte) { return fmt.Sprintf("%d.svg", i), svg })
}

func svgLongName(n int) []byte { return atkSVG("", "<"+strings.Repeat("a", n)+"/>") }

func svgManyElements(n int) []byte { return atkSVG("", strings.Repeat("<a/>", n)) }

func svgOpenTags(n int) []byte { return atkSVG("", strings.Repeat("<!--", n)) }

func svgOpenCDATA(n int) []byte { return atkSVG("", strings.Repeat("<![CDATA[", n)) }

func svgUTF16(n int) []byte {
	u := utf16.Encode([]rune("<?xml version=\"1.0\" encoding=\"UTF-16\"?>" + string(svgLaughs(n))))
	b := []byte{0xFF, 0xFE}
	for _, c := range u {
		b = le.AppendUint16(b, c)
	}
	return b
}

// svgCSS wraps a style sheet.
func svgCSS(css string) []byte { return atkSVG("", "<style>"+css+"</style><rect class='a'/>") }

func cssManyRules(n int) []byte { return svgCSS(strings.Repeat(".a{fill:red}", n)) }

func cssOpenBlocks(n int) []byte { return svgCSS(strings.Repeat("a{(", n)) }

func cssOpenComments(n int) []byte { return svgCSS(strings.Repeat("/*", n)) }

func cssOpenStrings(n int) []byte { return svgCSS(strings.Repeat("\"a\\\n", n)) }

func cssImports(n int) []byte { return svgCSS(strings.Repeat("@import url(http://127.0.0.1:9/);", n)) }

func cssURLs(n int) []byte {
	return svgCSS(strings.Repeat(".a{fill:url(#b);x:u\\72l(http://127.0.0.1:9/)}", n))
}

func cssVars(n int) []byte {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, ".a{--v%d:var(--v%d) var(--v%d)}", i, i+1, i+1)
	}
	return svgCSS(b.String())
}

func cssStyleElements(n int) []byte {
	return atkSVG("", strings.Repeat("<style>.a{fill:red}</style>", n))
}

func svgStyleAttributes(n int) []byte {
	return atkSVG("", strings.Repeat("<g style='fill:red;stroke:url(#a)'/>", n))
}

// svgUseBomb: n levels of groups that each use the one below ten times.
func svgUseBomb(n int) []byte {
	var b strings.Builder
	b.WriteString("<rect id='u0' width='1' height='1'/>")
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "<g id='u%d'>%s</g>", i, strings.Repeat(fmt.Sprintf("<use href='#u%d'/>", i-1), 10))
	}
	return atkSVG("", b.String())
}

// svgDataPictures: n data addresses with a picture in each.
func svgDataPictures(n int) []byte {
	pic := atkBase64(pngManyProfiles(1))
	return atkSVG("", strings.Repeat("<image href='data:image/png;base64,"+pic+"'/>", n))
}

// svgNestedData: SVG pictures in data addresses, n deep.
func svgNestedData(n int) []byte {
	b := atkSVG("", "<rect/>")
	for range n {
		b = atkSVG("", "<image href='data:image/svg+xml;base64,"+atkBase64(b)+"'/>")
	}
	return b
}

func svgzBomb(n int) []byte {
	return atkGzip(append([]byte("<svg xmlns='http://www.w3.org/2000/svg'><!--"), append(bytes.Repeat([]byte(" "), n<<20), "--></svg>"...)...))
}

func xmpLaughs(n int) []byte {
	x := []byte("http://ns.adobe.com/xap/1.0/\x00" + xmlLaughs(9) + "<x>&a9;</x>")
	return atkJPEG(16, 16, bytes.Repeat(jpegSegment(0xE1, x), n))
}

func markupAttacks() []attack {
	return []attack{
		{name: "svg-laughs", n: 9, build: svgLaughs},
		{name: "svg-quadratic", n: 100000, build: svgQuadratic},
		{name: "svg-external-entity", build: svgExternalEntity},
		{name: "svg-deep", n: 200000, build: svgDeep},
		{name: "svg-many-attributes", n: 1000000, build: svgManyAttributes},
		{name: "svg-many-namespaces", n: 30000, build: svgManyNamespaces},
		{name: "svg-prefixes", n: 40000, build: svgPrefixes},
		{name: "xml-prefixes", n: 40000, build: xmlManyPrefixes},
		{name: "svgz-attributes", n: 12000000, build: svgzAttributes},
		{name: "svg-rounds", n: 3, build: svgRounds},
		{name: "zip-of-svg", n: 300, build: zipOfSVG},
		{name: "svg-long-name", n: 1 << 22, build: svgLongName},
		{name: "svg-many-elements", n: 90000, build: svgManyElements},
		{name: "svg-open-comments", n: 200000, build: svgOpenTags},
		{name: "svg-open-cdata", n: 100000, build: svgOpenCDATA},
		{name: "svg-utf16-laughs", n: 9, build: svgUTF16},
		{name: "css-many-rules", n: 80000, build: cssManyRules},
		{name: "css-open-blocks", n: 200000, build: cssOpenBlocks},
		{name: "css-open-comments", n: 400000, build: cssOpenComments},
		{name: "css-open-strings", n: 200000, build: cssOpenStrings},
		{name: "css-imports", n: 30000, build: cssImports},
		{name: "css-urls", n: 20000, build: cssURLs},
		{name: "css-variables", n: 20000, build: cssVars},
		{name: "css-style-elements", n: 30000, build: cssStyleElements},
		{name: "svg-style-attributes", n: 25000, build: svgStyleAttributes},
		{name: "svg-use-bomb", n: 1000, build: svgUseBomb},
		{name: "svg-data-pictures", n: 30, build: svgDataPictures},
		{name: "svg-nested-data", n: 20, build: svgNestedData},
		{name: "svgz-bomb", n: 200, build: svgzBomb, refuse: ErrLimit},
		{name: "xmp-laughs", n: 1000, build: xmpLaughs},
	}
}
