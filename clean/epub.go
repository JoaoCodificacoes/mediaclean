package clean

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
)

// EPUB constants. The placeholder identifier and modified date are fixed, so a
// cleaned book cleaned again is unchanged.
const (
	epubMIME                = "application/epub+zip"
	epubPlaceholderID       = "urn:mediaclean:anonymous"
	epubPlaceholderModified = "2000-01-01T00:00:00Z"
	epubNCXType             = "application/x-dtbncx+xml"
	epubOPFType             = "application/oebps-package+xml"
	epubIDPFAlgorithm       = nsIDPFEmbed
	// epubObfuscatedPrefix is how many bytes of a font the IDPF scheme XORs.
	epubObfuscatedPrefix = 1040
)

// cleanEPUB cleans an EPUB 2 or EPUB 3 package. The package document keeps
// only the metadata the specification requires (identifier, title, language
// and the modified date), and the identifier is replaced with a fixed
// placeholder everywhere it appears, including in the NCX and in the key of
// obfuscated fonts, which are re-obfuscated. Content documents are cleaned as
// XML, their images and media are cleaned as files of their own, and any
// member that is not listed in the manifest is removed. DRM (rights.xml, or
// encryption.xml that encrypts more than the IDPF font scheme) refuses the book.
func cleanEPUB(j *job, data []byte) ([]byte, error) {
	arc, err := parseZIP(j, data)
	if err != nil {
		return nil, err
	}
	mem := arc.members
	if len(mem) == 0 || mem[0].name != "mimetype" || mem[0].method != 0 || string(mem[0].data) != epubMIME {
		return nil, fmt.Errorf("%w: EPUB mimetype must be the first stored member", ErrMalformed)
	}
	byName := make(map[string]int, len(mem))
	for i, m := range mem {
		byName[m.name] = i
	}
	if _, ok := byName["META-INF/rights.xml"]; ok {
		return nil, fmt.Errorf("%w: EPUB has rights management (rights.xml)", ErrEncrypted)
	}
	ci, ok := byName["META-INF/container.xml"]
	if !ok {
		return nil, fmt.Errorf("%w: EPUB container.xml is missing", ErrMalformed)
	}
	cont, err := epubParseMember(j, mem[ci])
	if err != nil {
		return nil, err
	}
	opfPath, err := epubRootfile(cont)
	if err != nil {
		return nil, err
	}
	oi, ok := byName[opfPath]
	if !ok {
		return nil, fmt.Errorf("%w: EPUB package document %q is missing", ErrMalformed, opfPath)
	}
	fonts, err := epubFontEntries(j, mem, byName)
	if err != nil {
		return nil, err
	}
	opf, err := epubParseMember(j, mem[oi])
	if err != nil {
		return nil, err
	}
	pkg := opf.docElement()
	if pkg == nil || !pkg.is(nsOPF, "package") {
		return nil, fmt.Errorf("%w: EPUB package document has no package element", ErrMalformed)
	}
	uid, ok := pkg.attrVal("", "unique-identifier")
	if !ok {
		return nil, fmt.Errorf("%w: EPUB package has no unique-identifier", ErrMalformed)
	}
	ident := epubIdentifier(pkg, uid)
	if ident == nil {
		return nil, fmt.Errorf("%w: EPUB unique-identifier %q matches no identifier", ErrMalformed, uid)
	}
	oldID := strings.TrimSpace(ident.textContent())

	var oldKey, newKey []byte
	if len(fonts) > 0 {
		if oldKey, err = epubOldFontKey(j, oldID, mem, byName, fonts); err != nil {
			return nil, err
		}
		newKey = epubFontKey(epubPlaceholderID)
	}

	// Manifest items, by full path in the archive.
	role := map[string]string{}
	if man := pkg.child(nsOPF, "manifest"); man != nil {
		for _, e := range man.kids {
			if !e.is(nsOPF, "item") {
				continue
			}
			href, _ := e.attrVal("", "href")
			mt, _ := e.attrVal("", "media-type")
			if full, ok := epubMemberPath(path.Dir(opfPath), href); ok {
				role[full] = mt
			}
		}
	}
	for full := range role {
		if _, ok := byName[full]; !ok {
			return nil, fmt.Errorf("%w: EPUB manifest lists missing member %q", ErrMalformed, full)
		}
	}

	commonXMLClean(j, opfPath, opf)
	epubCleanOPF(j, opfPath, pkg, ident)
	opfOut := serializeXML(opf)

	kept := map[string]bool{"mimetype": true, "META-INF/container.xml": true, opfPath: true}
	for name := range role {
		kept[name] = true
	}
	if _, ok := byName["META-INF/encryption.xml"]; ok {
		kept["META-INF/encryption.xml"] = true
	}

	var out []zipOut
	for _, m := range mem {
		if err := j.tick(); err != nil {
			return nil, err
		}
		name := m.name
		if strings.HasSuffix(name, "/") {
			j.remove(KindStructure, "directory entry "+name, 1)
			continue
		}
		o, keep, err := epubMemberOut(j, m, opfPath, opfOut, role, fonts, oldKey, newKey, kept)
		if err != nil {
			return nil, err
		}
		if keep {
			out = append(out, o)
		}
	}
	reportZIPMembersSet(j, mem)
	if len(arc.comment) > 0 {
		j.remove(KindComment, "ZIP archive comment", 1)
	}
	if arc.afterEnd > 0 {
		j.remove(KindTrailing, "bytes after the ZIP end record", arc.afterEnd)
	}
	if arc.unreferred > 0 {
		j.remove(KindTrailing, "bytes the ZIP directory does not describe", arc.unreferred)
	}
	return zipWrite(out)
}

