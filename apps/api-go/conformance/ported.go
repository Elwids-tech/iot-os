// Package ported holds the gate list: the operations of the public contract, and the
// routes outside it, that this build serves (spec 041,
// specs/041-laravel-go-api/data-model.md "Gate list").
//
// An entry is added by the pull request that ports the operation, with the tests that
// prove it, and refreshed by the one that catches it up after its contract changed.
// `node tooling/api-conformance.mjs --hash <id>` prints the hash to write.
package ported

import (
	_ "embed"
	"encoding/json"
	"sync"
)

//go:embed ported.json
var raw []byte

// Entry is one ported operation.
type Entry struct {
	// Contract is the operation's hash when it was ported, or last caught up.
	Contract string `json:"contract"`
	// PortedIn is the pull request that ported it.
	PortedIn string `json:"ported_in"`
}

// List is the gate list, by operationId, or by route id for a route outside the
// contract.
type List struct {
	Version    int              `json:"version"`
	Operations map[string]Entry `json:"operations"`
}

// Load returns the committed gate list.
var Load = sync.OnceValue(func() List {
	var list List
	if err := json.Unmarshal(raw, &list); err != nil {
		panic("conformance/ported.json is not valid: " + err.Error())
	}
	if list.Version != 1 {
		panic("conformance/ported.json has a version this build does not know")
	}

	return list
})
