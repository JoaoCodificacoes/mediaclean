package clean

import (
	"bytes"
	"fmt"
	"strings"
)

// cleanPDF rewrites a PDF as a new file that holds only the objects reachable
// from the catalogue. Every object is passed through an allow-list: keys that
// hold personal data or scripts are dropped and reported, keys that the
// document needs are kept, and keys that hold user content the document
// shows (annotation text, form values, structure text) are kept and listed
// under Kept unless RemoveHiddenContent is set.
//
// The output is always a complete rewrite with a classic cross-reference
// table: earlier revisions, unreferenced objects, bytes before the header and
// bytes after the last %%EOF are not copied, and each removal is reported.
func cleanPDF(j *job, data []byte) ([]byte, error) {
	f, err := openPDF(j, data)
	if err != nil {
		return nil, err
	}
	c := &pdfCleaner{
		j:       j,
		f:       f,
		newNum:  map[int]int{},
		ctx:     map[int]string{},
		out:     map[int]pdfObj{},
		dropped: map[int]bool{},
		content: map[int]bool{},

		iccAlternate: map[int]pdfName{},
	}
	if err := c.checkHiddenContent(); err != nil {
		return nil, err
	}
	c.reportFileLayout(data)
	c.reportInfo()
	c.enqueue(f.root, "catalog")
	if err := c.run(); err != nil {
		return nil, err
	}
	c.reportUnreferenced()
	out, id, err := pdfWrite(c)
	if err != nil {
		return nil, err
	}
	if !pdfSameID(f.id, id) {
		j.remove(KindProvenance, "trailer /ID (replaced by a content-derived ID)", 1)
	}
	return out, nil
}

// pdfSameID reports whether the /ID of a trailer is the pair [<id> <id>] that
// the writer produces. A file the cleaner wrote already has that ID, so a
// second clean removes nothing.
func pdfSameID(v pdfObj, id string) bool {
	arr, ok := v.(pdfArray)
	if !ok || len(arr) != 2 {
		return false
	}
	for _, e := range arr {
		s, ok := e.(pdfString)
		if !ok || string(s) != mustHex(id) {
			return false
		}
	}
	return true
}

// pdfCleaner holds the state of one rewrite.
type pdfCleaner struct {
	j       *job
	f       *pdfFile
	newNum  map[int]int    // old object number -> new number
	order   []int          // old object numbers in new-number order
	queue   []int          // objects waiting to be cleaned
	ctx     map[int]string // the context an object was first reached in
	out     map[int]pdfObj // cleaned objects by old number
	dropped map[int]bool   // objects dropped (reported once)
	content map[int]bool   // streams known to be page content
	// iccAlternate is what readICCFallback said about each profile object.
	iccAlternate map[int]pdfName
}

// checkHiddenContent refuses a file whose RemoveHiddenContent request this
// version cannot honour safely: removing form widgets changes their appearance,
// and removing hidden layers means rewriting the content that uses them.
func (c *pdfCleaner) checkHiddenContent() error {
	if !c.j.opts.RemoveHiddenContent {
		return nil
	}
	cat := c.f.doc()
	if _, ok := cat.get("AcroForm"); ok {
		return fmt.Errorf("%w: RemoveHiddenContent with a form (widgets cannot be removed without changing how the form looks)", ErrUnsupported)
	}
	if oc := dictOf(c.lookup(cat, "OCProperties")); oc != nil {
		if d := dictOf(c.lookup(oc, "D")); d != nil {
			if off, ok := d.get("OFF"); ok {
				if arr, ok := off.(pdfArray); ok && len(arr) > 0 {
					return fmt.Errorf("%w: RemoveHiddenContent with hidden layers (their content would have to be rewritten)", ErrUnsupported)
				}
			}
		}
	}
	return nil
}

// lookup returns the value of key in d, following one reference.
func (c *pdfCleaner) lookup(d *pdfDict, key pdfName) pdfObj {
	v, ok := d.get(key)
	if !ok {
		return nil
	}
	if r, ok := v.(pdfRef); ok {
		return c.f.resolve(r.num)
	}
	return v
}

