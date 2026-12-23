// Command mediaclean removes hidden data from files and reports what it did.
//
//	mediaclean [--inspect] [--hidden] [--json] [--include-values] [--drop-color-profile] FILE...
//
// Each cleaned file is written next to the input as name.cleaned.ext. An
// existing file is never overwritten. Exit status: 0 when every file was
// handled, 1 for a usage or file error, 2 when some file was refused.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/JoaoCodificacoes/mediaclean/clean"
)

// maxFileBytes is the largest file the CLI reads. It matches the library's
// default input limit so a file is never read and then refused for size.
const maxFileBytes = 256 << 20

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run does the work for main. It is separate so the exit status and the output
// can be checked by tests.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mediaclean", flag.ContinueOnError)
	fs.SetOutput(stderr)
	inspect := fs.Bool("inspect", false, "only report what would be removed; write nothing")
	hidden := fs.Bool("hidden", false, "also remove comments, notes, tracked changes and hidden content")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	values := fs.Bool("include-values", false, "print removed text values (private data)")
	dropProfile := fs.Bool("drop-color-profile", false, "remove embedded colour profiles")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	if fs.NArg() == 0 {
		fmt.Fprintln(stderr, "usage: mediaclean [flags] FILE...")
		return 1
	}
	opts := clean.Options{
		RemoveHiddenContent: *hidden,
		IncludeValues:       *values,
		DropColorProfile:    *dropProfile,
	}
	status := 0
	for _, path := range fs.Args() {
		if err := handleFile(path, opts, *inspect, *asJSON, stdout, stderr); err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", filepath.Base(path), err)
			if errors.Is(err, errFile) {
				status = max(status, 1)
			} else {
				status = max(status, 2)
			}
		}
	}
	return status
}

// errFile marks a problem reading or writing a file, as opposed to a refusal.
var errFile = errors.New("file error")

// handleFile cleans one file and prints its report. A refused file returns the
// clean package's error; the message never contains file contents.
func handleFile(path string, opts clean.Options, inspect, asJSON bool, stdout, stderr io.Writer) error {
	data, err := readLimited(path)
	if err != nil {
		return fmt.Errorf("%w: %v", errFile, err)
	}
	var rep clean.Report
	var out []byte
	if inspect {
		rep, err = clean.Inspect(context.Background(), data, opts)
	} else {
		var res clean.Result
		res, err = clean.Clean(context.Background(), data, opts)
		rep, out = res.Report, res.Data
	}
	if err != nil {
		return err
	}
	if !inspect {
		dst, werr := writeCleaned(path, out)
		if werr != nil {
			return fmt.Errorf("%w: %v", errFile, werr)
		}
		// With -json the status line goes to stderr so stdout is one JSON document.
		status := stdout
		if asJSON {
			status = stderr
		}
		fmt.Fprintf(status, "%s -> %s\n", filepath.Base(path), filepath.Base(dst))
	}
	printReport(stdout, filepath.Base(path), rep, asJSON)
	return nil
}

// readLimited reads a file, refusing anything larger than maxFileBytes before
// reading it all.
func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if st.Size() > maxFileBytes {
		return nil, fmt.Errorf("file is larger than %d bytes", maxFileBytes)
	}
	return io.ReadAll(io.LimitReader(f, maxFileBytes+1))
}

// writeCleaned writes the cleaned bytes to name.cleaned.ext next to the input.
// O_EXCL means an existing file is never replaced. The permissions are those of the
// input, so cleaning a private file does not publish it.
func writeCleaned(path string, data []byte) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	dst := cleanedName(path)
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm()|0o200)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return "", err
	}
	return dst, f.Close()
}

// cleanedName returns the output name. A compression suffix (.gz, .bz2, .xz)
// stays last, so a.tar.gz becomes a.cleaned.tar.gz and not a.tar.cleaned.gz.
func cleanedName(path string) string {
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)
	if ext == ".gz" || ext == ".bz2" || ext == ".xz" {
		if inner := filepath.Ext(stem); inner != "" {
			return strings.TrimSuffix(stem, inner) + ".cleaned" + inner + ext
		}
	}
	return stem + ".cleaned" + ext
}

// printReport writes the report as text or JSON. Values are printed only when
// the report holds them, which needs --include-values.
func printReport(w io.Writer, name string, rep clean.Report, asJSON bool) {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(struct {
			File   string       `json:"file"`
			Report clean.Report `json:"report"`
		}{name, rep})
		return
	}
	fmt.Fprintf(w, "%s (%s)\n", name, rep.Format)
	for _, f := range rep.Removed {
		fmt.Fprintf(w, "  removed %-14s %4d  %s%s\n", f.Kind, f.Count, f.Location, valueSuffix(f))
	}
	for _, f := range rep.Kept {
		fmt.Fprintf(w, "  kept    %-14s %4d  %s\n", f.Kind, f.Count, f.Location)
	}
}

// valueSuffix shows a removed value after its location, if the report has one.
func valueSuffix(f clean.Finding) string {
	if f.Value == "" {
		return ""
	}
	return fmt.Sprintf(" = %q", f.Value)
}
