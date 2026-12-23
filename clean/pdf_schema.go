package clean

import "strings"

// This file is the allow-list for PDF dictionaries. A key is kept only when the
// schema of its dictionary lists it, with a value of an allowed type; anything
// else is dropped and reported. A dictionary whose schema cannot be worked out
// from its own /Type, /Subtype or keys, or that sits where its parent does not
// allow, is dropped as a whole.
//
// The key lists follow ISO 32000-2 (PDF 2.0) tables for each dictionary type,
// restricted to what rendering and accessibility need. Keys that carry personal
// or authoring data (names, dates, authors, software, scripts, attachments, the
// XMP link, thumbnails, private application data) are not listed.
//
// Type codes: n name, i integer, r number (integer or real), b boolean,
// s string, a array, d dictionary, x any. A reference is always accepted; the
// object it points to is checked with its own schema. "*" in a schema means
// every key is a map entry; its child schema is the one under "*" in the
// child table.

// pdfKeys maps a key to its type codes.
type pdfKeys map[pdfName]string

// pdfKeyRule is one key with its type codes, or with its child schema.
type pdfKeyRule struct {
	key  pdfName
	rule string
}

// pdfSchemaRow is one schema. The tables are rows, not map literals: a large
// map literal compiles to one initialiser function that is too big for a Java
// method, which breaks the Java build. Rows are plain data.
type pdfSchemaRow struct {
	name string
	keys []pdfKeyRule
}

func buildPDFSchema(rows []pdfSchemaRow) map[string]pdfKeys {
	out := make(map[string]pdfKeys, len(rows))
	for _, r := range rows {
		keys := make(pdfKeys, len(r.keys))
		for _, k := range r.keys {
			keys[k.key] = k.rule
		}
		out[r.name] = keys
	}
	return out
}

// pdfSchemaKeys lists the keys each schema keeps.
var pdfSchemaKeys = buildPDFSchema(pdfSchemaKeyRows)

