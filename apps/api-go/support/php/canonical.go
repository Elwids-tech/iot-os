package php

import (
	"bytes"
	"math"
	"sort"
	"strings"
)

// EncodeCanonical writes a value as the profiles' CanonicalJson::encode does: every
// object's keys sorted as strings (ksort with SORT_STRING), lists in their order, and
// json_encode with JSON_UNESCAPED_SLASHES, JSON_UNESCAPED_UNICODE and
// JSON_PRESERVE_ZERO_FRACTION. A device configuration's hash is the sha256 of it.
func EncodeCanonical(value Value) string {
	var out bytes.Buffer
	encodeCanonical(&out, value)

	return out.String()
}

func encodeCanonical(out *bytes.Buffer, value Value) {
	switch value := value.(type) {
	case string:
		storedString(out, value, flags{slashes: true, unicode: true})
	case Float:
		out.WriteString(canonicalFloat(float64(value)))
	case List:
		out.WriteByte('[')
		for i, item := range value {
			if i > 0 {
				out.WriteByte(',')
			}
			encodeCanonical(out, item)
		}
		out.WriteByte(']')
	case *Object:
		// PHP decodes `{}` and an object keyed 0..n-1 to a list, and writes them as one.
		if list, isList := arrayOf(value).(List); isList {
			encodeCanonical(out, list)

			return
		}
		keys := append([]string(nil), value.Keys...)
		// SORT_STRING compares the keys' bytes, integer keys as their digits.
		sort.SliceStable(keys, func(i, j int) bool { return keys[i] < keys[j] })
		// Sorted to 0..n-1, json_encode writes the array as a list.
		sorted := &Object{Keys: keys, Values: value.Values}
		if list, isList := arrayOf(sorted).(List); isList {
			encodeCanonical(out, list)

			return
		}
		out.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				out.WriteByte(',')
			}
			storedString(out, key, flags{slashes: true, unicode: true})
			out.WriteByte(':')
			encodeCanonical(out, value.Values[key])
		}
		out.WriteByte('}')
	default:
		encode(out, value)
	}
}

// canonicalFloat is a float as JSON_PRESERVE_ZERO_FRACTION writes it: a whole number
// in plain notation keeps its `.0`.
func canonicalFloat(f float64) string {
	text := FormatFloat(f)
	if !math.IsInf(f, 0) && !math.IsNaN(f) && !strings.ContainsAny(text, ".e") {
		text += ".0"
	}

	return text
}
