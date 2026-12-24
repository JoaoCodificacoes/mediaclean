package clean

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Value kinds for attributes and text slots of the OOXML parts. Every value the
// cleaner keeps has one kind. A value that does not satisfy its kind is replaced
// by a value the schema allows (ids are renumbered, a scheme name becomes
// "Office", a formula becomes "val 0") or dropped. Only free text is kept
// without a check, and free text is always listed in the report.

// ooxType is the kind of value an attribute or text slot holds.
type ooxType int

const (
	tyFree       ooxType = iota // free text the reader sees or needs: kept and listed
	tyInt                       // signed decimal integer
	tyID                        // element id: a decimal number; other values are renumbered
	tyVMLID                     // VML shape id such as _x0000_s1025; other values are renumbered
	tyToken                     // enumeration token from the name lists, or a number
	tyLang                      // BCP 47 language tag
	tyColor                     // hex colour, or a colour token
	tyURI                       // a namespace, extension or graphic URI the cleaner knows
	tyFormula                   // guide formula; replaced by "val 0" when it does not parse
	tyCoord                     // VML coordinate or number list
	tyStyleRef                  // styleId of a style in the package
	tyGUID                      // braced GUID
	tyScheme                    // theme or scheme name; replaced by "Office"
	tyGuide                     // layout guide name; renamed per part
	tyChar                      // one character
	tyDefinition                // SmartArt definition identifier (lowercase path)
	tyRelRef                    // relationship reference: an XML name, checked against the kept relationships
	tyStyleDef                  // styleId of a style definition: renamed through the style map
	tyScript                    // four-letter script code such as Jpan
	tyVMLPath                   // VML path data
	tyEnum                      // enumeration in the table ooxEnumList; replaced by its default
	tyCSS                       // CSS declaration list of a VML shape
	tyDecimal                   // decimal number, such as a tint
	tyFieldType                 // DrawingML field type: lowercase word, then digits
	tyNumber                    // decimal number or NaN (SmartArt rules)
	tyAnim                      // animated property name such as style.visibility
	tyCompat                    // compatibility setting name from the name list
	tyLatent                    // latent style name from the name list
	tyLayout                    // SmartArt presentation name
	tyHandle                    // VML coordinate, handle or formula list
	tyTableStyle                // table style GUID: built-in or defined in the package
	tyAction                    // hyperlink action: a ppaction:// address
	tyCharset                   // character set or encoding name, such as windows-1252
	tyFormText                  // text input format of a form field: a fixed list of four
)

// nsVML is the namespace of VML attributes such as v:shape/@id.
const nsVML = "urn:schemas-microsoft-com:vml"

// Namespaces used by the type rules for elements that carry names or references.
const (
	nsDrawA      = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsDgm        = "http://schemas.openxmlformats.org/drawingml/2006/diagram"
	nsOOXMLChart = "http://schemas.openxmlformats.org/drawingml/2006/chart"
	nsXDR        = "http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"
	nsXExcel     = "urn:schemas-microsoft-com:office:excel"
)

