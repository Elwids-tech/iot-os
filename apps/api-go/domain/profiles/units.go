package profiles

import (
	"strings"
	"sync"

	"app/internal/buildinfo"
	"app/support/php"
)

// catalogue is UnitCatalogue: the canonical units of contracts/units/v1/units.json.
// Custom units stay valid; they have no quantity and are never converted.
type catalogue struct {
	quantities php.Value
	units      php.Value
	entries    []unitEntry
}

// unitEntry is one unit: its symbol, quantity and every spelling of it.
type unitEntry struct {
	symbol    string
	quantity  php.Value
	spellings []string
}

// units is the catalogue the build carries.
var units = sync.OnceValue(func() *catalogue {
	decoded, ok := php.Decode([]byte(buildinfo.Load().Units))
	if !ok {
		panic("the unit catalogue in internal/buildinfo/buildinfo.json is not JSON: run node tooling/api-go/prebuild.mjs")
	}
	c := &catalogue{quantities: at(decoded, "quantities"), units: at(decoded, "units")}
	for _, entry := range listOf(c.units) {
		symbol, _ := at(entry, "symbol").(string)
		spellings := []string{symbol}
		for _, alias := range listOf(at(entry, "aliases")) {
			if text, isText := alias.(string); isText {
				spellings = append(spellings, text)
			}
		}
		c.entries = append(c.entries, unitEntry{symbol: symbol, quantity: at(entry, "quantity"), spellings: spellings})
	}

	return c
})

// resolve is UnitCatalogue::resolve: an exact spelling wins; a case-insensitive match
// only when it is unambiguous, so "mw" never guesses between milliwatt and megawatt.
func (c *catalogue) resolve(unit *string) *unitEntry {
	if unit == nil {
		return nil
	}
	trimmed := strings.Trim(*unit, " \t\n\r\x00\x0B")
	if trimmed == "" {
		return nil
	}
	folded := map[string]*unitEntry{}
	order := []string{}
	for i := range c.entries {
		entry := &c.entries[i]
		for _, spelling := range entry.spellings {
			if spelling == trimmed {
				return entry
			}
		}
		for _, spelling := range entry.spellings {
			if strings.ToLower(spelling) == strings.ToLower(trimmed) {
				if _, seen := folded[entry.symbol]; !seen {
					order = append(order, entry.symbol)
				}
				folded[entry.symbol] = entry
			}
		}
	}
	if len(order) != 1 {
		return nil
	}

	return folded[order[0]]
}

// quantity is UnitCatalogue::quantity: what a known unit measures, else null.
func (c *catalogue) quantity(unit *string) php.Value {
	entry := c.resolve(unit)
	if entry == nil {
		return nil
	}

	return entry.quantity
}
