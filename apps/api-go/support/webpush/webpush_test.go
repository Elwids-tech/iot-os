package webpush

import (
	"crypto/ecdh"
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

func keys(t *testing.T) (public, private string) {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	return encode(key.PublicKey().Bytes()), encode(key.Bytes())
}

func Test_a_push_reads_back_in_both_encodings(t *testing.T) {
	vapidPublic, vapidPrivate := keys(t)
	vapid := VAPID{Public: vapidPublic, Private: vapidPrivate, Subject: "mailto:alerts@example.test"}
	now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	for _, encoding := range []string{"aes128gcm", "aesgcm"} {
		browserPublic, browserPrivate := keys(t)
		subscription := Subscription{Endpoint: "https://push.example.test/send/1?x=y", PublicKey: browserPublic, Auth: encode([]byte("0123456789abcdef")), Encoding: encoding}
		message, err := Encrypt(subscription, []byte(`{"v":1}`), vapid, now)
		if err != nil {
			t.Fatal(encoding, err)
		}
		plain, err := Decrypt(subscription, browserPrivate, message.Body, message.Headers)
		if err != nil || string(plain) != `{"v":1}` {
			t.Fatalf("%s: read back %q, %v", encoding, plain, err)
		}
		if message.Headers["Content-Encoding"] != encoding {
			t.Fatalf("%s: Content-Encoding %q", encoding, message.Headers["Content-Encoding"])
		}
		var token string
		if encoding == "aes128gcm" {
			// The body is RFC 8188's header, the padded payload and the tag.
			if len(message.Body) != 16+4+1+65+Padded+16 {
				t.Fatalf("body is %d bytes", len(message.Body))
			}
			token, _, _ = strings.Cut(strings.TrimPrefix(message.Headers["Authorization"], "vapid t="), ", k=")
		} else {
			if len(message.Body) != 2+Padded+16 || !strings.HasSuffix(message.Headers["Crypto-Key"], ";p256ecdsa="+vapidPublic) {
				t.Fatalf("body %d bytes, Crypto-Key %q", len(message.Body), message.Headers["Crypto-Key"])
			}
			token = strings.TrimPrefix(message.Headers["Authorization"], "WebPush ")
		}
		claims, err := Verify(token, vapidPublic)
		if err != nil {
			t.Fatal(encoding, err)
		}
		if claims["aud"] != "https://push.example.test" || claims["sub"] != "mailto:alerts@example.test" || claims["exp"] != float64(now.Add(12*time.Hour).Unix()) {
			t.Fatalf("%s: claims %v", encoding, claims)
		}
	}
}

func Test_a_push_refuses_keys_it_cannot_use(t *testing.T) {
	vapidPublic, vapidPrivate := keys(t)
	vapid := VAPID{Public: vapidPublic, Private: vapidPrivate, Subject: "mailto:alerts@example.test"}
	for name, subscription := range map[string]Subscription{
		"not a point":   {Endpoint: "https://push.example.test/1", PublicKey: encode([]byte("short")), Auth: encode([]byte("0123456789abcdef")), Encoding: "aes128gcm"},
		"not base64":    {Endpoint: "https://push.example.test/1", PublicKey: "!!", Auth: "x", Encoding: "aes128gcm"},
		"not a url":     {Endpoint: "recorded", PublicKey: vapidPublic, Auth: encode([]byte("0123456789abcdef")), Encoding: "aes128gcm"},
		"no such codec": {Endpoint: "https://push.example.test/1", PublicKey: vapidPublic, Auth: encode([]byte("0123456789abcdef")), Encoding: "gzip"},
	} {
		if _, err := Encrypt(subscription, []byte("{}"), vapid, time.Now()); err == nil {
			t.Fatalf("%s: encrypted", name)
		}
	}
	if _, err := Encrypt(Subscription{Endpoint: "https://push.example.test/1", PublicKey: vapidPublic, Auth: "AAAA", Encoding: "aes128gcm"}, make([]byte, Padded), vapid, time.Now()); err == nil {
		t.Fatal("a payload over the padded length was encrypted")
	}
}
