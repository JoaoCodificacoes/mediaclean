package clean

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"hash/crc32"
	"path"
	"strconv"
	"strings"
)

// Office Open XML packages (DOCX, DOCM, DOTX, XLSX, XLSM, XLTX, PPTX, PPTM,
// PPSX, POTX) are ZIP archives with a [Content_Types].xml part. The cleaner
// works on the package structure, not the file name:
//
//  1. Parts are reached by walking relationships from the package root. A part
//     no relationship reaches is dropped and reported.
//  2. Each relationship is judged by its type. Types that carry personal or
//     hidden data are dropped; the parts they point to go with them.
//  3. Every kept XML part is parsed by a safe parser (xmlfilter.go), cleaned by
//     rules for its family, and written again. Embedded images, media and
//     packages are cleaned with their own cleaners. Anything that cannot be
//     cleaned refuses the whole file.
//  4. [Content_Types].xml and every .rels file are rebuilt from what was kept,
//     so the package stays consistent.
//
// Hidden content (comments, tracked changes, hidden sheets and slides, notes)
// is kept and listed by default, with authors, initials and dates anonymised.
// Options.RemoveHiddenContent removes it.

// ooxFamily is the kind of Office document, from its main content type.
type ooxFamily uint8

const (
	ooxWord ooxFamily = iota + 1
	ooxSheet
	ooxSlides
)

// ooxMainType describes one main document content type.
type ooxMainType struct {
	format Format
	family ooxFamily
	macro  bool   // the document carries a macro project part
	plain  string // the same document without macros (used when macros are removed)
}

const (
	ctWordDoc           = "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"
	ctWordTmpl          = "application/vnd.openxmlformats-officedocument.wordprocessingml.template.main+xml"
	ctWordDocM          = "application/vnd.ms-word.document.macroEnabled.main+xml"
	ctSheet             = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"
	ctSheetTmpl         = "application/vnd.openxmlformats-officedocument.spreadsheetml.template.main+xml"
	ctSheetM            = "application/vnd.ms-excel.sheet.macroEnabled.main+xml"
	ctPres              = "application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"
	ctPresShow          = "application/vnd.openxmlformats-officedocument.presentationml.slideshow.main+xml"
	ctPresTmpl          = "application/vnd.openxmlformats-officedocument.presentationml.template.main+xml"
	ctPresM             = "application/vnd.ms-powerpoint.presentation.macroEnabled.main+xml"
	ctVBA               = "application/vnd.ms-office.vbaProject"
	ctCoreProps         = "application/vnd.openxmlformats-package.core-properties+xml"
	ctExtProps          = "application/vnd.openxmlformats-officedocument.extended-properties+xml"
	ctRels              = "application/vnd.openxmlformats-package.relationships+xml"
	ctXMLDefault        = "application/xml"
	nsRel               = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsPkgRel            = "http://schemas.openxmlformats.org/package/2006/relationships"
	nsContentType       = "http://schemas.openxmlformats.org/package/2006/content-types"
	nsExtProps          = "http://schemas.openxmlformats.org/officeDocument/2006/extended-properties"
	nsVT                = "http://schemas.openxmlformats.org/officeDocument/2006/docPropsVTypes"
	nsCoreProps         = "http://schemas.openxmlformats.org/package/2006/metadata/core-properties"
	nsDCMIType          = "http://purl.org/dc/dcmitype/"
	nsXSI               = "http://www.w3.org/2001/XMLSchema-instance"
	ooxContentTypesPart = "[Content_Types].xml"
)

// ooxMainTypes lists the main content types this cleaner handles. Other main
// types (for example an add-in or a Visio file) are refused.
var ooxMainTypes = map[string]ooxMainType{
	ctWordDoc:   {FormatDOCX, ooxWord, false, ""},
	ctWordTmpl:  {FormatDOTX, ooxWord, false, ""},
	ctWordDocM:  {FormatDOCM, ooxWord, true, ctWordDoc},
	ctSheet:     {FormatXLSX, ooxSheet, false, ""},
	ctSheetTmpl: {FormatXLTX, ooxSheet, false, ""},
	ctSheetM:    {FormatXLSM, ooxSheet, true, ctSheet},
	ctPres:      {FormatPPTX, ooxSlides, false, ""},
	ctPresShow:  {FormatPPSX, ooxSlides, false, ""},
	ctPresTmpl:  {FormatPOTX, ooxSlides, false, ""},
	ctPresM:     {FormatPPTM, ooxSlides, true, ctPres},
}

// ooxRel is one relationship of a part (or of the package root).
type ooxRel struct {
	id       string
	typ      string
	target   string
	external bool
}

// ooxPart is one member of the package.
type ooxPart struct {
	name string
	ct   string
	data []byte
}

// ooxPackage is the parsed package: its parts, content types and relationships.
type ooxPackage struct {
	order []string // member names in archive order
	parts map[string]*ooxPart
	rels  map[string][]ooxRel // source part name ("" for the package root)
}

