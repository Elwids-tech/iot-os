package tests

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.laravel.com/crypt"
	"go.laravel.com/webtest"

	"app/support/api"
	"app/support/conformance"
)

// The PHP application's own answers are the measure of this one's (spec 041, research
// R11). tooling/api-go/record-examples.php puts a cast of people and organizations in
// the template database, sends the PHP application requests as them, and keeps each
// request with its answer beside the cast. A test sends the same request here and
// compares: the status, the body, the headers a client can act on, and which cookies
// were set.

// Example is one recorded request and what the PHP application answered.
type Example struct {
	Request struct {
		Method  string            `json:"method"`
		Path    string            `json:"path"`
		Body    json.RawMessage   `json:"body"`
		Headers map[string]string `json:"headers"`
	} `json:"request"`
	Response struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Cookies []string          `json:"cookies"`
		Body    json.RawMessage   `json:"body"`
		// KeptSignIn is the "keep me signed in" cookie the answer set, as the browser
		// holds it.
		KeptSignIn string `json:"kept_sign_in"`
		// BodyBase64 is a body that is not text, such as a downloaded image, in base64.
		BodyBase64 string `json:"body_base64"`
		// Zipped says the body is a zip archive, compared by its entries (names, order,
		// contents and times): two compressors write the same files as other bytes.
		Zipped bool `json:"zipped"`
	} `json:"response"`
	// At is the time the request was answered at, when the recording set one.
	At string `json:"at"`
	// Exit is a recorded command's exit status, when it is not 0.
	Exit int `json:"exit"`
	// Runtime is what the PHP application asked the device runtime while answering,
	// and what the fake runtime answered; nil when it asked nothing.
	Runtime *RuntimeExchange `json:"runtime"`
	// Runtimes are the requests, in order, when it asked the runtime more than once.
	Runtimes []RuntimeExchange `json:"runtimes"`
	// Stripe is what the PHP application asked Stripe, in order, and what the fake
	// Stripe answered (tests/feature/stripe_payments_test.go).
	Stripe []StripeExchange `json:"stripe"`
	// Signed is how many seconds before it was sent a Stripe event was signed, when its
	// signature is a real one: the test signs the bytes it sends itself.
	Signed *int64 `json:"signed"`
	// Moments are the places in the body (dotted paths) that hold the time the request
	// was answered: they must hold a time in either answer, not the same one.
	Moments []string `json:"moments"`
	// Generated are the places in the body (dotted paths) that hold a UUID made while
	// answering: they must hold one in either answer, not the same one.
	Generated []string `json:"generated"`
	// Numbered are the places in the body (dotted paths) that hold an id a sequence
	// made while answering: they must hold a whole number in either answer.
	Numbered []string `json:"numbered"`
	// Unordered are the lists of the body (keys, or dotted paths) that come in no order.
	Unordered []string `json:"unordered"`
	// Sealed are the places in the body (dotted paths) that hold text encrypted with the
	// application key: they must hold the same text once opened.
	Sealed []string `json:"sealed"`
	// Patterned are the places in the body (dotted paths) that hold a secret made while
	// answering, each with the pattern it must match in either answer.
	Patterned map[string]string `json:"patterned"`
}

// StripeExchange is one request to Stripe, its parameters form-encoded as stripe-php
// writes them, and its answer; a status of 0 is no answer at all.
type StripeExchange struct {
	Method string  `json:"method"`
	Path   string  `json:"path"`
	Params string  `json:"params"`
	Key    *string `json:"key"`
	Status int     `json:"status"`
	Body   string  `json:"body"`
}