// epubMemberOut decides and produces one member. keep is false for a member
// that is removed; the reason is in the report.
func epubMemberOut(j *job, m zipMember, opfPath string, opfOut []byte, role map[string]string,
	fonts map[string]bool, oldKey, newKey []byte, kept map[string]bool) (zipOut, bool, error) {
	name := m.name
	switch {
	case name == "mimetype":
		return zipOut{m: m, data: m.data, crc: m.crc, csize: m.csize, usize: m.usize}, true, nil
	case name == opfPath:
		o, err := zipOutFor(m, opfOut)
		return o, err == nil, err
	case name == "META-INF/container.xml":
		plain, err := epubInflate(j, m)
		if err != nil {
			return zipOut{}, false, err
		}
		root, err := parseXML(j, plain)
		if err != nil {
			return zipOut{}, false, fmt.Errorf("%s: %w", name, err)
		}
		commonXMLClean(j, name, root)
		o, err := zipOutFor(m, serializeXML(root))
		return o, err == nil, err
	case name == "META-INF/encryption.xml":
		return epubEncryptionOut(j, m, kept)
	case name == "META-INF/signatures.xml":
		j.remove(KindSignature, name, 1)
		return zipOut{}, false, nil
	case strings.HasPrefix(name, "META-INF/"):
		j.remove(KindProvenance, "package file "+name, 1)
		return zipOut{}, false, nil
	}
	mt, listed := role[name]
	if !listed {
		j.remove(KindUnknownBlock, "unlisted member "+name, 1)
		return zipOut{}, false, nil
	}
	o, err := epubContentOut(j, m, mt, fonts[name], oldKey, newKey)
	return o, err == nil, err
}