// ooxTypeOf returns the kind of the attribute attr on element, in namespace
// space. reason is the reviewed reason from the text table, used for the rows
// that do not match a specific rule.
func ooxTypeOf(e *xmlNode, a xmlAttr, reason string) ooxType {
	space, element, attr := a.space, e.local, a.local
	if space == nsRel {
		return tyRelRef
	}
	// VML attributes have no namespace; the element's namespace decides.
	if e.space == nsVML {
		switch attr {
		case "id":
			return tyVMLID
		case "to", "from", "points":
			return tyCoord
		case "eqn":
			return tyFormula
		}
	}
	if ooxEnumList(element, attr) != "" {
		return tyEnum
	}
	if e.space == nsOOXMLChart && element == "style" && attr == "val" {
		return tyInt
	}
	switch element + "/" + attr {
	case "fld/type", "cat/type", "prSet/qsCatId":
		return tyFieldType
	case "cmd/cmd", "cTn/evtFilter":
		return tyAnim
	case "format/val":
		return tyFormText
	case "charset/characterSet", "encoding/val":
		return tyCharset
	case "rule/fact", "rule/max", "rule/val", "imagedata/croptop":
		return tyNumber
	case "h/position", "h/xrange", "h/yrange", "path/connectlocs", "path/textboxrect":
		return tyHandle
	}
	switch attr {
	case "tint":
		return tyDecimal
	case "style":
		if element == "col" {
			return tyInt
		}
		if e.space == nsVML {
			return tyCSS
		}
	case "fmla":
		return tyFormula
	case "id":
		return tyID
	}
	switch element {
	case "lang", "themeFontLang":
		return tyLang
	case "decimalSymbol":
		return tyChar
	case "clrScheme", "fontScheme", "fmtScheme", "theme":
		if attr == "name" {
			return tyScheme
		}
	case "gd":
		if attr == "name" {
			return tyGuide
		}
	case "forEach", "else", "choose":
		if attr == "name" {
			return tyGuide
		}
	case "constr":
		if attr == "forName" || attr == "refForName" {
			return tyGuide
		}
	case "graphicData", "ext":
		if attr == "uri" {
			return tyURI
		}
	case "pStyle", "rStyle", "tblStyle", "link", "styleLink", "numStyleLink", "basedOn", "next":
		if attr == "val" {
			return tyStyleRef
		}
	case "color":
		if attr == "val" {
			return tyColor
		}
	case "tableStyleId":
		return tyGUID
	case "style":
		if attr == "styleId" {
			return tyStyleDef
		}
	case "lsdException":
		if attr == "name" {
			return tyLatent
		}
	case "tableStyleInfo":
		if attr == "name" {
			return tyStyleRef
		}
	case "tableStyles":
		if attr == "defaultTableStyle" || attr == "defaultPivotStyle" {
			return tyStyleRef
		}
	case "layoutNode":
		switch attr {
		case "name", "styleLbl":
			return tyGuide
		}
	case "styleLbl", "if":
		if attr == "name" {
			return tyGuide
		}
	case "buChar":
		if attr == "char" {
			return tyChar
		}
	case "activeWritingStyle":
		if attr == "appName" {
			return tyToken
		}
	case "font":
		if attr == "script" {
			return tyScript
		}
	case "smartTagType", "smartTag":
		switch attr {
		case "name", "element":
			return tyLayout
		case "namespaceuri", "uri":
			return tyURI
		}
	case "compatSetting":
		switch attr {
		case "name":
			return tyCompat
		case "uri":
			return tyURI
		}
	case "hlinkClick":
		if attr == "action" {
			return tyAction
		}
	case "path":
		if attr == "path" {
			return tyToken
		}
	case "shapetype":
		if attr == "path" {
			return tyVMLPath
		}
	case "posOffset", "align":
		return tyInt
	}
	switch attr {
	case "fillcolor", "strokecolor", "shadowcolor", "color", "color2", "colors":
		return tyColor
	case "presId", "uniqueId", "loTypeId", "qsTypeId", "csTypeId":
		return tyDefinition
	case "presName", "presStyleLbl":
		return tyLayout
	case "presOf":
		return tyToken
	case "spid":
		return tyID
	}
	return ooxTypeFromReason(reason)
}

// ooxTypeFromReason maps the reason in the reviewed text table to a kind. Rows
// whose reason is a list of names or user text stay free text.
func ooxTypeFromReason(reason string) ooxType {
	switch {
	case strings.HasPrefix(reason, "enumeration value"), strings.HasPrefix(reason, "hyperlink action"):
		return tyToken
	case strings.HasPrefix(reason, "identifier or URI"):
		return tyURI
	}
	return tyFree
}

