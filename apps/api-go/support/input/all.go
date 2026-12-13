package input

import (
	"go.laravel.com/web"

	"app/support/api"
	"app/support/php"
)

// All is `$request->all()` for a request without files: the query, then the JSON body
// over it, as `$request->validate()` sees them.
func All(r *web.Request) *php.Object {
	fields := php.NewObject()
	for key, value := range api.Query(r) {
		if list, isList := value.([]any); isList {
			listed := make(php.List, len(list))
			for i, item := range list {
				listed[i] = item
			}
			fields.Set(key, listed)

			continue
		}
		fields.Set(key, value)
	}
	for key, value := range JSON(r).Values {
		fields.Set(key, value)
	}

	return fields
}