// ooxDecision is the outcome for one relationship.
type ooxDecision struct {
	drop     bool
	kind     Kind
	text     string // what is dropped or kept, for the report
	keepNote bool   // a kept item that the report lists (hidden or sensitive)
}

// ooxPlan carries one cleaning run of an Office package.
type ooxPlan struct {
	ids     *idMaps
	j       *job
	pkg     *ooxPackage
	info    ooxMainType
	main    string
	maxNode int

	kept      map[string]bool
	keptRels  map[string][]ooxRel
	dropRels  map[string][]string
	excluded  map[string]map[string]ooxDecision // pre-decided relationships (hidden content)
	core      string                            // part name of the core properties
	app       string                            // part name of the extended properties
	removedIx map[int]bool                      // hidden sheets removed, by sheet index
	removedID map[string]bool                   // hidden slides removed, by slide id
	removedNm map[string]bool                   // names of hidden sheets removed
	macroGone bool

	freshIDs   map[string]string // replacement ids by kind and old value
	nextFresh  int
	styleMap   map[string]string            // output name of each style id in the package
	tableGUIDs map[string]bool              // table style ids defined in the package
	dgmMap     map[string]string            // output name of each diagram layout and style label name
	relMap     map[string]map[string]string // relationship ids by source part: input id -> output id
	// targets is the internal part each relationship of a source part points to, by id.
	targets map[string]map[string]string
	typeErr error // a required value that no replacement can keep
}

// cleanOOXML cleans an Office Open XML package. arc is the parsed ZIP directory of
// data, already checked by parseZIP.
func cleanOOXML(j *job, data []byte, arc *zipArchive) ([]byte, error) {
	pkg, err := loadOOXPackage(j, arc)
	if err != nil {
		return nil, err
	}
	mainName, err := packageMain(pkg)
	if err != nil {
		return nil, err
	}
	info, ok := ooxMainTypes[pkg.parts[mainName].ct]
	if !ok {
		return nil, fmt.Errorf("%w: Office document type %q", ErrUnsupported, pkg.parts[mainName].ct)
	}
	j.format = info.format
	ids, err := buildIDMaps(j, pkg, j.opts.MaxEntries*50)
	if err != nil {
		return nil, err
	}
	styles, err := buildStyleMap(j, pkg, j.opts.MaxEntries*50)
	if err != nil {
		return nil, err
	}
	dgm, err := buildDiagramNames(j, pkg, j.opts.MaxEntries*50)
	if err != nil {
		return nil, err
	}
	tables, err := buildTableStyleIDs(j, pkg, j.opts.MaxEntries*50)
	if err != nil {
		return nil, err
	}
	p := &ooxPlan{
		j:          j,
		ids:        ids,
		styleMap:   styles,
		tableGUIDs: tables,
		dgmMap:     dgm,
		pkg:        pkg,
		info:       info,
		main:       mainName,
		maxNode:    j.opts.MaxEntries * 50,
		kept:       map[string]bool{},
		keptRels:   map[string][]ooxRel{},
		dropRels:   map[string][]string{},
		excluded:   map[string]map[string]ooxDecision{},
		removedIx:  map[int]bool{},
		removedID:  map[string]bool{},
		removedNm:  map[string]bool{},
	}
	for _, r := range pkg.rels[""] {
		if r.external {
			continue
		}
		switch relSuffix(r.typ) {
		case "core-properties":
			p.core = resolveTarget("", r.target)
		case "extended-properties":
			p.app = resolveTarget("", r.target)
		}
	}
	if err := p.preDecide(); err != nil {
		return nil, err
	}
	if err := p.traverse(); err != nil {
		return nil, err
	}
	p.reportUnreached()
	return p.output()
}