// ooxTypeOK reports whether value satisfies kind t.
func ooxTypeOK(t ooxType, value string) bool {
	switch t {
	case tyFree:
		return true
	case tyInt:
		return ooxSignedInt(value)
	case tyID:
		return ooxDigits(value)
	case tyVMLID:
		return ooxVMLIDOK(value)
	case tyToken:
		return ooxDigits(value) || ooxBoolish(value) || ooxTokenListed(value)
	case tyLang:
		return ooxLangOK(value)
	case tyColor:
		return ooxColorOK(value) || ooxTokenListed(value)
	case tyURI:
		return ooxKnownURI(value)
	case tyFormula:
		return ooxGuideFormulaOK(value)
	case tyCoord:
		return ooxNumListOK(value) || ooxCoordOK(value)
	case tyScheme:
		return value == "Office"
	case tyStyleRef:
		// A style id is any text (ST_String). Whether it names a style of the
		// package is decided by attrValue against the style map, so the id needs
		// no grammar here: an id such as "1Dash" or "2" is a valid reference.
		return value != ""
	case tyGuide:
		return ooxXMLNameOK(value)
	case tyGUID:
		return ooxGUIDish(value)
	case tyChar:
		return len([]rune(value)) == 1
	case tyDefinition:
		return ooxDefinitionOK(value)
	case tyRelRef:
		return value == "" || ooxXMLNameOK(value)
	case tyStyleDef:
		return ooxXMLNameOK(value)
	case tyScript:
		return len(value) == 4 && value[0] >= 'A' && value[0] <= 'Z' && ooxLowerWord(value[1:])
	case tyVMLPath:
		return ooxVMLPathOK(value)
	case tyCSS:
		return ooxCSSOK(value)
	case tyDecimal:
		return ooxDecimalOK(value)
	case tyFieldType:
		return ooxFieldTypeOK(value)
	case tyNumber:
		return ooxNumberOK(value)
	case tyAnim:
		return ooxAnimNameOK(value)
	case tyCompat:
		return ooxCompatNameOK(value)
	case tyLatent:
		return ooxLatentNameOK(value)
	case tyLayout:
		return ooxLayoutNameOK(value)
	case tyHandle:
		return ooxHandleOK(value)
	case tyAction:
		return ooxActionOK(value)
	case tyCharset:
		return ooxCharsetOK(value)
	case tyFormText:
		return ooxFormTextOK(value)
	}
	return false
}

// ooxSignedInt reports an optionally signed decimal integer.
func ooxSignedInt(s string) bool {
	if strings.HasPrefix(s, "-") {
		s = s[1:]
	}
	return ooxDigits(s) && len(s) <= 12
}

// ooxVMLIDOK reports a VML shape id: _x0000_ followed by letters and digits, as
// Office writes it (_x0000_s1025, _x0000_i1026).
func ooxVMLIDOK(s string) bool {
	if len(s) < 9 || !strings.HasPrefix(s, "_x") || s[6] != '_' {
		return false
	}
	if !ooxHexish(s[2:6]) {
		return false
	}
	rest := s[7:]
	i := 0
	for i < len(rest) && rest[i] >= 'a' && rest[i] <= 'z' {
		i++
	}
	return i > 0 && i < len(rest) && ooxDigits(rest[i:])
}

// ooxCoordOK reports a VML coordinate pair "x,y" or a single coordinate with an
// optional unit, as VML writes them.
func ooxCoordOK(s string) bool {
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSuffix(part, "px")
		part = strings.TrimSuffix(part, "pt")
		part = strings.TrimSuffix(part, "in")
		part = strings.TrimSuffix(part, "cm")
		part = strings.TrimSuffix(part, "mm")
		part = strings.TrimSuffix(part, "%")
		part = strings.TrimSuffix(part, "@")
		if !ooxSignedInt(part) && !ooxNumberish(part) {
			return false
		}
	}
	return len(s) > 0 && len(s) <= 40
}

// ooxGuideFormulaOK reports a DrawingML guide formula: an operator word and
// its arguments, each a number or a guide name. Guide names are checked by the
// per-part rename, so here a name only needs the XML name form.
func ooxGuideFormulaOK(s string) bool {
	fields := strings.Fields(s)
	if len(fields) == 0 || len(fields) > 12 {
		return false
	}
	if !ooxLowerWord(fields[0]) {
		return false
	}
	for _, f := range fields[1:] {
		if !ooxSignedInt(f) && !ooxXMLNameOK(f) {
			return false
		}
	}
	return true
}

// ooxKnownURI reports a URI that the cleaner knows: a namespace it reads, an
// extension it keeps, or a graphic data URI.
func ooxKnownURI(s string) bool {
	if ooxKnownNS[s] || ooxExt().keep[s] || ooxGraphicURI(s) {
		return true
	}
	if s == "urn:schemas-microsoft-com:office:smarttags" || s == "http://schemas.microsoft.com/office/word" {
		return true
	}
	_, known := ooxExt().names[s]
	return known
}