// RuntimeExchange is one request to the device runtime and its answer.
type RuntimeExchange struct {
	Request struct {
		Method  string             `json:"method"`
		Path    string             `json:"path"`
		Query   map[string]string  `json:"query"`
		Headers map[string]*string `json:"headers"`
		// Body is what a request that is not a read sent, as JSON.
		Body json.RawMessage `json:"body"`
		// Generated are the places in the body (dotted paths) that hold a UUID made while
		// answering, so two bodies made at different times compare equal.
		Generated []string `json:"generated"`
		// GeneratedWithin are the places in the body (dotted paths) whose text holds a
		// UUID made while answering, as the result of a tool shown to the provider holds
		// the proposal the tool made.
		GeneratedWithin []string `json:"generated_within"`
		// Moments are the places in the body that hold the time the request was made.
		Moments []string `json:"moments"`
		// Unordered are the lists of the body (dotted paths) that come in no order.
		Unordered []string `json:"unordered"`
		// Patterned are the places in the body that hold a secret made while answering
		// (a password, a generated signing secret), each with the pattern it must match.
		Patterned map[string]string `json:"patterned"`
	} `json:"request"`
	Response struct {
		Status int    `json:"status"`
		Body   string `json:"body"`
		Refuse bool   `json:"refuse"`
		// Headers are the answer's headers besides its JSON content type, such as a
		// provider's Retry-After.
		Headers map[string]string `json:"headers"`
	} `json:"response"`
}

// The cast's password, and the page their browsers are on.
const (
	CastPassword = "password"
	Origin       = "http://localhost:5173"
)

var examples struct {
	sync.Once
	byName map[string]Example
	err    error
}

// Recorded returns a recorded example by name.
func Recorded(t testing.TB, name string) Example {
	t.Helper()
	admin := AdminURL(t)
	examples.Do(func() {
		ctx := context.Background()
		conn, err := pgx.Connect(ctx, admin)
		if err != nil {
			examples.err = err

			return
		}
		defer conn.Close(ctx)
		rows, err := conn.Query(ctx, "select name, example from api_go_test.examples")
		if err != nil {
			examples.err = err

			return
		}
		examples.byName = map[string]Example{}
		for rows.Next() {
			var name string
			var raw []byte
			var example Example
			if examples.err = rows.Scan(&name, &raw); examples.err == nil {
				examples.err = json.Unmarshal(raw, &example)
			}
			if examples.err != nil {
				return
			}
			examples.byName[name] = example
		}
		examples.err = rows.Err()
	})
	if examples.err != nil {
		t.Fatalf("reading the recorded examples: %v", examples.err)
	}
	example, ok := examples.byName[name]
	if !ok {
		t.Fatalf("no recorded example %q: see tooling/api-go/record-examples.php", name)
	}

	return example
}

// Browser is one browser on the portal's page: it keeps the cookies it is given and
// sends the anti-forgery token back, as the portal does.
type Browser struct {
	t      testing.TB
	client *webtest.Client
	// Address is where its requests come from; sign-in tries are counted per address.
	Address string
	// Host is the API host its requests go to: the one the recorded requests went to,
	// which answers carry in their links.
	Host string
	// SendToken is whether it sends the anti-forgery token back.
	SendToken bool
	// Runtime is the fake device runtime the application asks, if it has one.
	Runtime *Runtime
	// Rewrite replaces text in a recorded path before it is sent: a UUID the PHP
	// application made, by the one this application made in its place.
	Rewrite map[string]string
	// Learn adds to Rewrite every UUID an answer holds where the recorded answer holds
	// another, so later requests name what this application made.
	Learn bool
	// Clock sets this application's clock to an example's time before it is sent.
	Clock func(at time.Time)
	// Amend, when set, changes a recorded answer's body before it is compared: where
	// this build answers more than the PHP application on purpose (ADR-060), such as
	// the agent tools only it runs.
	Amend func(name string, body []byte) []byte
	token string
}

var browsers struct {
	sync.Mutex
	opened int
}

// NewBrowser opens a browser with no cookies, at an address of its own.
func NewBrowser(t testing.TB, client *webtest.Client) *Browser {
	browsers.Lock()
	browsers.opened++
	address := "198.51.100." + strconv.Itoa(browsers.opened%250+1)
	browsers.Unlock()

	return &Browser{t: t, client: client.NewBrowser(), Address: address, Host: "localhost", SendToken: true}
}

