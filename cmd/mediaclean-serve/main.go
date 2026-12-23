// Command mediaclean-serve is the HTTP service behind the Java package's
// fallback. It runs the same clean package as the CLI and answers with the wire
// record from internal/wire, so the Java client decodes it the same way.
//
//	mediaclean-serve [-addr :8080] [-timeout 20s] [-max-concurrent N] [-max-bytes 268435456]
//
// Endpoints:
//
//	POST /v1/clean    body = file bytes; returns the cleaned file in the record
//	POST /v1/inspect  body = file bytes; returns the report with empty data
//	GET  /healthz     200 "ok"
//
// Query parameters: hidden, values, drop_profile (1 or true), timeout_ms, and
// the limits max_input, max_decompressed, max_entries, max_depth, max_pixels.
// A client can lower a limit or the timeout, never raise it above the service
// value. The service never writes files and never logs request bodies.
package main

import (
	"context"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"os/signal"
	"runtime"
	"strconv"
	"syscall"
	"time"

	"github.com/JoaoCodificacoes/mediaclean/clean"
	"github.com/JoaoCodificacoes/mediaclean/internal/wire"
)

// server holds the limits and the concurrency bound of one service.
type server struct {
	timeout time.Duration
	slots   chan struct{}
	base    clean.Options
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	timeout := flag.Duration("timeout", 20*time.Second, "maximum processing time per request")
	maxConcurrent := flag.Int("max-concurrent", runtime.NumCPU(), "requests processed at once; others wait, then get 503")
	maxBytes := flag.Int64("max-bytes", 256<<20, "largest accepted input in bytes")
	flag.Parse()

	s := &server{
		timeout: *timeout,
		slots:   make(chan struct{}, max(*maxConcurrent, 1)),
		base:    serviceLimits(*maxBytes),
	}
	srv := &http.Server{
		Handler:           s.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := serveUntil(ctx, srv, ln); err != nil {
		log.Fatal(err)
	}
}

// serviceLimits are the most a request may use. They are spelled out, not left
// at zero, so a limit from a client can be compared with them. The values are the
// clean package's defaults.
func serviceLimits(maxBytes int64) clean.Options {
	if maxBytes <= 0 {
		maxBytes = 256 << 20
	}
	return clean.Options{
		MaxInputBytes:        maxBytes,
		MaxDecompressedBytes: 64 << 20,
		MaxEntries:           100000,
		MaxDepth:             32,
		MaxPixels:            100_000_000,
	}
}

// shutdownGrace is how long requests in progress may take after a stop signal.
const shutdownGrace = 30 * time.Second

// serveUntil serves until ctx is done, then waits for the requests in progress.
// Serve returns as soon as Shutdown starts, so returning at that point would cut
// them off.
func serveUntil(ctx context.Context, srv *http.Server, ln net.Listener) error {
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	grace, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	return srv.Shutdown(grace)
}

func (s *server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/clean", func(w http.ResponseWriter, r *http.Request) { s.handle(w, r, false) })
	mux.HandleFunc("POST /v1/inspect", func(w http.ResponseWriter, r *http.Request) { s.handle(w, r, true) })
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	return mux
}

func (s *server) handle(w http.ResponseWriter, r *http.Request, inspect bool) {
	ctx, cancel := context.WithTimeout(r.Context(), s.budget(r))
	defer cancel()

	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		http.Error(w, "busy", http.StatusServiceUnavailable)
		return
	}

	// The slot is held while the body arrives, so the body must arrive within the
	// request's time.
	if deadline, ok := ctx.Deadline(); ok {
		_ = http.NewResponseController(w).SetReadDeadline(deadline)
	}
	opts := s.options(r)
	data, tooLarge, err := readBody(r, opts.MaxInputBytes)
	if err != nil {
		http.Error(w, "read failed", http.StatusBadRequest)
		return
	}
	if tooLarge {
		s.write(w, wire.Error(errLimit("input is larger than the service limit")))
		return
	}

	res, err := safeClean(ctx, data, opts)
	if err != nil {
		s.write(w, wire.Error(err))
		return
	}
	s.write(w, wire.Result(res, !inspect))
}

