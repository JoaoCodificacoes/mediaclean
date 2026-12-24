package clean

import (
	"fmt"
	"hash/crc32"
	"path"
	"strconv"
	"strings"
)

// odfMIME lists the OpenDocument media types this cleaner handles: text,
// spreadsheet, presentation and drawing documents and their templates. Other
// OpenDocument types (chart, formula, database, master document) are refused.
var odfMIME = map[string]bool{
	"application/vnd.oasis.opendocument.text":                  true,
	"application/vnd.oasis.opendocument.text-template":         true,
	"application/vnd.oasis.opendocument.spreadsheet":           true,
	"application/vnd.oasis.opendocument.spreadsheet-template":  true,
	"application/vnd.oasis.opendocument.presentation":          true,
	"application/vnd.oasis.opendocument.presentation-template": true,
	"application/vnd.oasis.opendocument.graphics":              true,
	"application/vnd.oasis.opendocument.graphics-template":     true,
}

// Placeholders written over authors and dates. They are fixed, so cleaning a
// cleaned file changes nothing.
const (
	odfAnonAuthor = "Anonymous"
	odfAnonDate   = "2000-01-01T00:00:00"
)

// odfMember is one archive member of an OpenDocument package after the
// rules of this file have been applied.
type odfMember struct {
	m    zipMember
	keep bool
}