// loadOOXPackage reads every member of the archive: its bytes, its content type
// and its relationships. A part name that differs only in case from another is
// refused, because OOXML readers disagree about such names.
func loadOOXPackage(j *job, arc *zipArchive) (*ooxPackage, error) {
	pkg := &ooxPackage{parts: map[string]*ooxPart{}, rels: map[string][]ooxRel{}}
	lower := map[string]string{}
	raw := map[string][]byte{}
	for _, m := range arc.members {
		key := strings.ToLower(m.name)
		if prev, ok := lower[key]; ok {
			return nil, fmt.Errorf("%w: part names %q and %q differ only in case", ErrMalformed, prev, m.name)
		}
		lower[key] = m.name
		b, err := zipInflate(j, m)
		if err != nil {
			return nil, err
		}
		if b == nil {
			return nil, fmt.Errorf("%w: part %s uses a compression method this package cannot read", ErrUnsupported, m.name)
		}
		pkg.order = append(pkg.order, m.name)
		raw[m.name] = b
	}
	ctData, ok := raw[ooxContentTypesPart]
	if !ok {
		return nil, fmt.Errorf("%w: no %s part", ErrMalformed, ooxContentTypesPart)
	}
	defaults, overrides, err := parseContentTypes(j, ctData)
	if err != nil {
		return nil, err
	}
	for _, name := range pkg.order {
		if name == ooxContentTypesPart || isRelsName(name) {
			continue
		}
		ct := overrides["/"+name]
		if ct == "" {
			ct = defaults[extKey(name)]
		}
		if ct == "" {
			return nil, fmt.Errorf("%w: part %s has no content type", ErrMalformed, name)
		}
		pkg.parts[name] = &ooxPart{name: name, ct: ct, data: raw[name]}
	}
	for _, name := range pkg.order {
		if !isRelsName(name) {
			continue
		}
		src, ok := relsSource(name)
		if !ok {
			continue
		}
		if src != "" && pkg.parts[src] == nil {
			continue // a relationships file for a missing part: nothing reaches it
		}
		rels, err := parseRels(j, raw[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		pkg.rels[src] = rels
	}
	return pkg, nil
}

// extKey returns the lower-case extension of a part name without its dot, the
// form [Content_Types].xml uses for Default entries.
func extKey(name string) string {
	return strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
}

// isRelsName reports whether name is a relationships part.
func isRelsName(name string) bool {
	return strings.HasSuffix(name, ".rels") && (name == "_rels/.rels" || path.Base(path.Dir(name)) == "_rels")
}

// relsSource returns the part a relationships file belongs to ("" for the
// package root).
func relsSource(name string) (string, bool) {
	if name == "_rels/.rels" {
		return "", true
	}
	if !isRelsName(name) {
		return "", false
	}
	dir := path.Dir(path.Dir(name))
	base := strings.TrimSuffix(path.Base(name), ".rels")
	if dir == "." {
		return base, true
	}
	return dir + "/" + base, true
}

// relsName returns the relationships part name for a source part ("" for root).
func relsName(src string) string {
	if src == "" {
		return "_rels/.rels"
	}
	return path.Join(path.Dir(src), "_rels", path.Base(src)+".rels")
}

// parseContentTypes reads the defaults (by lower-case extension) and overrides
// (by part name with a leading slash) of [Content_Types].xml.
func parseContentTypes(j *job, data []byte) (map[string]string, map[string]string, error) {
	root, _, err := parseXMLSafe(j, data, 1<<20)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", ooxContentTypesPart, err)
	}
	if !root.is(nsContentType, "Types") {
		return nil, nil, fmt.Errorf("%w: %s root element", ErrMalformed, ooxContentTypesPart)
	}
	defaults := map[string]string{}
	overrides := map[string]string{}
	for _, k := range root.kids {
		if k.kind != xmlElem {
			continue
		}
		ct, _ := k.attr("", "ContentType")
		switch {
		case k.is(nsContentType, "Default"):
			ext, _ := k.attr("", "Extension")
			defaults[strings.ToLower(ext)] = ct
		case k.is(nsContentType, "Override"):
			name, _ := k.attr("", "PartName")
			overrides[name] = ct
		}
	}
	return defaults, overrides, nil
}

// parseRels reads one relationships part.
func parseRels(j *job, data []byte) ([]ooxRel, error) {
	root, _, err := parseXMLSafe(j, data, 1<<20)
	if err != nil {
		return nil, err
	}
	if !root.is(nsPkgRel, "Relationships") {
		return nil, fmt.Errorf("%w: relationships root element", ErrMalformed)
	}
	var out []ooxRel
	seen := map[string]bool{}
	for _, k := range root.kids {
		if !k.is(nsPkgRel, "Relationship") {
			continue
		}
		id, _ := k.attr("", "Id")
		typ, _ := k.attr("", "Type")
		target, _ := k.attr("", "Target")
		mode, _ := k.attr("", "TargetMode")
		if id == "" || typ == "" || target == "" {
			return nil, fmt.Errorf("%w: relationship without Id, Type or Target", ErrMalformed)
		}
		if seen[id] {
			return nil, fmt.Errorf("%w: duplicate relationship Id %q", ErrMalformed, id)
		}
		seen[id] = true
		out = append(out, ooxRel{id: id, typ: typ, target: target, external: asciiUpperEqual(mode, "EXTERNAL")})
	}
	return out, nil
}

// packageMain finds the main document from the package root relationships.
func packageMain(pkg *ooxPackage) (string, error) {
	for _, r := range pkg.rels[""] {
		if !r.external && r.typ == nsRel+"/officeDocument" {
			name := resolveTarget("", r.target)
			if pkg.parts[name] == nil {
				return "", fmt.Errorf("%w: main document %s is missing", ErrMalformed, name)
			}
			return name, nil
		}
	}
	return "", fmt.Errorf("%w: package has no main document relationship", ErrMalformed)
}

// resolveTarget returns the part a relationship target names, relative to the
// directory of its source part (or absolute with a leading slash).
func resolveTarget(src, target string) string {
	if i := strings.IndexByte(target, '#'); i >= 0 {
		target = target[:i]
	}
	if strings.HasPrefix(target, "/") {
		return path.Clean(target[1:])
	}
	return path.Clean(path.Join(path.Dir(src), target))
}

// relSuffix returns the last segment of a relationship type URI.
func relSuffix(typ string) string {
	s := typ[strings.LastIndex(typ, "/")+1:]
	// Some producers write extendedProperties without the hyphen; the strict
	// and transitional schemas use the hyphenated name. Compare without case
	// and hyphens, then return the known name.
	if asciiUpperEqual(strings.ReplaceAll(s, "-", ""), "EXTENDEDPROPERTIES") {
		return "extended-properties"
	}
	return s
}

// ctOf returns the content type of a kept part, with the macro-free type for
// the main document when macros were removed.
func (p *ooxPlan) ctOf(name string) string {
	ct := p.pkg.parts[name].ct
	if name == p.main && p.macroGone {
		return p.info.plain
	}
	return ct
}

// preDecide chooses what hidden content to remove before the walk, because
// hidden slides and sheets are known from the presentation or workbook part.
func (p *ooxPlan) preDecide() error {
	if p.info.family == ooxWord {
		return nil
	}
	root, _, err := p.parsePart(p.main)
	if err != nil {
		return err
	}
	hide := p.j.opts.RemoveHiddenContent
	switch p.info.family {
	case ooxSlides:
		lst := findChild(root, nsP, "sldIdLst")
		if lst == nil {
			return nil
		}
		hidden := 0
		for _, s := range lst.kids {
			if !s.is(nsP, "sldId") {
				continue
			}
			id, _ := s.attr("", "id")
			rid, _ := s.attr(nsRel, "id")
			target, ok := p.relTarget(p.main, rid)
			if !ok {
				return fmt.Errorf("%w: slide %s has no relationship", ErrMalformed, id)
			}
			slide, _, err := p.parsePart(target)
			if err != nil {
				return err
			}
			if v, _ := slide.attr("", "show"); v != "0" && v != "false" {
				continue
			}
			hidden++
			if hide {
				p.removedID[id] = true
				p.exclude(p.main, rid, ooxDecision{drop: true, kind: KindHidden, text: "hidden slide removed"})
			}
		}
		if hidden > 0 && !hide {
			p.j.keep(KindHidden, "presentation: hidden slides kept", hidden)
		}
	case ooxSheet:
		lst := findChild(root, nsS, "sheets")
		if lst == nil {
			return nil
		}
		hidden, index := 0, 0
		for _, s := range lst.kids {
			if !s.is(nsS, "sheet") {
				continue
			}
			state, _ := s.attr("", "state")
			rid, _ := s.attr(nsRel, "id")
			if state == "hidden" || state == "veryHidden" {
				hidden++
				if hide {
					p.removedIx[index] = true
					p.removedNm[nameOf(s)] = true
					p.exclude(p.main, rid, ooxDecision{drop: true, kind: KindHidden, text: "hidden sheet removed"})
				}
			}
			index++
		}
		if hidden > 0 && !hide {
			p.j.keep(KindHidden, "workbook: hidden sheets kept", hidden)
		}
	}
	return nil
}

func (p *ooxPlan) exclude(src, rid string, d ooxDecision) {
	if p.excluded[src] == nil {
		p.excluded[src] = map[string]ooxDecision{}
	}
	p.excluded[src][rid] = d
}

// relTarget returns the internal part a relationship of src points to.
func (p *ooxPlan) relTarget(src, rid string) (string, bool) {
	if p.targets == nil {
		p.targets = map[string]map[string]string{}
	}
	// A presentation can have as many slides as relationships, so they are indexed.
	if p.targets[src] == nil {
		p.targets[src] = map[string]string{}
		for _, r := range p.pkg.rels[src] {
			if !r.external {
				p.targets[src][r.id] = resolveTarget(src, r.target)
			}
		}
	}
	name, ok := p.targets[src][rid]
	return name, ok && p.pkg.parts[name] != nil
}

// parsePart parses a part with the safe XML parser.
func (p *ooxPlan) parsePart(name string) (*xmlNode, xmlStats, error) {
	part := p.pkg.parts[name]
	root, st, err := parseXMLSafe(p.j, part.data, p.maxNode)
	if err != nil {
		return nil, st, fmt.Errorf("%s: %w", name, err)
	}
	return root, st, nil
}

// traverse walks relationships from the package root and decides each one. It
// keeps the parts they reach, and drops the rest with their relationships.
func (p *ooxPlan) traverse() error {
	queue := []string{""}
	for len(queue) > 0 {
		src := queue[0]
		queue = queue[1:]
		for _, old := range p.pkg.rels[src] {
			d, err := p.decide(src, old)
			if err != nil {
				return err
			}
			// The output names each relationship rIdN in document order; the
			// references in the part are renamed when the part is cleaned.
			r := old
			r.id = p.newRelID(src, old.id)
			if d.drop {
				p.dropRels[src] = append(p.dropRels[src], r.id)
				p.j.remove(d.kind, locOf(src)+": "+d.text, 1)
				continue
			}
			if d.keepNote {
				p.j.keep(d.kind, locOf(src)+": "+d.text, 1)
			}
			p.keptRels[src] = append(p.keptRels[src], r)
			if r.external {
				continue
			}
			target := resolveTarget(src, r.target)
			if p.pkg.parts[target] == nil {
				return fmt.Errorf("%w: relationship %s in %s points to a missing part", ErrMalformed, r.id, locOf(src))
			}
			if !p.kept[target] {
				p.kept[target] = true
				queue = append(queue, target)
			}
		}
	}
	return nil
}

// locOf names a relationships source for the report.
func locOf(src string) string {
	if src == "" {
		return "package relationships"
	}
	return src + " relationships"
}

// decide applies the relationship policy. Hidden-content choices made before the
// walk come first. Unknown relationship types are refused, never kept silently.
func (p *ooxPlan) decide(src string, r ooxRel) (ooxDecision, error) {
	if d, ok := p.excluded[src][r.id]; ok {
		return d, nil
	}
	suffix := relSuffix(r.typ)
	hide := p.j.opts.RemoveHiddenContent
	drop := func(kind Kind, text string) (ooxDecision, error) {
		return ooxDecision{drop: true, kind: kind, text: text}, nil
	}
	if r.external {
		if suffix == "hyperlink" {
			if webOrMail(r.target) {
				return ooxDecision{}, nil
			}
			return drop(KindProvenance, "link to a local file or path removed")
		}
		return drop(KindAttachment, "link to an external file removed")
	}
	hiddenOnly := func(kind Kind, keepText, removeText string) (ooxDecision, error) {
		if hide {
			return ooxDecision{drop: true, kind: kind, text: removeText}, nil
		}
		return ooxDecision{kind: kind, text: keepText, keepNote: true}, nil
	}
	switch suffix {
	case "officeDocument", "styles", "stylesWithEffects", "settings", "webSettings", "fontTable",
		"numbering", "theme", "themeOverride", "footnotes", "endnotes", "header", "footer",
		"glossaryDocument", "image", "slide", "slideLayout", "slideMaster", "notesMaster",
		"handoutMaster", "presProps", "viewProps", "tableStyles", "worksheet", "chartsheet",
		"dialogsheet", "sharedStrings", "workbook", "drawing", "chart", "chartUserShapes",
		"vmlDrawing", "legacyDrawing", "legacyDrawingHF", "table", "tableSingleCells", "pivotTable",
		"pivotCacheDefinition", "pivotCacheRecords", "sheetMetadata", "metadata", "slicer",
		"slicerCache", "timeline", "timelineCache", "diagramData", "diagramLayout",
		"diagramQuickStyle", "diagramColors", "diagramDrawing", "font", "video", "audio", "media",
		"package", "authors", "core-properties", "extended-properties", "hyperlink":
		return ooxDecision{}, nil
	case "vbaProject", "vbaProjectSignature":
		if hide {
			p.macroGone = true
			return drop(KindScript, "macro project removed")
		}
		return ooxDecision{kind: KindScript, text: "macro project kept without inspection", keepNote: true}, nil
	case "comments", "commentAuthors", "threadedComment", "commentsExtended", "commentsIds", "person":
		return hiddenOnly(KindComment, "comments kept, authors and dates anonymised", "comments removed")
	case "notesSlide":
		return hiddenOnly(KindHidden, "speaker notes kept", "speaker notes removed")
	case "commentsExtensible":
		return drop(KindDates, "comment timestamps (UTC) removed")
	case "people":
		return drop(KindAuthor, "comment author list removed")
	case "custom-properties":
		return drop(KindUserData, "custom document properties removed")
	case "thumbnail":
		return drop(KindThumbnail, "embedded thumbnail removed")
	case "printerSettings":
		return drop(KindDevice, "printer settings removed")
	case "customXml", "customXmlProps":
		return drop(KindUserData, "custom XML part removed")
	case "xmlMaps":
		return drop(KindUserData, "XML mapping to a custom schema removed (the schemas and the cell bindings go with it)")
	case "attachedTemplate":
		return drop(KindAttachment, "attached template removed")
	case "origin", "certificate", "signature":
		if strings.Contains(r.typ, "digital-signature") || suffix == "signature" {
			return drop(KindSignature, "digital signature removed")
		}
	case "externalLink", "connections":
		return drop(KindAttachment, "external workbook link or data connection removed")
	case "calcChain":
		return drop(KindStructure, "calculation chain removed (Excel rebuilds it)")
	case "revisionHeaders", "revisionLog", "userNames":
		return drop(KindHistory, "shared revision log removed")
	case "tags":
		return drop(KindTags, "presentation tags removed")
	case "webextension", "webextensions", "webextensiontaskpanes":
		return drop(KindAttachment, "web add-in reference removed")
	case "control", "activeXControlBinary", "ctrlProp", "queryTable", "oleObject", "dataModel":
		return ooxDecision{}, fmt.Errorf("%w: %s part (%s) cannot be cleaned", ErrUnsupported, suffix, src)
	}
	return ooxDecision{}, fmt.Errorf("%w: unknown relationship type %q from %s", ErrUnsupported, suffix, locOf(src))
}

// webOrMail reports whether an external link is a web, FTP or mail address.
// Anything else (a file path, a UNC path, a file: URI) names a local place.
func webOrMail(target string) bool {
	t := strings.ToLower(target)
	return strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://") ||
		strings.HasPrefix(t, "mailto:") || strings.HasPrefix(t, "ftp://")
}

// findChild returns the first child element with this namespace and local name.
func findChild(n *xmlNode, space, local string) *xmlNode {
	for _, k := range n.kids {
		if k.is(space, local) {
			return k
		}
	}
	return nil
}

// reportUnreached lists parts that no kept relationship reaches. A part only
// dropped through its relationship is already reported.
func (p *ooxPlan) reportUnreached() {
	dropped := map[string]bool{}
	for src, ids := range p.dropRels {
		for _, id := range ids {
			for _, r := range p.pkg.rels[src] {
				if r.id == id && !r.external {
					dropped[resolveTarget(src, r.target)] = true
				}
			}
		}
	}
	for _, name := range p.pkg.order {
		if name == ooxContentTypesPart || isRelsName(name) || p.kept[name] || dropped[name] {
			continue
		}
		if p.pkg.parts[name] == nil {
			continue
		}
		kind, text := KindUnknownBlock, "part no relationship reaches"
		if strings.HasPrefix(name, "_xmlsignatures/") {
			kind, text = KindSignature, "signature part removed"
		}
		p.j.remove(kind, name+": "+text, 1)
	}
}

// output builds the cleaned package.
func (p *ooxPlan) output() ([]byte, error) {
	var outs []zipOut
	add := func(name string, data []byte) error {
		o, err := newOutPart(p.j, name, data)
		if err != nil {
			return err
		}
		outs = append(outs, o)
		return nil
	}
	if err := add(ooxContentTypesPart, p.contentTypesXML()); err != nil {
		return nil, err
	}
	for _, name := range p.pkg.order {
		if name == ooxContentTypesPart {
			continue
		}
		if isRelsName(name) {
			src, _ := relsSource(name)
			if (src == "" || p.kept[src]) && len(p.keptRels[src]) > 0 {
				if err := add(relsName(src), relsXML(p.keptRels[src])); err != nil {
					return nil, err
				}
			}
			continue
		}
		if !p.kept[name] {
			continue
		}
		data, err := p.partData(name)
		if err != nil {
			return nil, err
		}
		if err := p.checkSheetRefs(name, data); err != nil {
			return nil, err
		}
		if err := add(name, data); err != nil {
			return nil, err
		}
	}
	if len(outs) > 0xFFFF {
		return nil, fmt.Errorf("%w: too many parts", ErrLimit)
	}
	out, err := zipWrite(outs, false)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// newOutPart stores a part for zipWrite with the deflate method.
func newOutPart(j *job, name string, data []byte) (zipOut, error) {
	m := zipMember{name: name, method: 8, needVer: 20}
	stored, err := zipDeflate(j, 8, data)
	if err != nil {
		return zipOut{}, err
	}
	return zipOut{m: m, data: stored, crc: crc32.ChecksumIEEE(data), csize: uint32(len(stored)), usize: uint32(len(data))}, nil
}

// partData returns the cleaned bytes of a kept part.
func (p *ooxPlan) partData(name string) ([]byte, error) {
	part := p.pkg.parts[name]
	if name == p.core {
		return p.corePart(name)
	}
	if name == p.app {
		return p.appPart(name)
	}
	ct := p.ctOf(name)
	switch {
	case strings.HasSuffix(ct, "+xml") || ct == ctXMLDefault || ct == "text/xml" || strings.HasSuffix(ct, ".vmlDrawing"):
		// VML drawings (legacy comment and control shapes) are XML text.
		return p.cleanXMLPart(name)
	case ct == ctVBA:
		return part.data, nil
	case strings.Contains(ct, "oleObject") || strings.Contains(ct, "ole-object"):
		return nil, fmt.Errorf("%w: embedded OLE object %s cannot be cleaned", ErrUnsupported, name)
	case strings.Contains(strings.ToLower(ct), "font"):
		p.j.keep(KindStructure, name+": embedded font kept as stored", 1)
		return part.data, nil
	}
	if out, handled, err := cleanMetafilePart(p, name, part.data); handled {
		return out, err
	}
	if imageExtMismatch(p.j, name, part.data) {
		return nil, fmt.Errorf("%w: %s is named as an image but its content is a document", ErrUnsupported, name)
	}
	out, sub, err := cleanEmbedded(p.j, part.data)
	if err != nil {
		return nil, fmt.Errorf("embedded %s: %w", name, err)
	}
	mergeMemberReport(p.j, name, sub.report())
	return out, nil
}

// contentTypesXML builds [Content_Types].xml for the kept parts.
func (p *ooxPlan) contentTypesXML() []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString(`<Types xmlns="` + nsContentType + `">`)
	b.WriteString(`<Default Extension="rels" ContentType="` + ctRels + `"/>`)
	b.WriteString(`<Default Extension="xml" ContentType="` + ctXMLDefault + `"/>`)
	for _, name := range p.pkg.order {
		if name == ooxContentTypesPart || isRelsName(name) || !p.kept[name] {
			continue
		}
		b.WriteString(`<Override PartName="/` + name + `" ContentType="`)
		_ = xml.EscapeText(&b, []byte(p.ctOf(name)))
		b.WriteString(`"/>`)
	}
	b.WriteString(`</Types>`)
	return b.Bytes()
}

// relsXML builds one relationships part from the kept relationships.
func relsXML(rels []ooxRel) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	b.WriteString(`<Relationships xmlns="` + nsPkgRel + `">`)
	for _, r := range rels {
		b.WriteString(`<Relationship Id="`)
		_ = xml.EscapeText(&b, []byte(r.id))
		b.WriteString(`" Type="`)
		_ = xml.EscapeText(&b, []byte(r.typ))
		b.WriteString(`" Target="`)
		_ = xml.EscapeText(&b, []byte(r.target))
		b.WriteString(`"`)
		if r.external {
			b.WriteString(` TargetMode="External"`)
		}
		b.WriteString(`/>`)
	}
	b.WriteString(`</Relationships>`)
	return b.Bytes()
}

