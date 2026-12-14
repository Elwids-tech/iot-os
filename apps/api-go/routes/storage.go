package routes

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/storage"
	"go.laravel.com/web"

	"app/support/api"
	"app/support/finfo"
	"app/support/settings"
)

// The local disk's signed URLs (`storage.local`, `storage.local.upload`): Laravel's
// ServeFile and ReceiveFile, which serve a file at the URL `temporaryUrl()` signs and
// take one at the URL `temporaryUploadUrl()` signs. Neither has a session.

// servedHeaders are what ServeFile sends with a file.
var servedHeaders = map[string]string{
	// As Symfony writes it.
	"Cache-Control":           "max-age=0, must-revalidate, no-cache, no-store, private",
	"Content-Security-Policy": "default-src 'none'; style-src 'unsafe-inline'; sandbox",
}

// serveFile answers `GET /storage/{path}` (ServeFile).
func serveFile(r *web.Request) *web.Response {
	if uploading(r) || !validRelativeSignature(r) {
		return refused(r)
	}
	path, climbs := normalized(r.PathValue("path"))
	if climbs {
		return abort(r, http.StatusNotFound)
	}
	disk := storage.Use("local")
	if exists, err := disk.Exists(r, path); err != nil || !exists {
		return abort(r, http.StatusNotFound)
	}
	content, err := disk.Get(r, path)
	if err != nil {
		return web.Fail(err)
	}
	kind, err := finfo.MimeType(r, content)
	if err != nil {
		return web.Fail(err)
	}
	// Symfony names the charset of a text type.
	if strings.HasPrefix(kind, "text/") && !strings.Contains(kind, "charset") {
		kind += "; charset=utf-8"
	}
	name := path[strings.LastIndex(path, "/")+1:]
	res := web.Text(string(content)).
		WithHeader("Content-Type", kind).
		WithHeader("Content-Length", strconv.Itoa(len(content))).
		WithHeader("Content-Disposition", api.Disposition("inline", name))
	for header, value := range servedHeaders {
		res = res.WithHeader(header, value)
	}

	return res
}

// receiveFile answers `PUT /storage/{path}` (ReceiveFile): the body becomes the file.
func receiveFile(r *web.Request) *web.Response {
	if !uploading(r) || !validRelativeSignature(r) {
		return refused(r)
	}
	path, climbs := normalized(r.PathValue("path"))
	if climbs {
		return abort(r, http.StatusNotFound)
	}
	content, err := io.ReadAll(r.Body)
	if err != nil {
		return web.Fail(err)
	}
	// The disk does not throw: a file it cannot write is answered as written.
	if err := storage.Use("local").Put(r, path, content); err != nil {
		r.Report(err)
	}

	return web.NoContent()
}

// refused is a URL without a good signature: 404 in production, 403 anywhere else.
func refused(r *web.Request) *web.Response {
	if config.From(r).App.Env == "production" {
		return abort(r, http.StatusNotFound)
	}

	return abort(r, http.StatusForbidden)
}

// uploading is `filter_var($request->query('upload', false), FILTER_VALIDATE_BOOLEAN)`.
func uploading(r *web.Request) bool {
	value, _ := api.Query(r)["upload"].(string)
	switch strings.ToLower(value) {
	case "1", "true", "on", "yes":
		return true
	}

	return false
}

// validRelativeSignature is `$request->hasValidRelativeSignature()`: the path and the
// query without its signature, signed with one of the application's keys, and not
// expired.
func validRelativeSignature(r *web.Request) bool {
	query := api.Query(r)
	signature, isText := query["signature"].(string)
	if !isText {
		return false
	}
	rawPath, rawQuery, _ := strings.Cut(r.RequestURI, "?")
	if rawPath == "" {
		rawPath, rawQuery = r.URL.EscapedPath(), r.URL.RawQuery
	}
	var kept []string
	for _, parameter := range strings.Split(rawQuery, "&") {
		name, _, _ := strings.Cut(parameter, "=")
		if name != "signature" {
			kept = append(kept, parameter)
		}
	}
	path := strings.Trim(rawPath, "/")
	if path == "" {
		path = "/"
	}
	original := strings.TrimRight("/"+path+"?"+strings.Join(kept, "&"), "?")
	correct := false
	for _, key := range settings.From(r).SigningKeys {
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(original))
		if hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(signature)) {
			correct = true
		}
	}

	return correct && notExpired(r, query["expires"])
}

// notExpired is signatureHasNotExpired: no `expires`, or one not before now.
func notExpired(r *web.Request, expires any) bool {
	if expires == nil {
		return true
	}
	written, isText := expires.(string)
	if !isText {
		return false
	}
	if written == "" || written == "0" {
		return true
	}
	now := date.Now(r).Unix()
	if at, err := strconv.ParseFloat(strings.TrimSpace(written), 64); err == nil {
		return !(float64(now) > at)
	}

	// PHP 8 compares a number with a non-numeric string as strings.
	return !(strconv.FormatInt(now, 10) > written)
}

// normalized is Flysystem's WhitespacePathNormalizer: `.` and empty segments dropped,
// `..` taking the one before; a path that climbs above the disk is refused.
func normalized(path string) (string, bool) {
	var segments []string
	for _, segment := range strings.Split(strings.ReplaceAll(path, `\`, "/"), "/") {
		switch segment {
		case "", ".":
		case "..":
			if len(segments) == 0 {
				return "", true
			}
			segments = segments[:len(segments)-1]
		default:
			segments = append(segments, segment)
		}
	}

	return strings.Join(segments, "/"), false
}
