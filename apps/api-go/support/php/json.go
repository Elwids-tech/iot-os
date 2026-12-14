package php

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Where the PHP application passes another service's JSON on, it decodes it into PHP
// arrays (`json_decode($body, true)`) and encodes those again. The trip changes the
// JSON, and a client sees what came out of it:
//
//   - an empty object is an empty list (`{}` becomes `[]`);
//   - an object whose keys are exactly "0", "1", ... in order is a list;
//   - a key written twice keeps its first place and its last value;
//   - an integer too large for 64 bits is a float;
//   - numbers are written as PHP writes them (`1e2` is `100`, `-0` is `0`).
//
// Value holds a document as PHP holds it after the decode.

// Value is a decoded JSON document in PHP's terms: nil, bool, string, Int, Float, List
// or *Object.
type Value any

// Int and Float are PHP's two kinds of number.
type (
	Int   int64
	Float float64
)

// List is a PHP array with the keys 0..n-1 in order.
type List []Value

// Object is a PHP array with other keys, in the order they were first written.
type Object struct {
	Keys   []string
	Values map[string]Value
}

// Get returns a key's value, and whether the object has the key.
func (o *Object) Get(key string) (Value, bool) {
	value, found := o.Values[key]

	return value, found
}

// Set gives a key a value, keeping its place when it has one.
func (o *Object) Set(key string, value Value) {
	if _, found := o.Values[key]; !found {
		o.Keys = append(o.Keys, key)
	}
	o.Values[key] = value
}

// maxDepth is json_decode's default nesting limit: 512 levels counting the value
// itself, so at most 511 nested arrays.
const maxDepth = 511

var errNotJSON = errors.New("not JSON as PHP reads it")

// Decode reads JSON as `json_decode($raw, true)` does. It returns false where PHP's
// answer is null for a document that is not JSON (invalid text, bytes that are not
// UTF-8, nesting deeper than PHP allows, an empty body); a document that is `null`
// decodes to nil and true.
func Decode(raw []byte) (Value, bool) {
	if !utf8.Valid(raw) {
		return nil, false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	value, err := decode(decoder, 0)
	if err != nil {
		return nil, false
	}
	// Nothing may follow the value.
	if _, err := decoder.Token(); err == nil || decoder.More() {
		return nil, false
	}

	return value, true
}

func decode(decoder *json.Decoder, depth int) (Value, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token := token.(type) {
	case json.Delim:
		if depth >= maxDepth {
			return nil, errNotJSON
		}
		if token == '[' {
			list := List{}
			for decoder.More() {
				item, err := decode(decoder, depth+1)
				if err != nil {
					return nil, err
				}
				list = append(list, item)
			}
			if _, err := decoder.Token(); err != nil {
				return nil, err
			}

			return list, nil
		}
		object := &Object{Values: map[string]Value{}}
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			value, err := decode(decoder, depth+1)
			if err != nil {
				return nil, err
			}
			object.Set(key.(string), value)
		}
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}

		return arrayOf(object), nil
	case json.Number:
		return number(string(token)), nil
	default:
		// nil, bool or string.
		return token, nil
	}
}

// Array is an object as PHP writes it after changing it: a list when its keys are
// 0..n-1 in order.
func Array(object *Object) Value { return arrayOf(object) }

// ObjectOf is an array as PHP holds it, with its keys written out: a list's keys are
// "0".."n-1". It is false for a value that is no array.
func ObjectOf(value Value) (*Object, bool) {
	switch value := value.(type) {
	case *Object:
		copied := &Object{Keys: append([]string(nil), value.Keys...), Values: make(map[string]Value, len(value.Values))}
		for key, item := range value.Values {
			copied.Values[key] = item
		}

		return copied, true
	case List:
		object := &Object{Values: make(map[string]Value, len(value))}
		for i, item := range value {
			object.Set(strconv.Itoa(i), item)
		}

		return object, true
	}

	return nil, false
}

// NewObject is an empty PHP array with string keys.
func NewObject() *Object { return &Object{Values: map[string]Value{}} }

