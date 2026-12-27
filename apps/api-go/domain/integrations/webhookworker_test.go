package integrations_test

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"app/domain/integrations"
	"app/tests"
)

// Each delivery is sent over a connection of its own, which ends with it: a receiver that
// keeps connections open does not leave the worker holding one for every delivery.
func Test_a_webhook_delivery_leaves_no_connection_open(t *testing.T) {
	closed := make(chan struct{}, 1)
	receiver := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	receiver.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			closed <- struct{}{}
		}
	}
	receiver.Start()
	t.Cleanup(receiver.Close)

	if status := integrations.SendToSink(tests.New(t).Context(), receiver.URL); status == nil || *status != http.StatusNoContent {
		t.Fatalf("the receiver's answer was read as %v", status)
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Error("the connection is still open after the delivery")
	}
}