// ooxGraphicURI reports a graphic data URI of DrawingML or WordprocessingML. A
// graphic with another URI is not drawn by Office, so it is not kept.
func ooxGraphicURI(s string) bool {
	switch s {
	case "http://schemas.openxmlformats.org/drawingml/2006/picture",
		"http://schemas.openxmlformats.org/drawingml/2006/table",
		"http://schemas.openxmlformats.org/drawingml/2006/chart",
		"http://schemas.openxmlformats.org/drawingml/2006/diagram",
		"http://schemas.openxmlformats.org/drawingml/2006/lockedCanvas",
		"http://schemas.microsoft.com/office/word/2010/wordprocessingShape",
		"http://schemas.microsoft.com/office/word/2010/wordprocessingGroup",
		"http://schemas.microsoft.com/office/word/2010/wordprocessingCanvas",
		"http://schemas.microsoft.com/office/drawing/2010/chartDrawing",
		"http://schemas.microsoft.com/office/drawing/2014/chartex",
		"http://schemas.microsoft.com/office/drawing/2017/model3d":
		return true
	}
	return false
}

// ooxDefinitionOK reports a SmartArt definition identifier: the Office path of
// a colours, layout or quick-style definition, with lowercase names.
func ooxDefinitionOK(s string) bool {
	prefix := ""
	for _, p := range []string{"urn:microsoft.com/office/officeart/2005/8/", "urn:microsoft.com/office/officeart/2005/", "urn:microsoft.com/office/officeart/2008/"} {
		if strings.HasPrefix(s, p) {
			prefix = p
		}
	}
	if prefix == "" {
		return false
	}
	rest := s[len(prefix):]
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '/' || c == '_') {
			return false
		}
	}
	return len(rest) > 0
}

// ooxColorOK reports a six-digit hex colour, with or without the leading #.
func ooxColorOK(s string) bool {
	// A colour with an optional tint, such as "infoBackground [80]" or "#f2f2f2 [3041]".
	if i := strings.IndexByte(s, '['); i > 0 && strings.HasSuffix(s, "]") {
		base := strings.TrimSpace(s[:i])
		return (ooxSystemColorOK(base) || ooxColorOK(base)) && ooxDigits(s[i+1:len(s)-1])
	}
	s = strings.TrimPrefix(s, "#")
	return (len(s) == 6 || len(s) == 3) && ooxHexish(s)
}

// ooxReplaceable reports the kinds whose bad values are replaced, not dropped.
func ooxReplaceable(t ooxType) bool {
	switch t {
	case tyID, tyVMLID, tyScheme, tyFormula, tyChar, tyGUID, tyStyleDef, tyEnum:
		return true
	}
	return false
}

// attrValue decides an attribute for the output: whether it stays, and the value
// it keeps. A value that does not match its kind is replaced when the kind has a
// replacement (see ooxReplaceable); other kinds are dropped by ooxAttrAllowed.
func (p *ooxPlan) attrValue(e *xmlNode, a xmlAttr, declared map[string]bool) (string, bool, string) {
	keep, why := ooxAttrAllowed(e, a, declared)
	if !keep {
		return a.value, false, why
	}
	t := ooxTypeOf(e, a, ooxReviewReason(e.local, a.local))
	if t == tyStyleRef {
		if v, ok := p.styleMap[a.value]; ok {
			return v, true, why
		}
		if v, ok := p.styleMap["tbl:"+a.value]; ok {
			return v, true, why
		}
		if ooxTokenListed(a.value) || ooxBuiltinTableStyle(a.value) {
			return a.value, true, why
		}
		return a.value, false, "style reference to a style the package does not define"
	}
	if t == tyStyleDef {
		return p.styleName(a.value), true, why
	}
	if t == tyGuide && e.space == nsDgm {
		return p.diagramName(a.value), true, why
	}
	if t == tyEnum {
		list := ooxEnumList(e.local, a.local)
		if ooxEnumHas(list, a.value) {
			return a.value, true, why
		}
		if requiredValue(e.local, a.local) {
			if p.typeErr == nil {
				p.typeErr = fmt.Errorf("%w: required <%s %s> has a value the file does not allow", ErrUnsupported, e.local, a.local)
			}
			return a.value, false, "required enumeration value not allowed"
		}
		if def := ooxEnumDefault(list); def != "" {
			return def, true, "enumeration value not in its list set to the default"
		}
		return a.value, false, "enumeration value not in its list"
	}
	if t == tyFree || ooxTypeOK(t, a.value) {
		return a.value, true, why
	}
	if !ooxReplaceable(t) && requiredValue(e.local, a.local) {
		if p.typeErr == nil {
			p.typeErr = fmt.Errorf("%w: required <%s %s> has a value the cleaner cannot keep", ErrUnsupported, e.local, a.local)
		}
		return a.value, false, "required value not in its kind"
	}
	switch t {
	case tyID, tyVMLID:
		return p.freshID(t, a.value), true, "identifier renumbered"
	case tyScheme:
		return "Office", true, "theme or scheme name replaced by Office"
	case tyFormula:
		return "val 0", true, "guide formula replaced by val 0"
	case tyGUID:
		return p.freshID(t, a.value), true, "GUID replaced"
	case tyStyleDef:
		return p.styleName(a.value), true, "style id renamed"
	case tyChar:
		if e.local == "buChar" {
			return "\u2022", true, "bullet character replaced by the default bullet"
		}
		return ".", true, "decimal symbol replaced by ."
	}
	return a.value, true, why
}

