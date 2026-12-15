package feature_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.laravel.com/db"

	"app/tests"
)

// A page that leaves while its request is being answered stops a read and not a write,
// as the PHP application behaves: the sender's context is cancelled before the request is
// handled, and the write is there afterwards.
func Test_a_write_is_finished_when_its_sender_leaves(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{"CACHE_STORE": "database"})
	exec(t, client, `delete from api_go.cache`)
	left := func(method, path, body string) {
		ctx, leave := context.WithCancel(client.Context())
		leave()
		request := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
		request.Header.Set("Accept", "application/json")
		request.Header.Set("Content-Type", "application/json")
		client.Do(request)
	}

	// An attempt to sign in is counted, here in the database.
	left(http.MethodPost, "/api/v1/auth/login", `{"email":"nobody@example.test","password":"wrong"}`)
	counted, err := db.Select[int64](client.Context(), `select count(*) from api_go.cache`)
	if err != nil {
		t.Fatal(err)
	}
	if counted[0] == 0 {
		t.Error("the attempt was dropped with its sender")
	}
}
