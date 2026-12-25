package thresholds

import (
	"errors"
	"regexp"
)

var uuidShape = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Addressed says whether the document names an organization, a device and a revision. One
// that does not can neither be stored nor answered.
func (d Document) Addressed() bool {
	return uuidShape.MatchString(d.OrganizationUUID) && uuidShape.MatchString(d.DeviceUUID) && d.Revision > 0
}

// Watch is a device's document with its parameters' rules made ready.
type Watch struct {
	Document Document
	Rules    map[string]Rule // by parameter
}

// Prepare compiles a document. A parameter of a kind this runtime does not judge is left
// out; one it cannot read refuses the whole document.
func Prepare(document Document) (Watch, error) {
	watch := Watch{Document: document, Rules: map[string]Rule{}}
	for _, parameter := range document.Parameters {
		if !uuidShape.MatchString(parameter.ParameterUUID) || !uuidShape.MatchString(parameter.SetUUID) {
			return Watch{}, errors.New("a parameter or its set is not named")
		}
		rule, err := Compile(parameter)
		if errors.Is(err, ErrUnsupported) {
			continue
		}
		if err != nil {
			return Watch{}, err
		}
		watch.Rules[parameter.ParameterUUID] = rule
	}
	return watch, nil
}

// Set is the set a parameter's thresholds come from, "" when the document has none.
func (w Watch) Set(parameter string) string {
	for _, one := range w.Document.Parameters {
		if one.ParameterUUID == parameter {
			return one.SetUUID
		}
	}
	return ""
}
