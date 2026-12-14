package input

import (
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/web"

	"app/support/php"
	"app/support/rules"
)

// uploadsLimit is the PHP image's post_max_size.
const uploadsLimit = 26 << 20

// Uploads marks a route whose handler reads a form with files itself, as PHP does,
// field names with brackets included. UnreadUploads acts on the mark.
func Uploads(r *web.Request, next web.Next) *web.Response {
	return next(r)
}

// uploadsMark is the name Uploads goes by in a route's middleware.
var uploadsMark = (web.Stack{web.MiddlewareFunc(Uploads)}).Names()[0]

// LargeJSON marks a route that takes a JSON document of any number of fields, as PHP
// does: its max_input_vars counts form fields only. (The body may be as large as on any
// route: api.PostSize.) UnreadUploads lifts the field limit before the session stack's
// CSRF check reads the body: a handler lifting it would be too late for the portal.
func LargeJSON(r *web.Request, next web.Next) *web.Response {
	return next(r)
}

// largeMark is the name LargeJSON goes by in a route's middleware.
var largeMark = (web.Stack{web.MiddlewareFunc(LargeJSON)}).Names()[0]

// UnreadUploads leaves the body of a route marked with Uploads unread, with room for
// its files. It comes first in the API stack: the session stack's CSRF check reads
// the body before a route's own middleware runs.
type UnreadUploads struct{}

// Handle leaves a marked route's body for its handler.
func (UnreadUploads) Handle(r *web.Request, next web.Next) *web.Response {
	route := r.Route()
	if slices.Contains(route.Middleware, largeMark) {
		limits := r.Limits()
		limits.Fields = web.NoLimit
		r.SetLimits(limits)
	}
	if !slices.Contains(route.Middleware, uploadsMark) {
		return next(r)
	}
	route.Standard = true
	r.SetRoute(route)
	limits := r.Limits()
	limits.Uploads = uploadsLimit
	r.SetLimits(limits)

	return next(r)
}

// Form is a request's fields as a PHP controller validates them (`$request->all()`):
// a multipart form's text, trimmed, with its files beside it as uploads, field names
// with brackets included; or a JSON body.
func Form(r *web.Request) *php.Object {
	kind, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind == "application/x-www-form-urlencoded" {
		return urlencoded(r)
	}
	if kind != "multipart/form-data" {
		return JSON(r)
	}
	text, files := php.NewObject(), php.NewObject()
	reader := multipart.NewReader(r.Body, params["boundary"])
	for {
		part, err := reader.NextRawPart()
		if err != nil {
			break
		}
		_, disposition, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		name := disposition["name"]
		content, err := io.ReadAll(part)
		if err != nil {
			break
		}
		if filename, isFile := disposition["filename"]; isFile {
			var value php.Value
			if filename != "" {
				value = &rules.Upload{Name: filename, Content: content}
			}
			place(files, name, value)

			continue
		}
		place(text, name, Trimmed(string(content)))
	}
	merge(text, files)

	return text
}

// urlencoded is a browser's posted form as PHP parses it, in the order it was sent,
// trimmed, bracketed names placed as PHP places them.
func urlencoded(r *web.Request) *php.Object {
	fields := php.NewObject()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return fields
	}
	for _, pair := range strings.Split(string(body), "&") {
		if pair == "" {
			continue
		}
		name, value, _ := strings.Cut(pair, "=")
		name, _ = url.QueryUnescape(name)
		value, _ = url.QueryUnescape(value)
		place(fields, name, Trimmed(value))
	}

	return fields
}

// place sets a form field by its PHP name: `a[b][]` is a's b, appended to.
func place(fields *php.Object, name string, value php.Value) {
	base, rest, nested := strings.Cut(name, "[")
	if !nested || base == "" {
		fields.Set(name, value)

		return
	}
	keys := []string{base}
	for rest != "" {
		key, after, closed := strings.Cut(rest, "]")
		if !closed {
			break
		}
		keys = append(keys, key)
		if !strings.HasPrefix(after, "[") {
			break
		}
		rest = after[1:]
	}
	at := fields
	for i, key := range keys {
		if key == "" {
			key = strconv.Itoa(nextIndex(at))
		}
		if i == len(keys)-1 {
			at.Set(key, value)

			return
		}
		inner, isArray := at.Values[key].(*php.Object)
		if !isArray {
			inner = php.NewObject()
			at.Set(key, inner)
		}
		at = inner
	}
}

func nextIndex(array *php.Object) int {
	next := 0
	for _, key := range array.Keys {
		if n, err := strconv.Atoi(key); err == nil && n >= next {
			next = n + 1
		}
	}

	return next
}

// merge is array_replace_recursive of the files over the text.
func merge(into, from *php.Object) {
	for _, key := range from.Keys {
		inner, isArray := from.Values[key].(*php.Object)
		existing, wasArray := into.Values[key].(*php.Object)
		if isArray && wasArray {
			merge(existing, inner)

			continue
		}
		into.Set(key, from.Values[key])
	}
}