// reportFileLayout reports the bytes around the file's structure and the
// earlier revisions it does not copy.
func (c *pdfCleaner) reportFileLayout(data []byte) {
	if i := bytes.Index(data, []byte("%PDF-")); i > 0 {
		c.j.remove(KindTrailing, "bytes before the %PDF header", i)
	}
	if i := bytes.LastIndex(data, []byte("%%EOF")); i >= 0 {
		rest := data[i+len("%%EOF"):]
		n := len(bytes.TrimRight(rest, "\r\n \t\x00\f"))
		if n > 0 {
			c.j.remove(KindTrailing, "bytes after the last %%EOF", n)
		}
	}
	if c.f.sections > 1 {
		c.j.remove(KindHistory, "earlier revisions (incremental updates)", c.f.sections-1)
	}
}

// reportInfo lists the document information dictionary, which is not copied.
func (c *pdfCleaner) reportInfo() {
	info := dictOf(c.f.info())
	if info == nil {
		return
	}
	for _, k := range info.keys {
		kind := KindTags
		switch k {
		case "Author":
			kind = KindAuthor
		case "CreationDate", "ModDate":
			kind = KindDates
		case "Creator", "Producer":
			kind = KindSoftware
		}
		c.j.remove(kind, "document information dictionary /"+string(k), 1)
	}
}

// reportUnreferenced counts objects the file defines that the catalogue does not reach.
func (c *pdfCleaner) reportUnreferenced() {
	n := 0
	for num, e := range c.f.entries {
		if e.kind != 0 {
			if _, ok := c.newNum[num]; !ok {
				n++
			}
		}
	}
	if n > 0 {
		c.j.remove(KindUnknownBlock, "unreferenced objects", n)
	}
}

// enqueue schedules obj for cleaning and gives it a new number. The first
// context an object is reached in is the one it is cleaned with.
func (c *pdfCleaner) enqueue(num int, ctx string) {
	if _, ok := c.newNum[num]; ok {
		return
	}
	c.newNum[num] = len(c.order) + 1
	c.order = append(c.order, num)
	c.ctx[num] = ctx
	c.queue = append(c.queue, num)
}

// run cleans every queued object. New references found on the way are queued.
func (c *pdfCleaner) run() error {
	for len(c.queue) > 0 {
		if err := c.j.tick(); err != nil {
			return err
		}
		num := c.queue[0]
		c.queue = c.queue[1:]
		obj := c.f.resolve(num)
		ctx := c.ctx[num]
		if d := dictOf(obj); d != nil && pdfRefineSchema(d, ctx) == "" {
			c.j.remove(KindUnknownBlock, "object dropped: dictionary in an unexpected place", 1)
			c.out[num] = pdfNull{}
			continue
		}
		switch t := obj.(type) {
		case *pdfStream:
			s, err := c.stream(t, ctx, num)
			if err != nil {
				return err
			}
			c.out[num] = s
		case *pdfDict:
			d, err := c.dict(t, ctx, 1, false)
			if err != nil {
				return err
			}
			c.out[num] = d
		default:
			v, keep, err := c.value(obj, ctx, 1)
			if err != nil {
				return err
			}
			if !keep {
				v = pdfNull{}
			}
			c.out[num] = v
		}
	}
	return nil
}

