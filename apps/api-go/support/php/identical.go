package php

// Identical is PHP's `===`: the same type and value, and for arrays the same keys
// with identical values in the same order.
func Identical(a, b Value) bool {
	left, isArray := ObjectOf(a)
	right, alsoArray := ObjectOf(b)
	if isArray || alsoArray {
		if !isArray || !alsoArray || len(left.Keys) != len(right.Keys) {
			return false
		}
		for i, key := range left.Keys {
			if right.Keys[i] != key || !Identical(left.Values[key], right.Values[key]) {
				return false
			}
		}

		return true
	}
	switch a := a.(type) {
	case nil:
		return b == nil
	case bool:
		b, same := b.(bool)
		return same && a == b
	case Int:
		b, same := b.(Int)
		return same && a == b
	case Float:
		b, same := b.(Float)
		return same && a == b
	case string:
		b, same := b.(string)
		return same && a == b
	}

	return false
}