// cleanODF cleans an OpenDocument package. The mimetype member must come first
// and be stored, as the format requires. Every member is either cleaned,
// kept on purpose and listed, or removed and listed. The manifest is rewritten
// to match the members that remain. Encrypted members and unknown kinds of
// listed member refuse the whole file.
func cleanODF(j *job, data []byte) ([]byte, error) {
	arc, err := parseZIP(j, data)
	if err != nil {
		return nil, err
	}
	mem := arc.members
	if len(mem) == 0 || mem[0].name != "mimetype" || mem[0].method != 0 {
		return nil, fmt.Errorf("%w: OpenDocument mimetype must be the first stored member", ErrMalformed)
	}
	if !odfMIME[string(mem[0].data)] {
		return nil, fmt.Errorf("%w: OpenDocument type %q is not supported", ErrUnsupported, string(mem[0].data))
	}
	manIdx := -1
	for i, m := range mem {
		if m.name == "META-INF/manifest.xml" {
			manIdx = i
		}
	}
	if manIdx < 0 {
		return nil, fmt.Errorf("%w: OpenDocument manifest is missing", ErrMalformed)
	}
	manPlain, err := zipInflate(j, mem[manIdx])
	if err != nil || manPlain == nil {
		return nil, fmt.Errorf("%w: OpenDocument manifest cannot be read", ErrMalformed)
	}
	man, err := parseXML(j, manPlain)
	if err != nil {
		return nil, err
	}
	listed, err := odfListed(man)
	if err != nil {
		return nil, err
	}

	// Decide each member first, so that the manifest can be rebuilt from the
	// members that are kept.
	var parts []odfMember
	kept := map[string]bool{"mimetype": true, "META-INF/manifest.xml": true}
	for _, m := range mem {
		if err := j.tick(); err != nil {
			return nil, err
		}
		om := odfMember{m: m}
		switch {
		case m.name == "mimetype" || m.name == "META-INF/manifest.xml":
			om.keep = true
		case strings.HasSuffix(m.name, "/"):
			j.remove(KindStructure, "directory entry "+m.name, 1)
		default:
			keep, err := odfDecide(j, m, listed)
			if err != nil {
				return nil, err
			}
			om.keep = keep
		}
		if om.keep {
			kept[m.name] = true
		}
		parts = append(parts, om)
	}

	if !kept["content.xml"] {
		return nil, fmt.Errorf("%w: OpenDocument content.xml is missing or not listed", ErrMalformed)
	}

	// The XML parts are written first, because they name the pictures they
	// use. A picture that no part refers to is removed and reported.
	ctx := &odfCtx{pkg: map[string]bool{}, refs: map[string]bool{}, values: map[string]bool{}}
	for _, m := range mem {
		ctx.pkg[m.name] = true
	}
	for _, p := range parts {
		if p.keep && isODFPart(p.m.name, path.Base(p.m.name)) {
			odfCollectValues(j, p, ctx.values)
		}
	}
	ctx.names, ctx.bookmarks = odfCollectNames(j, keptParts(parts))
	outs := map[string]zipOut{}
	for _, p := range parts {
		if !p.keep || isODFPicture(p.m.name) || p.m.name == "META-INF/manifest.xml" {
			continue
		}
		o, err := odfWriteMember(j, p, ctx)
		if err != nil {
			return nil, err
		}
		outs[p.m.name] = o
	}
	for _, p := range parts {
		if !p.keep || !isODFPicture(p.m.name) {
			continue
		}
		if !ctx.refs[p.m.name] {
			kept[p.m.name] = false
			j.remove(KindUnknownBlock, "unreferenced picture "+p.m.name, 1)
			continue
		}
		o, err := odfWriteMember(j, p, ctx)
		if err != nil {
			return nil, err
		}
		outs[p.m.name] = o
	}
	// The manifest is pruned once the kept members are known, then its values
	// are checked like those of the other parts.
	man.prune(func(c *xnode) bool {
		if !c.is(nsManifest, "file-entry") {
			return false
		}
		full, _ := c.attrVal(nsManifest, "full-path")
		if full == "/" || kept[full] || (strings.HasSuffix(full, "/") && hasKeptPrefix(kept, full)) {
			return false
		}
		j.remove(KindStructure, "manifest entry for removed member "+full, 1)
		return true
	})
	typedAttrPolicy(j, "META-INF/manifest.xml", man)
	manifestMediaTypes(j, man)
	manOut, err := zipOutFor(j, mem[manIdx], serializeXML(man))
	if err != nil {
		return nil, err
	}
	outs["META-INF/manifest.xml"] = manOut

	var out []zipOut
	for _, p := range parts {
		if !kept[p.m.name] {
			continue
		}
		out = append(out, outs[p.m.name])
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
	return zipWrite(out, arc.zip64)
}

// odfListed returns the full paths in the manifest, and refuses a manifest
// with encryption data, which means the member is encrypted.
func odfListed(man *xnode) (map[string]bool, error) {
	listed := map[string]bool{}
	var encrypted bool
	man.eachElem(func(e *xnode) {
		if e.is(nsManifest, "encryption-data") {
			encrypted = true
		}
		if e.is(nsManifest, "file-entry") {
			if full, ok := e.attrVal(nsManifest, "full-path"); ok {
				listed[full] = true
			}
		}
	})
	if encrypted {
		return nil, fmt.Errorf("%w: OpenDocument members are encrypted", ErrEncrypted)
	}
	return listed, nil
}

// hasKeptPrefix reports whether a kept member lies below the directory dir.
func hasKeptPrefix(kept map[string]bool, dir string) bool {
	for name := range kept {
		if strings.HasPrefix(name, dir) {
			return true
		}
	}
	return false
}

// odfDecide applies the rules for one member and reports whether it is kept.
// Removed members are listed in the report. Pictures are cleaned, and an
// unlisted member is removed.
func odfDecide(j *job, m zipMember, listed map[string]bool) (bool, error) {
	name := m.name
	base := path.Base(name)
	switch {
	case name == "META-INF/documentsignatures.xml":
		j.remove(KindSignature, name, 1)
		return false, nil
	case strings.HasPrefix(name, "META-INF/"):
		j.remove(KindUnknownBlock, "package metadata "+name, 1)
		return false, nil
	case hasDir(name, "Thumbnails"):
		j.remove(KindThumbnail, name, 1)
		return false, nil
	case hasDir(name, "Configurations2"):
		j.remove(KindUserData, "interface configuration "+name, 1)
		return false, nil
	case name == "VersionList.xml":
		j.remove(KindHistory, name, 1)
		return false, nil
	case base == "layout-cache":
		j.remove(KindStructure, "layout cache "+name, 1)
		return false, nil
	case strings.HasSuffix(name, ".rdf"):
		j.remove(KindProvenance, "RDF metadata "+name, 1)
		return false, nil
	case strings.HasPrefix(name, "Basic/") || strings.HasPrefix(name, "Scripts/"):
		if j.opts.RemoveHiddenContent {
			j.remove(KindScript, name, 1)
			return false, nil
		}
		j.keep(KindScript, "macro kept (RemoveHiddenContent is off): "+name, 1)
		return true, nil
	}
	if !listed[name] {
		j.remove(KindUnknownBlock, "unlisted member "+name, 1)
		return false, nil
	}
	switch {
	case isODFPicture(name):
		return true, nil
	case isODFPart(name, base):
		return true, nil
	}
	return false, fmt.Errorf("%w: member %q has a type this cleaner does not handle", ErrUnsupported, name)
}

// hasDir reports whether one of the folders of name (at any depth) is dir.
func hasDir(name, dir string) bool {
	for _, seg := range strings.Split(path.Dir(name), "/") {
		if seg == dir {
			return true
		}
	}
	return false
}

// isODFPicture reports whether name is an image stored in a Pictures or
// ObjectReplacements folder (at any depth).
func isODFPicture(name string) bool {
	for _, seg := range strings.Split(path.Dir(name), "/") {
		if seg == "Pictures" || seg == "ObjectReplacements" {
			return true
		}
	}
	return false
}

// isODFPart reports whether name is an XML part this cleaner rewrites: the
// root content, styles, metadata and settings parts, and the same parts of an
// embedded object.
func isODFPart(name, base string) bool {
	switch base {
	case "content.xml", "styles.xml", "meta.xml", "settings.xml":
	default:
		return false
	}
	dir := path.Dir(name)
	return dir == "." || (!strings.Contains(dir, "/") && strings.HasPrefix(dir, "Object "))
}

// odfWriteMember returns the bytes of a kept member: pictures are cleaned as
// files of their own, XML parts are rewritten, and everything else (macros,
// the mimetype) is copied as it is.
func odfWriteMember(j *job, p odfMember, ctx *odfCtx) (zipOut, error) {
	m := p.m
	if m.name == "mimetype" {
		return zipOut{m: m, data: m.data, crc: m.crc, csize: m.csize, usize: m.usize}, nil
	}
	plain, err := zipInflate(j, m)
	if err != nil {
		return zipOut{}, err
	}
	if plain == nil {
		return zipOut{}, fmt.Errorf("%w: member %q uses a compression method this cleaner does not read", ErrUnsupported, m.name)
	}
	base := path.Base(m.name)
	switch {
	case isODFPicture(m.name):
		cleaned, sub, err := cleanEmbedded(j, plain)
		if err != nil {
			return zipOut{}, fmt.Errorf("%w: picture %q cannot be cleaned: %v", ErrUnsupported, m.name, err)
		}
		mergeMemberReport(j, m.name, sub.report())
		return zipOutFor(j, m, cleaned)
	case isODFPart(m.name, base):
		cleaned, err := cleanODFPart(j, m.name, plain, ctx)
		if err != nil {
			return zipOut{}, err
		}
		return zipOutFor(j, m, cleaned)
	case strings.HasPrefix(m.name, "Basic/") || strings.HasPrefix(m.name, "Scripts/"):
		return zipOut{m: m, data: m.data, crc: m.crc, csize: m.csize, usize: m.usize}, nil
	}
	return zipOut{}, fmt.Errorf("%w: member %q is not handled", ErrUnsupported, m.name)
}

// zipOutFor builds the directory fields and stored bytes of a member whose
// content is plain, with the method the original member used.
func zipOutFor(j *job, m zipMember, plain []byte) (zipOut, error) {
	stored, err := zipDeflate(j, m.method, plain)
	if err != nil {
		return zipOut{}, err
	}
	return zipOut{m: m, data: stored, crc: crc32.ChecksumIEEE(plain), csize: uint32(len(stored)), usize: uint32(len(plain))}, nil
}

// reportZIPMembersSet reports the timestamps, extra fields and comments that
// the members carry. Only fields that are set are reported, so a cleaned file
// that is cleaned again reports nothing.
func reportZIPMembersSet(j *job, mem []zipMember) {
	for _, m := range mem {
		if m.dosDate != 0 || m.dosTime != 0 {
			j.remove(KindDates, "ZIP member times: "+m.name, 1)
		}
		if len(m.comment) > 0 {
			j.remove(KindComment, "ZIP member comment: "+m.name, 1)
		}
		if len(m.extra) > 0 {
			j.remove(KindUnknownBlock, "ZIP extra fields: "+m.name, 1)
		}
	}
}

// odfCtx is what the parts of one package share: the members of the package,
// and the members the parts refer to (filled in as the parts are written).
type odfCtx struct {
	pkg  map[string]bool
	refs map[string]bool
	// values holds every attribute value of the XML parts, and every fragment
	// target. A drawing name in it is referred to, so it is not renamed.
	values map[string]bool
	// names maps each style, table, bookmark and field name to its generated
	// name, and bookmarks holds the bookmark names.
	names     map[string]string
	bookmarks map[string]bool
}

// keptParts returns the members that are kept.
func keptParts(parts []odfMember) []odfMember {
	var out []odfMember
	for _, p := range parts {
		if p.keep {
			out = append(out, p)
		}
	}
	return out
}

// odfCollectValues adds the attribute values of one XML part to values. A part
// that does not parse adds nothing; it is refused when it is written.
func odfCollectValues(j *job, p odfMember, values map[string]bool) {
	plain, err := zipInflate(j, p.m)
	if err != nil || plain == nil {
		return
	}
	root, err := parseXML(j, plain)
	if err != nil {
		return
	}
	root.eachElem(func(e *xnode) {
		for _, a := range e.attrs {
			if a.ns == nsDraw && a.local == "name" {
				continue
			}
			values[a.value] = true
			if strings.HasPrefix(a.value, "#") {
				values[a.value[1:]] = true
			}
		}
	})
}

// cleanODFPart rewrites one XML part of an OpenDocument package.
func cleanODFPart(j *job, name string, plain []byte, ctx *odfCtx) ([]byte, error) {
	root, err := parseXML(j, plain)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	doc := root.docElement()
	if doc == nil {
		return nil, fmt.Errorf("%w: %s has no root element", ErrMalformed, name)
	}
	if path.Base(name) == "content.xml" || path.Base(name) == "styles.xml" {
		fixMetaFields(j, name, doc)
	}
	commonXMLClean(j, name, root)
	xmlNamespacePolicy(j, name, root)
	xmlLinkPolicy(j, name, root, linkRules{dir: path.Dir(name), pkg: ctx.pkg, refs: ctx.refs})
	typedAttrPolicy(j, name, root)
	typedElemPolicy(j, name, root)
	dropRSIDs(j, name, root)
	switch path.Base(name) {
	case "meta.xml":
		cleanODFMeta(j, name, doc)
	case "settings.xml":
		cleanODFSettings(j, name, doc)
	default:
		if err := cleanODFBody(j, name, doc, ctx); err != nil {
			return nil, err
		}
	}
	typedConfigPolicy(j, name, root)
	// Names are replaced after the settings and body cleaning, which match some
	// names (the view settings) by their original value.
	if n := renameNames(root, ctx.names, ctx.bookmarks); n > 0 {
		j.remove(KindUserData, name+": style, table, bookmark and field names replaced with generated names", n)
	}
	return serializeXML(root), nil
}

// odfMetaFields are the fields that display a document property this cleaner
// removes (dates, author, subject, keywords, description, user-defined values,
// template). Their value comes from meta.xml, so a document that shows one of
// them would look different after cleaning, and it is refused. The title is
// kept, so a title field is left alone.
var odfMetaFields = map[string]bool{
	"subject": true, "keywords": true, "description": true,
	"creation-date": true, "creation-time": true, "modification-date": true, "modification-time": true,
	"print-date": true, "print-time": true, "printed-by": true,
	"author-name": true, "author-initials": true, "user-defined": true, "template-name": true,
}

// fixMetaFields makes each document-property field show the text it holds, as
// a fixed field (text:fixed="true"). The text of the field is what the document
// shows, so the page looks the same after the metadata it used to read is
// removed. A date or time field's stored value (text:date-value, text:time-value)
// is a copy of the metadata, so it is removed too.
func fixMetaFields(j *job, part string, doc *xnode) {
	n := 0
	doc.eachElem(func(e *xnode) {
		if e.ns != nsText || !odfMetaFields[e.local] {
			return
		}
		n++
		e.dropAttrs(func(a xattr) bool {
			return a.ns == nsText && (a.local == "date-value" || a.local == "time-value")
		}, func(a xattr) {
			j.remove(KindAuthor, part+": stored "+a.local+" of a document-property field", 1)
		})
		e.setOrAddAttr(nsText, "fixed", "true")
	})
	if n > 0 {
		j.keep(KindUserData, part+": document-property fields kept as their shown text (text:fixed)", n)
	}
}

// dropRSIDs removes revision-session identifiers from every element.
func dropRSIDs(j *job, part string, root *xnode) {
	root.eachElem(func(e *xnode) {
		e.dropAttrs(func(a xattr) bool {
			return strings.Contains(strings.ToLower(a.local), "rsid")
		}, func(a xattr) {
			j.remove(KindHistory, part+": revision identifier "+a.name, 1)
		})
	})
}

// odfMetaKind names what a metadata element holds.
func odfMetaKind(c *xnode) Kind {
	switch {
	case c.is(nsDC, "creator"), c.is(nsMeta, "initial-creator"), c.is(nsMeta, "creator"):
		return KindAuthor
	case c.is(nsDC, "date"), c.is(nsMeta, "creation-date"), c.is(nsMeta, "print-date"):
		return KindDates
	case c.is(nsMeta, "generator"):
		return KindSoftware
	case c.is(nsMeta, "editing-duration"), c.is(nsMeta, "editing-cycles"), c.is(nsMeta, "document-statistic"):
		return KindHistory
	case c.is(nsDC, "subject"), c.is(nsMeta, "keyword"):
		return KindTags
	case c.is(nsDC, "description"):
		return KindComment
	case c.is(nsMeta, "user-defined"):
		return KindUserData
	case c.is(nsMeta, "template"):
		return KindProvenance
	}
	return KindUnknownBlock
}

// cleanODFMeta keeps the title and the language of the document metadata and
// removes everything else: authors, dates, editing history, the generator,
// keywords and user-defined fields.
func cleanODFMeta(j *job, part string, root *xnode) {
	meta := root.child(nsOffice, "meta")
	if meta == nil {
		return
	}
	meta.prune(func(c *xnode) bool {
		if c.kind != xElem {
			return false
		}
		if c.is(nsDC, "title") || c.is(nsDC, "language") {
			j.keep(KindStructure, part+": "+c.name+" kept", 1)
			return false
		}
		j.remove(odfMetaKind(c), part+": "+c.name, 1)
		return true
	})
}

// cleanODFSettings removes printer names and setup, the saved view (cursor,
// zoom, window position) and any setting that holds a file path.
func cleanODFSettings(j *job, part string, root *xnode) {
	root.prune(func(c *xnode) bool {
		if c.is(nsConfig, "config-item-set") {
			if v, _ := c.attrVal(nsConfig, "name"); v == "ooo:view-settings" {
				j.remove(KindUserData, part+": view settings", 1)
				return true
			}
		}
		if !c.is(nsConfig, "config-item") {
			return false
		}
		name, _ := c.attrVal(nsConfig, "name")
		switch name {
		case "PrinterName", "PrinterSetup", "PrintFaxName":
			j.remove(KindDevice, part+": printer setting "+name, 1)
			return true
		}
		if v := c.textContent(); isPathValue(v) {
			j.remove(KindProvenance, part+": file path setting "+name, 1)
			return true
		}
		return false
	})
}

// isPathValue reports whether a setting value names a file on a disk.
func isPathValue(v string) bool {
	if strings.HasPrefix(v, "file:") || strings.HasPrefix(v, "/") || strings.HasPrefix(v, `\\`) {
		return true
	}
	return len(v) >= 3 && v[1] == ':' && (v[2] == '\\' || v[2] == '/') && isASCIILetter(v[0])
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// cleanODFBody handles the content and styles parts. Comments (annotations) and
// tracked changes keep their text but lose their authors and dates. With
// RemoveHiddenContent they are removed, with the speaker notes, macros and
// event bindings.
func cleanODFBody(j *job, part string, root *xnode, ctx *odfCtx) error {
	hidden := j.opts.RemoveHiddenContent
	if err := odfHiddenContent(j, part, root, hidden); err != nil {
		return err
	}
	renameShapes(j, part, root, ctx.values)
	root.eachElem(func(e *xnode) {
		if v, ok := e.attrVal(nsStyle, "display-name"); ok {
			j.keep(KindUserData, part+": style display name kept (listed): "+v, 1)
		}
		if v, _ := e.attrVal(nsTable, "formula"); formulaCallsOut(v) {
			j.keep(KindScript, part+": "+callsOutNote, 1)
		}
	})
	root.prune(func(c *xnode) bool {
		switch {
		case c.is(nsOffice, "dde-source"), c.is(nsText, "dde-connection-decls"), c.is(nsTable, "dde-link"):
			j.remove(KindStructure, part+": DDE link to another application removed", 1)
			return true
		case c.is(nsOffice, "annotation"), c.is(nsOffice, "annotation-end"):
			if hidden {
				j.remove(KindComment, part+": annotation", 1)
				return true
			}
			if c.is(nsOffice, "annotation") {
				j.keep(KindComment, part+": annotation text kept", 1)
				anonymise(j, part+": annotation", c)
			}
		case c.is(nsText, "tracked-changes"):
			if hidden {
				j.remove(KindHidden, part+": tracked changes", 1)
				return true
			}
			j.keep(KindHidden, part+": tracked changes kept", 1)
		case c.is(nsText, "changed-region"):
			anonymise(j, part+": tracked change", c)
		case hidden && (c.is(nsText, "change") || c.is(nsText, "change-start") || c.is(nsText, "change-end")):
			j.remove(KindHidden, part+": tracked change marker", 1)
			return true
		case c.is(nsPresent, "notes"):
			if hidden {
				j.remove(KindHidden, part+": speaker notes", 1)
				return true
			}
			j.keep(KindHidden, part+": speaker notes kept", 1)
		case c.is(nsOffice, "scripts"), c.is(nsScript, "event-listener"), c.is(nsText, "script"):
			if hidden {
				j.remove(KindScript, part+": "+c.name, 1)
				return true
			}
			j.keep(KindScript, part+": "+c.name+" kept", 1)
		case c.is(nsText, "user-field-decl"):
			j.keep(KindUserData, part+": user field declaration kept", 1)
		}
		return false
	})
	return nil
}

// odfHiddenContent finds the hidden sheets, rows, slides and text of a part.
// With RemoveHiddenContent the file is refused, because removing hidden content
// is not implemented for these: the cleaner never reports success while such
// content stays. Without it, each kind is listed as kept.
func odfHiddenContent(j *job, part string, root *xnode, hidden bool) error {
	found := map[string]int{}
	var order []string
	add := func(what string) {
		if found[what] == 0 {
			order = append(order, what)
		}
		found[what]++
	}
	root.eachElem(func(e *xnode) {
		if v, ok := e.attrVal(nsTable, "display"); ok && e.is(nsTable, "table") && v == "false" {
			add("hidden sheet")
		}
		if v, ok := e.attrVal(nsTable, "visibility"); ok && (v == "collapse" || v == "filter") {
			add("hidden rows or columns")
		}
		if v, ok := e.attrVal(nsPresent, "visibility"); ok && v == "hidden" {
			add("hidden slide or shape")
		}
		if v, ok := e.attrVal(nsText, "display"); ok && v == "none" {
			add("hidden text")
		}
	})
	if len(order) == 0 {
		return nil
	}
	if hidden {
		return fmt.Errorf("%w: %s contains %s, which RemoveHiddenContent cannot remove; the file is refused", ErrUnsupported, part, strings.Join(order, ", "))
	}
	for _, what := range order {
		j.keep(KindHidden, part+": "+what+" kept (RemoveHiddenContent is off)", found[what])
	}
	return nil
}

// shapeElements are the drawing elements whose draw:name is a label of the
// shape. Names of resources (gradients, markers, layers, pages) are referred to
// by other attributes, so they are not renamed.
var shapeElements = map[string]bool{
	"frame": true, "custom-shape": true, "rect": true, "ellipse": true, "circle": true,
	"line": true, "polyline": true, "polygon": true, "path": true, "connector": true,
	"measure": true, "caption": true, "g": true, "control": true, "text-box": true,
	"page-thumbnail": true, "image": true,
}

// renameShapes replaces the names of shapes in a part with generated names, in
// document order. A name that some attribute refers to (in this part or any
// other) is kept and listed, because renaming it would break the reference.
func renameShapes(j *job, part string, root *xnode, referred map[string]bool) {
	renamed, kept := 0, 0
	n := 0
	root.eachElem(func(e *xnode) {
		v, ok := e.attrVal(nsDraw, "name")
		if !ok || e.ns != nsDraw || !shapeElements[e.local] {
			return
		}
		if referred[v] {
			kept++
			return
		}
		for {
			n++
			if !referred["obj"+itoa(n)] {
				break
			}
		}
		if nv := "obj" + itoa(n); nv != v {
			e.setAttrFunc(nsDraw, "name", func(string) (string, bool) { return nv, true })
			renamed++
		}
	})
	if renamed > 0 {
		j.remove(KindUserData, part+": shape names replaced with generated names", renamed)
	}
	if kept > 0 {
		j.keep(KindUserData, part+": shape names kept (referred to by another element)", kept)
	}
}

// itoa formats a non-negative number in decimal.
func itoa(n int) string {
	return strconv.Itoa(n)
}

// anonymise replaces the author and date children of a comment or tracked
// change with fixed placeholders. A value that is already the placeholder is
// not reported again, so cleaning twice removes nothing the second time.
func anonymise(j *job, where string, c *xnode) {
	// Creator initials are not defined by the ODF schema for this element, so the
	// schema check removes them before this point.
	c.eachElem(func(e *xnode) {
		if e.is(nsDC, "creator") && e.textContent() != odfAnonAuthor {
			e.setText(odfAnonAuthor)
			j.remove(KindAuthor, where+" author (anonymised)", 1)
		}
		if e.is(nsDC, "date") && e.textContent() != odfAnonDate {
			e.setText(odfAnonDate)
			j.remove(KindDates, where+" date (anonymised)", 1)
		}
	})
}
