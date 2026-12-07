package rules

import (
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
)

// browserKey is PushDeviceController::key: `base64_decode(strtr($value, '-_', '+/'),
// true)` gives exactly args[0] bytes, starting with args[1] (hex) when given. PHP's
// strict decode takes the padding or leaves it off.
func browserKey(text string, args []string) bool {
	size, err := strconv.Atoi(args[0])
	if err != nil {
		return false
	}
	standard := strings.NewReplacer("-", "+", "_", "/").Replace(text)
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(standard, "="))
	if err != nil || len(raw) != size {
		return false
	}
	if len(args) > 1 {
		prefix, err := hex.DecodeString(args[1])
		if err != nil || !strings.HasPrefix(string(raw), string(prefix)) {
			return false
		}
	}

	return true
}
