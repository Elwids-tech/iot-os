// Package help is the Help library of a member's organization (the PHP Help domain:
// HelpCatalog, HelpAccess, HelpRetrieval and HelpController). The approved library ships
// with the release: the files in resources/help are embedded, and the library is checked
// and rendered here once, as HelpCatalog::all does.
package help

import (
	"bytes"
	"errors"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"

	source "app/resources/help"
	"app/support/php"
)

// chunk is one `## ` section of an article.
type chunk struct {
	ID    string
	Title string
	Text  string
	HTML  string
}

// article is an article's metadata, in the order its file writes it, with its sections.
type article struct {
	Slug     string
	Meta     *php.Object
	Contexts []string
	Required []string
	Chunks   []chunk
	Tours    []*Tour
	News     []news
	// Markdown is the body after the metadata, headings included.
	Markdown string
}

// library is the checked catalog: the contexts in their file's order and the articles
// in the order PHP's glob lists their files.
type library struct {
	Contexts *php.Object
	Articles []*article
	bySlug   map[string]*article
	tours    map[string]*Tour
}

var front = regexp.MustCompile(`(?s)\A---\n(.*?)\n---\n(.*)\z`)
var slugPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
var linkPattern = regexp.MustCompile(`\]\(([^)]+)\)`)
var helpLink = regexp.MustCompile(`^/help/([a-z][a-z0-9-]*)(?:#([a-z0-9-]+))?$`)

// capabilityNames are those an article may require (HelpCatalog::all).
var capabilityNames = []string{"devices.view", "devices.manage", "profiles.view", "workflows.view", "workflows.manage", "adapters.manage", "dashboards.share", "reports.view", "reports.create"}

// requiredHeadings every article answers.
var requiredHeadings = []string{"purpose", "before-you-start", "steps", "expected-result", "troubleshooting", "related-guides"}

// contexts reads contexts.json, as HelpCatalog::contexts does.
func contexts(files fs.FS) (*php.Object, error) {
	raw, err := fs.ReadFile(files, "contexts.json")
	if err != nil {
		return nil, err
	}
	decoded, valid := php.Decode(raw)
	object, isObject := php.ObjectOf(decoded)
	if !valid || !isObject {
		return nil, errors.New("help: contexts.json is not a JSON object")
	}

	return object, nil
}

// catalog is HelpCatalog::all, read once.
var catalog = sync.OnceValues(func() (*library, error) { return load(source.Files) })

func load(guides fs.FS) (*library, error) {
	known, err := contexts(guides)
	if err != nil {
		return nil, err
	}
	lib := &library{Contexts: known, bySlug: map[string]*article{}, tours: map[string]*Tour{}}
	files, err := fs.Glob(guides, "*.md")
	if err != nil {
		return nil, err
	}
	for _, name := range files {
		source, err := fs.ReadFile(guides, name)
		if err != nil {
			return nil, err
		}
		matches := front.FindStringSubmatch(string(source))
		if matches == nil {
			return nil, errors.New("Missing help metadata: " + name)
		}
		decoded, valid := php.Decode([]byte(matches[1]))
		meta, isObject := php.ObjectOf(decoded)
		if !valid || !isObject {
			return nil, errors.New("help: invalid metadata: " + name)
		}
		slug, _ := meta.Values["slug"].(string)
		if !slugPattern.MatchString(slug) || lib.bySlug[slug] != nil {
			return nil, errors.New("Invalid or duplicate help slug: " + slug)
		}
		for _, field := range []string{"title", "section", "summary", "contexts", "keywords", "required_capabilities", "revision", "questions"} {
			if _, has := meta.Get(field); !has {
				return nil, errors.New("Missing help " + field + ": " + slug)
			}
		}
		_, titled := meta.Values["title"].(string)
		_, summarised := meta.Values["summary"].(string)
		if revision, isInt := integer(meta.Values["revision"]); !isInt || revision < 1 || !titled || !summarised {
			return nil, errors.New("Invalid help revision/title: " + slug)
		}
		lists := map[string][]string{}
		for _, field := range []string{"contexts", "keywords", "required_capabilities", "questions"} {
			list, isList := strings_(meta.Values[field])
			if !isList {
				return nil, errors.New("Invalid help " + field + ": " + slug)
			}
			lists[field] = list
		}
		chunks, err := sections(matches[2], slug)
		if err != nil {
			return nil, err
		}
		for _, heading := range requiredHeadings {
			found := slices.IndexFunc(chunks, func(c chunk) bool { return c.ID == heading })
			if found < 0 || chunks[found].Text == "" || chunks[found].Text == "0" {
				return nil, errors.New("Missing help heading " + heading + ": " + slug)
			}
		}
		a := &article{Slug: slug, Meta: meta, Contexts: lists["contexts"], Required: lists["required_capabilities"], Chunks: chunks, Markdown: matches[2]}
		if err := lib.guidance(a); err != nil {
			return nil, err
		}
		lib.Articles = append(lib.Articles, a)
		lib.bySlug[slug] = a
	}
	if len(lib.Articles) == 0 {
		return nil, errors.New("Help library is empty.")
	}
	for _, a := range lib.Articles {
		for _, capability := range a.Required {
			if !slices.Contains(capabilityNames, capability) {
				return nil, errors.New("Unknown help capability: " + capability)
			}
		}
		for _, context := range a.Contexts {
			if _, has := known.Get(context); !has {
				return nil, errors.New("Unknown article context: " + context)
			}
		}
		for _, link := range linkPattern.FindAllStringSubmatch(a.Markdown, -1) {
			parts := helpLink.FindStringSubmatch(link[1])
			if parts == nil || lib.bySlug[parts[1]] == nil {
				return nil, errors.New("Invalid help link: " + link[1])
			}
			if parts[2] != "" && !slices.ContainsFunc(lib.bySlug[parts[1]].Chunks, func(c chunk) bool { return c.ID == parts[2] }) {
				return nil, errors.New("Unknown help heading link: " + link[1])
			}
		}
	}
	for _, key := range known.Keys {
		page, _ := php.ObjectOf(known.Values[key])
		var overview string
		if page != nil {
			overview, _ = page.Values["overview"].(string)
		}
		if lib.bySlug[overview] == nil || !slices.Contains(lib.bySlug[overview].Contexts, key) {
			return nil, errors.New("Missing help overview mapping: " + key)
		}
	}
	if err := lib.checkNews(); err != nil {
		return nil, err
	}

	return lib, nil
}