// Send sends a request from the browser. A nil header set is the portal's: its page
// as Origin.
func (b *Browser) Send(method, path string, body any, headers map[string]string) *webtest.Response {
	b.t.Helper()
	if headers == nil {
		headers = map[string]string{"Origin": Origin}
	}
	var content []byte
	if raw, isRaw := body.(json.RawMessage); isRaw {
		if !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			content = raw
		}
	} else if body != nil {
		var err error
		if content, err = json.Marshal(body); err != nil {
			b.t.Fatal(err)
		}
	}

	request := httptest.NewRequest(method, path, bytes.NewReader(content))
	request.Host = b.Host
	request.RemoteAddr = b.Address + ":40000"
	request.Header.Set("Accept", "application/json")
	// The portal's page is on another port than the API, so a browser calls this a
	// request from the same site, not the same origin: the token is what lets it in.
	request.Header.Set("Sec-Fetch-Site", "same-site")
	if content != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		// A host the request was sent to, as the portal's proxy passes an address's on.
		if name == "Host" {
			request.Host = value

			continue
		}
		request.Header.Set(name, value)
	}
	if _, fromPage := headers["Origin"]; fromPage && b.SendToken && b.token != "" {
		request.Header.Set("X-XSRF-TOKEN", b.token)
	}

	res := b.client.Do(request)
	for _, cookie := range (&http.Response{Header: res.Header}).Cookies() {
		if cookie.Name == "XSRF-TOKEN" && cookie.MaxAge >= 0 {
			b.token, _ = url.QueryUnescape(cookie.Value)
		}
	}

	return res
}

// Hold gives the browser a cookie, as if a response had set it.
func (b *Browser) Hold(name, value string) { b.client.SetCookie(name, value) }

// SignIn asks for the anti-forgery cookie and signs the person in, as the portal
// does.
func (b *Browser) SignIn(email string) *webtest.Response {
	b.t.Helper()
	b.Send(http.MethodGet, "/sanctum/csrf-cookie", nil, nil)

	return b.Send(http.MethodPost, "/api/v1/auth/login", map[string]any{"email": email, "password": CastPassword}, nil)
}

// Replay sends a recorded request from the browser and fails the test where this
// application's answer differs from the PHP application's.
func (b *Browser) Replay(name string) *webtest.Response {
	b.t.Helper()
	example := Recorded(b.t, name)
	headers := map[string]string{}
	for header, value := range example.Request.Headers {
		// Send asks for JSON itself; a request that asked for something else says so.
		if header != "Content-Type" && (header != "Accept" || value != "application/json") {
			headers[header] = value
		}
	}
	if b.Runtime != nil {
		exchanges := example.Runtimes
		if example.Runtime != nil {
			exchanges = []RuntimeExchange{*example.Runtime}
		}
		b.Runtime.Expect(name, exchanges)
	}
	if example.At != "" && b.Clock != nil {
		at, err := time.Parse(time.RFC3339, example.At)
		if err != nil {
			b.t.Fatal(err)
		}
		b.Clock(at)
	}
	path, body := example.Request.Path, example.Request.Body
	for recorded, made := range b.Rewrite {
		body = bytes.ReplaceAll(body, []byte(recorded), []byte(made))
	}
	// A form with files is kept as its fields and files, and sent as a browser sends it.
	if kind := example.Request.Headers["Content-Type"]; kind == "multipart/form-data" {
		body, headers["Content-Type"] = multipartOf(b.t, body)
	} else if kind != "" && kind != "application/json" {
		// A form is kept as the text sent, and sent again as it was.
		var form string
		if err := json.Unmarshal(body, &form); err != nil {
			b.t.Fatal(err)
		}
		body, headers["Content-Type"] = json.RawMessage(form), kind
	}
	for recorded, made := range b.Rewrite {
		path = strings.ReplaceAll(path, recorded, made)
	}
	res := b.Send(example.Request.Method, path, body, headers)
	if b.Runtime != nil {
		b.Runtime.Done()
	}
	if b.Learn {
		if b.Rewrite == nil {
			b.Rewrite = map[string]string{}
		}
		var got, recorded any
		if json.Unmarshal([]byte(res.Body), &got) == nil && json.Unmarshal(example.Response.Body, &recorded) == nil {
			learn(recorded, got, b.Rewrite)
		}
	}

	matchesAmended(b.t, name, res, b.Rewrite, b.Amend)

	return res
}