// checkSheetRefs refuses the file when the cleaned output still names a removed
// hidden sheet in another part, such as a formula or a chart series. The check
// is textual, so it is conservative: a match refuses the file rather than leave
// a reference that now points nowhere.
func (p *ooxPlan) checkSheetRefs(name string, data []byte) error {
	if len(p.removedNm) == 0 || !strings.HasSuffix(p.ctOf(name), "+xml") {
		return nil
	}
	for _, name := range sheetRefNames(data) {
		if p.removedNm[name] {
			return fmt.Errorf("%w: a removed hidden sheet is referenced by %s", ErrUnsupported, name)
		}
	}
	return nil
}

// nameOf returns the name attribute of a sheet element.
func nameOf(s *xmlNode) string {
	n, _ := s.attr("", "name")
	return n
}

// corePart writes minimal core properties: every field is removed and reported.
func (p *ooxPlan) corePart(name string) ([]byte, error) {
	root, _, err := p.parsePart(name)
	if err != nil {
		return nil, err
	}
	for _, k := range root.kids {
		if k.kind != xmlElem {
			continue
		}
		kind := KindUserData
		switch k.local {
		case "creator", "lastModifiedBy":
			kind = KindAuthor
		case "created", "modified", "lastPrinted":
			kind = KindDates
		}
		p.j.remove(kind, name+": "+k.local, 1)
	}
	return []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
		`<cp:coreProperties xmlns:cp="` + nsCoreProps + `" xmlns:dc="` + nsDC +
		`" xmlns:dcterms="` + nsDCTerms + `" xmlns:dcmitype="` + nsDCMIType +
		`" xmlns:xsi="` + nsXSI + `"/>`), nil
}

