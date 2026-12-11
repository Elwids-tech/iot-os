// Package assistant is the AI assistant (specs 010, 019, 021; spec 041, T077): the
// platform's provider, model, keys and spend limits, and the conversations people
// hold with it.
package assistant

// Model is a selectable model and its price in USD per million tokens
// (config/assistant.php).
type Model struct {
	ID, Label             string
	InputUSD, OutputUSD   float64
	LongContextAboveInput int
	LongInputUSD          float64
	LongOutputUSD         float64
}

// Provider is an AI provider the assistant may use and its models, in the order
// config/assistant.php lists them.
type Provider struct {
	ID, Label, DefaultModel string
	Models                  []Model
}

// Providers is config/assistant.php's `providers`, in order. Add a model here with
// its prices, as there.
var Providers = []Provider{
	{ID: "openai", Label: "OpenAI", DefaultModel: "gpt-5.4-mini-2026-03-17", Models: []Model{
		{ID: "gpt-5.4-mini-2026-03-17", Label: "GPT-5.4 mini", InputUSD: 0.75, OutputUSD: 4.50},
	}},
	{ID: "anthropic", Label: "Anthropic", DefaultModel: "claude-opus-5-5", Models: []Model{
		{ID: "claude-opus-5-5", Label: "Claude Opus 5.5", InputUSD: 4.00, OutputUSD: 20.00},
		{ID: "claude-sonnet-5-5", Label: "Claude Sonnet 5.5", InputUSD: 2.00, OutputUSD: 10.00},
		{ID: "claude-haiku-5-5", Label: "Claude Haiku 5.5", InputUSD: 0.10, OutputUSD: 0.50,
			LongContextAboveInput: 100000, LongInputUSD: 0.50, LongOutputUSD: 2.50},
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