// epubContentOut cleans one manifest item by its media type.
func epubContentOut(j *job, m zipMember, mt string, obfuscated bool, oldKey, newKey []byte) (zipOut, error) {
	name := m.name
	switch {
	case obfuscated:
		plain, err := epubInflate(j, m)
		if err != nil {
			return zipOut{}, err
		}
		if oldKey != nil && string(oldKey) != string(newKey) {
			plain = epubXORPrefix(epubXORPrefix(plain, oldKey), newKey)
		}
		j.keep(KindStructure, "font kept, name table not cleaned: "+name, 1)
		return zipOutFor(m, plain)
	case mt == epubNCXType:
		plain, err := epubInflate(j, m)
		if err != nil {
			return zipOut{}, err
		}
		root, err := parseXML(j, plain)
		if err != nil {
			return zipOut{}, fmt.Errorf("%s: %w", name, err)
		}
		epubCleanNCX(j, name, root)
		return zipOutFor(m, serializeXML(root))
	case mt == "image/svg+xml":
		plain, err := epubInflate(j, m)
		if err != nil {
			return zipOut{}, err
		}
		cleaned, sub, err := cleanEmbedded(j, plain)
		if err != nil {
			return zipOut{}, fmt.Errorf("%w: SVG %q cannot be cleaned: %v", ErrUnsupported, name, err)
		}
		mergeMemberReport(j, name, sub.report())
		return zipOutFor(m, cleaned)
	case strings.HasPrefix(mt, "image/"), strings.HasPrefix(mt, "audio/"), strings.HasPrefix(mt, "video/"):
		plain, err := epubInflate(j, m)
		if err != nil {
			return zipOut{}, err
		}
		cleaned, sub, err := cleanEmbedded(j, plain)
		if err != nil {
			return zipOut{}, fmt.Errorf("%w: %s %q cannot be cleaned: %v", ErrUnsupported, mt, name, err)
		}
		mergeMemberReport(j, name, sub.report())
		return zipOutFor(m, cleaned)
	case epubIsKeptText(mt):
		plain, err := epubInflate(j, m)
		if err != nil {
			return zipOut{}, err
		}
		j.keep(KindScript, "script or caption kept without cleaning: "+name, 1)
		return zipOutFor(m, plain)
	case epubIsFontType(mt):
		j.keep(KindStructure, "font kept, name table not cleaned: "+name, 1)
		return zipOut{m: m, data: m.data, crc: m.crc, csize: m.csize, usize: m.usize}, nil
	case mt == "text/css":
		plain, err := epubInflate(j, m)
		if err != nil {
			return zipOut{}, err
		}
		cleaned, n := stripCSSComments(plain)
		if n > 0 {
			j.remove(KindComment, fmt.Sprintf("CSS comments: %s (%d)", name, n), n)
		}
		return zipOutFor(m, cleaned)
	case epubIsXMLType(mt):
		plain, err := epubInflate(j, m)
		if err != nil {
			return zipOut{}, err
		}
		cleaned, err := cleanEPUBXML(j, name, plain, mt)
		if err != nil {
			return zipOut{}, err
		}
		return zipOutFor(m, cleaned)
	}
	return zipOut{}, fmt.Errorf("%w: EPUB member %q has media type %q, which this cleaner does not handle", ErrUnsupported, name, mt)
}

// epubEncryptionOut keeps encryption.xml for the IDPF font obfuscation entries
// that still have a member, and refuses any other encryption.
func epubEncryptionOut(j *job, m zipMember, kept map[string]bool) (zipOut, bool, error) {
	plain, err := epubInflate(j, m)
	if err != nil {
		return zipOut{}, false, err
	}
	root, err := parseXML(j, plain)
	if err != nil {
		return zipOut{}, false, fmt.Errorf("%s: %w", m.name, err)
	}
	commonXMLClean(j, m.name, root)
	root.prune(func(c *xnode) bool {
		if !c.is(nsXMLEnc, "EncryptedData") {
			return false
		}
		uri := ""
		if cr := c.child(nsXMLEnc, "CipherData"); cr != nil {
			if ref := cr.child(nsXMLEnc, "CipherReference"); ref != nil {
				uri, _ = ref.attrVal("", "URI")
			}
		}
		if em := c.child(nsXMLEnc, "EncryptionMethod"); em == nil || !epubIsObfuscation(em) {
			j.remove(KindStructure, "encryption entry (not the IDPF font scheme)", 1)
			return true
		}
		if !kept[epubPathOf(uri)] {
			j.remove(KindStructure, "font entry for a removed member", 1)
			return true
		}
		return false
	})
	o, err := zipOutFor(m, serializeXML(root))
	return o, err == nil, err
}