// appPart writes minimal extended properties. The company, manager, template and
// editing time are removed and reported. The generator name and version are
// kept, and listed: viewers such as LibreOffice decide from them whether to
// recalculate formulas, so removing them changes what the file shows. They name
// software, not a person.
func (p *ooxPlan) appPart(name string) ([]byte, error) {
	root, _, err := p.parsePart(name)
	if err != nil {
		return nil, err
	}
	var kept bytes.Buffer
	for _, k := range root.kids {
		if k.kind != xmlElem {
			continue
		}
		if k.space == nsExtProps && (k.local == "Application" || k.local == "AppVersion") {
			if !ooxGeneratorOK(k.local, k.textContent()) {
				p.j.remove(KindSoftware, name+": "+k.local+" not a generator name or version", 1)
				continue
			}
			kept.WriteString("<" + k.local + ">")
			_ = xml.EscapeText(&kept, []byte(k.textContent()))
			kept.WriteString("</" + k.local + ">")
			p.j.keep(KindSoftware, name+": "+k.local+" kept (the generator decides how formulas recalculate)", 1)
			continue
		}
		kind := KindSoftware
		switch k.local {
		case "Company", "Manager":
			kind = KindAuthor
		case "Template", "HyperlinkBase":
			kind = KindAttachment
		case "TotalTime":
			kind = KindDates
		case "TitlesOfParts", "HeadingPairs":
			kind = KindUserData
		}
		p.j.remove(kind, name+": "+k.local, 1)
	}
	return []byte(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
		`<Properties xmlns="` + nsExtProps + `" xmlns:vt="` + nsVT + `">` + kept.String() + `</Properties>`), nil
}

