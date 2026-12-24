package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JoaoCodificacoes/mediaclean/clean"
)

// The service promises that a client can lower a limit but never raise it.
func TestClientCannotRaiseALimit(t *testing.T) {
	s := &server{timeout: time.Second, slots: make(chan struct{}, 1), base: serviceLimits(1 << 20)}
	huge := "9000000000000000000"
	r := httptest.NewRequest(http.MethodPost, "/v1/clean?max_input="+huge+"&max_decompressed="+huge+
		"&max_entries="+huge+"&max_depth="+huge+"&max_pixels="+huge, nil)
	if got := s.options(r); got != s.base {
		t.Fatalf("limits were raised: %+v, want %+v", got, s.base)
	}
	r = httptest.NewRequest(http.MethodPost, "/v1/clean?max_input=5&max_decompressed=6&max_entries=7&max_depth=8&max_pixels=9", nil)
	want := clean.Options{MaxInputBytes: 5, MaxDecompressedBytes: 6, MaxEntries: 7, MaxDepth: 8, MaxPixels: 9}
	if got := s.options(r); got != want {
		t.Fatalf("limits not lowered: %+v, want %+v", got, want)
	}
}

// A client that sends its body slowly must lose its slot when its time is up,
// or a few such clients would block everyone.
func TestSlowBodyReleasesItsSlot(t *testing.T) {
	s := &server{timeout: 300 * time.Millisecond, slots: make(chan struct{}, 1), base: serviceLimits(1 << 20)}
	srv := httptest.NewServer(s.routes())
	defer srv.Close()
	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "POST /v1/clean HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\nabc"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(900 * time.Millisecond)
	select {
	case s.slots <- struct{}{}:
	default:
		t.Fatal("a stalled upload still holds the only slot")
	}
}

// startUpload opens a connection and sends the start of a request. The caller closes it.
func startUpload(t *testing.T, srv *httptest.Server, length int, body []byte) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := fmt.Fprintf(conn, "POST /v1/clean HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n%s", length, body); err != nil {
		t.Fatal(err)
	}
	return conn
}

// postPNG sends a small picture and returns the status and how long the answer took.
func postPNG(t *testing.T, srv *httptest.Server) (int, time.Duration) {
	t.Helper()
	start := time.Now()
	res, err := http.Post(srv.URL+"/v1/clean", "", bytes.NewReader(tinyPNG()))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	return res.StatusCode, time.Since(start)
}

// Clients that send slowly, or do not read their answer, must not keep others waiting.
func TestSlowClientsDoNotBlockOthers(t *testing.T) {
	// The answer is larger than the buffers of a connection.
	const samples = 12 << 20
	wav := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x00\x00\x00\x00")
	binary.LittleEndian.PutUint32(wav[4:], 36+samples)
	binary.LittleEndian.PutUint32(wav[40:], samples)
	wav = append(wav, make([]byte, samples)...)
	for name, start := range map[string]func(t *testing.T, srv *httptest.Server){
		"slow body":   func(t *testing.T, srv *httptest.Server) { startUpload(t, srv, 1000, []byte("abc")) },
		"slow answer": func(t *testing.T, srv *httptest.Server) { startUpload(t, srv, len(wav), wav) },
	} {
		t.Run(name, func(t *testing.T) {
			s := &server{timeout: 10 * time.Second, slots: make(chan struct{}, 1), base: serviceLimits(64 << 20)}
			srv := httptest.NewServer(s.routes())
			defer srv.CloseClientConnections()
			for range 3 {
				start(t, srv)
			}
			time.Sleep(300 * time.Millisecond)
			if code, took := postPNG(t, srv); code != http.StatusOK || took > 7*time.Second {
				t.Fatalf("status %d after %v", code, took)
			}
		})
	}
}

// The bodies of all requests together stay below one full body for each slot.
func TestBodiesInMemoryAreBounded(t *testing.T) {
	s := &server{timeout: 10 * time.Second, slots: make(chan struct{}, 2), base: serviceLimits(1 << 20)}
	srv := httptest.NewServer(s.routes())
	defer srv.CloseClientConnections()
	var conns []net.Conn
	for range 3 { // each stops short of its end, so its bytes stay in memory
		conns = append(conns, startUpload(t, srv, 1<<20, make([]byte, 700<<10)))
	}
	refused := 0
	for _, c := range conns {
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		b := make([]byte, 64)
		if n, _ := c.Read(b); strings.Contains(string(b[:n]), " 503 ") {
			refused++
		}
	}
	if refused != 1 {
		t.Fatalf("%d of 3 uploads refused, want 1", refused)
	}
	for _, c := range conns {
		_ = c.Close()
	}
	for range 100 {
		if s.held.Load() == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%d bytes still counted after every request ended", s.held.Load())
}

// Stopping the service lets a request that is being answered finish.
func TestShutdownWaitsForTheRequestInProgress(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, "done")
	})}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- serveUntil(ctx, srv, ln) }()
	body := make(chan string, 1)
	go func() {
		res, err := http.Get("http://" + ln.Addr().String())
		if err != nil {
			body <- err.Error()
			return
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		body <- string(b)
	}()
	<-started
	stop()
	select {
	case <-served:
		t.Fatal("the service stopped while a request was in progress")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if got := <-body; got != "done" {
		t.Fatalf("answer = %q", got)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}
