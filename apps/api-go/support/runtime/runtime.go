// Package runtime asks the device runtime's internal API, as the PHP application's
// RuntimeClient does, and answers what goes wrong in its words.
package runtime

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/settings"
)

// Timeout is how long a read may take (RuntimeClient's default).
const Timeout = 10 * time.Second

// RangeTimeout is how long a read over a range may take (RuntimeClient::RANGE_TIMEOUT).
const RangeTimeout = 30 * time.Second

// Param is one query parameter. A nil value is left out, as PHP's http_build_query
// leaves out null.
type Param struct {
	Name  string
	Value *string
}

// client is shared: its connections are kept between requests.
var client = &http.Client{}

// ErrNotJSONArray is a runtime answer PHP cannot return from a method declared to
// return an array (a bare number, text or boolean): PHP answers 500.
var ErrNotJSONArray = errors.New("the device runtime answered with JSON that is not an object or a list")

// Get asks the runtime and returns its answer as PHP decoded it, or the response PHP
// gives when it cannot. An error is for the caller to report as a server error.
func Get(ctx context.Context, path string, query []Param) (php.Value, *web.Response, error) {
	return GetWithin(ctx, Timeout, path, query)
}

// GetWithin is Get with the time the runtime has to answer.
func GetWithin(ctx context.Context, timeout time.Duration, path string, query []Param) (php.Value, *web.Response, error) {
	values := make([]string, 0, len(query))
	for _, param := range query {
		if param.Value != nil {
			values = append(values, url.QueryEscape(param.Name)+"="+url.QueryEscape(*param.Value))
		}
	}
	if len(values) > 0 {
		path += "?" + strings.Join(values, "&")
	}

	return send(ctx, timeout, http.MethodGet, path, nil)
}

// Post sends the runtime a JSON body, as RuntimeClient::request does for anything but
// a read, and returns its answer as Get does.
func Post(ctx context.Context, path string, body php.Value) (php.Value, *web.Response, error) {
	return PostWithin(ctx, Timeout, path, body)
}

// PostWithin is Post with the time the runtime has to answer.
func PostWithin(ctx context.Context, timeout time.Duration, path string, body php.Value) (php.Value, *web.Response, error) {
	return send(ctx, timeout, http.MethodPost, path, php.Encode(body))
}

func send(ctx context.Context, timeout time.Duration, method, path string, body []byte) (php.Value, *web.Response, error) {
	config := settings.From(ctx)
	if config.RuntimeToken == "" {
		return nil, api.Message(http.StatusServiceUnavailable, "The device runtime is not configured."), nil
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, config.RuntimeURL+path, reader)
	if err != nil {
		return nil, nil, err
	}
	request.Header.Set("Authorization", "Bearer "+config.RuntimeToken)
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := client.Do(request)
	if err != nil {
		return nil, api.Message(http.StatusServiceUnavailable, "The device runtime is unavailable."), nil
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, api.Message(http.StatusServiceUnavailable, "The device runtime is unavailable."), nil
	}

	switch status := response.StatusCode; {
	case status == http.StatusUnprocessableEntity:
		message := messageIn(answer, "The runtime rejected this configuration.")
		invalid := &api.Invalid{}
		invalid.Add("runtime", message)

		return nil, invalid.Response(), nil
	case status == http.StatusGatewayTimeout:
		return nil, api.Message(http.StatusGatewayTimeout, messageIn(answer, "This range took too long to load. Choose a shorter range.")), nil
	case status < 200 || status >= 300:
		return nil, api.Message(http.StatusServiceUnavailable, "The device runtime could not complete this request."), nil
	}

	// `$response->json() ?? []`: what is not JSON, or is null, is an empty list.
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

// messageIn is `$response->json('message', $default)` for an answer that names its
// message in text.
func messageIn(body []byte, otherwise string) string {
	value, ok := php.Decode(body)
	if !ok {
		return otherwise
	}
	if object, isObject := value.(*php.Object); isObject {
		if message, found := object.Get("message"); found {
			if text, isText := message.(string); isText {
				return text
			}
		}
	}

	return otherwise
}

// JSON answers with a decoded runtime answer, written again as PHP writes it.
func JSON(value php.Value) *web.Response {
	return &web.Response{Status: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: php.Encode(value)}
}

// OpenStream opens a server-sent event stream of the runtime's, as
// RuntimeClient::openStream does: the body is the caller's to read and close. A
// refusal comes back as the answer PHP gives before the client has a byte.
func OpenStream(ctx context.Context, path string, query []Param) (io.ReadCloser, *web.Response, error) {
	config := settings.From(ctx)
	if config.RuntimeToken == "" {
		return nil, api.Message(http.StatusServiceUnavailable, "The device runtime is not configured."), nil
	}
	values := make([]string, 0, len(query))
	for _, param := range query {
		if param.Value != nil {
			values = append(values, url.QueryEscape(param.Name)+"="+url.QueryEscape(*param.Value))
		}
	}
	if len(values) > 0 {
		path += "?" + strings.Join(values, "&")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, config.RuntimeURL+path, nil)
	if err != nil {
		return nil, nil, err
	}
	request.Header.Set("Authorization", "Bearer "+config.RuntimeToken)
	request.Header.Set("Accept", "text/event-stream")

	response, err := streams.Do(request)
	if err != nil {
		return nil, api.Message(http.StatusServiceUnavailable, "The device runtime is unavailable."), nil
	}
	if status := response.StatusCode; status < 200 || status >= 300 {
		answer, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if status == http.StatusUnprocessableEntity {
			invalid := &api.Invalid{}
			invalid.Add("runtime", messageIn(answer, "The runtime rejected this request."))

			return nil, invalid.Response(), nil
		}

		return nil, api.Message(http.StatusServiceUnavailable, "The device runtime could not complete this request."), nil
	}

	return response.Body, nil, nil
}

// streams opens streams: no time limit on the body, five seconds to connect.
var streams = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
	ResponseHeaderTimeout: 0,
}}