// Delete removes a key, as `unset` does.
func (o *Object) Delete(key string) {
	if _, found := o.Values[key]; !found {
		return
	}
	delete(o.Values, key)
	for i, kept := range o.Keys {
		if kept == key {
			o.Keys = append(o.Keys[:i:i], o.Keys[i+1:]...)

			break
		}
	}
}

// IntegerKey reports whether PHP holds a key as an integer: a decimal integer with
// no sign but a leading minus, no leading zero, within 64 bits.
func IntegerKey(key string) bool {
	if key == "0" {
		return true
	}
	digits := strings.TrimPrefix(key, "-")
	if digits == "" || digits[0] < '1' || digits[0] > '9' {
		return false
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return false
		}
	}
	_, err := strconv.ParseInt(key, 10, 64)

	return err == nil
}

// arrayOf is what PHP makes of an object's keys: an array whose keys are 0..n-1 in
// order is a list when it is written again.
func arrayOf(object *Object) Value {
	for i, key := range object.Keys {
		if key != strconv.Itoa(i) {
			return object
		}
	}
	list := make(List, len(object.Keys))
	for i, key := range object.Keys {
		list[i] = object.Values[key]
	}

	return list
}

// number is a JSON number as PHP's parser reads it: an integer when it is written as
// one and fits in 64 bits, else a float.
func number(text string) Value {
	if !strings.ContainsAny(text, ".eE") {
		if whole, err := strconv.ParseInt(text, 10, 64); err == nil {
			return Int(whole)
		}
	}
	float, _ := strconv.ParseFloat(text, 64)

	return Float(float)
}

// Encode writes a value as `json_encode` does with Laravel's flags for a response
// (none): what it means is the same as PHP's text, though PHP also escapes `/` and
// characters outside ASCII.
func Encode(value Value) []byte {
	var out bytes.Buffer
	encode(&out, value)

	return out.Bytes()
}

func encode(out *bytes.Buffer, value Value) {
	switch value := value.(type) {
	case nil:
		out.WriteString("null")
	case bool:
		out.WriteString(strconv.FormatBool(value))
	case string:
		encoded, _ := json.Marshal(value)
		out.Write(encoded)
	case Int:
		out.WriteString(strconv.FormatInt(int64(value), 10))
	case Float:
		out.WriteString(FormatFloat(float64(value)))
	case List:
		out.WriteByte('[')
		for i, item := range value {
			if i > 0 {
				out.WriteByte(',')
			}
			encode(out, item)
		}
		out.WriteByte(']')
	case *Object:
		out.WriteByte('{')
		for i, key := range value.Keys {
			if i > 0 {
				out.WriteByte(',')
			}
			encode(out, key)
			out.WriteByte(':')
			encode(out, value.Values[key])
		}
		out.WriteByte('}')
	}
}

// FormatFloat writes a float as PHP does with `serialize_precision = -1`: the
// shortest digits that read back the same, in plain notation unless the point is more
// than 17 places right or 4 places left of the first digit, and with no `.0` on a
// whole number in plain notation.
func FormatFloat(f float64) string {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		// json_encode refuses these; the runtime never sends them.
		return "0"
	}
	scientific := strconv.FormatFloat(f, 'e', -1, 64)
	sign := ""
	if strings.HasPrefix(scientific, "-") {
		sign, scientific = "-", scientific[1:]
	}
	mantissa, exponent, _ := strings.Cut(scientific, "e")
	digits := strings.Replace(mantissa, ".", "", 1)
	power, _ := strconv.Atoi(exponent)
	point := power + 1 // digits before the point
	if f == 0 {
		return sign + "0"
	}

	if point < -3 || point > 17 {
		rest := digits[1:]
		if rest == "" {
			rest = "0"
		}
		signed := "+"
		if power < 0 {
			signed, power = "-", -power
		}

		return sign + digits[:1] + "." + rest + "e" + signed + strconv.Itoa(power)
	}
	if point <= 0 {
		return sign + "0." + strings.Repeat("0", -point) + digits
	}
	if len(digits) <= point {
		return sign + digits + strings.Repeat("0", point-len(digits))
	}

	return sign + digits[:point] + "." + digits[point:]
}

