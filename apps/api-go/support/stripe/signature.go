package stripe

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Why a signature was refused, in stripe-php's words: the PHP application answers 403
// with them.
var (
	ErrNoTimestamp = errors.New("Unable to extract timestamp and signatures from header")
	ErrNoSignature = errors.New("No signatures found with expected scheme")
	ErrMismatch    = errors.New("No signatures found matching the expected signature for payload")
	ErrTooOld      = errors.New("Timestamp outside the tolerance zone")
)

// Verify checks the `Stripe-Signature` header of an event as stripe-php's
// WebhookSignature::verifyHeader does: one of its `v1` signatures is the HMAC-SHA256 of
// `<t>.<payload>` with the endpoint's secret, and its time is within the tolerance of
// now, either way (0 or less: any time). A part without `=`, which PHP fails on with an
// error of its own, is a refusal here.
func Verify(payload []byte, header, secret string, tolerance time.Duration, now time.Time) error {
	var stamp string
	var timed bool
	var signatures []string
	for _, item := range strings.Split(header, ",") {
		name, value, _ := strings.Cut(item, "=")
		if name == "t" && !timed {
			stamp, timed = value, true
		}
		if strings.TrimSpace(name) == "v1" && value != "" {
			signatures = append(signatures, value)
		}
	}
	at, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		return ErrNoTimestamp
	}
	if len(signatures) == 0 {
		return ErrNoSignature
	}
	expected := sign(at, payload, secret)
	matched := false
	for _, signature := range signatures {
		matched = matched || hmac.Equal([]byte(expected), []byte(signature))
	}
	if !matched {
		return ErrMismatch
	}
	if age := now.Unix() - at; tolerance > 0 && (age > int64(tolerance/time.Second) || -age > int64(tolerance/time.Second)) {
		return ErrTooOld
	}

	return nil
}

// Header signs a payload as Stripe does, for a test that plays Stripe.
func Header(payload []byte, secret string, at time.Time) string {
	return "t=" + strconv.FormatInt(at.Unix(), 10) + ",v1=" + sign(at.Unix(), payload, secret)
}

func sign(at int64, payload []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(at, 10) + "."))
	mac.Write(payload)

	return hex.EncodeToString(mac.Sum(nil))
}
