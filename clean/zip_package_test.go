package clean

import (
	"context"
	"errors"
	"testing"
)

// A document that happens to be a ZIP keeps its author in members the plain ZIP
// cleaner does not understand, so a success result would be a false promise.
func TestZIPDocumentPackagesAreRefused(t *testing.T) {
	cases := map[string][]string{
		"OOXML":                  {"[Content_Types].xml", "docProps/core.xml"},
		"OOXML, other case":      {"docProps/core.xml", "[content_types].XML"},
		"ODF or EPUB":            {"mimetype", "meta.xml"},
		"EPUB without mimetype":  {"META-INF/container.xml", "content.opf"},
		"ODF without mimetype":   {"content.xml", "META-INF/manifest.xml"},
		"iWork":                  {"Index/Document.iwa", "Metadata/Properties.plist"},
		"iWork, older packaging": {"Index.zip", "Metadata/Properties.plist"},
	}
	for name, members := range cases {
		t.Run(name, func(t *testing.T) {
			files := map[string][]byte{}
			for _, m := range members {
				files[m] = []byte("<creator>CANARY7731</creator>")
			}
			_, err := Clean(context.Background(), stdlibZIP(t, files, members, ""), Options{})
			if !errors.Is(err, ErrUnsupported) {
				t.Fatalf("err = %v, want ErrUnsupported", err)
			}
		})
	}
}

// Only the package root marks a document: a folder that contains an unpacked
// one is still a plain archive.
func TestZIPWithPackageNamesInAFolderIsStillPlain(t *testing.T) {
	order := []string{"backup/mimetype", "backup/[Content_Types].xml", "notes.txt"}
	files := map[string][]byte{}
	for _, m := range order {
		files[m] = []byte("text")
	}
	mustClean(t, stdlibZIP(t, files, order, ""), Options{})
}
