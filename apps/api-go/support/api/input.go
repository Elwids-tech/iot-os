package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"

	"go.laravel.com/web"
)

// most is how much of a body BrokenJSON looks at; a longer one is left as it came.
const most = 1 << 20

// BrokenJSON reads a JSON body that does not parse as no input at all, as the PHP
// application does: the request is then judged by its rules (a required field is
// missing) and not turned away with the framework's 400.
type BrokenJSON struct{}

func (BrokenJSON) Handle(r *web.Request, next web.Next) *web.Response {
	if r.Body == nil || r.Body == http.NoBody {
		return next(r)
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" && !strings.HasSuffix(mediaType, "+json") {
		return next(r)
	}

	read, err := io.ReadAll(io.LimitReader(r.Body, most+1))
	switch {
	case err != nil || len(read) > most:
		r.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(read), r.Body), r.Body}
	case len(bytes.TrimSpace(read)) > 0 && !json.Valid(read):
		r.Body = http.NoBody
	default:
		r.Body = io.NopCloser(bytes.NewReader(read))
	}

	return next(r)
}