// crossOrigin are the headers that tell a browser whether a page on another origin
// may read the answer.
var crossOrigin = []string{
	"Access-Control-Allow-Origin", "Access-Control-Allow-Credentials", "Access-Control-Allow-Methods",
	"Access-Control-Allow-Headers", "Access-Control-Max-Age", "Access-Control-Expose-Headers",
}

// listed is a comma-separated header as a sorted list of lower-case names.
func listed(value string) []string {
	var names []string
	for _, name := range strings.Split(value, ",") {
		if name = strings.ToLower(strings.TrimSpace(name)); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)

	return names
}

// randomKey is a role key made of a ULID, as Str::ulid writes it in lower case.
var randomKey = regexp.MustCompile(`"key":\s*"custom-[0-9a-hjkmnp-tv-z]{26}"`)

// timed are the headers that count seconds: equal within a few, not to the second.
var timed = []string{"Retry-After", "X-RateLimit-Reset"}

// Matches fails the test where a response differs from a recorded example's, and
// writes down that it matched when it does.
func Matches(t testing.TB, name string, res *webtest.Response) {
	t.Helper()
	matches(t, name, res, nil)
}

// matches is Matches with the recorded UUIDs a browser rewrites read as the ones this
// application made in their place.
func matches(t testing.TB, name string, res *webtest.Response, rewrite map[string]string) {
	t.Helper()
	matchesAmended(t, name, res, rewrite, nil)
}

