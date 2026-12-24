package clean

import "strings"

// The EPUB vocabularies: the element and attribute names a content document,
// an OPF package document or an NCX may carry. Anything else with no namespace
// is removed and reported; an unknown element in XHTML or SVG is unwrapped, so
// its text stays, and an unknown element in OPF or NCX is removed. The tables are
// plain strings, parsed into sets at run time, because a large map literal is
// too big for the Java build.

// vocabKind selects the table a document is checked against.
type vocabKind int

const (
	vocabXHTML vocabKind = iota
	vocabOPF
	vocabNCX
)

// htmlElements is the set of HTML element names.
const htmlElements = `a abbr acronym address area article aside audio b base basefont bdi bdo big
blockquote body br button canvas caption center cite code col colgroup data datalist dd del details
dfn dialog dir div dl dt em embed fieldset figcaption figure font footer form frame frameset h1 h2 h3
h4 h5 h6 head header hgroup hr html i iframe img input ins kbd label legend li link main map mark menu
meta meter nav noframes noscript object ol optgroup option output p param picture pre progress q rp rt
ruby s samp script section select slot small source span strike strong style sub summary sup table
tbody td template textarea tfoot th thead time title tr track tt u ul var video wbr`

// htmlGlobalAttrs are allowed on every HTML element. The ARIA attributes are
// checked against ariaAttrs; data-* attributes are removed earlier.
const htmlGlobalAttrs = `id class style title lang dir tabindex accesskey hidden role translate
draggable spellcheck autocapitalize contenteditable inert itemid itemprop itemref itemscope itemtype
slot part nonce is enterkeyhint inputmode popover xmlns`

// htmlElemAttrs lists the attributes of single elements, one element per line:
// the element name, a colon, then its attribute names.
const htmlElemAttrs = `a: href target rel type hreflang download ping referrerpolicy media
area: alt coords shape href target rel download hreflang ping
audio: src controls autoplay loop muted preload crossorigin
base: href target
basefont: color face size
blockquote: cite
body: alink link vlink text background bgcolor
br: clear
button: name type value disabled form formaction formenctype formmethod formnovalidate formtarget popovertarget
canvas: width height
caption: align
col: span width align valign
colgroup: span width align valign
data: value
del: cite datetime
details: open name
dialog: open
dir: compact
div: align
dl: compact
embed: src type width height
fieldset: disabled form name
font: color face size
form: action method enctype name target accept-charset autocomplete novalidate rel
frame: src name frameborder scrolling marginwidth marginheight noresize
frameset: rows cols
h1: align
h2: align
h3: align
h4: align
h5: align
h6: align
head: profile
hr: align noshade size width
html: version manifest
iframe: src srcdoc name width height sandbox allow loading allowfullscreen frameborder scrolling marginwidth marginheight
img: src alt width height longdesc usemap ismap srcset sizes crossorigin decoding loading referrerpolicy align border hspace vspace
input: accept alt autocomplete checked dirname disabled form formaction formenctype formmethod formnovalidate formtarget height list max maxlength min minlength multiple name pattern placeholder readonly required size src step type value width
ins: cite datetime
label: for form
legend: align
li: value type
link: href rel type media hreflang sizes title crossorigin integrity referrerpolicy as disabled
map: name
menu: compact type
meta: name content charset http-equiv scheme property
meter: value min max low high optimum form
object: data type width height name usemap form typemustmatch
ol: start reversed type compact
optgroup: label disabled
option: value label selected disabled
output: for form name
p: align
param: name value type valuetype
pre: width
progress: value max
q: cite
script: src type async defer crossorigin integrity nomodule charset language
select: name size multiple disabled form required autofocus autocomplete
slot: name
source: src type srcset sizes media width height
style: type media scoped
table: summary width border frame rules cellspacing cellpadding align bgcolor
tbody: align valign
td: colspan rowspan headers scope abbr align valign width height axis bgcolor nowrap
textarea: name rows cols placeholder disabled readonly required maxlength minlength wrap form autocomplete dirname
tfoot: align valign
th: colspan rowspan headers scope abbr align valign width height axis bgcolor nowrap
thead: align valign
time: datetime
tr: align valign bgcolor
track: kind src srclang label default
ul: type compact
video: src poster width height controls autoplay loop muted preload playsinline crossorigin`

// ariaAttrs are the ARIA 1.1 attribute names; an aria-* attribute outside this
// list is removed.
const ariaAttrs = `aria-activedescendant aria-atomic aria-autocomplete aria-busy aria-checked
aria-colcount aria-colindex aria-colspan aria-controls aria-current aria-describedby aria-details
aria-disabled aria-dropeffect aria-errormessage aria-expanded aria-flowto aria-grabbed aria-haspopup
aria-hidden aria-invalid aria-keyshortcuts aria-label aria-labelledby aria-level aria-live aria-modal
aria-multiline aria-multiselectable aria-orientation aria-owns aria-placeholder aria-posinset
aria-pressed aria-readonly aria-relevant aria-required aria-roledescription aria-rowcount aria-rowindex
aria-rowspan aria-selected aria-setsize aria-sort aria-valuemax aria-valuemin aria-valuenow aria-valuetext`

