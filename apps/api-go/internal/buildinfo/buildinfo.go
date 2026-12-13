// Package buildinfo holds what this build knows about the rest of the repository: the
// newest PHP migration it was built for and the public contract's operations.
//
// buildinfo.json is written by tooling/api-go/prebuild.mjs and ignored by git, so a
// build that skipped the step does not compile (spec 041, research R7).
package buildinfo

import (
	_ "embed"
	"encoding/json"
	"sync"
)

//go:embed buildinfo.json
var raw []byte

// Operation is one operation of the public contract.
type Operation struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	// Path is the request path, with the contract's server prefix: /api/v1/...
	Path string `json:"path"`
	// Hash is what the gate list must hold for the operation to be open: it changes
	// when the operation's contract does (tooling/api-go/operation-hash.mjs).
	Hash string `json:"hash"`
}

// Route is one route the PHP application serves outside the public contract
// (contracts/openapi/unlisted-routes.json).
type Route struct {
	// ID is the route's name, or its methods and path when it has none.
	ID      string   `json:"id"`
	Methods []string `json:"methods"`
	Path    string   `json:"path"`
	// Rest names the parameters that take the rest of the path, as `storage/{path}`
	// does in the PHP application.
	Rest []string `json:"rest"`
	Hash string   `json:"hash"`
}

type Info struct {
	// Schema is the newest PHP migration's name.
	Schema string `json:"schema"`
	// Contract is the hash of contracts/openapi/openapi.json, as "sha256:<hex>".
	Contract   string      `json:"contract"`
	Operations []Operation `json:"operations"`
	Unlisted   []Route     `json:"unlisted"`
	Help       Help        `json:"help"`
	// Units is contracts/units/v1/units.json as written.
	Units string `json:"units"`
	// Laravel is the PHP application's framework version (`app()->version()`).
	Laravel string `json:"laravel"`
}

// Help is the Help library as apps/api/resources/help holds it.
type Help struct {
	// Contexts is contexts.json as written.
	Contexts string `json:"contexts"`
	// Articles are the Markdown files in the order PHP's glob lists them.
	Articles []Article `json:"articles"`
}

// Article is one Markdown file of the Help library.
type Article struct {
	File   string `json:"file"`
	Source string `json:"source"`
}

// Load returns the embedded build information.
var Load = sync.OnceValue(func() Info {
	var info Info
	if err := json.Unmarshal(raw, &info); err != nil {
		panic("internal/buildinfo/buildinfo.json is not valid: run node tooling/api-go/prebuild.mjs (" + err.Error() + ")")
	}

	return info
})
