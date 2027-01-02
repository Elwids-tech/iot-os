package devices

import (
	"strings"
	"testing"
	"unsafe"
)

// Devices of one profile hold one copy of its text, whose size times the devices would
// not fit in the runtime's container (ADR-086).
func TestDevicesOfAProfileShareItsText(t *testing.T) {
	text := `{"parameters":[],"schema_version":"device-profile.v1"}`
	one, other := Definition{ProfileCanonicalJSON: strings.Clone(text)}, Definition{ProfileCanonicalJSON: strings.Clone(text)}
	one.ShareProfile()
	other.ShareProfile()
	if one.ProfileCanonicalJSON != text || unsafe.StringData(one.ProfileCanonicalJSON) != unsafe.StringData(other.ProfileCanonicalJSON) {
		t.Fatal("two devices of one profile hold a copy each")
	}
	different := Definition{ProfileCanonicalJSON: text + " "}
	different.ShareProfile()
	if different.ProfileCanonicalJSON != text+" " {
		t.Fatal("another profile's text was replaced")
	}
}
