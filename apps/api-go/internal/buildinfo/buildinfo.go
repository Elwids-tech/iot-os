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
}

type Info struct {
	// Schema is the newest PHP migration's name.
	Schema string `json:"schema"`
	// Contract is the hash of contracts/openapi/openapi.json, as "sha256:<hex>".
	Contract   string      `json:"contract"`
	Operations []Operation `json:"operations"`
}

// Load returns the embedded build information.
var Load = sync.OnceValue(func() Info {
	var info Info
	if err := json.Unmarshal(raw, &info); err != nil {
		panic("internal/buildinfo/buildinfo.json is not valid: run node tooling/api-go/prebuild.mjs (" + err.Error() + ")")
	}

	return info
})