// freeTextAttrs are attributes whose values are text the reader sees or hears
// (or metadata a page carries). They stay, and are listed under Kept.
const freeTextAttrs = `title alt placeholder aria-label aria-description aria-roledescription content`

// svgElements is the set of SVG 1.1 element names, plus the SVG 2 names that the
// EPUB 3 content documents use.
const svgElements = `a altGlyph altGlyphDef altGlyphItem animate animateColor animateMotion
animateTransform circle clipPath color-profile cursor defs desc ellipse feBlend feColorMatrix
feComponentTransfer feComposite feConvolveMatrix feDiffuseLighting feDisplacementMap feDistantLight
feFlood feFuncA feFuncB feFuncG feFuncR feGaussianBlur feImage feMerge feMergeNode feMorphology
feOffset fePointLight feSpecularLighting feSpotLight feTile feTurbulence filter font font-face
font-face-format font-face-name font-face-src font-face-uri foreignObject g glyph glyphRef hkern
image line linearGradient marker mask metadata missing-glyph mpath path pattern polygon polyline
radialGradient rect script set stop style svg switch symbol text textPath title tref tspan use view
vkern`

// svgAttrs is the set of SVG attribute names allowed on SVG elements.
const svgAttrs = `x y width height viewBox preserveAspectRatio d points cx cy r rx ry x1 x2 y1 y2
fill fill-opacity fill-rule stroke stroke-width stroke-opacity stroke-linecap stroke-linejoin
stroke-miterlimit stroke-dasharray stroke-dashoffset opacity transform clip-path clip-rule clip mask
filter flood-color flood-opacity lighting-color stop-color stop-opacity offset gradientUnits
gradientTransform spreadMethod fx fy fr patternUnits patternContentUnits patternTransform markerWidth
markerHeight markerUnits refX refY orient marker-start marker-mid marker-end font-family font-size
font-style font-weight font-variant font-stretch text-anchor text-decoration letter-spacing
word-spacing dominant-baseline alignment-baseline baseline-shift writing-mode direction unicode-bidi
dx dy rotate textLength lengthAdjust startOffset method spacing display visibility overflow color
color-interpolation color-rendering image-rendering shape-rendering text-rendering vector-effect
pointer-events cursor requiredFeatures requiredExtensions systemLanguage externalResourcesRequired
pathLength begin end dur repeatCount repeatDur keyTimes keyPoints keySplines calcMode values from to
by additive accumulate attributeName attributeType restart min max type in in2 operator k1 k2 k3 k4
mode result stdDeviation kernelMatrix divisor bias targetX targetY edgeMode order kernelUnitLength
preserveAlpha surfaceScale diffuseConstant specularConstant specularExponent azimuth elevation pointsAtX
pointsAtY pointsAtZ limitingConeAngle baseFrequency numOctaves seed stitchTiles xChannelSelector
yChannelSelector tableValues slope intercept amplitude exponent radius scale z href src target
version baseProfile media lang requiredFeatures onload id class style xml:space`

// opfElemAttrs and ncxElemAttrs use the same format as htmlElemAttrs. An element
// not listed is unknown; an element of the DC namespace takes only dcAttrs.
const opfElems = `package metadata meta link manifest item spine itemref guide reference collection bindings`

const opfElemAttrs = `package: version unique-identifier prefix dir id xml:lang
metadata: id
meta: property refines scheme id dir
link: href rel id refines media-type hreflang properties
manifest: id
item: id href media-type fallback fallback-style media-overlay properties
spine: id toc page-progression-direction
itemref: idref id linear properties
guide:
reference: type title href
collection: role id dir
bindings:`

const dcAttrs = `id dir`

const ncxElems = `ncx head meta docTitle docAuthor navMap navPoint navLabel text content navList navInfo pageList pageTarget`

const ncxElemAttrs = `ncx: version dir id
head: id
meta: name content scheme id
docTitle: id dir
docAuthor: id dir
navMap: id class
navPoint: id class playOrder
navLabel: id dir
text: id dir
content: id src
navList: id class
navInfo: id dir
pageList: id class
pageTarget: id class value type playOrder`

// vocabSets maps each element name to its attribute set, from an element list
// and an "element: attributes" list. The element list gives the names that are
// known; a name with no line in the attribute list has no attributes of its own.
func vocabSets(elems, elemAttrs string) (known map[string]bool, attrs map[string]map[string]bool) {
	known = map[string]bool{}
	for _, e := range strings.Fields(elems) {
		known[e] = true
	}
	attrs = map[string]map[string]bool{}
	for _, line := range strings.Split(elemAttrs, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		set := map[string]bool{}
		for _, a := range strings.Fields(rest) {
			set[a] = true
		}
		attrs[strings.TrimSpace(name)] = set
	}
	return known, attrs
}