// sheetRefNames returns the names written before each "!" in data, as in
// Sheet1!A1 or 'Sheet name'!A1. A name is the run of characters before the "!"
// that are not a quote, "<", ">", "&", a double quote or white space, with one
// optional quote before the "!" dropped.
func sheetRefNames(data []byte) []string {
	var names []string
	for i, c := range data {
		if c != '!' {
			continue
		}
		j := i
		if j > 0 && data[j-1] == '\'' {
			j--
		}
		k := j
		for k > 0 && !isSheetNameStop(data[k-1]) {
			k--
		}
		if k < j {
			names = append(names, string(data[k:j]))
		}
	}
	return names
}

// isSheetNameStop reports whether c ends a sheet name in a formula.
func isSheetNameStop(c byte) bool {
	switch c {
	case '\'', '!', '<', '>', '&', '"', ' ', '\t', '\n', '\r', '\f', '\v':
		return true
	}
	return false
}

// imageExtMismatch reports whether a part named as a picture holds a document
// container instead. Such a file can carry a second format's trailer (a PDF
// after an EMF's records), and cleaning it as that format would drop the
// picture's own bytes. The part is refused instead.
func imageExtMismatch(j *job, name string, data []byte) bool {
	dot := strings.LastIndexByte(name, '.')
	if dot < 0 {
		return false
	}
	switch strings.ToLower(name[dot+1:]) {
	case "emf", "wmf", "png", "jpg", "jpeg", "gif", "bmp", "tif", "tiff":
	default:
		return false
	}
	format, err := detect(j, data)
	return err == nil && (format == FormatPDF || format == FormatZIP)
}

