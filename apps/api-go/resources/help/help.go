// Package help embeds the Help library: one Markdown file per article and contexts.json,
// which says which articles a page of the portal shows. The API checks it when it starts
// and serves it (domain/help); apps/docs publishes the same files.
package help

import "embed"

// Files holds the articles and contexts.json.
//
//go:embed *.md contexts.json
var Files embed.FS
