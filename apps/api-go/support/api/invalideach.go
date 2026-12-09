package api

// EachMessage visits every recorded message in the order recorded, field by field, so
// one validation's messages can be added to another's in their place.
func (v *Invalid) EachMessage(visit func(field, message string)) {
	for _, field := range v.fields {
		for _, message := range v.messages[field] {
			visit(field, message)
		}
	}
}