// cleanMetafilePart cleans an EMF or WMF picture whose content really is one.
// handled is false for any other part, so the general path still refuses it.
func cleanMetafilePart(p *ooxPlan, name string, data []byte) ([]byte, bool, error) {
	dot := strings.LastIndexByte(name, '.')
	if dot < 0 {
		return nil, false, nil
	}
	t := newTally(p.j, name)
	var out []byte
	var err error
	switch strings.ToLower(name[dot+1:]) {
	case "emf":
		if !isEMF(data) {
			return nil, false, nil
		}
		out, err = cleanEMF(data, t)
	case "wmf":
		if !isWMF(data) {
			return nil, false, nil
		}
		out, err = cleanWMF(data, t)
	default:
		return nil, false, nil
	}
	if err != nil {
		return nil, true, fmt.Errorf("embedded %s: %w", name, err)
	}
	t.flush()
	return out, true, nil
}

// newRelID returns the output id of a relationship of src with input id old. An
// id already in the rIdN form keeps its value, so a second clean changes
// nothing. Any other id gets a number from a range no file uses for ids.
func (p *ooxPlan) newRelID(src, old string) string {
	if p.relMap == nil {
		p.relMap = map[string]map[string]string{}
	}
	if p.relMap[src] == nil {
		p.relMap[src] = map[string]string{}
	}
	if v, ok := p.relMap[src][old]; ok {
		return v
	}
	v := old
	if !(strings.HasPrefix(old, "rId") && ooxDigits(old[3:])) {
		v = "rId" + strconv.Itoa(900000000+len(p.relMap[src])+1)
	}
	p.relMap[src][old] = v
	return v
}

