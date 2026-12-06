package php

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// PHP's `encrypt()` (and Fortify's encrypter) serializes a value with `serialize()`
// before it encrypts it, and `decrypt()` unserializes what it decrypted. The two-step
// secret and the recovery codes are stored that way: a string in `s:<bytes>:"...";`
// form. Serialize and Unserialize read and write that form for the values the
// application stores: null, booleans, integers, strings and arrays of them.

// ErrNotSerialized is a text `unserialize()` would not read, or one holding a value
// this codec does not read (a float or an object).
var ErrNotSerialized = errors.New("php: not a serialized value this application stores")

// Serialize writes a value as PHP's `serialize()` does. It refuses floats: PHP writes
// them in a form of its own, and nothing the application encrypts holds one.
func Serialize(value Value) (string, error) {
	var out strings.Builder
	if err := serialize(&out, value); err != nil {
		return "", err
	}

	return out.String(), nil
}

func serialize(out *strings.Builder, value Value) error {
	switch value := value.(type) {
	case nil:
		out.WriteString("N;")
	case bool:
		if value {
			out.WriteString("b:1;")
		} else {
			out.WriteString("b:0;")
		}
	case Int:
		fmt.Fprintf(out, "i:%d;", int64(value))
	case string:
		// The length is in bytes.
		fmt.Fprintf(out, "s:%d:\"%s\";", len(value), value)
	case List:
		fmt.Fprintf(out, "a:%d:{", len(value))
		for i, item := range value {
			fmt.Fprintf(out, "i:%d;", i)
			if err := serialize(out, item); err != nil {
				return err
			}
		}
		out.WriteString("}")
	case *Object:
		fmt.Fprintf(out, "a:%d:{", len(value.Keys))
		for _, key := range value.Keys {
			if IntegerKey(key) {
				fmt.Fprintf(out, "i:%s;", key)
			} else {
				fmt.Fprintf(out, "s:%d:\"%s\";", len(key), key)
			}
			if err := serialize(out, value.Values[key]); err != nil {
				return err
			}
		}
		out.WriteString("}")
	default:
		return fmt.Errorf("%w: %T", ErrNotSerialized, value)
	}

	return nil
}

// Unserialize reads a text `serialize()` wrote. Nothing may follow the value.
func Unserialize(text string) (Value, error) {
	reader := &unserializer{text: text}
	value, err := reader.value(0)
	if err != nil {
		return nil, err
	}
	if reader.at != len(text) {
		return nil, ErrNotSerialized
	}

	return value, nil
}

// UnserializeString reads a serialized string, the form of every secret the
// application encrypts this way.
func UnserializeString(text string) (string, error) {
	value, err := Unserialize(text)
	if err != nil {
		return "", err
	}
	if s, ok := value.(string); ok {
		return s, nil
	}

	return "", fmt.Errorf("%w: a %T where a string was stored", ErrNotSerialized, value)
}

type unserializer struct {
	text string
	at   int
}

func (u *unserializer) value(depth int) (Value, error) {
	if depth > maxDepth || u.at+2 > len(u.text) {
		return nil, ErrNotSerialized
	}
	kind := u.text[u.at]
	if kind == 'N' {
		if u.text[u.at+1] != ';' {
			return nil, ErrNotSerialized
		}
		u.at += 2

		return nil, nil
	}
	if u.text[u.at+1] != ':' {
		return nil, ErrNotSerialized
	}
	u.at += 2
	switch kind {
	case 'b':
		digits, err := u.until(';')
		if err != nil || (digits != "0" && digits != "1") {
			return nil, ErrNotSerialized
		}

		return digits == "1", nil
	case 'i':
		digits, err := u.until(';')
		if err != nil {
			return nil, err
		}
		number, err := strconv.ParseInt(digits, 10, 64)
		if err != nil {
			return nil, ErrNotSerialized
		}

		return Int(number), nil
	case 's':
		return u.string()
	case 'a':
		digits, err := u.until(':')
		if err != nil {
			return nil, err
		}
		count, err := strconv.Atoi(digits)
		if err != nil || count < 0 || !u.expect('{') {
			return nil, ErrNotSerialized
		}
		array := NewObject()
		for range count {
			key, err := u.key()
			if err != nil {
				return nil, err
			}
			item, err := u.value(depth + 1)
			if err != nil {
				return nil, err
			}
			array.Set(key, item)
		}
		if !u.expect('}') {
			return nil, ErrNotSerialized
		}

		return Array(array), nil
	}

	return nil, ErrNotSerialized
}

// key reads an array key: an integer or a string.
func (u *unserializer) key() (string, error) {
	if u.at+2 > len(u.text) || u.text[u.at+1] != ':' {
		return "", ErrNotSerialized
	}
	switch u.text[u.at] {
	case 'i':
		u.at += 2
		digits, err := u.until(';')
		if err != nil {
			return "", err
		}
		if _, err := strconv.ParseInt(digits, 10, 64); err != nil {
			return "", ErrNotSerialized
		}

		return digits, nil
	case 's':
		u.at += 2
		key, err := u.string()
		if err != nil {
			return "", err
		}

		return key.(string), nil
	}

	return "", ErrNotSerialized
}

// string reads `<bytes>:"...";` after `s:`.
func (u *unserializer) string() (Value, error) {
	digits, err := u.until(':')
	if err != nil {
		return nil, err
	}
	length, err := strconv.Atoi(digits)
	if err != nil || length < 0 || !u.expect('"') || u.at+length+2 > len(u.text) {
		return nil, ErrNotSerialized
	}
	value := u.text[u.at : u.at+length]
	u.at += length
	if !u.expect('"') || !u.expect(';') {
		return nil, ErrNotSerialized
	}

	return value, nil
}

func (u *unserializer) until(end byte) (string, error) {
	at := strings.IndexByte(u.text[u.at:], end)
	if at < 0 {
		return "", ErrNotSerialized
	}
	text := u.text[u.at : u.at+at]
	u.at += at + 1

	return text, nil
}

func (u *unserializer) expect(c byte) bool {
	if u.at >= len(u.text) || u.text[u.at] != c {
		return false
	}
	u.at++

	return true
}
