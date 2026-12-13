package adapters

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
	"app/support/rules"
	"app/support/settings"
)

// A data source's settings checked and written out as the PHP application's
// SourceSettings::normalize does (spec 020). Secrets never appear in them.

const reservedPrefix = "iot-os/"

var placeholders = []string{"cursor", "window_start", "window_end", "now", "page_size"}

var refusedHeaders = []string{"authorization", "cookie", "host", "proxy-authorization", "forwarded", "x-forwarded-for", "x-forwarded-host", "x-real-ip",
	"content-length", "transfer-encoding", "connection"}

// headerToken is the rule an HTTP header name is held to.
const headerToken = "regex:/^[A-Za-z0-9!#$%&'*+.^_`|~-]+$/"

var placeholder = regexp.MustCompile(`\{([a-z_]+)\}`)

// unprocessable is an `abort(422, …)`.
func unprocessable(message string) *web.Response {
	return api.Message(http.StatusUnprocessableEntity, message)
}

// sourceSettings is SourceSettings::normalize. The refusal is a 422, of the rules or
// with a message of its own.
func sourceSettings(ctx context.Context, source *php.Object) (php.Value, *web.Response) {
	switch text(get(source, "type")) {
	case "platform", "vendor":
		return mqttSource(source)
	case "webhook":
		return webhookSource(ctx, source)
	case "poll":
		return pollSource(ctx, source)
	case "opcua":
		normalized := php.NewObject()
		normalized.Set("type", "opcua")
		normalized.Set("connection_uuid", text(get(source, "connection_uuid")))
		var points php.Value
		if rules.IsArray(get(source, "point_map")) {
			points = get(source, "point_map")
		}
		normalized.Set("point_map", points)

		return normalized, nil
	}

	return nil, unprocessable("Choose how the adapter receives data.")
}

// nested validates `['source' => $source]` by rules written against it.
func nested(source *php.Object, written [][2]string) *web.Response {
	fields := php.NewObject()
	fields.Set("source", php.Array(source))
	if invalid := rules.Validate(fields, written); invalid.Any() {
		return invalid.Response()
	}

	return nil
}

// parsedURL is what PHP's parse_url finds in an address, as far as these checks read it.
type parsedURL struct {
	scheme, host, path            string
	user, query, fragment, parsed bool
}

func parseURL(address string) parsedURL {
	found, err := url.Parse(address)
	if err != nil {
		return parsedURL{}
	}
	scheme, _, _ := strings.Cut(address, ":")
	if found.Scheme == "" {
		scheme = ""
	}

	return parsedURL{scheme: scheme, host: found.Hostname(), path: found.EscapedPath(), user: found.User != nil,
		query: found.RawQuery != "" || found.ForceQuery, fragment: strings.Contains(address, "#"), parsed: true}
}

// mqttSource is SourceSettings::mqtt: a platform or vendor broker's topics.
func mqttSource(source *php.Object) (php.Value, *web.Response) {
	if refused := nested(source, [][2]string{{"source", "required|array:type,url,topics"}, {"source.url", "required_if:source.type,vendor|nullable|string|max:500"},
		{"source.topics", "required|array|min:1|max:32"}, {"source.topics.*", "required|string|max:255"}}); refused != nil {
		return nil, refused
	}
	kind := text(get(source, "type"))
	var address php.Value
	if kind == "vendor" {
		address = get(source, "url")
		at := parseURL(text(address))
		if !at.parsed || !slices.Contains([]string{"mqtt", "mqtts", "ssl"}, at.scheme) || at.host == "" || at.user || at.query || at.fragment || (at.path != "" && at.path != "/") {
			return nil, unprocessable("Use an MQTT broker URL without embedded credentials. Enter secrets in the connection fields.")
		}
	}
	topics := php.List{}
	for _, topic := range list(get(source, "topics")) {
		topics = append(topics, topic)
		written := text(topic)
		levels := strings.Split(written, "/")
		if strings.HasPrefix(written, "$") || strings.HasPrefix(written, "spBv1.0/") || strings.HasPrefix(written, reservedPrefix) || levels[0] == "#" || levels[0] == "+" ||
			strings.Contains(written, "\x00") {
			return nil, unprocessable("Choose a scoped manufacturer topic; reserved and broad subscriptions are unavailable.")
		}
		for i, level := range levels {
			if strings.ContainsAny(level, "+#") && level != "+" && (level != "#" || i != len(levels)-1) {
				return nil, unprocessable("MQTT wildcards must occupy a complete topic level.")
			}
		}
	}
	normalized := php.NewObject()
	normalized.Set("type", kind)
	normalized.Set("url", address)
	normalized.Set("topics", topics)

	return normalized, nil
}

