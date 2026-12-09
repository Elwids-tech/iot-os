package api

// Merge records another's messages after this one's, field by field in its order: the
// rules of a request judged in parts, as Laravel judges them in one.
func (v *Invalid) Merge(other *Invalid) {
	for _, field := range other.fields {
		for _, message := range other.messages[field] {
			v.Add(field, message)
		}
	}
}

// Has reports whether a field has a message.
func (v *Invalid) Has(field string) bool {
	_, has := v.messages[field]

	return has
}