// epubIsObfuscation reports whether an EncryptionMethod names the IDPF font scheme.
func epubIsObfuscation(em *xnode) bool {
	alg, _ := em.attrVal("", "Algorithm")
	return alg == epubIDPFAlgorithm
}

// epubFontEntries lists the members that encryption.xml says are obfuscated
// fonts. Any other encryption is refused.
func epubFontEntries(j *job, mem []zipMember, byName map[string]int) (map[string]bool, error) {
	fonts := map[string]bool{}
	ei, ok := byName["META-INF/encryption.xml"]
	if !ok {
		return fonts, nil
	}
	plain, err := epubInflate(j, mem[ei])
	if err != nil {
		return nil, err
	}
	root, err := parseXML(j, plain)
	if err != nil {
		return nil, err
	}
	doc := root.docElement()
	var refuse bool
	if doc != nil {
		doc.eachElem(func(e *xnode) {
			if !e.is(nsXMLEnc, "EncryptedData") {
				return
			}
			em := e.child(nsXMLEnc, "EncryptionMethod")
			if em == nil || !epubIsObfuscation(em) {
				refuse = true
				return
			}
			if cd := e.child(nsXMLEnc, "CipherData"); cd != nil {
				if ref := cd.child(nsXMLEnc, "CipherReference"); ref != nil {
					uri, _ := ref.attrVal("", "URI")
					fonts[epubPathOf(uri)] = true
				}
			}
		})
	}
	if refuse {
		return nil, fmt.Errorf("%w: EPUB content is encrypted (not the IDPF font scheme)", ErrEncrypted)
	}
	return fonts, nil
}

// epubRootfile returns the full path of the one package document named in
// container.xml. More than one rootfile is refused.
func epubRootfile(cont *xnode) (string, error) {
	doc := cont.docElement()
	if doc == nil {
		return "", fmt.Errorf("%w: container.xml has no root", ErrMalformed)
	}
	var found []string
	doc.eachElem(func(e *xnode) {
		if e.is(nsOCF, "rootfile") {
			if mt, _ := e.attrVal("", "media-type"); mt == epubOPFType {
				if full, ok := e.attrVal("", "full-path"); ok {
					found = append(found, full)
				}
			}
		}
	})
	if len(found) != 1 {
		return "", fmt.Errorf("%w: EPUB has %d package documents, this cleaner handles one", ErrUnsupported, len(found))
	}
	if !safeZIPName(found[0]) {
		return "", fmt.Errorf("%w: unsafe package path", ErrMalformed)
	}
	return found[0], nil
}

// epubIdentifier finds the dc:identifier whose id attribute is uid.
func epubIdentifier(pkg *xnode, uid string) *xnode {
	md := pkg.child(nsOPF, "metadata")
	if md == nil {
		return nil
	}
	for _, c := range md.kids {
		if c.is(nsDC, "identifier") {
			if id, _ := c.attrVal("", "id"); id == uid {
				return c
			}
		}
	}
	return nil
}

// epubCleanOPF keeps the required metadata of the package document and
// replaces the identifier and modified date with the placeholders. The caller
// has already removed comments and other top-level nodes.
func epubCleanOPF(j *job, name string, pkg, ident *xnode) {
	md := pkg.child(nsOPF, "metadata")
	if md == nil {
		return
	}
	md.prune(func(c *xnode) bool {
		if c.kind != xElem {
			return false
		}
		switch {
		case c == ident:
			if c.textContent() != epubPlaceholderID {
				c.setText(epubPlaceholderID)
				j.remove(KindProvenance, name+": identifier replaced with a placeholder", 1)
			}
			// The scheme (for example ISBN or URI) describes the old identifier.
			c.dropAttrs(func(a xattr) bool { return a.local == "scheme" }, func(a xattr) {
				j.remove(KindProvenance, name+": identifier scheme", 1)
			})
			return false
		case c.is(nsDC, "title"), c.is(nsDC, "language"):
			j.keep(KindStructure, name+": "+c.name+" kept", 1)
			return false
		case c.is(nsOPF, "meta"):
			prop, _ := c.attrVal("", "property")
			if prop == "dcterms:modified" {
				if c.textContent() != epubPlaceholderModified {
					c.setText(epubPlaceholderModified)
					j.remove(KindDates, name+": modified date fixed", 1)
				}
				return false
			}
			if nm, _ := c.attrVal("", "name"); nm == "cover" {
				j.keep(KindStructure, name+": cover reference kept", 1)
				return false
			}
			j.remove(epubMetaKind(c), name+": meta "+firstNonEmpty(prop, c.attrNameValue("name")), 1)
			return true
		case c.is(nsOPF, "link"):
			j.remove(KindProvenance, name+": link", 1)
			return true
		}
		j.remove(epubMetadataKind(c), name+": "+c.name, 1)
		return true
	})
}