// integer is a JSON number that json_decode reads as an int.
func integer(value php.Value) (int64, bool) {
	whole, isInt := value.(php.Int)

	return int64(whole), isInt
}

// strings_ is a JSON array of text, as `is_array` with every value `is_string` reads it.
func strings_(value php.Value) ([]string, bool) {
	var values []php.Value
	switch value := value.(type) {
	case php.List:
		values = value
	case *php.Object:
		for _, key := range value.Keys {
			values = append(values, value.Values[key])
		}
	default:
		return nil, false
	}
	list := make([]string, 0, len(values))
	for _, item := range values {
		text, isText := item.(string)
		if !isText {
			return nil, false
		}
		list = append(list, text)
	}

	return list, true
}

// sections splits an article's body at its `## ` headings, as
// `/^## ([^\n]+)\n(.*?)(?=^## |\z)/ms` does: text before the first heading belongs to none.
func sections(body, slug string) ([]chunk, error) {
	var starts []int
	for i := 0; i < len(body); i++ {
		if (i == 0 || body[i-1] == '\n') && strings.HasPrefix(body[i:], "## ") {
			starts = append(starts, i)
		}
	}
	var chunks []chunk
	for n, start := range starts {
		end := len(body)
		if n+1 < len(starts) {
			end = starts[n+1]
		}
		line := body[start+3 : end]
		newline := strings.IndexByte(line, '\n')
		if newline <= 0 {
			// A heading with nothing after it on its line, or without a line break, is
			// not a section; the next one may still be.
			continue
		}
		title := line[:newline]
		id := slugOf(title)
		if id == "" || slices.ContainsFunc(chunks, func(c chunk) bool { return c.ID == id }) {
			return nil, errors.New("Invalid or duplicate help heading: " + slug)
		}
		text := strings.Trim(line[newline+1:], " \t\n\r\x00\x0B")
		rendered, err := render(text)
		if err != nil {
			return nil, err
		}
		chunks = append(chunks, chunk{ID: id, Title: title, Text: text, HTML: rendered})
	}

	return chunks, nil
}

// slugOf is Str::slug for the library's headings: underscores become dashes, `@`
// becomes "at", anything but letters, digits, spaces and dashes goes, and runs of
// spaces and dashes become one dash.
func slugOf(title string) string {
	title = strings.ReplaceAll(title, "_", "-")
	title = strings.ReplaceAll(title, "@", "-at-")
	var kept strings.Builder
	for _, c := range strings.ToLower(title) {
		if c == '-' || unicode.IsLetter(c) || unicode.IsNumber(c) || unicode.IsSpace(c) {
			kept.WriteRune(c)
		}
	}
	var slug strings.Builder
	dash := false
	for _, c := range kept.String() {
		if c == '-' || unicode.IsSpace(c) {
			dash = true

			continue
		}
		if dash {
			slug.WriteByte('-')
			dash = false
		}
		slug.WriteRune(c)
	}
	if dash && slug.Len() > 0 {
		slug.WriteByte('-')
	}

	return strings.Trim(slug.String(), "-")
}

// markdown is CommonMarkConverter with `html_input: strip` and no unsafe links: raw
// HTML is left out entirely, and goldmark already empties dangerous addresses.
var markdown = goldmark.New(goldmark.WithRendererOptions(
	renderer.WithNodeRenderers(util.Prioritized(stripHTML{}, 0)),
))

type stripHTML struct{}

func (stripHTML) RegisterFuncs(registerer renderer.NodeRendererFuncRegisterer) {
	skip := func(util.BufWriter, []byte, ast.Node, bool) (ast.WalkStatus, error) { return ast.WalkSkipChildren, nil }
	registerer.Register(ast.KindRawHTML, skip)
	registerer.Register(ast.KindHTMLBlock, skip)
}

func render(text string) (string, error) {
	var out bytes.Buffer
	if err := markdown.Convert([]byte(text), &out); err != nil {
		return "", err
	}

	return out.String(), nil
}
