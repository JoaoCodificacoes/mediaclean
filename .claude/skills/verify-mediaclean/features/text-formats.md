# Text-based formats: SVG, SVGZ

Removed: script elements and on* attributes, javascript: links, metadata elements,
editor namespaces (Inkscape, Sodipodi, Adobe, Sketch, Serif, Dublin Core, Creative
Commons, RDF) with their attributes and xmlns declarations, XML comments, DOCTYPE,
non-XML processing instructions.

Kept: the XML declaration, the drawing elements and their presentation attributes.

Refused: non-UTF-8 declarations, a root element that is not svg (ErrUnsupported),
malformed XML (ErrMalformed). SVGZ is inflated with a size limit, cleaned, and
deflated again with a zero gzip header.

Not checked: rendering. No gate compares a rasterised SVG before and after. Planned
for v0.3 with librsvg. Until then an SVG output is judged by the tests and the
tags/canary checks only.