// freshID returns the number (or VML id) that replaces an identifier which is
// not a number. The same old value gets the same new value across the package,
// so references to it still match, and new numbers start above any id a file
// normally holds.
func (p *ooxPlan) freshID(t ooxType, old string) string {
	if p.freshIDs == nil {
		p.freshIDs = map[string]string{}
	}
	key := strconv.Itoa(int(t)) + "\x00" + old
	if v, ok := p.freshIDs[key]; ok {
		return v
	}
	p.nextFresh++
	v := strconv.Itoa(900000000 + p.nextFresh)
	switch t {
	case tyVMLID:
		v = "_x0000_s" + v
	case tyGUID:
		v = "{00000000-0000-4000-8000-" + strings.Repeat("0", 12-len(v)) + v + "}"
	}
	p.freshIDs[key] = v
	return v
}

// buildStyleMap gives every style id in the package a name that the output can
// keep. An id the name lists know (a built-in style) keeps its name; any other id
// becomes Style1, Style2, ... in document order, so references still match.
func buildStyleMap(j *job, pkg *ooxPackage, maxNodes int) (map[string]string, error) {
	out := map[string]string{}
	names := make([]string, 0, len(pkg.parts))
	for name := range pkg.parts {
		if strings.HasSuffix(name, "styles.xml") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	n := 0
	for _, name := range names {
		root, _, err := parseXMLSafe(j, pkg.parts[name].data, maxNodes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		root.walk(func(e *xmlNode) {
			if e.local == "tableStyle" {
				if nm, ok := e.attr("", "name"); ok && nm != "" {
					out["tbl:"+nm] = nm
				}
				return
			}
			if !e.is(nsW, "style") {
				return
			}
			id, ok := e.attr(nsW, "styleId")
			if !ok {
				return
			}
			if _, seen := out[id]; seen {
				return
			}
			if ooxTokenListed(id) {
				out[id] = id
				return
			}
			n++
			out[id] = "Style" + strconv.Itoa(n)
		})
	}
	return out, nil
}

// styleName returns the output name of a style id of the package.
func (p *ooxPlan) styleName(id string) string {
	if v, ok := p.styleMap[id]; ok {
		return v
	}
	return "Style0"
}

// ooxGuideAttr reports the attributes that name layout guides, layout nodes or
// style labels. Their values are renamed consistently: per part for custom
// DrawingML guides, per package for diagram names.
func ooxGuideAttr(e *xmlNode, a xmlAttr) bool {
	if a.space != "" {
		return false
	}
	switch e.local {
	case "gd", "forEach", "else", "choose", "styleLbl", "if", "layoutNode":
		return a.local == "name" || (e.local == "layoutNode" && a.local == "styleLbl")
	case "constr":
		return a.local == "forName" || a.local == "refForName"
	}
	return false
}

// renameGuides renames the guide and layout names of one part. Every distinct
// name gets a new name, g1, g2, ..., in document order, and the formulas that
// use a name are rewritten the same way.
func renameGuides(root *xmlNode) {
	names := map[string]string{}
	custom := func(e *xmlNode, a xmlAttr) bool {
		return e.local == "gd" && e.space == nsDrawA && a.local == "name" && a.space == "" && !strings.HasPrefix(a.value, "adj")
	}
	root.walk(func(e *xmlNode) {
		for _, a := range e.attrs {
			if custom(e, a) {
				if _, ok := names[a.value]; !ok {
					names[a.value] = "g" + strconv.Itoa(len(names)+1)
				}
			}
		}
	})
	if len(names) == 0 {
		return
	}
	root.walk(func(e *xmlNode) {
		for i, a := range e.attrs {
			if custom(e, a) {
				e.attrs[i].value = names[a.value]
			}
		}
		if e.local == "gd" && e.space == nsDrawA {
			if f, ok := e.attr("", "fmla"); ok {
				fields := strings.Fields(f)
				for i := 1; i < len(fields); i++ {
					if v, ok := names[fields[i]]; ok {
						fields[i] = v
					}
				}
				for i := range e.attrs {
					if e.attrs[i].local == "fmla" && e.attrs[i].space == "" {
						e.attrs[i].value = strings.Join(fields, " ")
					}
				}
			}
		}
	})
}

// requiredValue reports the attributes whose schema has no optional form: a
// file without them is not valid, so a bad value refuses the file.
func requiredValue(element, attr string) bool {
	switch element {
	case "fldChar":
		return attr == "fldCharType"
	case "graphicData":
		return attr == "uri"
	case "smartTagType":
		return attr == "name" || attr == "namespaceuri"
	}
	return false
}

// textSlots checks the text of an element whose content has a kind. A position
// offset that is not a number becomes 0. A table style id that is not a GUID is
// dropped with its element (the table keeps the default style). An alignment
// that is not a token refuses the file, because the alignment is required.
func (p *ooxPlan) textSlots(e *xmlNode, t *ooxTally) xmlEdit {
	text := func() (*xmlNode, string) {
		for _, k := range e.kids {
			if k.kind == xmlText {
				return k, strings.TrimSpace(k.text)
			}
		}
		return nil, ""
	}
	if e.space == nsXExcel {
		// Excel's comment and control data (x:Anchor, x:Row, x:AutoFill and so on)
		// hold numbers, lists of numbers, booleans or the alignment words of a
		// comment box.
		for _, k := range e.kids {
			if k.kind == xmlText && strings.TrimSpace(k.text) != "" {
				v := strings.TrimSpace(k.text)
				if e.local == "TextVAlign" && ooxEnumHas("Top Center Bottom Justify Distribute", v) ||
					e.local == "TextHAlign" && ooxEnumHas("Left Center Right Justify Distribute", v) {
					continue
				}
				if !ooxNumListOK(v) && !ooxBoolish(strings.ToLower(v)) && !ooxDigits(v) {
					k.text = ""
					t.add(true, KindStructure, "control data that is not a number or boolean removed", 1)
				}
			}
		}
		return xmlKeep
	}
	if !ooxTextBearing(e.local) {
		for _, k := range e.kids {
			if k.kind == xmlText && strings.TrimSpace(k.text) != "" {
				k.text = ""
				t.add(true, KindStructure, "text in an element with no text in its schema removed", 1)
			}
		}
	}
	switch {
	case e.local == "col" || e.local == "colOff" || e.local == "row" || e.local == "rowOff":
		// Anchor positions of a drawing: a cell index or an offset in EMU.
		if k, v := text(); k != nil && e.space == nsXDR && !ooxSignedInt(v) {
			k.text = "0"
			t.add(true, KindStructure, "drawing anchor that is not a number set to 0", 1)
		}
	case e.local == "id":
		// An identifier element (extension ids) holds a GUID or nothing.
		if k, v := text(); k != nil && v != "" && !ooxGUIDish(v) {
			k.text = ""
			t.add(true, KindStructure, "identifier that is not a GUID removed", 1)
		}
	case e.local == "posOffset":
		if k, v := text(); k != nil && !ooxSignedInt(v) {
			k.text = "0"
			t.add(true, KindStructure, "position offset that is not a number set to 0", 1)
		}
	case e.local == "attrName" && e.space == nsP:
		// The property an animation changes (style.visibility, ppt_x). Other
		// names are dropped with the text.
		if k, v := text(); k != nil && v != "" && !ooxAnimNameOK(v) {
			k.text = ""
			t.add(true, KindStructure, "animated property name not in its form removed", 1)
		}
	case e.local == "smartTag" && e.space == nsW:
		// A smart tag needs its element name. A tag without a usable name is
		// unwrapped: its runs stay, the tag goes.
		if _, ok := e.attr(nsW, "element"); !ok {
			t.add(true, KindStructure, "smart tag without a usable name removed, its text kept", 1)
			return xmlUnwrap
		}
	case (e.local == "lsdException" || e.local == "compatSetting") && e.space == nsW:
		// The name is required. A latent style or compatibility setting whose
		// name the cleaner does not keep is dropped with its name.
		if _, ok := e.attr(nsW, "name"); !ok {
			t.add(true, KindStructure, "latent style or compatibility setting without a kept name removed", 1)
			return xmlDrop
		}
	case e.local == "smartTagType" && e.space == nsW:
		// The type is optional, so an unusable one is dropped.
		if _, ok := e.attr(nsW, "name"); !ok {
			t.add(true, KindStructure, "smart tag type without a usable name removed", 1)
			return xmlDrop
		}
	case e.local == "tableStyleId":
		// A table style GUID the output can use: built in, or defined in a
		// tableStyles part of the package. Anything else drops the reference.
		if _, v := text(); v != "" && !ooxTableStyleOK(v, p.tableGUIDs) {
			t.add(true, KindStructure, "table style reference to a style the package does not define dropped", 1)
			return xmlDrop
		}
	case e.local == "align" && e.space == nsWP:
		if k, v := text(); k != nil && !ooxEnumHas("left center right inside outside", v) {
			k.text = "left"
			t.add(true, KindStructure, "alignment not in its list set to left", 1)
		}
	case e.local == "f" && e.space == nsOOXMLChart:
		if k, v := text(); k != nil && !ooxChartRefOK(v) {
			k.text = "Sheet1!$A$1"
			t.add(true, KindStructure, "chart reference not a cell reference set to the default", 1)
		}
	}
	return xmlKeep
}

// ooxVMLPathOK checks VML path data: lowercase command letters, each followed by
// numbers, separated by spaces or commas. Other letters refuse the value.
func ooxVMLPathOK(value string) bool {
	const commands = "mlcxetrvnfsqyaw"
	const digits = "0123456789-.,@"
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
		case strings.IndexByte(commands, c) >= 0:
		case strings.IndexByte(digits, c) >= 0:
		default:
			return false
		}
	}
	return true
}

