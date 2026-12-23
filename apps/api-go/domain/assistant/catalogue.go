// Package assistant is the AI assistant (specs 010, 019, 021; spec 041, T077): the
// platform's provider, model, keys and spend limits, and the conversations people
// hold with it.
package assistant

// Model is a selectable model and its price in USD per million tokens. Input a provider
// read from its cache, or wrote to it, has a price of its own; without one it is charged
// as other input, so an estimate is never too low. The long prices are those of a request
// whose input, cached or not, passes the threshold.
type Model struct {
	ID, Label                                        string
	InputUSD, OutputUSD, CacheReadUSD, CacheWriteUSD float64
	LongContextAboveInput                            int
	LongInputUSD, LongOutputUSD                      float64
	LongCacheReadUSD, LongCacheWriteUSD              float64
}

// cost is what one request cost, before rounding.
func (m Model) cost(used usage) float64 {
	in, out, read, write := m.InputUSD, m.OutputUSD, m.CacheReadUSD, m.CacheWriteUSD
	if m.LongContextAboveInput > 0 && used.Input > int64(m.LongContextAboveInput) {
		in, out, read, write = m.LongInputUSD, m.LongOutputUSD, m.LongCacheReadUSD, m.LongCacheWriteUSD
	}
	plain, total := used.Input, float64(used.Output)*out
	for _, cached := range []struct {
		tokens *int64
		price  float64
	}{{used.CacheRead, read}, {used.CacheWrite, write}} {
		if cached.tokens != nil && cached.price > 0 {
			plain -= *cached.tokens
			total += float64(*cached.tokens) * cached.price
		}
	}

	return (total + float64(max(plain, 0))*in) / 1000000
}

// Provider is an AI provider the assistant may use and its models, in the order
// config/assistant.php lists them.
type Provider struct {
	ID, Label, DefaultModel string
	Models                  []Model
}

// Providers are the listed providers, in order. Add a model here with its prices.
// Anthropic's cache prices are those of the five-minute cache, read from its pricing page
// on 2026-12-23. OpenAI's cached input has no price here until it is checked.
var Providers = []Provider{
	{ID: "openai", Label: "OpenAI", DefaultModel: "gpt-5.4-mini-2026-03-17", Models: []Model{
		{ID: "gpt-5.4-mini-2026-03-17", Label: "GPT-5.4 mini", InputUSD: 0.75, OutputUSD: 4.50},
	}},
	{ID: "anthropic", Label: "Anthropic", DefaultModel: "claude-opus-5-5", Models: []Model{
		{ID: "claude-opus-5-5", Label: "Claude Opus 5.5", InputUSD: 4.00, OutputUSD: 20.00, CacheReadUSD: 0.20, CacheWriteUSD: 5.00},
		{ID: "claude-sonnet-5-5", Label: "Claude Sonnet 5.5", InputUSD: 2.00, OutputUSD: 10.00, CacheReadUSD: 0.10, CacheWriteUSD: 2.50},
		{ID: "claude-haiku-5-5", Label: "Claude Haiku 5.5", InputUSD: 0.10, OutputUSD: 0.50, CacheReadUSD: 0.01, CacheWriteUSD: 0.125,
			LongContextAboveInput: 100000, LongInputUSD: 0.50, LongOutputUSD: 2.50, LongCacheReadUSD: 0.05, LongCacheWriteUSD: 0.625},
	}},
}

// providerOf is the listed provider, or nil.
func providerOf(id string) *Provider {
	for i := range Providers {
		if Providers[i].ID == id {
			return &Providers[i]
		}
	}

	return nil
}

// label is AssistantProvider::label: the provider's name, or its id when unlisted.
func label(id string) string {
	if provider := providerOf(id); provider != nil {
		return provider.Label
	}

	return id
}

// defaultModel is the provider's default model, empty when unlisted.
func defaultModel(id string) string {
	if provider := providerOf(id); provider != nil {
		return provider.DefaultModel
	}

	return ""
}

// lists is whether the provider lists the model.
func (p *Provider) lists(model string) bool {
	if p == nil {
		return false
	}
	for _, listed := range p.Models {
		if listed.ID == model {
			return true
		}
	}

	return false
}