// webhookSource is SourceSettings::webhook: how the vendor's deliveries prove who sent them.
func webhookSource(ctx context.Context, source *php.Object) (php.Value, *web.Response) {
	if !webhookAvailable(ctx) {
		return nil, unprocessable("This deployment does not accept webhooks yet. An operator must configure a public ingest address.")
	}
	header := "nullable|string|max:64|" + headerToken
	if refused := nested(source, [][2]string{{"source", "required|array:type,auth"},
		{"source.auth", "required|array:mode,header,scheme,signature_header,encoding,prefix,timestamp_header"}, {"source.auth.mode", "required|in:hmac,header,url"},
		{"source.auth.header", header}, {"source.auth.scheme", "nullable|in:Bearer"}, {"source.auth.signature_header", "required_if:source.auth.mode,hmac|" + header},
		{"source.auth.encoding", "nullable|in:hex,base64"}, {"source.auth.prefix", `nullable|string|max:32|regex:/^[\x21-\x7e]+$/`},
		{"source.auth.timestamp_header", header}}); refused != nil {
		return nil, refused
	}
	given := asObject(get(source, "auth"))
	auth := php.NewObject()
	switch mode := text(get(given, "mode")); mode {
	case "hmac":
		auth.Set("mode", "hmac")
		auth.Set("signature_header", strings.ToLower(text(get(given, "signature_header"))))
		auth.Set("encoding", or(get(given, "encoding"), "hex"))
		auth.Set("prefix", get(given, "prefix"))
		var timestamp php.Value
		if value := get(given, "timestamp_header"); value != nil {
			timestamp = strings.ToLower(text(value))
		}
		auth.Set("timestamp_header", timestamp)
	case "header":
		auth.Set("mode", "header")
		auth.Set("header", strings.ToLower(text(or(get(given, "header"), "authorization"))))
		var scheme php.Value = "Bearer"
		if value, sent := given.Get("scheme"); sent {
			scheme = value
		}
		auth.Set("scheme", scheme)
	default:
		auth.Set("mode", mode)
	}
	normalized := php.NewObject()
	normalized.Set("type", "webhook")
	normalized.Set("auth", auth)

	return normalized, nil
}

// publiclyReachable is FILTER_VALIDATE_IP with FILTER_FLAG_NO_PRIV_RANGE and
// FILTER_FLAG_NO_RES_RANGE: an address in no private or reserved range.
func publiclyReachable(address netip.Addr) bool {
	address = address.Unmap()
	if address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() || address.IsUnspecified() || address.IsMulticast() {
		return false
	}
	for _, reserved := range []string{"0.0.0.0/8", "240.0.0.0/4", "100.64.0.0/10", "192.0.0.0/24"} {
		if netip.MustParsePrefix(reserved).Contains(address) {
			return false
		}
	}

	return true
}

