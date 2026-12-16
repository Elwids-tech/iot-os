package feature_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"app/tests"
)

// Behind a deployment's proxies a caller is known by the address they forward, and only
// when the request came through one of them: limits count by it and sign-ups record it.
func Test_a_caller_is_known_by_the_address_a_trusted_proxy_forwards(t *testing.T) {
	for _, test := range []struct {
		name, trusted, peer, forwarded, ip string
		secure                             bool
	}{
		{"through both proxies", "172.30.80.0/24", "172.30.80.26", "203.0.113.9, 172.30.80.23", "203.0.113.9", true},
		{"an address the caller made up", "172.30.80.0/24", "172.30.80.26", "198.51.100.1, 203.0.113.9, 172.30.80.23", "203.0.113.9", true},
		{"not through a proxy", "172.30.80.0/24", "203.0.113.9", "198.51.100.1", "203.0.113.9", false},
		{"a list", "10.0.0.1, 172.30.80.26", "172.30.80.26", "203.0.113.9", "203.0.113.9", true},
		{"none trusted", "", "172.30.80.26", "203.0.113.9", "172.30.80.26", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := tests.NewWithEnv(t, map[string]string{"TRUSTED_PROXIES": test.trusted})
			request := httptest.NewRequest(http.MethodGet, "/health/build", nil)
			request.RemoteAddr = test.peer + ":40000"
			request.Header.Set("X-Forwarded-For", test.forwarded)
			request.Header.Set("X-Forwarded-Proto", "https")
			res := client.Do(request)
			if got := res.Request.IP(); got != test.ip {
				t.Errorf("the caller's address is %s, want %s", got, test.ip)
			}
			if got := res.Request.IsSecure(); got != test.secure {
				t.Errorf("secure is %t, want %t", got, test.secure)
			}
		})
	}
}
