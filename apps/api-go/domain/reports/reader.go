package reports

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/support/api"
	"app/support/php"
	"app/support/rules"
)

// reader takes the fields of one object of a request, says what is wrong with each at its
// own path, and refuses the ones nobody asked for: an AI that sends a value for a figure is
// told, instead of finding it missing later.
type reader struct {
	object  *php.Object
	path    string
	invalid *api.Invalid
	taken   map[string]bool
}

func (r *reader) at(field string) string {
	if r.path == "" {
		return field
	}

	return r.path + "." + field
}

func (r *reader) refuse(field, message string) { r.invalid.Add(r.at(field), message) }

// value is a field, nil when it is null or not sent.
func (r *reader) value(field string) php.Value {
	r.taken[field] = true

	return r.object.Values[field]
}

// object reads a value as an object, or says that it is none.
func object(value php.Value, path string, invalid *api.Invalid) *reader {
	read, isArray := php.ObjectOf(value)
	if !isArray {
		invalid.Add(path, "Send an object.")
		read = php.NewObject()
	}

	return &reader{object: read, path: path, invalid: invalid, taken: map[string]bool{}}
}

func (r *reader) sub(field string) *reader {
	return object(r.value(field), r.at(field), r.invalid)
}

// What a field that was not read is refused with.
const (
	noValues = "A page takes no values: the platform calculates every figure."
	noField  = "There is no such field."
)

// done refuses the fields that were not read.
func (r *reader) done() {
	for _, key := range r.object.Keys {
		if r.taken[key] {
			continue
		}
		switch key {
		case "value", "values", "text", "content":
			r.refuse(key, noValues)
		default:
			r.refuse(key, noField)
		}
	}
}

// text is a required text of one line and up to most characters.
func (r *reader) text(field string, most int) string {
	text, isText := r.value(field).(string)
	text = strings.TrimSpace(strings.Join(strings.FieldsFunc(text, unicode.IsControl), " "))
	r.measured(field, text, isText, most)

	return text
}

func (r *reader) measured(field, text string, isText bool, most int) {
	switch {
	case !isText || text == "":
		r.refuse(field, "Enter a text.")
	case utf8.RuneCountInString(text) > most:
		r.refuse(field, "Use at most "+strconv.Itoa(most)+" characters.")
	}
}

// paragraphsOrNull is a text of several lines that may be left out.
func (r *reader) paragraphsOrNull(field string, most int) *string {
	value := r.value(field)
	if value == nil || value == "" {
		return nil
	}
	text, isText := value.(string)
	text = strings.TrimSpace(strings.Map(func(c rune) rune {
		if unicode.IsControl(c) && c != '\n' {
			return -1
		}

		return c
	}, text))
	r.measured(field, text, isText, most)

	return &text
}

// textOrNull is a text that may be left out.
func (r *reader) textOrNull(field string, most int) *string {
	if value := r.value(field); value == nil || value == "" {
		return nil
	}
	text := r.text(field, most)

	return &text
}

var idShape = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// id is a short name that the rest of the report points to.
func (r *reader) id(field string) string {
	text, _ := r.value(field).(string)
	if !idShape.MatchString(text) {
		r.refuse(field, "Use 1 to 32 small letters, digits, - and _.")
	}

	return text
}

// uuid is a UUID in small letters.
func uuid(value php.Value) (string, bool) {
	text, isText := value.(string)

	return strings.ToLower(text), isText && api.IsUUID(text)
}

func (r *reader) uuid(field string) string {
	text, valid := uuid(r.value(field))
	if !valid {
		r.refuse(field, "Send a UUID.")
	}

	return text
}

// one is one of the choices; without a value it is the first of them where optional.
func (r *reader) one(field string, optional bool, choices ...string) string {
	value := r.value(field)
	if value == nil && optional {
		return choices[0]
	}
	text, _ := value.(string)
	for _, choice := range choices {
		if text == choice && text != "" {
			return text
		}
	}
	if choices[0] == "" {
		choices = choices[1:]
	}
	r.refuse(field, "Choose "+or(choices)+".")

	return ""
}

// setBy reads whether an AI set something that no person has confirmed.
func (r *reader) setBy(field string) setBy {
	if chosen := r.one(field, true, "person", "agent", "assistant"); chosen != "person" {
		return setBy(chosen)
	}

	return ""
}

// yes is true or false, false when it is not sent.
func (r *reader) yes(field string) bool {
	value := r.value(field)
	if value == nil {
		return false
	}
	answer, isBool := value.(bool)
	if !isBool {
		r.refuse(field, "Send true or false.")
	}

	return answer
}

// number is a number, nil when there is none.
func (r *reader) number(field string) *float64 {
	value := r.value(field)
	switch value.(type) {
	case nil:
		return nil
	case php.Int, php.Float:
		if number, valid := rules.Numeric(value); valid && number > -1e15 && number < 1e15 {
			return &number
		}
	}
	r.refuse(field, "Send a number.")

	return nil
}

// whole is a whole number from least to most, or usual when it is not sent.
func (r *reader) whole(field string, least, most, usual int) int {
	value := r.value(field)
	if value == nil {
		return usual
	}
	number, isWhole := value.(php.Int)
	if !isWhole || number < php.Int(least) || number > php.Int(most) {
		r.refuse(field, "Send a whole number from "+strconv.Itoa(least)+" to "+strconv.Itoa(most)+".")

		return usual
	}

	return int(number)
}

// list is the items of a list with least to most of them. what names them in a refusal.
func (r *reader) list(field string, least, most int, what string) []php.Value {
	value := r.value(field)
	if value == nil && least == 0 {
		return nil
	}
	items, isList := value.(php.List)
	switch {
	case !isList || len(items) < least:
		r.refuse(field, "Choose at least "+counted(least, what)+".")

		return nil
	case len(items) > most:
		r.refuse(field, "Use at most "+counted(most, what)+".")

		return nil
	}

	return items
}

// each reads the items of a list as objects.
func (r *reader) each(field string, least, most int, what string, read func(*reader)) {
	for i, item := range r.list(field, least, most, what) {
		one := object(item, r.at(field)+"."+strconv.Itoa(i), r.invalid)
		read(one)
		one.done()
	}
}

// counted is a number of things: `1 page`, `4 pages`.
func counted(number int, what string) string {
	if number == 1 {
		return "1 " + what
	}

	return strconv.Itoa(number) + " " + what + "s"
}

// or lists choices: `a, b or c`.
func or(choices []string) string {
	if len(choices) < 2 {
		return strings.Join(choices, "")
	}

	return strings.Join(choices[:len(choices)-1], ", ") + " or " + choices[len(choices)-1]
}