// ooxTextBearing lists the elements whose own text is content the reader sees or
// a formula, value or index the file needs. Text anywhere else is not part of
// the schema and is removed.
func ooxTextBearing(local string) bool {
	switch local {
	case "attrName", "tableStyleId", "TextVAlign", "TextHAlign", "t", "delText", "instrText", "delInstrText", "f", "v", "formula", "formula1", "formula2",
		"oddHeader", "oddFooter", "evenHeader", "evenFooter", "firstHeader", "firstFooter",
		"definedName", "lvlText", "docPartName", "instr", "tooltip", "altName", "formatCode", "sqref",
		"col", "colOff", "row", "rowOff", "id":
		return true
	}
	return false
}

// ooxEnumList returns the values an enumeration attribute may take, the default
// first. An empty result means the attribute is not in the table.
func ooxEnumList(element, attr string) string {
	switch element + "/" + attr {
	case "ph/type":
		return "obj title body ctrTitle subTitle dt sldNum ftr hdr chart tbl clipArt dgm media sldImg pic"
	case "tailEnd/type", "headEnd/type":
		return "none triangle stealth diamond oval arrow"
	case "tailEnd/len", "headEnd/len", "tailEnd/w", "headEnd/w":
		return "med sm lg"
	case "prstDash/val":
		return "solid dot dash lgDash dashDot lgDashDot lgDashDotDot sysDash sysDot sysDashDot sysDashDotDot"
	case "fileVersion/appName":
		return "xl"
	case "left/style", "right/style", "top/style", "bottom/style", "diagonal/style", "start/style", "end/style":
		return "none thin medium dashed dotted thick double hair mediumDashed dashDot mediumDashDot dashDotDot mediumDashDotDot slantDashDot"
	case "fldChar/fldCharType":
		return "begin separate end"
	case "tblW/type", "tcW/type":
		return "auto nil dxa pct"
	case "c/t":
		return "n s str inlineStr b e d"
	case "brkBinSub/val":
		return "-- -+ +-"
	case "activeWritingStyle/appName":
		return "MSWord"
	case "hyperlink/tgtFrame":
		return "_blank _self _parent _top _new"
	}
	return ""
}

