package main

import (
	"context"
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