// value returns the cleaned form of v, and false when v must be dropped.
// Missing references become null. hint is the context for a referenced object.
func (c *pdfCleaner) value(v pdfObj, hint string, depth int) (pdfObj, bool, error) {
	if depth > maxPDFDepth {
		return nil, false, fmt.Errorf("%w: nesting deeper than %d", ErrLimit, maxPDFDepth)
	}
	switch t := v.(type) {
	case pdfRef:
		target := c.f.resolve(t.num)
		if target == nil {
			return pdfNull{}, true, nil
		}
		if c.dropObject(t.num, target) {
			return nil, false, nil
		}
		c.enqueue(t.num, hint)
		return t, true, nil
	case *pdfDict:
		if kind, loc, drop := c.dropDict(t); drop {
			c.j.remove(kind, loc, 1)
			return nil, false, nil
		}
		if pdfRefineSchema(t, hint) == "" {
			c.j.remove(KindUnknownBlock, "dictionary in an unexpected place dropped", 1)
			return nil, false, nil
		}
		d, err := c.dict(t, hint, depth+1, false)
		if err != nil {
			return nil, false, err
		}
		return d, true, nil
	case pdfArray:
		if dev, ok := c.iccFallback(t); ok {
			c.j.remove(KindColorProfile, "unparseable ICC profile replaced by its Alternate device colour space (same rendering)", 1)
			return dev, true, nil
		}
		out := make(pdfArray, 0, len(t))
		for _, e := range t {
			ev, keep, err := c.value(e, hint, depth+1)
			if err != nil {
				return nil, false, err
			}
			if keep {
				out = append(out, ev)
			}
		}
		return out, true, nil
	case *pdfStream:
		return nil, false, nil
	}
	return v, true, nil
}

// dropObject decides whether a referenced object is dropped, reporting it
// the first time. The decision uses the object's own dictionary.
func (c *pdfCleaner) dropObject(num int, obj pdfObj) bool {
	d := dictOf(obj)
	if d == nil {
		return false
	}
	kind, loc, drop := c.dropDict(d)
	if !drop {
		return false
	}
	if !c.dropped[num] {
		c.dropped[num] = true
		c.j.remove(kind, loc, 1)
	}
	return true
}

// genericDrop names keys that are dropped in any dictionary, with the kind
// and location used in the report.
var genericDrop = map[pdfName]struct {
	kind Kind
	loc  string
}{
	"Metadata":       {KindXMP, "XMP metadata"},
	"PieceInfo":      {KindHistory, "application private data (PieceInfo)"},
	"LastModified":   {KindDates, "LastModified"},
	"AA":             {KindScript, "automatic actions (AA)"},
	"OPI":            {KindHistory, "open prepress references (OPI)"},
	"Thumb":          {KindThumbnail, "page thumbnail"},
	"Perms":          {KindSignature, "usage rights and signature permissions (Perms)"},
	"SigFlags":       {KindSignature, "signature flags (SigFlags)"},
	"XFA":            {KindUserData, "XFA form packet"},
	"Legal":          {KindProvenance, "legal attestation (Legal)"},
	"SpiderInfo":     {KindHistory, "web capture spider information"},
	"WebCaptureInfo": {KindHistory, "web capture information"},
	"Collection":     {KindAttachment, "portfolio collection (Collection)"},
}

// annotSubtypes are the annotation subtypes this cleaner knows.
var annotSubtypes = map[pdfName]bool{
	"Text": true, "Link": true, "FreeText": true, "Line": true, "Square": true, "Circle": true,
	"Polygon": true, "PolyLine": true, "Highlight": true, "Underline": true, "Squiggly": true,
	"StrikeOut": true, "Stamp": true, "Caret": true, "Ink": true, "Popup": true,
	"FileAttachment": true, "Sound": true, "Movie": true, "Widget": true, "Screen": true,
	"PrinterMark": true, "TrapNet": true, "Watermark": true, "3D": true, "RichMedia": true,
	"Redact": true, "Projection": true,
}

// markupSubtypes are annotations people write on a document. They are kept
// by default and removed with RemoveHiddenContent.
var markupSubtypes = map[pdfName]bool{
	"Text": true, "FreeText": true, "Line": true, "Square": true, "Circle": true,
	"Polygon": true, "PolyLine": true, "Highlight": true, "Underline": true, "Squiggly": true,
	"StrikeOut": true, "Stamp": true, "Caret": true, "Ink": true, "Popup": true, "Redact": true,
}

// attachmentSubtypes are annotations that carry other files or media. They
// are always dropped.
var attachmentSubtypes = map[pdfName]bool{
	"FileAttachment": true, "Sound": true, "Movie": true, "Screen": true, "3D": true, "RichMedia": true,
}

