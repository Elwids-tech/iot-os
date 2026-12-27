// Package stripe is the little of Stripe's API that card payments use (spec 029 US7,
// ADR-037), as the PHP application's stripe-php sends and reads it: form-encoded
// requests, JSON answers, an idempotency key for a charge, errors told apart by their
// status, and the signature on Stripe's events. Only the standard library is used.
package stripe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Version is the API version the PHP application asks for: stripe-php's
// ApiVersion::CURRENT, through Laravel Cashier. The two builds change it together.
const Version = "2026-08-26.dahlia"

// DefaultURL is Stripe's API.
const DefaultURL = "https://api.stripe.com"

// largest is the most of an answer that is read.
const largest = 8 << 20

// transport has stripe-php's timeouts: 30 seconds to connect and 80 for the request. A
// redirect is an answer like any other: the key is never sent on.
var transport = &http.Client{
	Timeout:       80 * time.Second,
	Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: (&net.Dialer{Timeout: 30 * time.Second}).DialContext, TLSHandshakeTimeout: 30 * time.Second, ForceAttemptHTTP2: true, IdleConnTimeout: 90 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Client asks Stripe with one secret key.
type Client struct {
	// Secret is the account's secret key (STRIPE_SECRET).
	Secret string
	// URL is the API's address, without the slash at its end.
	URL string
}

// Object is an object of Stripe's, as decoded; numbers are json.Number.
type Object map[string]any

// Param is one field of a request, in the order Stripe is sent them: a string, a whole
// number, a boolean, nested Params, or a list of any of these.
type Param struct {
	Name  string
	Value any
}

// Params are a request's fields, in order.
type Params []Param

// Error is stripe-php's ApiErrorException: Stripe refused the request, or never
// answered it.
type Error struct {
	// Status is the answer's HTTP status; 0 when no answer came (ApiConnectionException).
	Status int
	// Message is Stripe's, or what went wrong with the connection.
	Message string
	// Body is the answer's `error` object.
	Body Object
	err  error
}

func (e *Error) Error() string {
	if e.Status == 0 {
		return "could not connect to Stripe: " + e.Message
	}

	return fmt.Sprintf("Stripe answered %d: %s", e.Status, e.Message)
}

func (e *Error) Unwrap() error { return e.err }

// Declined is stripe-php's CardException: the card was refused (402).
func (e *Error) Declined() bool { return e.Status == http.StatusPaymentRequired }

// Unsettled tells whether the request may have gone through all the same: no answer, a
// rate limit, an error of Stripe's own, or a conflict (409), which is what a request with
// an idempotency key gets while an earlier one with the key is still being done.
func (e *Error) Unsettled() bool {
	return e.Status == 0 || e.Status == http.StatusConflict || e.Status == http.StatusTooManyRequests || e.Status >= http.StatusInternalServerError
}

// Get reads an object, or a list.
func (c Client) Get(ctx context.Context, path string, params Params) (Object, error) {
	return c.send(ctx, http.MethodGet, path, params, "")
}

// Post creates or changes an object.
func (c Client) Post(ctx context.Context, path string, params Params) (Object, error) {
	return c.send(ctx, http.MethodPost, path, params, "")
}

// PostOnce is Post with an idempotency key: Stripe does a request with the same key
// once, and answers the next with what it did.
func (c Client) PostOnce(ctx context.Context, path string, params Params, key string) (Object, error) {
	return c.send(ctx, http.MethodPost, path, params, key)
}

// Path joins an object's id to a path, escaped: an id is data, never a path.
func Path(prefix, id string, after ...string) string {
	return prefix + "/" + url.PathEscape(id) + strings.Join(after, "")
}

func (c Client) send(ctx context.Context, method, path string, params Params, key string) (Object, error) {
	address, encoded := strings.TrimRight(c.URL, "/")+path, params.Encode()
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader(encoded)
	} else if encoded != "" {
		address += "?" + encoded
	}
	request, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+c.Secret)
	request.Header.Set("Stripe-Version", Version)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "iot-os-api")
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if key != "" {
		request.Header.Set("Idempotency-Key", key)
	}

	response, err := transport.Do(request)
	if err != nil {
		return nil, &Error{Message: connectionProblem(err), err: err}
	}
	defer response.Body.Close()
	content, err := io.ReadAll(io.LimitReader(response.Body, largest))
	if err != nil {
		return nil, &Error{Message: connectionProblem(err), err: err}
	}
	var object Object
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	if err := decoder.Decode(&object); err != nil || object == nil {
		// stripe-php's UnexpectedValueException, which says nothing about a charge.
		return nil, fmt.Errorf("Stripe's answer (%d) is not a JSON object", response.StatusCode)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		details := object.Object("error")
		if details == nil {
			return nil, fmt.Errorf("Stripe's answer (%d) names no error", response.StatusCode)
		}

		return nil, &Error{Status: response.StatusCode, Message: details.Text("message"), Body: details}
	}

	return object, nil
}

// connectionProblem is what went wrong, without the address asked: a search names a
// payment in it.
func connectionProblem(err error) string {
	var wrapped *url.Error
	if errors.As(err, &wrapped) {
		err = wrapped.Err
	}

	return err.Error()
}

// Encode writes the fields as stripe-php does: `a[b][0]=c`, with the brackets as they
// are and a list by its indexes.
func (p Params) Encode() string {
	var pieces []string
	add := func(name, value string) { pieces = append(pieces, escape(name)+"="+escape(value)) }
	var flatten func(name string, value any)
	flatten = func(name string, value any) {
		switch value := value.(type) {
		case Params:
			for _, param := range value {
				flatten(name+"["+param.Name+"]", param.Value)
			}
		case []any:
			for i, item := range value {
				flatten(name+"["+strconv.Itoa(i)+"]", item)
			}
		case string:
			add(name, value)
		case bool:
			add(name, strconv.FormatBool(value))
		case int:
			add(name, strconv.Itoa(value))
		case int64:
			add(name, strconv.FormatInt(value, 10))
		default:
			panic(fmt.Sprintf("stripe: the field %s holds a %T", name, value))
		}
	}
	for _, param := range p {
		flatten(param.Name, param.Value)
	}

	return strings.Join(pieces, "&")
}

func escape(text string) string {
	return strings.NewReplacer("%5B", "[", "%5D", "]").Replace(url.QueryEscape(text))
}

// Object is a nested object, or nil when the field is absent or something else.
func (o Object) Object(name string) Object {
	nested, _ := o[name].(map[string]any)

	return nested
}

// Objects are the objects of a list.
func (o Object) Objects(name string) []Object {
	list, _ := o[name].([]any)
	objects := make([]Object, 0, len(list))
	for _, item := range list {
		if object, ok := item.(map[string]any); ok {
			objects = append(objects, object)
		}
	}

	return objects
}

// Text is a text field, or empty.
func (o Object) Text(name string) string {
	text, _ := o[name].(string)

	return text
}

// Whole is PHP's `(int) ($object[$name] ?? 0)` of a number or its text (Stripe keeps
// metadata as text); ok is false when the field is absent or null.
func (o Object) Whole(name string) (value int64, ok bool) {
	var text string
	switch field := o[name].(type) {
	case nil:
		return 0, false
	case json.Number:
		text = field.String()
	case string:
		text = field
	default:
		return 0, true
	}
	if whole, err := strconv.ParseInt(text, 10, 64); err == nil {
		return whole, true
	}
	float, _ := strconv.ParseFloat(text, 64)

	return int64(float), true
}
