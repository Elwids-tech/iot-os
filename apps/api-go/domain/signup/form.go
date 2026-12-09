package signup

import (
	"regexp"
	"strconv"

	"app/domain/authentication"
	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// plainText is StartSignUpRequest::plainText: names reach staff notifications and the
// admin app, so they carry no links or markup (FR-043).
var plainText = regexp.MustCompile(`(?i)[<>]|://|www\.`)

const plainTextMessage = "Use letters, numbers and punctuation only, without links."

// checkForm is StartSignUpRequest's rules, field by field in their order.
func checkForm(fields *php.Object) *api.Invalid {
	invalid := &api.Invalid{}
	one := func(name, written string) {
		if found := rules.Validate(fields, [][2]string{{name, written}}); found.Any() {
			for _, message := range found.Messages(name) {
				invalid.Add(name, message)
			}
		}
	}
	text := func(name string) (string, bool) {
		value, _ := fields.Get(name)
		text, isText := value.(string)

		return text, isText
	}
	plain := func(name string) {
		if value, isText := text(name); isText && plainText.MatchString(value) {
			invalid.Add(name, plainTextMessage)
		}
	}

	one("name", "required|string|min:1|max:120")
	plain("name")

	one("email", "required|string")
	// `email` runs whatever the value is: an array is no address either.
	if value, present := fields.Get("email"); present && value != nil && value != "" {
		if address, isText := value.(string); !isText || !authentication.ValidEmail(address) {
			invalid.Add("email", "The email field must be a valid email address.")
		}
	}
	one("email", "max:255")

	// Password::defaults() is twelve to 256 characters; its own checks repeat `string`,
	// which Laravel's message bag keeps once.
	one("password", "required|string|min:"+strconv.Itoa(passwordMin)+"|max:"+strconv.Itoa(passwordMax))
	if value, present := fields.Get("password"); present && value != nil && value != "" {
		confirmation, _ := fields.Get("password_confirmation")
		if !sameValue(value, confirmation) {
			invalid.Add("password", "The password field confirmation does not match.")
		}
	}

	one("organization_name", "required|string|min:2|max:80")
	plain("organization_name")
	one("form_token", "nullable|string|max:1000")
	one("website", "nullable|string|max:1000")

	return invalid
}

// sameValue is Laravel's `confirmed`: the confirmation is the same value, strictly.
func sameValue(a, b php.Value) bool {
	return string(php.Encode(a)) == string(php.Encode(b))
}