// actionTypes are the action types that stay. Any other action type is dropped.
var actionTypes = map[pdfName]bool{
	"GoTo": true, "URI": true, "Named": true, "ResetForm": true, "Hide": true, "SetOCGState": true,
}

// actionKind names every action type the cleaner knows, for the report.
var actionKind = map[pdfName]Kind{
	"GoToR": KindAttachment, "GoToE": KindAttachment, "Launch": KindAttachment, "ImportData": KindAttachment,
	"Rendition": KindAttachment, "Movie": KindAttachment, "Sound": KindAttachment, "RichMediaExecute": KindAttachment,
	"Thread": KindAttachment, "JavaScript": KindScript, "SubmitForm": KindScript, "Trans": KindScript,
	"GoTo3DView": KindAttachment,
}

// isActionDict reports whether d is an action: its /S names a known action type.
func isActionDict(d *pdfDict) bool {
	s := d.name("S")
	if s == "" {
		return false
	}
	if _, ok := actionKind[s]; ok {
		return true
	}
	return actionTypes[s]
}

// dropDict decides whether a dictionary (direct or the target of a reference)
// is removed as a whole. It returns the kind and location for the report.
func (c *pdfCleaner) dropDict(d *pdfDict) (Kind, string, bool) {
	switch d.name("Type") {
	case "Filespec":
		return KindAttachment, "file specification", true
	case "EmbeddedFile":
		return KindAttachment, "embedded file", true
	case "Metadata":
		return KindXMP, "XMP metadata stream", true
	case "Sig", "DocTimeStamp":
		return KindSignature, "digital signature", true
	}
	if d.name("FT") == "Sig" {
		return KindSignature, "signature field", true
	}
	if d.has("ByteRange") {
		// A signature value, whatever its /Type (many writers leave it out).
		return KindSignature, "signature dictionary", true
	}
	if isActionDict(d) {
		s := d.name("S")
		if k, ok := actionKind[s]; ok {
			return k, "action " + string(s), true
		}
		if s == "URI" {
			if u, ok := d.get("URI"); ok {
				if str, ok := u.(pdfString); ok && isLocalURI(str) {
					return KindAttachment, "URI action with a local path", true
				}
			}
		}
		return "", "", false
	}
	if t := d.name("Type"); t == "Annot" || (t == "" && annotSubtypes[d.name("Subtype")] && d.has("Rect")) {
		sub := d.name("Subtype")
		if attachmentSubtypes[sub] {
			return KindAttachment, "annotation " + string(sub), true
		}
		if sub == "Widget" && c.fieldType(d) == "Sig" {
			return KindSignature, "signature widget", true
		}
		if c.j.opts.RemoveHiddenContent && markupSubtypes[sub] {
			return KindHidden, "annotation " + string(sub), true
		}
	}
	return "", "", false
}

// has reports whether the key is present.
func (d *pdfDict) has(k pdfName) bool {
	_, ok := d.get(k)
	return ok
}

// fieldType returns the /FT of a field, following /Parent up to a bounded depth.
func (c *pdfCleaner) fieldType(d *pdfDict) pdfName {
	cur := d
	for i := 0; i < 32 && cur != nil; i++ {
		if ft := cur.name("FT"); ft != "" {
			return ft
		}
		p, ok := cur.get("Parent")
		if !ok {
			return ""
		}
		r, ok := p.(pdfRef)
		if !ok {
			return ""
		}
		cur = dictOf(c.f.resolve(r.num))
	}
	return ""
}