// matchesAmended is matches with the recorded body changed by amend first, when given.
func matchesAmended(t testing.TB, name string, res *webtest.Response, rewrite map[string]string, amend func(string, []byte) []byte) {
	t.Helper()
	example := Recorded(t, name)
	want := example.Response
	if amend != nil {
		want.Body = amend(name, want.Body)
	}
	failed := false
	differs := func(format string, args ...any) {
		t.Helper()
		failed = true
		t.Errorf("example "+name+": "+format, args...)
	}

	// Bytes that are not text are compared as they are.
	if want.BodyBase64 != "" {
		content, err := base64.StdEncoding.DecodeString(want.BodyBase64)
		if err != nil {
			t.Fatal(err)
		}
		if want.Zipped {
			if problem := sameZip([]byte(res.Body), content); problem != "" {
				differs("the archives differ: %s", problem)
			}
		} else if res.Body != string(content) && bytes.HasPrefix(content, []byte("%PDF")) {
			if problem := SamePDF(t, name, []byte(res.Body), content); problem != "" {
				differs("the documents differ: %s", problem)
			}
		} else if res.Body != string(content) {
			differs("the bytes differ: %d of them, the PHP application sends %d", len(res.Body), len(content))
		}
		want.Body = nil
		res = &webtest.Response{Status: res.Status, Header: res.Header}
	}
	if res.Status != want.Status {
		differs("status %d, the PHP application answers %d\n%s", res.Status, want.Status, res.Body)
	}
	for header, value := range want.Headers {
		got := res.Header.Get(header)
		if slices.Contains(timed, header) {
			if got == "" {
				differs("no %s header", header)
			}

			continue
		}
		if header == "Vary" {
			// A list in no order.
			if got = strings.Join(res.Header.Values(header), ","); !slices.Equal(listed(got), listed(value)) {
				differs("Vary is %q, the PHP application sends %q", got, value)
			}

			continue
		}
		if got != value {
			differs("%s is %q, the PHP application sends %q", header, got, value)
		}
	}
	for _, header := range append([]string{"X-RateLimit-Limit", "X-RateLimit-Remaining", "Retry-After", "X-RateLimit-Reset", "Allow", "Vary"}, crossOrigin...) {
		if _, sent := want.Headers[header]; !sent && res.Header.Get(header) != "" {
			differs("%s is sent (%q), the PHP application sends none", header, res.Header.Get(header))
		}
	}

	var set []string
	for _, cookie := range (&http.Response{Header: res.Header}).Cookies() {
		if !slices.Contains(set, cookie.Name) {
			set = append(set, cookie.Name)
		}
	}
	slices.Sort(set)
	if !slices.Equal(set, want.Cookies) && (len(set) > 0 || len(want.Cookies) > 0) {
		differs("sets the cookies %v, the PHP application sets %v", set, want.Cookies)
	}

	// A body that says how long to wait says it in seconds, like the header.
	body, recorded := res.Body, string(want.Body)
	for made, instead := range rewrite {
		recorded = strings.ReplaceAll(recorded, made, instead)
	}
	if wait, told := want.Headers["Retry-After"]; told && res.Header.Get("Retry-After") != "" {
		body = strings.ReplaceAll(body, " "+res.Header.Get("Retry-After")+" seconds", " N seconds")
		recorded = strings.ReplaceAll(recorded, " "+wait+" seconds", " N seconds")
		// And as a number beside it.
		body = strings.ReplaceAll(body, `"retry_after":`+res.Header.Get("Retry-After"), `"retry_after":"N"`)
		recorded = strings.ReplaceAll(recorded, `"retry_after":`+wait, `"retry_after":"N"`)
	}

	// A role's key is random where the role was made: the same shape is enough.
	body, recorded = randomKey.ReplaceAllString(body, `"key":"custom-*"`), randomKey.ReplaceAllString(recorded, `"key":"custom-*"`)

	// An event stream is text, frame by frame as PHP wrote it, and so are the page a
	// redirect carries and a download that is not JSON.
	if kind := res.Header.Get("Content-Type"); kind != "" && !strings.Contains(kind, "json") {
		var text string
		if len(want.Body) > 0 && string(want.Body) != "null" {
			if err := json.Unmarshal([]byte(recorded), &text); err != nil {
				t.Fatal(err)
			}
		}
		if body != text {
			differs("the text differs.\nthis application:     %q\nthe PHP application:  %q", body, text)
		}
		body, recorded = "", ""
		want.Body = nil
	}

	var got, expected any
	if strings.TrimSpace(body) != "" {
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			differs("the body is not JSON: %s", res.Body)
		}
	}
	if len(want.Body) > 0 {
		if err := json.Unmarshal([]byte(recorded), &expected); err != nil {
			t.Fatal(err)
		}
	}
	for _, moment := range example.Moments {
		if !atMoment(got, moment) {
			differs("%s is not a time: %s", moment, res.Body)
		}
		atMoment(expected, moment)
	}
	for _, place := range example.Generated {
		if !generatedAt(got, place) {
			differs("%s is not a UUID: %s", place, res.Body)
		}
		generatedAt(expected, place)
	}
	for _, place := range example.Numbered {
		if !numberedAt(got, strings.Split(place, ".")) {
			differs("%s is not a whole number: %s", place, res.Body)
		}
		numberedAt(expected, strings.Split(place, "."))
	}
	for _, place := range example.Sealed {
		if !sealedAt(got, place) {
			differs("%s is not sealed with the application key: %s", place, res.Body)
		}
		sealedAt(expected, place)
	}
	for place, pattern := range example.Patterned {
		shape := regexp.MustCompile(pattern)
		matches := func(text string) (string, bool) { return "a secret shaped " + pattern, shape.MatchString(text) }
		if !placed(got, strings.Split(place, "."), matches) {
			differs("%s does not match %s: %s", place, pattern, res.Body)
		}
		placed(expected, strings.Split(place, "."), matches)
	}
	for _, list := range example.Unordered {
		unordered(got, list)
		unordered(expected, list)
	}
	if !reflect.DeepEqual(got, expected) {
		differs("the body differs.\nthis application:     %s\nthe PHP application:  %s", res.Body, want.Body)
	}

	if !failed {
		// The operation is the path's; a query string chooses nothing.
		path, _, _ := strings.Cut(example.Request.Path, "?")
		if id, known := conformance.Operation(example.Request.Method, path); known {
			write(Record{Test: t.Name(), Operation: id, Status: res.Status, Result: "matched", Detail: name})
		}
	}
}

// generatedAt puts a placeholder where a body holds a UUID made while answering. It
// is false when a place holds no UUID.
func generatedAt(body any, path string) bool {
	return placed(body, strings.Split(path, "."), func(text string) (string, bool) { return "a UUID", api.IsUUID(text) })
}