// pdfSchemaKeyRows is the source of pdfSchemaKeys.
var pdfSchemaKeyRows = []pdfSchemaRow{
	{"catalog", []pdfKeyRule{
		{"Type", "n"}, {"Version", "n"}, {"Pages", "d"}, {"PageLayout", "n"}, {"PageMode", "n"},
		{"Outlines", "d"}, {"Names", "d"}, {"Dests", "d"}, {"ViewerPreferences", "d"}, {"PageLabels", "d"},
		{"OpenAction", "xa"}, {"AcroForm", "d"}, {"NeedsRendering", "b"}, {"Lang", "s"}, {"MarkInfo", "d"},
		{"StructTreeRoot", "d"}, {"OCProperties", "d"}, {"OutputIntents", "a"}, {"Requirements", "a"},
	}},
	{"names", []pdfKeyRule{{"Dests", "d"}}},
	{"destmap", []pdfKeyRule{{"*", "ad"}}},
	{"nameval", []pdfKeyRule{{"D", "x"}, {"Type", "n"}}},
	{"namestree", []pdfKeyRule{{"Names", "a"}, {"Kids", "a"}, {"Limits", "a"}, {"Nums", "a"}}},
	{"pages", []pdfKeyRule{{"Type", "n"}, {"Parent", "d"}, {"Kids", "a"}, {"Count", "i"}, {"Resources", "d"}, {"MediaBox", "a"}, {"CropBox", "a"}, {"Rotate", "i"}, {"Group", "d"}}},
	{"page", []pdfKeyRule{
		{"Type", "n"}, {"Parent", "d"}, {"Resources", "d"}, {"MediaBox", "a"}, {"CropBox", "a"}, {"BleedBox", "a"},
		{"TrimBox", "a"}, {"ArtBox", "a"}, {"Rotate", "i"}, {"Contents", "xa"}, {"Annots", "a"}, {"Group", "d"},
		{"Dur", "r"}, {"Trans", "d"}, {"Tabs", "n"}, {"StructParents", "i"}, {"UserUnit", "r"},
	}},
	{"trans", []pdfKeyRule{{"Type", "n"}, {"S", "n"}, {"D", "r"}, {"Dm", "n"}, {"M", "n"}, {"Di", "r"}, {"SS", "r"}, {"B", "b"}}},
	{"resources", []pdfKeyRule{{"Encoding", "d"}, {"ExtGState", "d"}, {"ColorSpace", "d"}, {"Pattern", "d"}, {"Shading", "d"}, {"XObject", "d"}, {"Font", "d"}, {"ProcSet", "a"}, {"Properties", "d"}}},
	{"extgstatemap", []pdfKeyRule{{"*", "d"}}},
	{"colorspacemap", []pdfKeyRule{{"*", "na"}}},
	{"patternmap", []pdfKeyRule{{"*", "d"}}},
	{"shadingmap", []pdfKeyRule{{"*", "d"}}},
	{"xobjmap", []pdfKeyRule{{"*", "d"}}},
	{"fontmap", []pdfKeyRule{{"*", "d"}}},
	{"encodingmap", []pdfKeyRule{{"*", "d"}}},
	{"propsmap", []pdfKeyRule{{"*", "d"}}},
	{"charprocs", []pdfKeyRule{{"*", "d"}}},
	{"font", []pdfKeyRule{
		{"Type", "n"}, {"Subtype", "n"}, {"BaseFont", "n"}, {"FirstChar", "i"}, {"LastChar", "i"}, {"Widths", "a"},
		{"FontDescriptor", "d"}, {"Encoding", "xn"}, {"ToUnicode", "x"}, {"DescendantFonts", "a"}, {"CharProcs", "d"},
		{"Resources", "d"}, {"FontMatrix", "a"}, {"FontBBox", "a"},
	}},
	{"font0", []pdfKeyRule{{"Type", "n"}, {"Subtype", "n"}, {"BaseFont", "n"}, {"Encoding", "xn"}, {"DescendantFonts", "a"}, {"ToUnicode", "x"}}},
	{"cidfont", []pdfKeyRule{
		{"Type", "n"}, {"Subtype", "n"}, {"BaseFont", "n"}, {"CIDSystemInfo", "d"}, {"FontDescriptor", "d"},
		{"DW", "r"}, {"W", "a"}, {"DW2", "a"}, {"W2", "a"}, {"CIDToGIDMap", "x"},
	}},
	{"cidsysinfo", []pdfKeyRule{{"Registry", "s"}, {"Ordering", "s"}, {"Supplement", "i"}}},
	{"fontdesc", []pdfKeyRule{{"CIDSet", "x"},
		{"Type", "n"}, {"FontName", "n"}, {"FontFamily", "s"}, {"FontStretch", "n"}, {"FontWeight", "r"}, {"Flags", "i"},
		{"FontBBox", "a"}, {"ItalicAngle", "r"}, {"Ascent", "r"}, {"Descent", "r"}, {"Leading", "r"}, {"CapHeight", "r"},
		{"XHeight", "r"}, {"StemV", "r"}, {"StemH", "r"}, {"AvgWidth", "r"}, {"MaxWidth", "r"}, {"MissingWidth", "r"},
		{"FontFile", "x"}, {"FontFile2", "x"}, {"FontFile3", "x"}, {"CharSet", "s"}, {"Lang", "n"},
	}},
	{"fontfile", []pdfKeyRule{{"Length1", "i"}, {"Length2", "i"}, {"Length3", "i"}, {"Subtype", "n"}}},
	{"encoding", []pdfKeyRule{{"Type", "n"}, {"BaseEncoding", "n"}, {"Differences", "a"}}},
	{"cmap", []pdfKeyRule{{"Type", "n"}, {"CMapName", "n"}, {"CIDSystemInfo", "d"}, {"WMode", "i"}, {"UseCMap", "xn"}}},
	{"tounicode", []pdfKeyRule{}},
	{"cidtogid", []pdfKeyRule{}},
	{"lookup", []pdfKeyRule{}},
	{"content", []pdfKeyRule{}},
	{"image", []pdfKeyRule{
		{"Type", "n"}, {"Subtype", "n"}, {"Width", "i"}, {"Height", "i"}, {"ColorSpace", "xna"}, {"BitsPerComponent", "i"},
		{"Intent", "n"}, {"ImageMask", "b"}, {"Mask", "xa"}, {"SMask", "x"}, {"SMaskInData", "i"}, {"Decode", "a"},
		{"Interpolate", "b"}, {"Matte", "a"}, {"StructParent", "i"}, {"OC", "d"},
	}},
	{"form", []pdfKeyRule{
		{"Type", "n"}, {"Subtype", "n"}, {"BBox", "a"}, {"FormType", "i"}, {"Matrix", "a"}, {"Resources", "d"}, {"Group", "d"},
		{"StructParent", "i"}, {"OC", "d"},
	}},
	{"xobject", []pdfKeyRule{}}, // pseudo schema: refined to image or form by Subtype
	{"group", []pdfKeyRule{{"Type", "n"}, {"S", "n"}, {"CS", "xna"}, {"I", "b"}, {"K", "b"}}},
	{"colorspace", []pdfKeyRule{}},
	{"icc", []pdfKeyRule{{"N", "i"}, {"Alternate", "xn"}, {"Range", "a"}}},
	{"colorattr", []pdfKeyRule{{"Subtype", "n"}, {"Colorants", "d"}, {"Process", "d"}}},
	{"colorants", []pdfKeyRule{{"*", "a"}}},
	{"process", []pdfKeyRule{{"ColorSpace", "xna"}, {"Components", "a"}}},
	{"shading", []pdfKeyRule{
		{"ShadingType", "i"}, {"ColorSpace", "xna"}, {"Background", "a"}, {"BBox", "a"}, {"AntiAlias", "b"},
		{"Function", "xa"}, {"Domain", "a"}, {"Matrix", "a"}, {"Extend", "a"}, {"Coords", "a"}, {"Decode", "a"},
		{"BitsPerCoordinate", "i"}, {"BitsPerComponent", "i"}, {"BitsPerFlag", "i"},
	}},
	{"function", []pdfKeyRule{
		{"FunctionType", "i"}, {"Domain", "a"}, {"Range", "a"}, {"Size", "a"}, {"BitsPerSample", "i"}, {"Order", "i"},
		{"Encode", "a"}, {"Decode", "a"}, {"Functions", "a"}, {"C0", "a"}, {"C1", "a"}, {"N", "r"}, {"Bounds", "a"},
	}},
	{"pattern", []pdfKeyRule{
		{"Type", "n"}, {"PatternType", "i"}, {"PaintType", "i"}, {"TilingType", "i"}, {"BBox", "a"}, {"XStep", "r"},
		{"YStep", "r"}, {"Resources", "d"}, {"Matrix", "a"}, {"Shading", "xd"}, {"ExtGState", "d"},
	}},
	{"extgstate", []pdfKeyRule{
		{"Type", "n"}, {"LW", "r"}, {"LC", "i"}, {"LJ", "i"}, {"ML", "r"}, {"D", "a"}, {"RI", "n"}, {"OP", "b"}, {"op", "b"},
		{"OPM", "i"}, {"Font", "a"}, {"BG", "x"}, {"BG2", "x"}, {"UCR", "x"}, {"UCR2", "x"}, {"TR", "x"}, {"TR2", "x"},
		{"FL", "r"}, {"SM", "r"}, {"SA", "b"}, {"BM", "xa"}, {"SMask", "xn"}, {"CA", "r"}, {"ca", "r"}, {"AIS", "b"}, {"TK", "b"},
	}},
	{"smask", []pdfKeyRule{{"Type", "n"}, {"S", "n"}, {"G", "d"}, {"BC", "a"}, {"TR", "x"}}},
	{"ocg", []pdfKeyRule{{"Type", "n"}, {"Name", "s"}, {"Intent", "xa"}, {"Usage", "d"}}},
	{"ocmd", []pdfKeyRule{{"Type", "n"}, {"OCGs", "xa"}, {"P", "n"}, {"VE", "a"}}},
	{"usage", []pdfKeyRule{{"Language", "d"}, {"Export", "d"}, {"Zoom", "d"}, {"Print", "d"}, {"View", "d"}, {"PageElement", "d"}}},
	{"usagesub", []pdfKeyRule{
		{"Type", "n"}, {"Lang", "s"}, {"Preferred", "a"}, {"ExportState", "b"}, {"min", "r"}, {"max", "r"},
		{"Subtype", "n"}, {"PrintState", "b"}, {"ViewState", "b"},
	}},
	{"ocprops", []pdfKeyRule{{"OCGs", "a"}, {"D", "d"}, {"Configs", "a"}}},
	{"occonfig", []pdfKeyRule{{"Name", "s"}, {"BaseState", "n"}, {"ON", "a"}, {"OFF", "a"}, {"AS", "a"}, {"Intent", "xa"}, {"Order", "a"}, {"RBGroups", "a"}, {"ListMode", "n"}, {"Locked", "a"}}},
	{"structroot", []pdfKeyRule{{"Type", "n"}, {"K", "xa"}, {"RoleMap", "d"}, {"IDTree", "d"}, {"ParentTree", "d"}, {"ParentTreeNextKey", "i"}}},
	{"rolemap", []pdfKeyRule{{"*", "n"}}},
	{"structelem", []pdfKeyRule{
		{"Type", "n"}, {"S", "n"}, {"P", "d"}, {"K", "xa"}, {"Pg", "d"}, {"Alt", "s"}, {"ActualText", "s"}, {"E", "s"},
		{"Lang", "s"}, {"T", "s"}, {"ID", "s"}, {"R", "i"},
	}},
	{"mcr", []pdfKeyRule{{"Type", "n"}, {"MCID", "i"}, {"Pg", "d"}, {"Stm", "d"}, {"StmOwn", "d"}}},
	{"objr", []pdfKeyRule{{"Type", "n"}, {"Obj", "d"}, {"Pg", "d"}}},
	{"props", []pdfKeyRule{{"MCID", "i"}, {"ActualText", "s"}, {"Alt", "s"}, {"E", "s"}, {"Lang", "s"}}},
	{"markinfo", []pdfKeyRule{{"Marked", "b"}, {"UserProperties", "b"}, {"Suspects", "b"}}},
	{"viewerpref", []pdfKeyRule{
		{"HideToolbar", "b"}, {"HideMenubar", "b"}, {"HideWindowUI", "b"}, {"FitWindow", "b"}, {"CenterWindow", "b"},
		{"DisplayDocTitle", "b"}, {"NonFullScreenPageMode", "n"}, {"Direction", "n"}, {"ViewArea", "n"}, {"ViewClip", "n"},
		{"PrintArea", "n"}, {"PrintClip", "n"}, {"PrintScaling", "n"}, {"Duplex", "n"}, {"PickTrayByPDFSize", "b"},
		{"PrintPageRange", "a"}, {"NumCopies", "i"}, {"Enforce", "a"},
	}},
	{"pagelabels", []pdfKeyRule{{"Nums", "a"}, {"Kids", "a"}, {"Limits", "a"}}},
	{"pagelabel", []pdfKeyRule{{"Type", "n"}, {"S", "n"}, {"P", "s"}, {"St", "i"}}},
	{"outputintent", []pdfKeyRule{
		{"Type", "n"}, {"S", "n"}, {"OutputCondition", "s"}, {"OutputConditionIdentifier", "s"},
		{"RegistryName", "s"}, {"Info", "s"}, {"DestOutputProfile", "x"},
	}},
	{"decodeparms", []pdfKeyRule{
		{"Predictor", "i"}, {"Colors", "i"}, {"BitsPerComponent", "i"}, {"Columns", "i"}, {"EarlyChange", "i"},
		{"K", "i"}, {"EndOfLine", "b"}, {"EncodedByteAlign", "b"}, {"EndOfBlock", "b"}, {"BlackIs1", "b"},
		{"DamagedRowsBeforeError", "i"}, {"ColorTransform", "i"},
	}},
	{"acroform", []pdfKeyRule{{"Fields", "a"}, {"NeedAppearances", "b"}, {"DR", "d"}, {"DA", "s"}, {"Q", "i"}, {"CO", "a"}}},
	{"field", []pdfKeyRule{
		{"FT", "n"}, {"Ff", "i"}, {"V", "x"}, {"DV", "x"}, {"DA", "s"}, {"Q", "i"}, {"MaxLen", "i"}, {"Opt", "x"},
		{"TI", "i"}, {"I", "a"}, {"T", "s"}, {"TU", "s"}, {"Parent", "d"}, {"Kids", "a"}, {"MK", "d"}, {"DR", "d"},
	}},
	{"mk", []pdfKeyRule{{"BC", "a"}, {"R", "i"}, {"BG", "a"}, {"CA", "s"}, {"RC", "s"}, {"AC", "s"}, {"I", "x"}, {"RI", "x"}, {"IX", "x"}, {"IF", "d"}, {"TP", "i"}}},
	{"iconfit", []pdfKeyRule{{"SW", "n"}, {"S", "n"}, {"A", "a"}, {"FB", "b"}}},
	{"ap", []pdfKeyRule{{"N", "xd"}, {"R", "xd"}, {"D", "xd"}}},
	{"apstates", []pdfKeyRule{{"*", "d"}}},
	{"bs", []pdfKeyRule{{"Type", "n"}, {"W", "r"}, {"S", "n"}, {"D", "a"}}},
	{"annot", []pdfKeyRule{{"Rotate", "i"},
		{"Type", "n"}, {"Subtype", "n"}, {"Rect", "a"}, {"Contents", "s"}, {"P", "d"}, {"F", "i"}, {"AP", "d"}, {"AS", "n"},
		{"Border", "a"}, {"BS", "d"}, {"C", "a"}, {"CA", "r"}, {"Dest", "xns"}, {"A", "d"}, {"StructParent", "i"},
		{"OC", "d"}, {"Popup", "d"}, {"Parent", "d"}, {"RC", "s"}, {"IRT", "d"}, {"RT", "n"}, {"IT", "n"}, {"Lang", "s"},
	}},
	{"annot.Link", []pdfKeyRule{{"QuadPoints", "a"}, {"H", "n"}, {"PA", "d"}}},
	{"annot.Text", []pdfKeyRule{{"Open", "b"}, {"Name", "n"}, {"State", "s"}, {"StateModel", "s"}}},
	{"annot.FreeText", []pdfKeyRule{{"DA", "s"}, {"Q", "i"}, {"DS", "s"}, {"CL", "a"}, {"IT", "n"}, {"BE", "d"}, {"RD", "a"}, {"LE", "n"}}},
	{"annot.Line", []pdfKeyRule{{"L", "a"}, {"LL", "r"}, {"LLE", "r"}, {"LE", "a"}, {"LLO", "r"}, {"CP", "n"}, {"IC", "a"}, {"Leader", "x"}}},
	{"annot.Square", []pdfKeyRule{{"IC", "a"}, {"RD", "a"}}},
	{"annot.Circle", []pdfKeyRule{{"IC", "a"}, {"RD", "a"}}},
	{"annot.Polygon", []pdfKeyRule{{"Vertices", "a"}, {"LE", "a"}, {"IC", "a"}}},
	{"annot.PolyLine", []pdfKeyRule{{"Vertices", "a"}, {"LE", "a"}, {"IC", "a"}}},
	{"annot.Highlight", []pdfKeyRule{{"QuadPoints", "a"}}},
	{"annot.Underline", []pdfKeyRule{{"QuadPoints", "a"}}},
	{"annot.Squiggly", []pdfKeyRule{{"QuadPoints", "a"}}},
	{"annot.StrikeOut", []pdfKeyRule{{"QuadPoints", "a"}}},
	{"annot.Stamp", []pdfKeyRule{{"Name", "n"}}},
	{"annot.Caret", []pdfKeyRule{{"RD", "a"}, {"Sy", "n"}}},
	{"annot.Ink", []pdfKeyRule{{"InkList", "a"}}},
	{"annot.Popup", []pdfKeyRule{{"Open", "b"}}},
	{"annot.Redact", []pdfKeyRule{{"QuadPoints", "a"}, {"IC", "a"}, {"OverlayText", "s"}, {"Repeat", "b"}, {"DA", "s"}, {"Q", "i"}, {"RO", "x"}}},
	{"annot.Watermark", []pdfKeyRule{{"FixedPrint", "d"}}},
	{"annot.PrinterMark", []pdfKeyRule{}},
	{"annot.TrapNet", []pdfKeyRule{}},
	{"annot.Projection", []pdfKeyRule{}},
	{"annot.Widget", []pdfKeyRule{{"H", "n"}, {"MK", "d"}, {"Parent", "d"}, {"Kids", "a"}, {"FT", "n"}, {"Ff", "i"}, {"V", "x"}, {"DV", "x"}, {"DA", "s"}, {"Q", "i"}, {"MaxLen", "i"}, {"Opt", "x"}, {"TI", "i"}, {"I", "a"}, {"T", "s"}, {"TU", "s"}, {"DR", "d"}, {"AP", "d"}}},
	{"action", []pdfKeyRule{
		{"Type", "n"}, {"S", "n"}, {"D", "x"}, {"N", "n"}, {"F", "x"}, {"URI", "s"}, {"IsMap", "b"}, {"NewWindow", "b"},
		{"Next", "xa"}, {"State", "a"}, {"T", "x"}, {"H", "n"}, {"Fields", "a"}, {"Flags", "i"},
	}},
	{"outline", []pdfKeyRule{{"Type", "n"}, {"Title", "s"}, {"Parent", "d"}, {"Prev", "d"}, {"Next", "d"}, {"First", "d"}, {"Last", "d"}, {"Count", "i"}, {"Dest", "xns"}, {"A", "d"}, {"C", "a"}, {"F", "i"}}},
}