// isLocalURI reports whether a URI names a file on the reader's machine rather
// than a web or mail address.
func isLocalURI(u pdfString) bool {
	s := bytes.ToLower(bytes.TrimSpace(u))
	switch {
	case bytes.HasPrefix(s, []byte("file:")):
		return true
	case bytes.HasPrefix(s, []byte("/")), bytes.HasPrefix(s, []byte("~")), bytes.HasPrefix(s, []byte(`\`)):
		return true
	case len(s) > 2 && s[1] == ':' && (s[2] == '\\' || s[2] == '/'):
		return true
	}
	return bytes.Contains(s, []byte("/users/")) || bytes.Contains(s, []byte("/home/"))
}

// dropKey reports whether key is dropped from a dictionary in context ctx.
func (c *pdfCleaner) dropKey(ctx string, d *pdfDict, key pdfName, isStream bool) (Kind, string, bool) {
	if g, ok := genericDrop[key]; ok {
		return g.kind, g.loc, true
	}
	switch ctx {
	case "names":
		switch key {
		case "EmbeddedFiles":
			return KindAttachment, "embedded files name tree", true
		case "JavaScript":
			return KindScript, "document JavaScript name tree", true
		}
	case "catalog":
		if key == "URI" {
			return KindProvenance, "base URI of the catalogue", true
		}
	case "acroform":
		if key == "XFA" {
			return KindUserData, "XFA form packet", true
		}
	case "annot.Widget", "annot.Text", "annot.Link", "annot.FreeText", "annot.Line", "annot.Square",
		"annot.Circle", "annot.Polygon", "annot.PolyLine", "annot.Highlight", "annot.Underline",
		"annot.Squiggly", "annot.StrikeOut", "annot.Stamp", "annot.Caret", "annot.Ink", "annot.Popup",
		"annot.Redact", "annot.Watermark", "annot.PrinterMark", "annot.TrapNet", "annot.Projection":
		switch key {
		case "M", "CreationDate":
			return KindDates, "annotation " + string(key), true
		case "NM":
			return KindProvenance, "annotation unique name (NM)", true
		case "T":
			if d.name("Subtype") != "Widget" && c.fieldType(d) == "" {
				return KindAuthor, "annotation author (T)", true
			}
		}
	case "info":
		switch key {
		case "Author":
			return KindAuthor, "thread information Author", true
		case "CreationDate", "ModDate":
			return KindDates, "thread information " + string(key), true
		case "Creator", "Producer", "Subject", "Keywords":
			return KindSoftware, "thread information " + string(key), true
		}
	}
	if isStream && key == "Length" {
		return "", "", true
	}
	return "", "", false
}

// dict cleans a dictionary against its schema. ctx is the schema the parent
// gave it; the dictionary's own /Type and keys refine it. A key the schema does
// not list, or whose value has a type the schema does not allow, is dropped and
// reported. isStream is set for the dictionary of a stream: its Filter and
// DecodeParms are kept, and its Length is written again by the writer.
func (c *pdfCleaner) dict(d *pdfDict, ctx string, depth int, isStream bool) (*pdfDict, error) {
	if depth > maxPDFDepth {
		return nil, fmt.Errorf("%w: nesting deeper than %d", ErrLimit, maxPDFDepth)
	}
	ctx = pdfRefineSchema(d, ctx)
	out := newPDFDict()
	if ctx == "" {
		return out, nil
	}
	for _, key := range d.keys {
		if kind, loc, drop := c.dropKey(ctx, d, key, isStream); drop {
			if loc != "" {
				c.j.remove(kind, loc, 1)
			}
			continue
		}
		var rule, child string
		switch {
		case isStream && key == "Length":
			continue // written again by the writer
		case isStream && key == "Filter":
			rule = "nax"
		case isStream && key == "DecodeParms":
			rule, child = "dax", "decodeparms"
		default:
			r, listed := pdfSchemaRule(ctx, key)
			if !listed {
				if g, ok := genericDrop[key]; ok {
					c.j.remove(g.kind, g.loc, 1)
				} else {
					c.j.remove(KindUnknownBlock, fmt.Sprintf("unlisted key /%s in %s", key, ctx), 1)
				}
				continue
			}
			rule, child = r, pdfChildOf(ctx, key)
		}
		v, _ := d.get(key)
		if !pdfTypeOK(rule, v) {
			c.j.remove(KindUnknownBlock, fmt.Sprintf("key /%s in %s has a type the schema does not allow", key, ctx), 1)
			continue
		}
		if child == "" {
			child = pdfChildOf(ctx, key)
		}
		if key == "Contents" || key == "CharProcs" {
			c.markContent(v)
		}
		cv, keep, err := c.value(v, child, depth+1)
		if err != nil {
			return nil, err
		}
		if !keep {
			continue
		}
		if _, isNull := cv.(pdfNull); isNull {
			continue
		}
		out.set(key, cv)
	}
	c.reportKept(ctx, d)
	return out, nil
}

// markContent marks the streams a Contents or CharProcs entry points to, so
// their data is treated as page content.
func (c *pdfCleaner) markContent(v pdfObj) {
	switch t := v.(type) {
	case pdfRef:
		c.content[t.num] = true
	case pdfArray:
		for _, e := range t {
			if r, ok := e.(pdfRef); ok {
				c.content[r.num] = true
			}
		}
	case *pdfDict:
		for _, v := range t.vals {
			if r, ok := v.(pdfRef); ok {
				c.content[r.num] = true
			}
		}
	}
}

// reportKept lists content this cleaner keeps on purpose, so nothing it keeps
// is silent: text that is visible or used for accessibility.
func (c *pdfCleaner) reportKept(ctx string, d *pdfDict) {
	if strings.HasPrefix(ctx, "annot") {
		if str, ok := d.get("Contents"); ok {
			if s, ok := str.(pdfString); ok && len(s) > 0 {
				c.j.keep(KindComment, "annotation contents kept (RemoveHiddenContent removes them)", 1)
			}
		}
		if d.has("RC") {
			c.j.keep(KindComment, "annotation rich text kept (visible text)", 1)
		}
	}
	switch ctx {
	case "catalog":
		if d.has("Outlines") {
			c.j.keep(KindUserData, "outline titles kept", 1)
		}
		if d.has("PageLabels") {
			c.j.keep(KindUserData, "page labels kept", 1)
		}
		if d.has("OutputIntents") {
			c.j.keep(KindColorProfile, "output intents kept (condition text may name a company)", 1)
		}
		if d.has("OCProperties") {
			c.j.keep(KindHidden, "optional content groups kept (layer names are visible text)", 1)
		}
	case "outline":
		if d.has("Title") {
			c.j.keep(KindUserData, "outline title kept (visible text)", 1)
		}
	case "field", "annot.Widget":
		if d.has("V") {
			c.j.keep(KindUserData, "form field value V kept (RemoveHiddenContent refuses files with forms)", 1)
		}
		if d.has("DV") {
			c.j.keep(KindUserData, "form default value DV kept", 1)
		}
		if d.has("TU") {
			c.j.keep(KindUserData, "form field alternate name TU kept (accessibility)", 1)
		}
	case "props", "structelem":
		if d.has("ActualText") {
			c.j.keep(KindUserData, "ActualText kept (text extraction and accessibility use it)", 1)
		}
		if d.has("Alt") {
			c.j.keep(KindUserData, "alternate text Alt kept (accessibility)", 1)
		}
	}
	if d.has("Lang") && ctx != "props" {
		c.j.keep(KindUserData, "language Lang kept (accessibility)", 1)
	}
}

// stream cleans a stream: its dictionary, then its data by kind.
func (c *pdfCleaner) stream(s *pdfStream, ctx string, num int) (*pdfStream, error) {
	if err := c.j.tick(); err != nil {
		return nil, err
	}
	d, err := c.dict(s.dict, ctx, 1, true)
	if err != nil {
		return nil, err
	}
	steps, err := pdfFilterChain(s.dict)
	if err != nil {
		return nil, err
	}
	for _, st := range steps {
		if st.name == "JPXDecode" {
			return nil, fmt.Errorf("%w: JPEG 2000 image data cannot be cleaned in this version", ErrUnsupported)
		}
	}
	data := s.raw
	reencoded := false
	subtype := s.dict.name("Subtype")
	switch {
	case subtype == "Image":
		data, reencoded, err = c.imageData(s, d, steps)
	case subtype == "Form" || c.content[num] || s.dict.name("PatternType") == "1" || (s.dict.has("PatternType") && s.dict.name("Type") == ""):
		data, reencoded, err = c.contentData(s, steps)
	case s.dict.has("N") && !s.dict.has("Subtype"):
		data, reencoded, err = c.profileData(s, steps)
	default:
		c.j.keep(KindStructure, "stream data copied unchanged ("+streamLabel(s.dict)+")", 1)
	}
	if err != nil {
		return nil, err
	}
	// An image keeps its own filter: imageData set DCTDecode and the JPEG data.
	if reencoded && subtype != "Image" {
		setFlate(d)
	}
	d.set("Length", pdfInt(len(data)))
	return &pdfStream{dict: d, raw: data}, nil
}

// streamLabel names a stream for the Kept report.
func streamLabel(d *pdfDict) string {
	if fl := d.name("Subtype"); fl != "" {
		return string(fl)
	}
	if d.has("Length1") || d.has("Length2") || d.has("Length3") {
		return "embedded font program"
	}
	return "other"
}

// setFlate marks a re-encoded stream as Flate with no predictor.
func setFlate(d *pdfDict) {
	d.set("Filter", pdfName("FlateDecode"))
	d.del("DecodeParms")
	d.del("DL")
}

// imageData cleans an image stream. DCT (JPEG) data goes through the JPEG
// cleaner; any other filter is copied and listed. Pixel data is not decoded.
func (c *pdfCleaner) imageData(s *pdfStream, d *pdfDict, steps []pdfFilterStep) ([]byte, bool, error) {
	if len(steps) == 0 || steps[len(steps)-1].name != "DCTDecode" {
		c.j.keep(KindStructure, "image data copied unchanged (filter not cleaned)", 1)
		return s.raw, false, nil
	}
	c.setDCTFilter(d, steps[len(steps)-1].parms)
	data := s.raw
	for _, st := range steps[:len(steps)-1] {
		var err error
		data, err = pdfDecodeStep(c.j, st, data)
		if err != nil {
			return nil, false, err
		}
	}
	cj, err := c.j.child(FormatJPEG)
	if err != nil {
		return nil, false, err
	}
	// PDF viewers ignore the EXIF orientation of an embedded JPEG, so it is removed.
	cj.pdfImage = true
	clean, err := cleanJPEG(cj, data)
	c.j.absorb(cj)
	if err != nil {
		return nil, false, err
	}
	if len(steps) == 1 && bytes.Equal(clean, s.raw) {
		return s.raw, false, nil
	}
	return clean, true, nil
}

// setDCTFilter makes the image's filter DCTDecode alone. Only ColorTransform
// survives in DecodeParms: it changes how the decoder reads the colours, so
// dropping it would change the picture. Any other parameter is dropped and
// listed.
func (c *pdfCleaner) setDCTFilter(d *pdfDict, parms *pdfDict) {
	d.set("Filter", pdfName("DCTDecode"))
	d.del("DecodeParms")
	if parms == nil {
		return
	}
	out := newPDFDict()
	for _, k := range parms.keys {
		if k == "ColorTransform" {
			if v, ok := parms.get(k); ok {
				out.set(k, v)
			}
			continue
		}
		c.j.remove(KindStructure, "DCT decode parameter /"+string(k)+" dropped", 1)
	}
	if len(out.keys) > 0 {
		d.set("DecodeParms", out)
	}
}

// contentData cleans a page content stream: comments are removed by the
// token rewriter, and inline marked-content property lists are kept and listed.
func (c *pdfCleaner) contentData(s *pdfStream, steps []pdfFilterStep) ([]byte, bool, error) {
	if len(steps) == 0 {
		out, st, err := pdfStripContent(c.j.ctx, s.raw)
		if err != nil {
			return nil, false, err
		}
		c.reportContent(st)
		if st.comments == 0 && st.droppedKeys == 0 {
			return s.raw, false, nil
		}
		packed, err := pdfFlate(c.j, out)
		return packed, true, err
	}
	data, err := pdfDecodeStream(c.j, s.dict, s.raw)
	if err != nil {
		return nil, false, err
	}
	out, st, err := pdfStripContent(c.j.ctx, data)
	if err != nil {
		return nil, false, err
	}
	c.reportContent(st)
	if st.comments == 0 && st.droppedKeys == 0 {
		return s.raw, false, nil
	}
	packed, err := pdfFlate(c.j, out)
	return packed, true, err
}

func (c *pdfCleaner) reportContent(st pdfContentStats) {
	if st.comments > 0 {
		c.j.remove(KindComment, "content stream comments", st.comments)
	}
	if st.droppedKeys > 0 {
		c.j.remove(KindUnknownBlock, "marked-content property list keys not listed in the schema", st.droppedKeys)
	}
	if st.propLists > 0 {
		c.j.keep(KindUserData, "marked-content property lists kept (MCID, ActualText, Alt, E, Lang only)", st.propLists)
	}
}

// profileData scrubs an ICC colour profile stream. Other streams with /N are
// copied unchanged.
func (c *pdfCleaner) profileData(s *pdfStream, steps []pdfFilterStep) ([]byte, bool, error) {
	if c.j.opts.DropColorProfile {
		// Colour spaces name their profile by object: dropping it would change
		// the colours, so the request cannot be honoured for PDF.
		return nil, false, fmt.Errorf("%w: DropColorProfile is not supported for PDF (colour spaces refer to profiles)", ErrUnsupported)
	}
	data, err := pdfDecodeStream(c.j, s.dict, s.raw)
	if err != nil || len(data) < 132 || string(data[36:40]) != "acsp" {
		c.j.keep(KindStructure, "stream data copied unchanged (not an ICC profile)", 1)
		return s.raw, false, nil
	}
	scrubbed, ok := scrubICC(c.j, data)
	if !ok {
		return nil, false, fmt.Errorf("%w: ICC profile cannot be parsed", ErrMalformed)
	}
	if bytes.Equal(scrubbed, data) && len(steps) == 0 {
		return s.raw, false, nil
	}
	packed, err := pdfFlate(c.j, scrubbed)
	return packed, true, err
}

// iccFallback handles [/ICCBased ref] whose profile cannot be parsed. Viewers
// that cannot read a profile draw with its /Alternate space, so when the
// Alternate is the device space for /N components the colour space is replaced
// by that device space: the rendering is the same. Otherwise the profile is
// still refused by profileData.
func (c *pdfCleaner) iccFallback(arr pdfArray) (pdfName, bool) {
	if len(arr) != 2 || arr[0] != pdfObj(pdfName("ICCBased")) {
		return "", false
	}
	ref, ok := arr[1].(pdfRef)
	if !ok {
		return "", false
	}
	dev, done := c.iccAlternate[ref.num]
	if !done {
		dev = c.readICCFallback(ref)
		c.iccAlternate[ref.num] = dev
	}
	return dev, dev != ""
}

// readICCFallback returns the device space that replaces the profile ref, or "" when
// the profile stays. A document can name one profile in thousands of colour spaces, so
// iccFallback asks once for each profile.
func (c *pdfCleaner) readICCFallback(ref pdfRef) pdfName {
	s, ok := c.f.resolve(ref.num).(*pdfStream)
	if !ok {
		return ""
	}
	n, ok := s.dict.int("N")
	if !ok {
		return ""
	}
	dev := map[int64]pdfName{1: "DeviceGray", 3: "DeviceRGB", 4: "DeviceCMYK"}[n]
	if dev == "" || s.dict.name("Alternate") != dev {
		return ""
	}
	data, err := pdfDecodeStream(c.j, s.dict, s.raw)
	if err != nil || len(data) < 132 || string(data[36:40]) != "acsp" {
		return ""
	}
	probe, err := c.j.child(FormatJPEG)
	if err != nil {
		return ""
	}
	if _, ok := scrubICC(probe, data); ok {
		return ""
	}
	return dev
}