// pollSource is SourceSettings::poll: the vendor API a polling source asks.
func pollSource(ctx context.Context, source *php.Object) (php.Value, *web.Response) {
	pair := "array|max:20"
	if refused := nested(source, [][2]string{
		{"source", "required|array:type,request,credentials,time_format,interval_seconds,page,records,cursor,initial_lookback_seconds"},
		{"source.request", "required|array:method,url,query,headers,body"}, {"source.request.method", "required|in:GET,POST"}, {"source.request.url", "required|string|max:2000"},
		{"source.request.query", "sometimes|" + pair}, {"source.request.query.*", "array:name,value"}, {"source.request.query.*.name", "required|string|max:128"},
		{"source.request.query.*.value", "present|nullable|string|max:1000"},
		{"source.request.headers", "sometimes|" + pair}, {"source.request.headers.*", "array:name,value"}, {"source.request.headers.*.name", "required|string|max:128|" + headerToken},
		{"source.request.headers.*.value", "present|nullable|string|max:1000"},
		{"source.request.body", "nullable|string|max:16384"},
		{"source.credentials", "sometimes|array:placement,name"}, {"source.credentials.placement", "required_with:source.credentials|in:none,header,query,bearer,basic"},
		{"source.credentials.name", "nullable|string|max:128"},
		{"source.time_format", "sometimes|in:iso,epoch_s,epoch_ms"}, {"source.interval_seconds", "sometimes|integer|min:60|max:86400"},
		{"source.page", "sometimes|array:size,size_param,more,max_pages"}, {"source.page.size", "nullable|integer|min:1|max:5000"},
		{"source.page.size_param", "nullable|string|max:128"}, {"source.page.more", "nullable|in:full_page,token,none"}, {"source.page.max_pages", "nullable|integer|min:1|max:100"},
		{"source.records", "present|nullable|string|max:500"}, {"source.cursor", "required|array:kind,pointer,lag_seconds"},
		{"source.cursor.kind", "required|in:timestamp,token,window"}, {"source.cursor.pointer", "nullable|string|max:500"},
		{"source.cursor.lag_seconds", "nullable|integer|min:0|max:3600"},
		{"source.initial_lookback_seconds", "sometimes|integer|min:60|max:2592000"},
	}); refused != nil {
		return nil, refused
	}
	request := asObject(get(source, "request"))
	address := text(get(request, "url"))
	at := parseURL(address)
	private := settings.From(ctx).AdapterPrivateEndpoints
	if !at.parsed || at.host == "" || (at.scheme != "https" && (!private || at.scheme != "http")) {
		return nil, unprocessable("Use an HTTPS URL for the vendor API.")
	}
	if at.user {
		return nil, unprocessable("Remove credentials from the URL. Enter them in the credentials fields.")
	}
	if at.fragment || strings.ContainsAny(address, "{}") {
		return nil, unprocessable("Put placeholders in query parameters, not in the URL.")
	}
	host := strings.Trim(at.host, "[]")
	if ip, err := netip.ParseAddr(host); !private && err == nil && ip.Zone() == "" && !publiclyReachable(ip) {
		return nil, unprocessable("The vendor API must be publicly reachable.")
	}
	if !private && slices.Contains([]string{"localhost", "localhost.localdomain"}, strings.ToLower(host)) {
		return nil, unprocessable("The vendor API must be publicly reachable.")
	}
	query, headers := list(get(request, "query")), list(get(request, "headers"))
	var texts []string
	for _, item := range append(append(php.List{}, query...), headers...) {
		texts = append(texts, text(get(item, "value")))
	}
	texts = append(texts, text(get(request, "body")))
	known := make([]string, len(placeholders))
	for i, name := range placeholders {
		known[i] = "{" + name + "}"
	}
	for _, written := range texts {
		for _, match := range placeholder.FindAllStringSubmatch(written, -1) {
			if !slices.Contains(placeholders, match[1]) {
				return nil, unprocessable("Unknown placeholder {" + match[1] + "}. Use " + strings.Join(known, ", ") + ".")
			}
		}
	}
	for _, item := range headers {
		if name := text(get(item, "name")); slices.Contains(refusedHeaders, strings.ToLower(name)) {
			return nil, unprocessable("The " + name + " header is set by the platform. Choose a credential placement instead.")
		}
	}
	method := text(get(request, "method"))
	body := get(request, "body")
	if filled(body) && method != "POST" {
		return nil, unprocessable("Only POST requests have a body.")
	}
	if filled(body) {
		probe := text(body)
		for _, name := range known {
			probe = strings.ReplaceAll(probe, name, "0")
		}
		if !json.Valid([]byte(probe)) {
			return nil, unprocessable("The body template must be JSON.")
		}
	}
	credentials := asObject(get(source, "credentials"))
	placement := text(or(get(credentials, "placement"), "none"))
	if (placement == "header" || placement == "query") && !filled(get(credentials, "name")) {
		return nil, unprocessable("Name the header or query parameter that carries the API key.")
	}
	page := asObject(get(source, "page"))
	size := get(page, "size")
	var more php.Value = get(page, "more")
	if more == nil {
		more = "none"
		if rules.Truthy(size) {
			more = "full_page"
		}
	}
	cursor := asObject(get(source, "cursor"))
	kind := text(get(cursor, "kind"))
	switch {
	case more == "full_page" && !rules.Truthy(size):
		return nil, unprocessable("Set a page size to fetch more pages when a page is full.")
	case kind == "window" && more == "full_page":
		return nil, unprocessable("Time windows page with a next-page token or not at all.")
	case more == "token" && kind != "token":
		return nil, unprocessable("Paging by token needs a next-page token cursor.")
	case kind != "window" && !filled(get(cursor, "pointer")):
		return nil, unprocessable("Choose where the response gives the next cursor.")
	}
	for _, pointer := range []php.Value{or(get(source, "records"), ""), or(get(cursor, "pointer"), "")} {
		if written := text(pointer); written != "" && !strings.HasPrefix(written, "/") {
			return nil, unprocessable("JSON Pointers start with /, for example /data.")
		}
	}
	pairs := func(items php.List) php.List {
		out := php.List{}
		for _, item := range items {
			one := php.NewObject()
			one.Set("name", get(item, "name"))
			one.Set("value", text(get(item, "value")))
			out = append(out, one)
		}

		return out
	}

	written := php.NewObject()
	written.Set("method", get(request, "method"))
	written.Set("url", get(request, "url"))
	written.Set("query", pairs(query))
	written.Set("headers", pairs(headers))
	if method == "POST" {
		written.Set("body", body)
	} else {
		written.Set("body", nil)
	}
	placed := php.NewObject()
	placed.Set("placement", placement)
	if placement == "header" || placement == "query" {
		placed.Set("name", get(credentials, "name"))
	} else {
		placed.Set("name", nil)
	}
	paged := php.NewObject()
	paged.Set("size", size)
	if rules.Truthy(size) {
		paged.Set("size_param", get(page, "size_param"))
	} else {
		paged.Set("size_param", nil)
	}
	paged.Set("more", more)
	paged.Set("max_pages", or(get(page, "max_pages"), php.Int(20)))
	next := php.NewObject()
	next.Set("kind", kind)
	if kind == "window" {
		next.Set("pointer", nil)
		next.Set("lag_seconds", or(get(cursor, "lag_seconds"), php.Int(0)))
	} else {
		next.Set("pointer", get(cursor, "pointer"))
		next.Set("lag_seconds", nil)
	}

	normalized := php.NewObject()
	normalized.Set("type", "poll")
	normalized.Set("request", written)
	normalized.Set("credentials", placed)
	normalized.Set("time_format", or(get(source, "time_format"), "iso"))
	normalized.Set("interval_seconds", or(get(source, "interval_seconds"), php.Int(300)))
	normalized.Set("page", paged)
	normalized.Set("records", or(get(source, "records"), ""))
	normalized.Set("cursor", next)
	normalized.Set("initial_lookback_seconds", or(get(source, "initial_lookback_seconds"), php.Int(3600)))

	return normalized, nil
}
