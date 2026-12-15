package feature_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"app/tests"
)

// In a deployment the runtime and the health checks call the API by its name on the
// private network, and portals by an account's own address: none is APP_URL's host.
// The framework's own check of the host answered them 400 outside development.
func Test_a_deployment_answers_under_any_host(t *testing.T) {
	for _, environment := range []string{"staging", "production"} {
		client := tests.NewWithEnv(t, map[string]string{"APP_ENV": environment, "APP_URL": "https://api.example.test"})
		for _, host := range []string{"api.example.test", "api-web", "api", "portal.customer.test"} {
			request := httptest.NewRequest(http.MethodGet, "/health/build", nil)
			request.Host = host
			if res := client.Do(request); !strings.Contains(res.Body, `"implementation":"go"`) {
				t.Errorf("%s, host %s: %d %s", environment, host, res.Status, res.Body)
			}
		}
	}
}
