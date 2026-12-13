// Package manager asks the adapter manager, which runs each organization's adapters,
// as the PHP application's AdapterManager does: a POST with the deployment's token,
// answered in the same words when it refuses or cannot be reached.
package manager

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// The manager is given five seconds to accept the connection and ninety to answer
// (AdapterManager::request).
const (
	connectTimeout = 5 * time.Second
	timeout        = 90 * time.Second
)

var client = &http.Client{Transport: &http.Transport{
	Proxy:               http.ProxyFromEnvironment,
	DialContext:         (&net.Dialer{Timeout: connectTimeout}).DialContext,
	MaxIdleConnsPerHost: 4,
}}

// Post sends body to path and returns the answer as PHP decodes it (`$response->json()
// ?? []`), or the response PHP gives when the manager is not configured, refuses or
// cannot be reached. An error is for the caller to report as a server error.
func Post(ctx context.Context, path string, body php.Value) (php.Value, *web.Response, error) {
	config := settings.From(ctx)
	if strings.TrimSpace(config.AdapterManagerToken) == "" {
		return nil, api.Message(http.StatusServiceUnavailable, "The device adapter runtime is not configured."), nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(config.AdapterManagerURL, "/")+path, bytes.NewReader(php.Encode(body)))
	if err != nil {
		return nil, nil, err
	}
	request.Header.Set("Authorization", "Bearer "+config.AdapterManagerToken)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")

	response, err := client.Do(request)
	if err != nil {
		return nil, api.Message(http.StatusServiceUnavailable, "The adapter runtime is unavailable. Your saved draft is preserved."), nil
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, api.Message(http.StatusServiceUnavailable, "The adapter runtime is unavailable. Your saved draft is preserved."), nil
	}
	switch status := response.StatusCode; {
	case status == http.StatusUnprocessableEntity:
		return nil, api.Message(http.StatusUnprocessableEntity, "The runtime rejected this adapter configuration."), nil
	case status < 200 || status >= 300:
		return nil, api.Message(http.StatusServiceUnavailable, "The adapter runtime could not complete this operation."), nil
	}
	value, ok := php.Decode(answer)
	if !ok || value == nil {
		return php.List{}, nil, nil
	}
	switch value.(type) {
	case php.List, *php.Object:
		return value, nil, nil
	}

	return nil, nil, ErrNotJSONArray
}

// ErrNotJSONArray is an answer PHP cannot return from a method declared to return an
// array (a bare number, text or boolean): PHP answers 500.
var ErrNotJSONArray = errors.New("the adapter manager answered with JSON that is not an object or a list")