// epubMetadataKind names what a dropped Dublin Core element held.
func epubMetadataKind(c *xnode) Kind {
	switch {
	case c.is(nsDC, "creator"), c.is(nsDC, "contributor"):
		return KindAuthor
	case c.is(nsDC, "date"):
		return KindDates
	case c.is(nsDC, "subject"):
		return KindTags
	case c.is(nsDC, "description"):
		return KindComment
	}
	return KindProvenance
}

// epubMetaKind names what a dropped meta element held. Calibre and Sigil
// write their own tags, which name the tool that made the book.
func epubMetaKind(c *xnode) Kind {
	nm, _ := c.attrVal("", "name")
	if strings.HasPrefix(nm, "calibre") || strings.HasPrefix(strings.ToLower(nm), "sigil") {
		return KindSoftware
	}
	return KindProvenance
}

// attrNameValue returns the value of an unqualified attribute, or "".
func (n *xnode) attrNameValue(name string) string {
	v, _ := n.attrVal("", name)
	return v
}

// firstNonEmpty returns the first of a and b that is not empty.
func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// epubCleanNCX keeps the NCX head entries the specification names, sets the
// dtb:uid to the placeholder, and drops the author and navigation information.
func epubCleanNCX(j *job, name string, root *xnode) {
	commonXMLClean(j, name, root)
	doc := root.docElement()
	if doc == nil {
		return
	}
	if head := doc.child(nsNCX, "head"); head != nil {
		head.prune(func(c *xnode) bool {
			if !c.is(nsNCX, "meta") {
				return false
			}
			nm, _ := c.attrVal("", "name")
			if nm == "dtb:uid" {
				if v, _ := c.attrVal("", "content"); v != epubPlaceholderID {
					c.setAttrValue("", "content", epubPlaceholderID)
					j.remove(KindProvenance, name+": NCX identifier replaced", 1)
				}
				return false
			}
			if strings.HasPrefix(nm, "dtb:") {
				return false
			}
			j.remove(KindProvenance, name+": NCX head meta "+nm, 1)
			return true
		})
	}
	doc.prune(func(c *xnode) bool {
		switch {
		case c.is(nsNCX, "docAuthor"):
			j.remove(KindAuthor, name+": NCX docAuthor", 1)
			return true
		case c.is(nsNCX, "navInfo"):
			j.remove(KindProvenance, name+": NCX navInfo", 1)
			return true
		}
		return false
	})
}

// cleanEPUBXML cleans a content document or another XML member. An XHTML
// DOCTYPE is replaced with the HTML5 form, so the DTD (and any entity it
// declares) is never needed and never fetched. Head metadata that names an
// author or a generator is removed.
func cleanEPUBXML(j *job, name string, plain []byte, mt string) ([]byte, error) {
	root, err := parseXML(j, plain)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	xhtml := mt == "application/xhtml+xml" || mt == "text/html"
	root.prune(func(c *xnode) bool {
		switch {
		case c.kind == xComment:
			j.remove(KindComment, name+": XML comment", 1)
			return true
		case c.kind == xPI && !xmlDeclOnly(c):
			j.remove(KindStructure, name+": processing instruction "+c.name, 1)
			return true
		case c.kind == xDirective:
			if !xhtml {
				j.remove(KindStructure, name+": DOCTYPE declaration", 1)
				return true
			}
			if !isHTML5Doctype(c.text) {
				j.remove(KindStructure, name+": DOCTYPE declaration replaced", 1)
				c.text = "DOCTYPE html"
			}
		}
		return false
	})
	if doc := root.docElement(); doc != nil && (doc.local == "html" && (doc.ns == nsXHTML || doc.ns == "")) {
		epubCleanHead(j, name, doc)
	}
	return serializeXML(root), nil
}