var (
	htmlKnown, htmlAttrSets = vocabSets(htmlElements, htmlElemAttrs)
	htmlGlobal              = wordSet(htmlGlobalAttrs)
	ariaSet                 = wordSet(ariaAttrs)
	freeTextSet             = wordSet(freeTextAttrs)
	svgKnown                = wordSet(svgElements)
	svgAttrSet              = wordSet(svgAttrs)
	opfKnown, opfAttrSets   = vocabSets(opfElems, opfElemAttrs)
	ncxKnown, ncxAttrSets   = vocabSets(ncxElems, ncxElemAttrs)
	dcAttrSet               = wordSet(dcAttrs)
)

// wordSet returns the set of the white-space separated words in s.
func wordSet(s string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(s) {
		set[w] = true
	}
	return set
}

// vocabCheck is what the walk knows about one element: whether its name is in
// the vocabulary, and which unqualified attributes it may carry. A nil
// attribute set means the element's attributes are not checked here.
type vocabCheck struct {
	known bool
	attrs map[string]bool
	// shared holds the attributes every element of the namespace may have.
	shared map[string]bool
}

// vocabFor returns the check for one element of a document of the given kind.
func vocabFor(kind vocabKind, e *xnode) vocabCheck {
	switch kind {
	case vocabXHTML:
		switch e.ns {
		case nsXHTML:
			return vocabCheck{known: htmlKnown[e.local], attrs: htmlAttrSets[e.local], shared: htmlGlobal}
		case nsSVG:
			return vocabCheck{known: svgKnown[e.local], attrs: svgAttrSet}
		}
		return vocabCheck{known: true}
	case vocabOPF:
		switch e.ns {
		case nsOPF:
			return vocabCheck{known: opfKnown[e.local], attrs: opfAttrSets[e.local]}
		case nsDC:
			return vocabCheck{known: true, attrs: dcAttrSet}
		}
		return vocabCheck{known: true}
	case vocabNCX:
		if e.ns == nsNCX {
			return vocabCheck{known: ncxKnown[e.local], attrs: ncxAttrSets[e.local]}
		}
		return vocabCheck{known: true}
	}
	return vocabCheck{known: true}
}

// xmlVocabPolicy applies the vocabulary of a document kind to the unqualified
// attributes and the elements of one part. An unknown XHTML or SVG element is
// unwrapped, so its children and text stay; an unknown OPF or NCX element is
// removed. Unknown unqualified attributes are removed. Attributes whose values
// are free text are kept and listed.
func xmlVocabPolicy(j *job, name string, root *xnode, kind vocabKind) {
	st := &vocabStats{}
	vocabWalk(j, name, root, kind, st)
	st.report(j, name)
}

// vocabStats counts what the walk changed in one part, for one report line
// per kind of change.
type vocabStats struct {
	unwrapped, removedElems, removedAttrs, freeText int
}

func (st *vocabStats) report(j *job, name string) {
	if st.unwrapped > 0 {
		j.remove(KindStructure, name+": unknown elements unwrapped (their text is kept)", st.unwrapped)
	}
	if st.removedElems > 0 {
		j.remove(KindStructure, name+": unknown elements removed", st.removedElems)
	}
	if st.removedAttrs > 0 {
		j.remove(KindStructure, name+": attributes outside the EPUB vocabulary removed", st.removedAttrs)
	}
	if st.freeText > 0 {
		j.keep(KindUserData, name+": free-text attributes kept (title, alt, aria-label, placeholder, content)", st.freeText)
	}
}

// vocabWalk checks the children of n, and recursively their children. It
// rebuilds n.kids: an unknown element is replaced by its children (XHTML and
// SVG) or dropped (OPF and NCX).
func vocabWalk(j *job, name string, n *xnode, kind vocabKind, st *vocabStats) {
	var kids []*xnode
	for _, k := range n.kids {
		if k.kind != xElem {
			kids = append(kids, k)
			continue
		}
		c := vocabFor(kind, k)
		if !c.known {
			if kind == vocabXHTML {
				st.unwrapped++
				vocabWalk(j, name, k, kind, st)
				kids = append(kids, k.kids...)
			} else {
				st.removedElems++
			}
			continue
		}
		if c.attrs != nil || c.shared != nil {
			vocabAttrs(k, c, st)
		}
		vocabWalk(j, name, k, kind, st)
		kids = append(kids, k)
	}
	n.kids = kids
}

// vocabAttrs keeps the attributes the vocabulary names. Qualified attributes
// are left to the namespace policy; the XML namespace (xml:lang, xml:base) and
// namespace declarations are always kept.
func vocabAttrs(e *xnode, c vocabCheck, st *vocabStats) {
	out := e.attrs[:0]
	for _, a := range e.attrs {
		if a.ns != "" {
			out = append(out, a)
			continue
		}
		keep := c.attrs[a.local] || c.shared[a.local]
		if !keep && strings.HasPrefix(a.local, "aria-") && ariaSet[a.local] {
			keep = true
		}
		if !keep {
			st.removedAttrs++
			continue
		}
		if freeTextSet[a.local] || (e.local == "meta" && a.local == "content") {
			st.freeText++
		}
		out = append(out, a)
	}
	e.attrs = out
}