// pdfSchemaChild names the schema of the value under each key. A key that is
// not listed passes the parent's schema down, which refinement can still change.
var pdfSchemaChild = buildPDFSchema(pdfSchemaChildRows)

// pdfSchemaChildRows is the source of pdfSchemaChild.
var pdfSchemaChildRows = []pdfSchemaRow{
	{"catalog", []pdfKeyRule{{"Pages", "pages"}, {"Outlines", "outline"}, {"Names", "names"}, {"Dests", "destmap"},
		{"AcroForm", "acroform"}, {"ViewerPreferences", "viewerpref"}, {"PageLabels", "pagelabels"},
		{"MarkInfo", "markinfo"}, {"StructTreeRoot", "structroot"}, {"OCProperties", "ocprops"},
		{"OpenAction", "action"}, {"OutputIntents", "outputintent"}, {"Requirements", "x"}}},
	{"names", []pdfKeyRule{{"Dests", "namestree"}}},
	{"destmap", []pdfKeyRule{{"*", "nameval"}}},
	{"namestree", []pdfKeyRule{{"Names", "nameval"}, {"Kids", "namestree"}, {"Nums", "structelem"}}},
	{"pages", []pdfKeyRule{{"Kids", "pages"}, {"Parent", "pages"}, {"Resources", "resources"}, {"Group", "group"}}},
	{"page", []pdfKeyRule{{"Parent", "pages"}, {"Resources", "resources"}, {"Contents", "content"}, {"Annots", "annot"},
		{"Group", "group"}, {"Trans", "trans"}}},
	{"resources", []pdfKeyRule{{"ExtGState", "extgstatemap"}, {"ColorSpace", "colorspacemap"}, {"Pattern", "patternmap"},
		{"Shading", "shadingmap"}, {"XObject", "xobjmap"}, {"Font", "fontmap"}, {"Properties", "propsmap"}, {"Encoding", "encodingmap"}}},
	{"extgstatemap", []pdfKeyRule{{"*", "extgstate"}}},
	{"colorspacemap", []pdfKeyRule{{"*", "colorspace"}}},
	{"patternmap", []pdfKeyRule{{"*", "pattern"}}},
	{"shadingmap", []pdfKeyRule{{"*", "shading"}}},
	{"xobjmap", []pdfKeyRule{{"*", "xobject"}}},
	{"fontmap", []pdfKeyRule{{"*", "font"}}},
	{"propsmap", []pdfKeyRule{{"*", "props"}}},
	{"encodingmap", []pdfKeyRule{{"*", "encoding"}}},
	{"charprocs", []pdfKeyRule{{"*", "content"}}},
	{"font", []pdfKeyRule{{"FontDescriptor", "fontdesc"}, {"Encoding", "encoding"}, {"ToUnicode", "tounicode"},
		{"DescendantFonts", "cidfont"}, {"CharProcs", "charprocs"}, {"Resources", "resources"}}},
	{"font0", []pdfKeyRule{{"Encoding", "encoding"}, {"DescendantFonts", "cidfont"}, {"ToUnicode", "tounicode"}}},
	{"cidfont", []pdfKeyRule{{"CIDSystemInfo", "cidsysinfo"}, {"FontDescriptor", "fontdesc"}, {"CIDToGIDMap", "cidtogid"}}},
	{"fontdesc", []pdfKeyRule{{"FontFile", "fontfile"}, {"FontFile2", "fontfile"}, {"FontFile3", "fontfile"}}},
	{"cmap", []pdfKeyRule{{"CIDSystemInfo", "cidsysinfo"}, {"UseCMap", "cmap"}}},
	{"image", []pdfKeyRule{{"ColorSpace", "colorspace"}, {"Mask", "image"}, {"SMask", "image"}, {"OC", "ocg"}}},
	{"form", []pdfKeyRule{{"Resources", "resources"}, {"Group", "group"}, {"OC", "ocg"}}},
	{"group", []pdfKeyRule{{"CS", "colorspace"}}},
	{"colorattr", []pdfKeyRule{{"Colorants", "colorants"}, {"Process", "process"}}},
	{"colorants", []pdfKeyRule{{"*", "colorspace"}}},
	{"process", []pdfKeyRule{{"ColorSpace", "colorspace"}}},
	{"shading", []pdfKeyRule{{"ColorSpace", "colorspace"}, {"Function", "function"}}},
	{"function", []pdfKeyRule{{"Functions", "function"}}},
	{"pattern", []pdfKeyRule{{"Resources", "resources"}, {"Shading", "shading"}, {"ExtGState", "extgstate"}}},
	{"extgstate", []pdfKeyRule{{"Font", "font"}, {"BG", "function"}, {"BG2", "function"}, {"UCR", "function"}, {"UCR2", "function"},
		{"TR", "function"}, {"TR2", "function"}, {"SMask", "smask"}, {"BM", "x"}}},
	{"smask", []pdfKeyRule{{"G", "form"}, {"TR", "function"}}},
	{"ocg", []pdfKeyRule{{"Usage", "usage"}}},
	{"ocmd", []pdfKeyRule{{"OCGs", "ocg"}}},
	{"usage", []pdfKeyRule{{"Language", "usagesub"}, {"Export", "usagesub"}, {"Zoom", "usagesub"}, {"Print", "usagesub"},
		{"View", "usagesub"}, {"PageElement", "usagesub"}}},
	{"ocprops", []pdfKeyRule{{"OCGs", "ocg"}, {"D", "occonfig"}, {"Configs", "occonfig"}}},
	{"occonfig", []pdfKeyRule{{"ON", "ocg"}, {"OFF", "ocg"}, {"AS", "x"}, {"Order", "ocg"}, {"RBGroups", "x"}}},
	{"structroot", []pdfKeyRule{{"K", "structelem"}, {"RoleMap", "rolemap"}, {"IDTree", "namestree"}, {"ParentTree", "namestree"}}},
	{"structelem", []pdfKeyRule{{"P", "structelem"}, {"K", "structelem"}, {"Pg", "page"}}},
	{"mcr", []pdfKeyRule{{"Pg", "page"}}},
	{"objr", []pdfKeyRule{{"Obj", "annot"}, {"Pg", "page"}}},
	{"pagelabels", []pdfKeyRule{{"Nums", "pagelabel"}, {"Kids", "pagelabels"}}},
	{"outputintent", []pdfKeyRule{{"DestOutputProfile", "icc"}}},
	{"acroform", []pdfKeyRule{{"Fields", "field"}, {"DR", "resources"}, {"CO", "field"}}},
	{"field", []pdfKeyRule{{"Parent", "field"}, {"Kids", "field"}, {"MK", "mk"}, {"DR", "resources"}}},
	{"mk", []pdfKeyRule{{"I", "form"}, {"RI", "form"}, {"IX", "form"}, {"IF", "iconfit"}}},
	{"ap", []pdfKeyRule{{"N", "apstates"}, {"R", "apstates"}, {"D", "apstates"}}},
	{"apstates", []pdfKeyRule{{"*", "form"}}},
	{"annot", []pdfKeyRule{{"P", "page"}, {"AP", "ap"}, {"BS", "bs"}, {"A", "action"}, {"OC", "ocg"}, {"Popup", "annot"}, {"Parent", "annot"}, {"IRT", "annot"}}},
	{"annot.Widget", []pdfKeyRule{{"Parent", "field"}, {"Kids", "field"}, {"MK", "mk"}, {"DR", "resources"}, {"AP", "ap"}, {"A", "action"}, {"P", "page"}, {"Popup", "annot"}, {"OC", "ocg"}, {"BS", "bs"}}},
	{"action", []pdfKeyRule{{"Next", "action"}, {"D", "x"}, {"Fields", "field"}}},
	{"outline", []pdfKeyRule{{"Parent", "outline"}, {"Prev", "outline"}, {"Next", "outline"}, {"First", "outline"}, {"Last", "outline"}, {"A", "action"}, {"Dest", "x"}}},
}