// isHTML5Doctype reports whether a directive is exactly "DOCTYPE html".
func isHTML5Doctype(text string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(text), " "), "DOCTYPE html")
}

// epubCleanHead removes head meta elements that name an author, a generator or
// a date. A charset, an http-equiv declaration and a viewport are kept.
func epubCleanHead(j *job, name string, html *xnode) {
	head := html.child(nsXHTML, "head")
	if head == nil {
		head = html.child("", "head")
	}
	if head == nil {
		return
	}
	head.prune(func(c *xnode) bool {
		if c.kind != xElem || c.local != "meta" {
			return false
		}
		if _, ok := c.attrVal("", "charset"); ok {
			return false
		}
		if _, ok := c.attrVal("", "http-equiv"); ok {
			return false
		}
		nm, _ := c.attrVal("", "name")
		if nm == "viewport" {
			return false
		}
		kind := KindProvenance
		switch strings.ToLower(nm) {
		case "author":
			kind = KindAuthor
		case "generator":
			kind = KindSoftware
		case "date":
			kind = KindDates
		}
		j.remove(kind, name+": head meta "+nm, 1)
		return true
	})
}

// epubIsFontType reports whether a media type names a font.
func epubIsFontType(mt string) bool {
	switch {
	case strings.HasPrefix(mt, "font/"), strings.HasPrefix(mt, "application/font-"),
		strings.HasPrefix(mt, "application/x-font-"), mt == "application/vnd.ms-opentype",
		mt == "application/x-truetype-font", mt == "application/vnd.ms-fontobject":
		return true
	}
	return false
}

// epubIsXMLType reports whether a media type is XML (XHTML, NCX, SMIL, OPF,
// the x-epub-* XML types or any +xml).
func epubIsXMLType(mt string) bool {
	switch mt {
	case "application/xhtml+xml", "application/xml", "text/xml", "text/html", "application/smil+xml":
		return true
	}
	return strings.HasSuffix(mt, "+xml") || strings.HasPrefix(mt, "application/x-epub-")
}

// epubIsKeptText reports whether a media type is script or caption text. Such
// members are kept byte for byte and listed under Kept, because they are code
// or captions, not structure this cleaner can rewrite.
func epubIsKeptText(mt string) bool {
	switch mt {
	case "text/javascript", "application/javascript", "application/ecmascript", "text/vtt":
		return true
	}
	return false
}

// epubParseMember inflates a member and parses it as XML.
func epubParseMember(j *job, m zipMember) (*xnode, error) {
	plain, err := epubInflate(j, m)
	if err != nil {
		return nil, err
	}
	root, err := parseXML(j, plain)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", m.name, err)
	}
	return root, nil
}

// epubInflate returns the content of a member, refusing a compression method
// this package does not read.
func epubInflate(j *job, m zipMember) ([]byte, error) {
	plain, err := zipInflate(j, m)
	if err != nil {
		return nil, err
	}
	if plain == nil {
		return nil, fmt.Errorf("%w: member %q uses a compression method this cleaner does not read", ErrUnsupported, m.name)
	}
	return plain, nil
}

// epubMemberPath resolves a manifest href against the directory of the package
// document. The href is percent-decoded and must stay inside the archive.
func epubMemberPath(dir, href string) (string, bool) {
	dec, err := url.PathUnescape(href)
	if err != nil || dec == "" {
		return "", false
	}
	full := dec
	if dir != "." && dir != "" {
		full = path.Join(dir, dec)
	}
	if !safeZIPName(full) {
		return "", false
	}
	return full, true
}

