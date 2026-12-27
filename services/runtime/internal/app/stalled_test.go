package app

import (
	"bytes"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The telemetry stream lifts the server's write deadline, so each write needs its own: a
// client that stops reading would otherwise hold its goroutine for as long as it stays.
func TestAStreamClientThatStopsReadingEndsTheStream(t *testing.T) {
	previous := streamWriteTimeout
	streamWriteTimeout = 200 * time.Millisecond
	t.Cleanup(func() { streamWriteTimeout = previous })
	ended := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sse := newSSEWriter(w)
		frame := strings.Repeat("x", 1<<20)
		for {
			if err := sse.comment(frame); err != nil {
				ended <- err
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	client, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if _, err = client.Write([]byte("GET / HTTP/1.1\r\nHost: runtime.test\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("the stream was still waiting on the client")
	}
}

// Claiming is quiet while the control plane restarts, and is not when it keeps failing,
// which stops every configuration change.
func TestClaimThatKeepsFailingIsWarned(t *testing.T) {
	var logged bytes.Buffer
	a := &Application{Logger: slog.New(slog.NewTextHandler(&logged, nil))}
	for failures := 1; failures < claimWarnEvery; failures++ {
		a.noteClaimFailure(failures, errors.New("control-plane request POST /outbox/claim returned 500"))
	}
	if logged.Len() != 0 {
		t.Fatalf("warned before %d failures: %s", claimWarnEvery, logged.String())
	}
	a.noteClaimFailure(claimWarnEvery, errors.New("control-plane request POST /outbox/claim returned 500"))
	if !strings.Contains(logged.String(), "level=WARN") || !strings.Contains(logged.String(), "returned 500") {
		t.Fatalf("%q", logged.String())
	}
}