// pdfChildOf returns the child schema of key within schema, and whether it is known.
func pdfChildOf(schema string, key pdfName) string {
	if m, ok := pdfSchemaChild[schema]; ok {
		if s, ok := m[key]; ok {
			return s
		}
		if s, ok := m["*"]; ok {
			return s
		}
	}
	if strings.HasPrefix(schema, "annot.") {
		return pdfChildOf("annot", key)
	}
	return ""
}

// pdfSchemaRule returns the type codes allowed for key in schema, and whether
// the key is listed. The subtype schema of an annotation adds to the common keys.
func pdfSchemaRule(schema string, key pdfName) (string, bool) {
	if strings.HasPrefix(schema, "annot.") {
		if r, ok := pdfSchemaKeys[schema][key]; ok {
			return r, true
		}
		return pdfSchemaRule("annot", key)
	}
	keys, ok := pdfSchemaKeys[schema]
	if !ok {
		return "", false
	}
	if r, ok := keys[key]; ok {
		return r, true
	}
	if r, ok := keys["*"]; ok {
		return r, true
	}
	return "", false
}

// pdfTypeOK reports whether v has a type allowed by rule.
func pdfTypeOK(rule string, v pdfObj) bool {
	if strings.ContainsRune(rule, 'x') {
		return true
	}
	switch v.(type) {
	case pdfRef, pdfNull:
		return true
	case pdfName:
		return strings.ContainsRune(rule, 'n')
	case pdfInt:
		return strings.ContainsRune(rule, 'i') || strings.ContainsRune(rule, 'r')
	case pdfReal:
		return strings.ContainsRune(rule, 'r')
	case pdfBool:
		return strings.ContainsRune(rule, 'b')
	case pdfString:
		return strings.ContainsRune(rule, 's')
	case pdfArray:
		return strings.ContainsRune(rule, 'a')
	case *pdfDict:
		return strings.ContainsRune(rule, 'd')
	}
	return false
}

