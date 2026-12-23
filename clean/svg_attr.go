package clean

import "strings"

// svgAttributeAllowed lists the SVG attributes without a namespace that are
// written. These are the SVG 1.1 and 2 presentation attributes, geometry,
// paint and animation attributes that draw the picture. Anything else (data-*,
// editor attributes, unknown names) is removed and reported. href, id, style and
// the aria and role attributes are handled by svgWriter.plainAttribute.
var svgAttributeAllowed = map[string]bool{
	// presentation
	"alignment-baseline": true, "baseline-shift": true, "clip": true, "clip-path": true,
	"clip-rule": true, "color": true, "color-interpolation": true,
	"color-interpolation-filters": true, "color-profile": true, "color-rendering": true,
	"cursor": true, "direction": true, "display": true, "dominant-baseline": true,
	"fill": true, "fill-opacity": true, "fill-rule": true, "filter": true,
	"flood-color": true, "flood-opacity": true, "font": true, "font-family": true,
	"font-size": true, "font-size-adjust": true, "font-stretch": true, "font-style": true,
	"font-variant": true, "font-weight": true, "glyph-orientation-horizontal": true,
	"glyph-orientation-vertical": true, "image-rendering": true, "isolation": true,
	"kerning": true, "letter-spacing": true, "lighting-color": true, "marker": true,
	"marker-end": true, "marker-mid": true, "marker-start": true, "mask": true,
	"mix-blend-mode": true, "opacity": true, "overflow": true, "paint-order": true,
	"pointer-events": true, "shape-rendering": true, "stop-color": true,
	"stop-opacity": true, "stroke": true, "stroke-dasharray": true,
	"stroke-dashoffset": true, "stroke-linecap": true, "stroke-linejoin": true,
	"stroke-miterlimit": true, "stroke-opacity": true, "stroke-width": true,
	"text-anchor": true, "text-decoration": true, "text-rendering": true,
	"transform": true, "transform-origin": true, "unicode-bidi": true,
	"vector-effect": true, "visibility": true, "word-spacing": true, "writing-mode": true,
	// geometry and text layout
	"x": true, "y": true, "width": true, "height": true, "viewBox": true,
	"preserveAspectRatio": true, "d": true, "points": true, "pathLength": true,
	"cx": true, "cy": true, "r": true, "rx": true, "ry": true, "x1": true, "x2": true,
	"y1": true, "y2": true, "fx": true, "fy": true, "dx": true, "dy": true,
	"rotate": true, "textLength": true, "lengthAdjust": true, "offset": true,
	// gradients, patterns, clipping, masks, markers, filters
	"gradientUnits": true, "gradientTransform": true, "spreadMethod": true,
	"patternUnits": true, "patternContentUnits": true, "patternTransform": true,
	"clipPathUnits": true, "maskUnits": true, "maskContentUnits": true,
	"markerWidth": true, "markerHeight": true, "markerUnits": true, "refX": true,
	"refY": true, "orient": true, "filterUnits": true, "primitiveUnits": true,
	"in": true, "in2": true, "result": true, "stdDeviation": true, "mode": true,
	"type": true, "values": true, "tableValues": true, "slope": true,
	"intercept": true, "amplitude": true, "exponent": true, "k1": true, "k2": true,
	"k3": true, "k4": true, "operator": true, "radius": true, "scale": true,
	"xChannelSelector": true, "yChannelSelector": true, "surfaceScale": true,
	"diffuseConstant": true, "specularConstant": true, "specularExponent": true,
	"kernelUnitLength": true, "kernelMatrix": true, "order": true, "bias": true,
	"divisor": true, "edgeMode": true, "targetX": true, "targetY": true,
	"preserveAlpha": true, "azimuth": true, "elevation": true, "pointsAtX": true,
	"pointsAtY": true, "pointsAtZ": true, "limitingConeAngle": true,
	"baseFrequency": true, "numOctaves": true, "seed": true, "stitchTiles": true,
	"filterRes": true,
	// structure, conditional processing and versioning
	"class": true, "version": true, "systemLanguage": true, "requiredFeatures": true,
	"requiredExtensions": true,
	// animation
	"attributeName": true, "attributeType": true, "begin": true, "dur": true,
	"end": true, "min": true, "max": true, "repeatCount": true, "repeatDur": true,
	"from": true, "to": true, "by": true, "keyTimes": true, "keySplines": true,
	"keyPoints": true, "calcMode": true, "additive": true, "accumulate": true,
	"restart": true, "path": true,
}

// asciiLower lowers ASCII letters only, so byte offsets in the result match the
// input. strings.ToLower can change the length of non-ASCII text.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// urlTargets returns the target of every url(...) in a CSS value or text. An
// unterminated url( gives a target that is never local.
func urlTargets(s string) []string {
	lower := asciiLower(s)
	var out []string
	for i := 0; ; {
		k := strings.Index(lower[i:], "url(")
		if k < 0 {
			return out
		}
		start := i + k + len("url(")
		end := strings.IndexByte(lower[start:], ')')
		if end < 0 {
			return append(out, "file:unterminated-url")
		}
		out = append(out, strings.Trim(s[start:start+end], " \t\r\n'\""))
		i = start + end + 1
	}
}

// hasExternalScheme reports whether a value mentions a local file or a network
// address. Such text is never needed by a picture, so it is removed.
func hasExternalScheme(s string) bool {
	lower := asciiLower(s)
	for _, p := range []string{"file:", "http:", "https:", "ftp:", "//"} {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// cssValueIsLocal reports whether an attribute value refers only to this
// document (fragments) and mentions no external resource or escape. An escape
// (backslash) inside a url or an @import is refused, because CSS escapes can
// spell url( in a form the check does not read.
func cssValueIsLocal(v string) bool {
	if hasExternalScheme(v) || strings.Contains(asciiLower(v), "@import") {
		return false
	}
	if strings.Contains(v, `\`) && strings.Contains(asciiLower(v), "url") {
		return false
	}
	for _, t := range urlTargets(v) {
		if classifyReference(t) != refLocal {
			return false
		}
	}
	return true
}

// cssTextIsLocal is cssValueIsLocal for the text of a style element.
func cssTextIsLocal(text []byte) bool {
	return cssValueIsLocal(string(text))
}