// ooxEnumHas reports whether value is one of the words of an enumeration list.
func ooxEnumHas(list, value string) bool {
	for _, w := range strings.Fields(list) {
		if w == value {
			return true
		}
	}
	return false
}

// ooxEnumDefault returns the default of an enumeration list, its first word.
func ooxEnumDefault(list string) string {
	if f := strings.Fields(list); len(f) > 0 {
		return f[0]
	}
	return ""
}

// diagramName gives a diagram layout or style label name its output name. The
// names are shared across the diagram parts of a package, so every reference to
// a name gets the same output name.
func (p *ooxPlan) diagramName(name string) string {
	if v, ok := p.dgmMap[name]; ok {
		return v
	}
	return "d0"
}

// buildDiagramNames gives each layout and style label name of the package's
// diagram parts an output name, in document order.
func buildDiagramNames(j *job, pkg *ooxPackage, maxNodes int) (map[string]string, error) {
	out := map[string]string{}
	names := make([]string, 0)
	for name := range pkg.parts {
		if strings.Contains(name, "diagram") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	n := 0
	for _, name := range names {
		root, _, err := parseXMLSafe(j, pkg.parts[name].data, maxNodes)
		if err != nil {
			continue
		}
		root.walk(func(e *xmlNode) {
			if e.space != nsDgm {
				return
			}
			for _, a := range e.attrs {
				if a.space != "" || a.value == "" || !ooxGuideAttr(e, a) {
					continue
				}
				if _, ok := out[a.value]; !ok {
					n++
					out[a.value] = "d" + strconv.Itoa(n)
				}
			}
		})
	}
	return out, nil
}

// ooxChartRefOK checks a chart series reference: a sheet name, an exclamation
// mark and cell references, for example Sheet1!$A$1:$A$4.
func ooxChartRefOK(value string) bool {
	if !strings.Contains(value, "!") {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !ok && !strings.ContainsRune("$:!' ._()", rune(c)) {
			return false
		}
	}
	return true
}

// ooxBuiltinTableStyle accepts the built-in table and pivot style names, such as
// TableStyleMedium2 and PivotStyleLight16.
func ooxBuiltinTableStyle(value string) bool {
	if !strings.HasPrefix(value, "TableStyle") && !strings.HasPrefix(value, "PivotStyle") {
		return false
	}
	return ooxFreeNameOK(value) && len(value) <= 40
}

// renameVMLTypes gives every VML shape type of a part a new id, and points the
// shapes that use it at the new id. A reference to a shape type the part does not
// define is dropped with its attribute. The rename is per part, because VML
// references do not cross parts.
func renameVMLTypes(root *xmlNode) {
	names := map[string]string{}
	root.walk(func(e *xmlNode) {
		if e.local != "shapetype" || e.space != nsVML {
			return
		}
		id, ok := e.attr("", "id")
		if !ok {
			return
		}
		if _, seen := names[id]; !seen {
			names[id] = "_x0000_t" + strconv.Itoa(900000000+len(names)+1)
		}
	})
	root.walk(func(e *xmlNode) {
		if e.local == "shapetype" && e.space == nsVML {
			for i, a := range e.attrs {
				if a.local == "id" && a.space == "" {
					if v, ok := names[a.value]; ok {
						e.attrs[i].value = v
					}
				}
			}
		}
		out := e.attrs[:0]
		for _, a := range e.attrs {
			if a.local == "type" && a.space == "" && strings.HasPrefix(a.value, "#") {
				if v, ok := names[a.value[1:]]; ok {
					a.value = "#" + v
				} else {
					continue
				}
			}
			out = append(out, a)
		}
		e.attrs = out
	})
}

// ooxDecimalOK accepts a signed decimal number of up to 32 characters, such as a
// tint of 0.79998168889431442.
func ooxDecimalOK(value string) bool {
	if value == "" || len(value) > 32 {
		return false
	}
	// An optional sign, digits with at most one point, and an optional exponent
	// (xsd:double, as Excel writes a tint of -9.9978637043366805E-2).
	i := 0
	if i < len(value) && value[i] == '-' {
		i++
	}
	mant, dots := 0, 0
	for ; i < len(value) && (value[i] >= '0' && value[i] <= '9' || value[i] == '.'); i++ {
		if value[i] == '.' {
			dots++
		} else {
			mant++
		}
	}
	if mant == 0 || dots > 1 {
		return false
	}
	if i < len(value) && (value[i] == 'E' || value[i] == 'e') {
		i++
		if i < len(value) && (value[i] == '+' || value[i] == '-') {
			i++
		}
		exp := 0
		for ; i < len(value) && value[i] >= '0' && value[i] <= '9'; i++ {
			exp++
		}
		if exp == 0 {
			return false
		}
	}
	return i == len(value)
}