// renameRefs points the relationship references of a part at the output ids.
func (p *ooxPlan) renameRefs(root *xmlNode, src string) {
	m := p.relMap[src]
	if len(m) == 0 {
		return
	}
	root.walk(func(e *xmlNode) {
		for i, a := range e.attrs {
			if a.space == nsRel {
				if v, ok := m[a.value]; ok {
					e.attrs[i].value = v
				}
			}
		}
	})
}

// ooxGeneratorOK checks the generator name and version kept in the app properties.
// The name must start with a known generator; the version is dotted digits.
// Anything else is removed.
func ooxGeneratorOK(local, value string) bool {
	if local == "AppVersion" {
		return ooxNumberish(value) && len(value) <= 16
	}
	for _, g := range []string{"Microsoft ", "LibreOffice", "OpenOffice", "Google", "Apache ", "WPS "} {
		if strings.HasPrefix(value, g) && len(value) <= 80 {
			return ooxFreeNameOK(value)
		}
	}
	return false
}

// ooxFreeNameOK accepts a short product name of letters, digits, spaces and . - _ ( ).
func ooxFreeNameOK(value string) bool {
	for i := 0; i < len(value); i++ {
		c := value[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !ok && !strings.ContainsRune(" .-_()", rune(c)) {
			return false
		}
	}
	return true
}