// pdfRefineSchema works out the schema of a dictionary from its own /Type,
// /Subtype and keys, falling back to the schema its parent gave it. It returns
// "" for a dictionary that has no known place: the caller drops it.
func pdfRefineSchema(d *pdfDict, ctx string) string {
	switch t := d.name("Type"); t {
	case "Catalog":
		return "catalog"
	case "Pages":
		return "pages"
	case "Page":
		return "page"
	case "Annot":
		return annotSchema(d)
	case "Font":
		switch d.name("Subtype") {
		case "Type0":
			return "font0"
		case "CIDFontType0", "CIDFontType2":
			return "cidfont"
		}
		return "font"
	case "CIDFont":
		return "cidfont"
	case "FontDescriptor":
		return "fontdesc"
	case "Encoding":
		return "encoding"
	case "CMap":
		return "cmap"
	case "XObject":
		return xobjectSchema(d)
	case "Pattern":
		return "pattern"
	case "ExtGState":
		return "extgstate"
	case "OCG":
		return "ocg"
	case "OCMD":
		return "ocmd"
	case "Group":
		return "group"
	case "Action":
		return "action"
	case "StructTreeRoot":
		return "structroot"
	case "StructElem":
		return "structelem"
	case "MCR":
		return "mcr"
	case "OBJR":
		return "objr"
	case "Trans":
		return "trans"
	case "Outlines":
		return "outline"
	case "OutputIntent":
		return "outputintent"
	case "":
		// no type: use the keys, then the parent's schema
	default:
		return "" // an unknown /Type is not kept
	}
	if d.has("FunctionType") {
		return "function"
	}
	if d.has("ShadingType") {
		return "shading"
	}
	if d.has("PatternType") {
		return "pattern"
	}
	if d.has("BaseFont") {
		return "font"
	}
	if s := d.name("Subtype"); s == "Image" || s == "Form" {
		return xobjectSchema(d)
	}
	if isActionDict(d) {
		return "action"
	}
	if ctx == "colorspace" || ctx == "outputintent" {
		if d.has("N") {
			return "icc"
		}
		if s := d.name("Subtype"); s == "NChannel" || s == "DeviceN" {
			return "colorattr"
		}
	}
	if ctx == "nameval" && (d.has("S") || d.has("K")) {
		// An ID or parent tree entry for a structure element, often without /Type.
		return "structelem"
	}
	if ctx == "" || ctx == "xobject" {
		if sub := d.name("Subtype"); annotSubtypes[sub] && d.has("Rect") {
			return annotSchema(d)
		}
		return ""
	}
	return ctx
}

// xobjectSchema is the schema of an image or form XObject.
func xobjectSchema(d *pdfDict) string {
	switch d.name("Subtype") {
	case "Image":
		return "image"
	case "Form":
		return "form"
	}
	return ""
}

// annotSchema is the subtype schema of an annotation.
func annotSchema(d *pdfDict) string {
	sub := d.name("Subtype")
	if !annotSubtypes[sub] {
		return ""
	}
	return "annot." + string(sub)
}