// write sends a record. The status line follows the record's status, so a
// plain HTTP client can tell a refusal from a success without decoding.
func (s *server) write(w http.ResponseWriter, rec []byte) {
	w.Header().Set("Content-Type", "application/x-mediaclean-record")
	w.WriteHeader(httpStatus(rec))
	_, _ = w.Write(rec)
}

// httpStatus reads the status field of a record.
func httpStatus(rec []byte) int {
	code := uint32(rec[4]) | uint32(rec[5])<<8 | uint32(rec[6])<<16 | uint32(rec[7])<<24
	switch code {
	case wire.StatusOK:
		return http.StatusOK
	case wire.StatusUnsupported:
		return http.StatusUnsupportedMediaType
	case wire.StatusMalformed, wire.StatusEncrypted:
		return http.StatusUnprocessableEntity
	case wire.StatusLimit:
		return http.StatusRequestEntityTooLarge
	case wire.StatusTimeout:
		return http.StatusGatewayTimeout
	}
	return http.StatusInternalServerError
}

// budget is the processing time for one request: the service timeout, lowered
// by the client's timeout_ms when that is smaller.
func (s *server) budget(r *http.Request) time.Duration {
	d := s.timeout
	if v, err := strconv.Atoi(r.URL.Query().Get("timeout_ms")); err == nil && v > 0 && int64(v) < d.Milliseconds() {
		if c := time.Duration(v) * time.Millisecond; c < d {
			d = c
		}
	}
	return d
}

// options reads the flags and limits from the query. A limit from the client
// is used only when it is lower than the service value.
func (s *server) options(r *http.Request) clean.Options {
	q := r.URL.Query()
	o := s.base
	o.RemoveHiddenContent = flag1(q.Get("hidden"))
	o.IncludeValues = flag1(q.Get("values"))
	o.DropColorProfile = flag1(q.Get("drop_profile"))
	o.MaxInputBytes = lower(q.Get("max_input"), o.MaxInputBytes)
	o.MaxDecompressedBytes = lower(q.Get("max_decompressed"), o.MaxDecompressedBytes)
	o.MaxEntries = lowerInt(q.Get("max_entries"), o.MaxEntries)
	o.MaxDepth = lowerInt(q.Get("max_depth"), o.MaxDepth)
	o.MaxPixels = lower(q.Get("max_pixels"), o.MaxPixels)
	return o
}

// lower returns the client's limit when it is a positive number below the
// service's own, and the service's own otherwise.
func lower(v string, service int64) int64 {
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 || n > service {
		return service
	}
	return n
}

// lowerInt is lower for a limit held as an int. Atoi refuses a number that does not
// fit one.
func lowerInt(v string, service int) int {
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 || n > service {
		return service
	}
	return n
}

func flag1(v string) bool { return v == "1" || v == "true" }

// readBody reads at most limit bytes. A body over the limit is reported, not
// read to the end.
func readBody(r *http.Request, limit int64) ([]byte, bool, error) {
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > limit {
		return nil, true, nil
	}
	return data, false, nil
}

// safeClean runs the cleaner and turns a panic into an error, so one hostile
// file cannot stop the service.
func safeClean(ctx context.Context, data []byte, opts clean.Options) (res clean.Result, err error) {
	defer func() {
		if recover() != nil {
			res = clean.Result{}
			err = wire.ErrInternal
		}
	}()
	return clean.Clean(ctx, data, opts)
}

func errLimit(msg string) error {
	return &limitError{msg}
}

type limitError struct{ msg string }

func (e *limitError) Error() string { return "clean: limit exceeded: " + e.msg }
func (e *limitError) Unwrap() error { return clean.ErrLimit }