// epubPathOf normalises a URI from encryption.xml to a member name.
func epubPathOf(uri string) string {
	dec, err := url.PathUnescape(uri)
	if err != nil {
		return uri
	}
	return strings.TrimPrefix(dec, "/")
}

// epubFontKey returns the IDPF obfuscation key for an identifier: the SHA-1 of
// the identifier with white space removed, as UTF-8. The sample files of the
// EPUB 3 specification confirm this for identifiers that are not UUIDs.
func epubFontKey(id string) []byte {
	sum := sha1.Sum([]byte(strings.Join(strings.Fields(id), "")))
	return sum[:]
}

// epubUUIDFontKey is the key for an identifier that names a UUID: the SHA-1 of
// the 16 bytes of the UUID. It is tried when the string key does not give a
// font, because the specification describes both forms.
func epubUUIDFontKey(id string) ([]byte, bool) {
	s := strings.ToLower(strings.Join(strings.Fields(id), ""))
	s = strings.TrimPrefix(s, "urn:uuid:")
	s = strings.ReplaceAll(s, "-", "")
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != 16 {
		return nil, false
	}
	sum := sha1.Sum(raw)
	return sum[:], true
}

// epubOldFontKey finds the key the book's fonts were obfuscated with. Each
// candidate is checked on every obfuscated font: after de-obfuscation the font
// must start with a known signature. If no candidate works, the fonts cannot
// be re-keyed, and the book is refused.
func epubOldFontKey(j *job, id string, mem []zipMember, byName map[string]int, fonts map[string]bool) ([]byte, error) {
	cands := [][]byte{epubFontKey(id)}
	if u, ok := epubUUIDFontKey(id); ok {
		cands = append(cands, u)
	}
	var names []string
	for name := range fonts {
		if _, ok := byName[name]; !ok {
			return nil, fmt.Errorf("%w: obfuscated font %q is missing", ErrMalformed, name)
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, cand := range cands {
		ok := true
		for _, name := range names {
			plain, err := epubInflate(j, mem[byName[name]])
			if err != nil {
				return nil, err
			}
			if !epubFontSignature(epubXORPrefix(plain, cand)) {
				ok = false
				break
			}
		}
		if ok {
			return cand, nil
		}
	}
	if len(names) == 0 {
		return epubFontKey(id), nil
	}
	return nil, fmt.Errorf("%w: cannot determine the key of the obfuscated fonts", ErrUnsupported)
}

// epubFontSignature reports whether data starts with the signature of a
// TrueType, OpenType, WOFF, WOFF2 or TrueType collection font.
func epubFontSignature(data []byte) bool {
	for _, sig := range []string{"\x00\x01\x00\x00", "OTTO", "true", "wOFF", "wOF2", "ttcf"} {
		if bytes.HasPrefix(data, []byte(sig)) {
			return true
		}
	}
	return false
}

// epubXORPrefix XORs the first 1040 bytes of data with key. The IDPF scheme is
// its own inverse, so the same call obfuscates and de-obfuscates.
func epubXORPrefix(data, key []byte) []byte {
	out := append([]byte(nil), data...)
	n := epubObfuscatedPrefix
	if n > len(out) {
		n = len(out)
	}
	for i := 0; i < n; i++ {
		out[i] ^= key[i%len(key)]
	}
	return out
}

// stripCSSComments removes /* ... */ comments outside string literals. It
// returns the CSS and how many comments were removed. A comment that is not
// closed runs to the end of the sheet.
func stripCSSComments(s []byte) ([]byte, int) {
	out := make([]byte, 0, len(s))
	n := 0
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '"' || c == '\'':
			out = append(out, c)
			i++
			for i < len(s) {
				ch := s[i]
				out = append(out, ch)
				i++
				if ch == '\\' && i < len(s) {
					out = append(out, s[i])
					i++
					continue
				}
				if ch == c || ch == '\n' {
					break
				}
			}
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(string(s[i+2:]), "*/")
			n++
			if end < 0 {
				i = len(s)
			} else {
				i = i + 2 + end + 2
			}
			out = append(out, ' ')
		default:
			out = append(out, c)
			i++
		}
	}
	return out, n
}