// orderedUUID is a version 7 UUID, as Laravel makes for a model's key; the fixtures'
// own UUIDs are version 4.
var orderedUUID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`)

// generatedWithin puts a placeholder for each UUID made while answering in the text a
// place holds. It is false when the text holds none.
func generatedWithin(body any, path string) bool {
	return placed(body, strings.Split(path, "."), func(text string) (string, bool) {
		replaced := orderedUUID.ReplaceAllString(text, "<a UUID>")

		return replaced, replaced != text
	})
}

// sealedAt puts what a place holds, opened with the application key both applications
// are given, where the body holds it sealed. It is false when a place holds nothing the
// key opens.
func sealedAt(body any, path string) bool {
	return placed(body, strings.Split(path, "."), func(text string) (string, bool) {
		plain, err := applicationKey().DecryptString(text)

		return "sealed " + plain, err == nil
	})
}

// applicationKey is the encrypter for the APP_KEY the tests and the recorder share.
var applicationKey = sync.OnceValue(func() *crypt.Encrypter {
	encrypter, err := crypt.New(AppKey, crypt.AES256CBC)
	if err != nil {
		panic(err)
	}

	return encrypter
})

// atMoment puts a placeholder where a body holds the time it was answered, so two
// answers given at different times compare equal. It is false when a place holds
// no time in Laravel's JSON form.
func atMoment(body any, path string) bool {
	return placed(body, strings.Split(path, "."), func(text string) (string, bool) {
		// Laravel's serialized dates, or a resource's toIso8601String.
		_, serialized := time.Parse("2006-01-02T15:04:05.000000Z", text)
		_, iso := time.Parse("2006-01-02T15:04:05-07:00", text)
		// Or toIso8601ZuluString.
		_, zulu := time.Parse("2006-01-02T15:04:05Z", text)
		// Or PostgreSQL's own text, where a model keeps no cast for the column.
		_, stored := time.Parse("2006-01-02 15:04:05-07", text)

		return "a moment", serialized == nil || iso == nil || stored == nil || (zulu == nil && strings.HasSuffix(text, "Z"))
	})
}

// placed replaces the text at a dotted path, where `*` is every item of a list. It is
// false when the path leads nowhere or a place holds something else.
func placed(body any, keys []string, replace func(text string) (string, bool)) bool {
	if index, err := strconv.Atoi(keys[0]); err == nil {
		items, ok := body.([]any)
		if !ok || index < 0 || index >= len(items) {
			return false
		}
		if len(keys) > 1 {
			return placed(items[index], keys[1:], replace)
		}
		text, ok := items[index].(string)
		if !ok {
			return false
		}
		placeholder, fits := replace(text)
		if fits {
			items[index] = placeholder
		}

		return fits
	}
	if keys[0] == "*" {
		items, ok := body.([]any)
		if !ok {
			return false
		}
		for _, item := range items {
			if !placed(item, keys[1:], replace) {
				return false
			}
		}

		return true
	}
	object, ok := body.(map[string]any)
	if !ok {
		return false
	}
	if len(keys) > 1 {
		return placed(object[keys[0]], keys[1:], replace)
	}
	text, ok := object[keys[0]].(string)
	if !ok {
		return false
	}
	placeholder, fits := replace(text)
	if fits {
		object[keys[0]] = placeholder
	}

	return fits
}

// numberedAt puts a placeholder where a body holds an id a sequence made, where `*` is
// every item of a list. It is false when a place holds no whole number.
func numberedAt(body any, keys []string) bool {
	if items, ok := body.([]any); ok {
		if keys[0] == "*" {
			for _, item := range items {
				if !numberedAt(item, keys[1:]) {
					return false
				}
			}

			return true
		}
		index, err := strconv.Atoi(keys[0])
		if err != nil || index < 0 || index >= len(items) {
			return false
		}
		if len(keys) > 1 {
			return numberedAt(items[index], keys[1:])
		}
		number, ok := items[index].(float64)
		if !ok || number != float64(int64(number)) {
			return false
		}
		items[index] = "an id"

		return true
	}
	object, ok := body.(map[string]any)
	if !ok {
		return false
	}
	if len(keys) > 1 {
		return numberedAt(object[keys[0]], keys[1:])
	}
	number, ok := object[keys[0]].(float64)
	if !ok || number != float64(int64(number)) {
		return false
	}
	object[keys[0]] = "an id"

	return true
}

// unordered sorts the list under a key of the body, or under a dotted path to one
// (`data.1.assignments`), so two answers that list the same things in another order
// compare equal.
func unordered(body any, key string) {
	path := strings.Split(key, ".")
	for _, step := range path[:len(path)-1] {
		switch parent := body.(type) {
		case map[string]any:
			body = parent[step]
		case []any:
			index, err := strconv.Atoi(step)
			if err != nil || index < 0 || index >= len(parent) {
				return
			}
			body = parent[index]
		default:
			return
		}
	}
	object, ok := body.(map[string]any)
	if !ok {
		return
	}
	items, ok := object[path[len(path)-1]].([]any)
	if !ok {
		return
	}
	slices.SortFunc(items, func(a, b any) int {
		first, _ := json.Marshal(a)
		second, _ := json.Marshal(b)

		return bytes.Compare(first, second)
	})
}

// multipartOf is a recorded form with files as a browser sends it: the fields in
// order, then the files.
func multipartOf(t testing.TB, recorded json.RawMessage) (json.RawMessage, string) {
	t.Helper()
	var form struct {
		Fields [][2]string `json:"fields"`
		Files  []struct {
			Field   string `json:"field"`
			Name    string `json:"name"`
			Content string `json:"content"`
		} `json:"files"`
	}
	if err := json.Unmarshal(recorded, &form); err != nil {
		t.Fatal(err)
	}
	var written bytes.Buffer
	writer := multipart.NewWriter(&written)
	for _, field := range form.Fields {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range form.Files {
		content, err := base64.StdEncoding.DecodeString(file.Content)
		if err != nil {
			t.Fatal(err)
		}
		part, err := writer.CreateFormFile(file.Field, file.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	return written.Bytes(), writer.FormDataContentType()
}

// learn pairs the UUIDs of a recorded answer with this application's at the same
// places, the timeline's `m-<uuid>` keys included.
func learn(recorded, got any, rewrite map[string]string) {
	switch recorded := recorded.(type) {
	case map[string]any:
		if other, isMap := got.(map[string]any); isMap {
			for key, value := range recorded {
				learn(value, other[key], rewrite)
			}
		}
	case []any:
		if other, isList := got.([]any); isList {
			for i := range min(len(recorded), len(other)) {
				learn(recorded[i], other[i], rewrite)
			}
		}
	case string:
		other, isText := got.(string)
		if !isText || other == recorded {
			return
		}
		was, made := strings.TrimPrefix(recorded, "m-"), strings.TrimPrefix(other, "m-")
		if _, known := rewrite[was]; !known && api.IsUUID(was) && api.IsUUID(made) {
			rewrite[was] = made
		}
	}
}

// sameZip says how two zip archives differ in their entries, or "".
func sameZip(got, want []byte) string {
	read := func(archive []byte) ([]string, error) {
		reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, err
		}
		var entries []string
		for _, f := range reader.File {
			opened, err := f.Open()
			if err != nil {
				return nil, err
			}
			content, err := io.ReadAll(opened)
			opened.Close()
			if err != nil {
				return nil, err
			}
			entries = append(entries, fmt.Sprintf("%s at %d/%d:\n%s", f.Name, f.ModifiedDate, f.ModifiedTime, content))
		}

		return entries, nil
	}
	mine, err := read(got)
	if err != nil {
		return "this application's is no zip: " + err.Error()
	}
	theirs, err := read(want)
	if err != nil {
		return "the PHP application's is no zip: " + err.Error()
	}
	if len(mine) != len(theirs) {
		return fmt.Sprintf("%d entries, the PHP application's %d", len(mine), len(theirs))
	}
	for i := range mine {
		if mine[i] != theirs[i] {
			return fmt.Sprintf("entry %d:\n%s\nthe PHP application's:\n%s", i, mine[i], theirs[i])
		}
	}

	return ""
}
