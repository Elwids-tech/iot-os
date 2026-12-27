package outbound

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestPublic(t *testing.T) {
	real := Resolve
	t.Cleanup(func() { Resolve = real })
	answer := func(err error, addresses ...string) {
		Resolve = func(context.Context, string) ([]string, error) { return addresses, err }
	}
	answer(nil, "8.8.8.8", "1.1.1.1")
	if got, err := Public(t.Context(), "app.example.com"); got != "8.8.8.8" || err != nil {
		t.Errorf("a public host is %q, %v", got, err)
	}
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0", "::1", "nonsense"} {
		answer(nil, "8.8.8.8", address)
		if _, err := Public(t.Context(), "app.example.com"); !errors.Is(err, ErrNotPublic) {
			t.Errorf("a host also at %s is %v", address, err)
		}
	}
	answer(errors.New("i/o timeout"))
	if _, err := Public(t.Context(), "app.example.com"); !errors.Is(err, ErrUnresolved) {
		t.Errorf("a failed lookup is %v", err)
	}
}

// The connection goes to the checked address, and the certificate must still be the host's.
func TestTransportKeepsToTheAddress(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(r.Host)) }))
	t.Cleanup(server.Close)
	at, _ := url.Parse(server.URL)
	address, port, _ := net.SplitHostPort(at.Host)
	pool := x509.NewCertPool()
	pool.AddCert(server.Certificate())
	try := func(host string) error {
		carrier := Transport(address, port)
		carrier.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		carrier.TLSClientConfig.RootCAs, carrier.TLSClientConfig.ServerName = pool, ""
		response, err := (&http.Client{Transport: carrier}).Get("https://" + host + "/out")
		if err != nil {
			return err
		}

		return response.Body.Close()
	}
	// The test certificate is example.com's, which is nowhere near this server.
	if err := try("example.com"); err != nil {
		t.Errorf("example.com: %v", err)
	}
	if err := try("elsewhere.test"); err == nil {
		t.Error("another host's certificate was accepted")
	}
}
