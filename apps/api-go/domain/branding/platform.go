package branding

import (
	"go.laravel.com/web"

	"app/support/platformsettings"
)

// Platform answers `GET /v1/platform` (`v1.platform.show`): the platform's name, its site
// and its map, which the web apps ask for before they draw anything (spec 049). Public, and
// so only what a sign-in page shows anyway. Never cached: a change shows on the next load.
func Platform(r *web.Request) *web.Response {
	platform := platformsettings.Effective(r)

	return web.JSON(map[string]any{"data": struct {
		Name        string  `json:"name"`
		URL         *string `json:"url"`
		MapStyleURL *string `json:"map_style_url"`
	}{platform.PlatformName, given(platform.PlatformSite), given(platform.MapStyleURL)}}).WithHeader("Cache-Control", "no-store")
}

// given is the text, or nil where there is none.
func given(text string) *string {
	if text == "" {
		return nil
	}

	return &text
}
