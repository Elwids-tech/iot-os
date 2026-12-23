package help

import (
	"strings"
	"testing"
	"testing/fstest"
)

const body = `
## Purpose
A.
## Before you start
B.
## Steps
C.
## Expected result
D.
## Troubleshooting
E.
## Related guides
F.
`

// guides is a library of two guides over two pages, the first with this guidance.
func guides(guidance string) fstest.MapFS {
	guide := func(slug, more string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(`---
{"slug": "` + slug + `", "title": "T", "section": "S", "summary": "S", "contexts": ["` + slug + `"], "keywords": [], "required_capabilities": [], "revision": 1, "questions": []` + more + `}
---` + body)}
	}

	return fstest.MapFS{
		"contexts.json": {Data: []byte(`{"one": {"title": "One", "overview": "one"}, "two": {"title": "Two", "overview": "two"}}`)},
		"one.md":        guide("one", guidance),
		"two.md":        guide("two", ""),
	}
}

func step1(change ...string) string {
	return strings.NewReplacer(change...).Replace(`{"page": "one", "control": "a.b", "text": "Press it.", "done": "click", "required_capabilities": ["dashboards.share"]}`)
}

func tour(steps ...string) string {
	return `, "tours": [{"id": "t.one", "title": "One", "steps": [` + strings.Join(steps, ",") + `]}]`
}

func item(change ...string) string {
	return `, "news": [` + strings.NewReplacer(change...).Replace(`{"id": "n-1", "contexts": ["one"], "title": "New", "text": "What it does.", "until": "2027-03-01"}`) + `]`
}

func TestAGuidesToursAndNewsAreChecked(t *testing.T) {
	visit := step1(`"click"`, `"visit"`)
	for name, guidance := range map[string]string{
		"none": "", "a tour": tour(step1()), "8 steps": tour(strings.Split(strings.Repeat(step1()+"|", 7)+step1(), "|")...),
		"a visit before another page": tour(visit, step1(`"one"`, `"two"`)),
		"news":                        item(),
		"news with a tour":            tour(step1()) + item(`"until"`, `"tour": "t.one", "until"`),
	} {
		if _, err := load(guides(guidance)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, broken := range map[string][2]string{
		"no steps":                {tour(), "1 to 8 steps"},
		"9 steps":                 {tour(strings.Split(strings.Repeat(step1()+"|", 8)+step1(), "|")...), "1 to 8 steps"},
		"an unknown page":         {tour(step1(`"one"`, `"three"`)), "Unknown help page in a tour: three"},
		"an unknown capability":   {tour(step1("dashboards.share", "dashboards.own")), "Unknown help capability: dashboards.own"},
		"another way to end":      {tour(step1(`"click"`, `"type"`)), "click, visit or manual"},
		"a selector as a control": {tour(step1("a.b", "button > a")), "Invalid help step"},
		"no text":                 {tour(step1("Press it.", " ")), "Invalid help step"},
		"an unknown key":          {tour(step1(`"text"`, `"fill": "x", "text"`)), "1 to 8 steps"},
		"a visit that ends":       {tour(visit), "next step on another page"},
		"a visit to the page":     {tour(visit, step1()), "next step on another page"},
		"a repeated tour":         {`, "tours": [` + strings.Repeat(`{"id": "t", "title": "T", "steps": [`+step1()+`]},`, 1) + `{"id": "t", "title": "T", "steps": [` + step1() + `]}]`, "Duplicate help tour: t"},
		"repeated news":           {strings.Replace(item(), `"news": [`, `"news": [`+strings.TrimSuffix(strings.TrimPrefix(item(), `, "news": [`), "]")+",", 1), "Duplicate help news: n-1"},
		"news of an unknown page": {item(`"one"`, `"three"`), "Unknown help page in news: three"},
		"news of no tour":         {item(`"until"`, `"tour": "t.none", "until"`), "Unknown help tour: t.none"},
		"news without an end":     {item("2027-03-01", "soon"), "the day it ends"},
	} {
		if _, err := load(guides(broken[0])); err == nil || !strings.Contains(err.Error(), broken[1]) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
