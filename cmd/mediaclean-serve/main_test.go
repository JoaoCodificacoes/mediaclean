package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/JoaoCodificacoes/mediaclean/internal/wire"
)

// newTestServer returns a server with the given budget and a 4-slot bound.
func newTestServer(timeout time.Duration) *server {
	return &server{timeout: timeout, slots: make(chan struct{}, 4), base: serviceLimits(0)}
}

func status(rec []byte) uint32 { return binary.LittleEndian.Uint32(rec[4:8]) }

func post(t *testing.T, s *server, path string, body []byte) (*httptest.ResponseRecorder, []byte) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	rr := httptest.NewRecorder()
	s.routes().ServeHTTP(rr, req)
	return rr, rr.Body.Bytes()
}

func TestRefusalIsRecordWithMatchingStatus(t *testing.T) {
	s := newTestServer(time.Minute)
	rr, rec := post(t, s, "/v1/clean", []byte("not a known format at all"))
	if rr.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("HTTP status = %d, want 415", rr.Code)
	}
	if got := status(rec); got != wire.StatusUnsupported {
		t.Fatalf("record status = %d, want %d", got, wire.StatusUnsupported)
	}
	if int(binary.LittleEndian.Uint32(rec[:4])) != len(rec) {
		t.Fatalf("record length field does not match body")
	}
}

func TestInspectReturnsEmptyData(t *testing.T) {
	s := newTestServer(time.Minute)
	png := tinyPNG()
	_, clean := post(t, s, "/v1/clean?values=1", png)
	_, insp := post(t, s, "/v1/inspect?values=1", png)
	if status(clean) != wire.StatusOK || status(insp) != wire.StatusOK {
		t.Fatalf("statuses = %d, %d; want ok", status(clean), status(insp))
	}
	if len(insp) >= len(clean) {
		t.Fatalf("inspect record (%d bytes) should be smaller than clean record (%d)", len(insp), len(clean))
	}
}

func TestClientCannotRaiseLimit(t *testing.T) {
	s := newTestServer(time.Minute)
	s.base.MaxInputBytes = 100
	req := httptest.NewRequest(http.MethodPost, "/v1/clean?max_input=100000000", nil)
	if got := s.options(req).MaxInputBytes; got != 100 {
		t.Fatalf("MaxInputBytes = %d, want the service value 100", got)
	}
	req = httptest.NewRequest(http.MethodPost, "/v1/clean?max_input=50", nil)
	if got := s.options(req).MaxInputBytes; got != 50 {
		t.Fatalf("MaxInputBytes = %d, want the lower client value 50", got)
	}
}

func TestOversizedInputIsLimitRecord(t *testing.T) {
	s := newTestServer(time.Minute)
	s.base.MaxInputBytes = 10
	rr, rec := post(t, s, "/v1/clean", bytes.Repeat([]byte("a"), 11))
	if status(rec) != wire.StatusLimit || rr.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, HTTP %d; want limit and 413", status(rec), rr.Code)
	}
}

func TestBudgetIsLowerOfServiceAndClient(t *testing.T) {
	s := newTestServer(10 * time.Second)
	req := httptest.NewRequest(http.MethodPost, "/v1/clean?timeout_ms=500", nil)
	if got := s.budget(req); got != 500*time.Millisecond {
		t.Fatalf("budget = %v, want 500ms", got)
	}
	req = httptest.NewRequest(http.MethodPost, "/v1/clean?timeout_ms=60000", nil)
	if got := s.budget(req); got != 10*time.Second {
		t.Fatalf("budget = %v, want the service 10s", got)
	}
}

// tinyPNG encodes a 2x2 image, so the cleaner has a real file to read.
func tinyPNG() []byte {
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}