// EncodeStored writes a value exactly as `json_encode` does: `/` escaped and every
// character outside ASCII as \uXXXX, which is how a model's `json` cast stores a
// document. With slashes kept it is JSON_UNESCAPED_SLASHES.
func EncodeStored(value Value, keepSlashes bool) string {
	var out bytes.Buffer
	encodeStored(&out, value, flags{slashes: keepSlashes})

	return out.String()
}

// EncodeUnicode writes a value as `json_encode` does with JSON_UNESCAPED_UNICODE: `/`
// escaped, characters outside ASCII as they are, but for U+2028 and U+2029, which PHP
// still escapes. laravel/mcp writes its answers so.
func EncodeUnicode(value Value) string {
	var out bytes.Buffer
	encodeStored(&out, value, flags{unicode: true})

	return out.String()
}

// EncodeFlags writes a value as `json_encode` does with JSON_UNESCAPED_SLASHES and
// JSON_UNESCAPED_UNICODE as asked.
func EncodeFlags(value Value, keepSlashes, keepUnicode bool) string {
	var out bytes.Buffer
	encodeStored(&out, value, flags{slashes: keepSlashes, unicode: keepUnicode})

	return out.String()
}

// EncodeKeepingZeros writes a value as `json_encode` does with
// JSON_PRESERVE_ZERO_FRACTION (a whole float keeps its `.0`), and JSON_UNESCAPED_SLASHES
// as asked: how the adapters' FixtureList cast stores samples.
func EncodeKeepingZeros(value Value, keepSlashes bool) string {
	var out bytes.Buffer
	encodeStored(&out, value, flags{slashes: keepSlashes, zeros: true})

	return out.String()
}

// flags are the `json_encode` flags a stored encoding honours.
type flags struct {
	slashes, unicode, zeros bool
}

func encodeStored(out *bytes.Buffer, value Value, with flags) {
	switch value := value.(type) {
	case string:
		storedString(out, value, with)
	case Float:
		if with.zeros {
			out.WriteString(canonicalFloat(float64(value)))
		} else {
			encode(out, value)
		}
	case List:
		out.WriteByte('[')
		for i, item := range value {
			if i > 0 {
				out.WriteByte(',')
			}
			encodeStored(out, item, with)
		}
		out.WriteByte(']')
	case *Object:
		out.WriteByte('{')
		for i, key := range value.Keys {
			if i > 0 {
				out.WriteByte(',')
			}
			storedString(out, key, with)
			out.WriteByte(':')
			encodeStored(out, value.Values[key], with)
		}
		out.WriteByte('}')
	default:
		encode(out, value)
	}
}

func storedString(out *bytes.Buffer, text string, with flags) {
	const hex = "0123456789abcdef"
	escape := func(unit rune) {
		out.WriteString(`\u`)
		for shift := 12; shift >= 0; shift -= 4 {
			out.WriteByte(hex[(unit>>shift)&0xf])
		}
	}
	out.WriteByte('"')
	for _, c := range text {
		switch {
		case c == '"':
			out.WriteString(`\"`)
		case c == '\\':
			out.WriteString(`\\`)
		case c == '/' && !with.slashes:
			out.WriteString(`\/`)
		case c == '\b':
			out.WriteString(`\b`)
		case c == '\f':
			out.WriteString(`\f`)
		case c == '\n':
			out.WriteString(`\n`)
		case c == '\r':
			out.WriteString(`\r`)
		case c == '\t':
			out.WriteString(`\t`)
		case c < 0x20:
			escape(c)
		case c < 0x80:
			out.WriteByte(byte(c))
		case with.unicode && c != 0x2028 && c != 0x2029:
			out.WriteRune(c)
		case c >= 0x10000:
			c -= 0x10000
			escape(0xd800 + (c >> 10))
			escape(0xdc00 + (c & 0x3ff))
		default:
			escape(c)
		}
	}
	out.WriteByte('"')
}
