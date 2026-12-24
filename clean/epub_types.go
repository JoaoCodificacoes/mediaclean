package clean

import "strings"

// epubRule is the value rule of an EPUB attribute: its kinds (see odfKindOK) and
// the words of an enumeration or token set.
type epubRule struct {
	kinds, enums string
}

// epubRelWords are the link relations a document may name.
const epubRelWords = "stylesheet alternate icon next prev start contents index chapter section " +
	"appendix glossary help copyright bookmark author license search prefetch preload"

// epubAttrRules are keyed by "element|attribute", or by "*|attribute" for any
// element. A value that fits no rule for its attribute is removed, so a version,
// language, charset, number, enumeration or identifier list cannot carry text.
var epubAttrRules = map[string]epubRule{
	"package|version":                  {kinds: "version"},
	"ncx|version":                      {kinds: "enum", enums: "2005-1"},
	"container|version":                {kinds: "version"},
	"*|lang":                           {kinds: "data:language"},
	"meta|charset":                     {kinds: "charset"},
	"meta|http-equiv":                  {kinds: "enum", enums: "Content-Type content-type Content-Style-Type content-style-type Content-Script-Type content-script-type Content-Language content-language default-style"},
	"navPoint|playOrder":               {kinds: "data:nonNegativeInteger"},
	"itemref|linear":                   {kinds: "enum", enums: "yes no"},
	"spine|page-progression-direction": {kinds: "enum", enums: "ltr rtl default"},
	"reference|type": {kinds: "enum", enums: "cover title-page toc index glossary acknowledgements " +
		"bibliography colophon copyright-page dedication epigraph foreword loi lot notes preface text start"},
	"item|properties":      {kinds: "tokenset", enums: "cover-image data-nav mathml nav remote-resources scripted svg switch"},
	"link|type":            {kinds: "mediatype"},
	"a|type":               {kinds: "mediatype"},
	"link|rel":             {kinds: "tokenset", enums: epubRelWords},
	"a|rel":                {kinds: "tokenset", enums: epubRelWords},
	"package|prefix":       {kinds: "prefixlist"},
	"collection|role":      {kinds: "tokenset", enums: "index preview index-group"},
	"svg|baseProfile":      {kinds: "enum", enums: "none tiny basic full"},
	"script|type":          {kinds: "mediatype"},
	"style|type":           {kinds: "mediatype"},
	"*|hidden":             {kinds: "enum", enums: "hidden until-found"},
	"*|dir":                {kinds: "enum", enums: "ltr rtl auto"},
	"*|colspan":            {kinds: "data:positiveInteger"},
	"*|rowspan":            {kinds: "data:nonNegativeInteger"},
	"*|required-namespace": {kinds: "uri"},
	"*|n":                  {kinds: "data:nonNegativeInteger"},
	"object|type":          {kinds: "mediatype"},
	"pageTarget|type":      {kinds: "enum", enums: "front normal special"},
}

// epubIDRefAttrs hold identifiers, one or more separated by spaces, that name
// elements of the same document. They follow the identifier mapping, and an
// identifier that names nothing is removed from the list.
var epubIDRefAttrs = map[string]bool{
	"headers": true, "for": true, "aria-labelledby": true, "aria-describedby": true,
	"aria-controls": true, "aria-owns": true, "aria-details": true, "aria-errormessage": true,
	"aria-flowto": true, "aria-activedescendant": true, "list": true, "form": true,
}

// epubRuleFor returns the rule that governs attribute a of element e.
func epubRuleFor(e *xnode, a xattr) (epubRule, bool) {
	// Only an unqualified attribute is governed by these rules, so epub:type is
	// not judged as the HTML type; xml:lang is the language attribute.
	if a.ns != "" && a.local != "lang" {
		return epubRule{}, false
	}
	if r, ok := epubAttrRules[e.local+"|"+a.local]; ok {
		return r, true
	}
	r, ok := epubAttrRules["*|"+a.local]
	return r, ok
}

// epubFits reports whether a value meets its rule. A meta content is checked only
// when the element is a meta http-equiv, so the content of a name (a viewport, for
// example) is not judged by the rule for the http header.
func epubFits(e *xnode, a xattr) bool {
	if a.local == "content" && a.ns == "" && e.local == "meta" {
		if kind, ok := e.attrVal("", "http-equiv"); ok {
			return metaContentOK(kind, a.value)
		}
		return true
	}
	r, ok := epubRuleFor(e, a)
	if !ok {
		return true
	}
	return odfValueOK(r.kinds, r.enums, a.value)
}

// epubTypedPolicy removes each attribute value that its rule refuses, and then
// lists the attributes it keeps for a reason: styling and semantic hooks, and
// accessibility text.
func epubTypedPolicy(j *job, part string, root *xnode) {
	typedElemPolicy(j, part, root)
	root.eachElem(func(e *xnode) {
		e.dropAttrs(func(a xattr) bool {
			return a.value != "" && !epubFits(e, a)
		}, func(a xattr) {
			j.removeValue(KindUserData, part+": attribute "+a.local+" value does not match its type", a.value)
		})
		for _, a := range e.attrs {
			if msg := epubNeededMessage(a); msg != "" {
				j.keep(KindUserData, part+": "+msg, 1)
			}
		}
	})
}

// epubNeededMessage names the kept attributes that are not visible text but are
// needed: a styling hook, an inline style, a semantic type and an accessibility
// summary. It returns "" for any other attribute.
func epubNeededMessage(a xattr) string {
	switch {
	case a.ns == "" && a.local == "class":
		return "class kept (styling hook the stylesheet needs)"
	case a.ns == "" && a.local == "style":
		return "inline style kept (needed to render)"
	case a.ns == nsOPS && a.local == "type":
		return "epub:type kept (semantic structure)"
	case a.ns == nsSSML && (a.local == "ph" || a.local == "alphabet"):
		return "SSML pronunciation kept (needed by a reading system to speak the word)"
	case a.ns == "" && a.local == "summary":
		return "table summary kept (read by assistive technology)"
	}
	return ""
}

// metaContentOK checks the content of a meta http-equiv by its kind: a charset
// for Content-Type, a media type for the style and script types, a language for
// Content-Language and a token for default-style.
func metaContentOK(kind, value string) bool {
	switch strings.ToLower(kind) {
	case "content-type":
		return httpContentOK(value)
	case "content-style-type", "content-script-type":
		return mediaTypeOK(strings.TrimSpace(value))
	case "content-language":
		return languageOK(strings.TrimSpace(value))
	case "default-style":
		return tokenOK(strings.TrimSpace(value))
	}
	return false
}
