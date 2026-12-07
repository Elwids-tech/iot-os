// Package webpush sends one Web Push message the way the PHP application's
// minishlink/web-push client does (spec 033, research R12): the payload padded to the
// same length and encrypted for the browser (RFC 8291 aes128gcm, or the older aesgcm
// draft some browsers still name), signed for the push service with the deployment's
// VAPID pair (RFC 8292). It is the standard library's elliptic curves, HKDF and AES-GCM;
// no module is added for it.
package webpush

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"time"
)

const (
	// Padded is the length every payload is padded to, the PHP client's automatic
	// padding (Encryption::MAX_COMPATIBILITY_PAYLOAD_LENGTH), so a push says nothing of
	// its size.
	Padded = 2820
	// recordSize is the aes128gcm record size the PHP client writes.
	recordSize = 4096
	// tokenLife is how long a VAPID token holds, the PHP client's 12 hours.
	tokenLife = 12 * time.Hour
)

// Subscription is what a browser gave when it subscribed: where to send and the keys
// to encrypt for, base64url as the browser wrote them.
type Subscription struct {
	Endpoint string
	// PublicKey is the browser's P-256 key (p256dh), uncompressed.
	PublicKey string
	// Auth is the browser's 16-byte authentication secret.
	Auth string
	// Encoding is aes128gcm (RFC 8291) or aesgcm (its draft).
	Encoding string
}

// VAPID is the deployment's application server key pair, base64url: the uncompressed
// public point and the private scalar, as the PHP application keeps them.
type VAPID struct {
	Public  string
	Private string
	// Subject is the contact the push service may reach (a mailto: or https: URL).
	Subject string
}

// Message is an encrypted push ready to send: its body and the headers that carry the
// keys and the VAPID token. The caller adds TTL, Urgency and Topic.
type Message struct {
	Body    []byte
	Headers map[string]string
}

// Encrypt pads and encrypts payload for one subscription and signs it for its push
// service, as of now.
func Encrypt(subscription Subscription, payload []byte, vapid VAPID, now time.Time) (*Message, error) {
	if len(payload) >= Padded {
		return nil, fmt.Errorf("the payload is %d bytes, the %d a push may carry or more", len(payload), Padded)
	}
	browserKey, err := decode(subscription.PublicKey)
	if err != nil {
		return nil, errors.New("the subscription's public key is not base64url")
	}
	auth, err := decode(subscription.Auth)
	if err != nil {
		return nil, errors.New("the subscription's auth secret is not base64url")
	}
	browser, err := ecdh.P256().NewPublicKey(browserKey)
	if err != nil {
		return nil, errors.New("the subscription's public key is not a P-256 point")
	}
	local, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	token, err := sign(subscription.Endpoint, vapid, now)
	if err != nil {
		return nil, err
	}
	body, headers, err := seal(subscription.Encoding, payload, browser, local, auth, salt)
	if err != nil {
		return nil, err
	}
	if subscription.Encoding == "aesgcm" {
		headers["Crypto-Key"] += ";p256ecdsa=" + vapid.Public
		headers["Authorization"] = "WebPush " + token
	} else {
		headers["Authorization"] = "vapid t=" + token + ", k=" + vapid.Public
	}

	return &Message{Body: body, Headers: headers}, nil
}

// seal is the encryption itself, with the sender's key pair and salt given.
func seal(encoding string, payload []byte, browser *ecdh.PublicKey, local *ecdh.PrivateKey, auth, salt []byte) ([]byte, map[string]string, error) {
	secret, err := local.ECDH(browser)
	if err != nil {
		return nil, nil, err
	}
	browserKey, localKey := browser.Bytes(), local.PublicKey().Bytes()
	headers := map[string]string{"Content-Type": "application/octet-stream", "Content-Encoding": encoding}
	var key, nonce, plain []byte
	switch encoding {
	case "aes128gcm":
		ikm, err := hkdf.Key(sha256.New, secret, auth, "WebPush: info\x00"+string(browserKey)+string(localKey), 32)
		if err != nil {
			return nil, nil, err
		}
		if key, err = hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16); err != nil {
			return nil, nil, err
		}
		if nonce, err = hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12); err != nil {
			return nil, nil, err
		}
		// The payload, its delimiter, then zeros to the padded length.
		plain = make([]byte, Padded)
		copy(plain, payload)
		plain[len(payload)] = 0x02
	case "aesgcm":
		ikm, err := hkdf.Key(sha256.New, secret, auth, "Content-Encoding: auth\x00", 32)
		if err != nil {
			return nil, nil, err
		}
		context := "\x00\x00\x41" + string(browserKey) + "\x00\x41" + string(localKey)
		if key, err = hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aesgcm\x00P-256"+context, 16); err != nil {
			return nil, nil, err
		}
		if nonce, err = hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00P-256"+context, 12); err != nil {
			return nil, nil, err
		}
		// The padding's length, the zeros, then the payload.
		padding := Padded - len(payload)
		plain = make([]byte, 2+Padded)
		binary.BigEndian.PutUint16(plain, uint16(padding))
		copy(plain[2+padding:], payload)
		headers["Encryption"] = "salt=" + encode(salt)
		headers["Crypto-Key"] = "dh=" + encode(localKey)
	default:
		return nil, nil, fmt.Errorf("the content encoding %q is not supported", encoding)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	sealed := gcm.Seal(nil, nonce, plain, nil)
	if encoding == "aesgcm" {
		return sealed, headers, nil
	}
	// RFC 8188's header: salt, record size, and the sender's key.
	body := make([]byte, 0, 16+4+1+len(localKey)+len(sealed))
	body = append(body, salt...)
	body = binary.BigEndian.AppendUint32(body, recordSize)
	body = append(body, byte(len(localKey)))
	body = append(body, localKey...)

	return append(body, sealed...), headers, nil
}

// sign is the VAPID token for an endpoint's push service: ES256 over its origin, the
// expiry and the subject.
func sign(endpoint string, vapid VAPID, now time.Time) (string, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("the subscription's endpoint is not a URL")
	}
	scalar, err := decode(vapid.Private)
	if err != nil {
		return "", errors.New("the VAPID private key is not base64url")
	}
	private, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), scalar)
	if err != nil {
		return "", errors.New("the VAPID private key is not a P-256 key")
	}
	claims, err := json.Marshal(struct {
		Audience string `json:"aud"`
		Expires  int64  `json:"exp"`
		Subject  string `json:"sub"`
	}{parsed.Scheme + "://" + parsed.Host, now.Add(tokenLife).Unix(), vapid.Subject})
	if err != nil {
		return "", err
	}
	signed := encode([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + encode(claims)
	digest := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, private, digest[:])
	if err != nil {
		return "", err
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	s.FillBytes(signature[32:])

	return signed + "." + encode(signature), nil
}

// Decrypt is what the browser does with a push: the payload, without its padding,
// from the body and headers Encrypt made. The tests read pushes with it.
func Decrypt(subscription Subscription, private string, body []byte, headers map[string]string) ([]byte, error) {
	scalar, err := decode(private)
	if err != nil {
		return nil, err
	}
	key, err := ecdh.P256().NewPrivateKey(scalar)
	if err != nil {
		return nil, err
	}
	auth, err := decode(subscription.Auth)
	if err != nil {
		return nil, err
	}
	var salt, senderKey, sealed []byte
	switch subscription.Encoding {
	case "aes128gcm":
		if len(body) < 21 || len(body) < 21+int(body[20]) {
			return nil, errors.New("the body is too short")
		}
		salt, senderKey, sealed = body[:16], body[21:21+int(body[20])], body[21+int(body[20]):]
	case "aesgcm":
		if salt, err = decode(strings.TrimPrefix(headers["Encryption"], "salt=")); err != nil {
			return nil, err
		}
		dh, _, _ := strings.Cut(strings.TrimPrefix(headers["Crypto-Key"], "dh="), ";")
		if senderKey, err = decode(dh); err != nil {
			return nil, err
		}
		sealed = body
	default:
		return nil, fmt.Errorf("the content encoding %q is not supported", subscription.Encoding)
	}
	sender, err := ecdh.P256().NewPublicKey(senderKey)
	if err != nil {
		return nil, err
	}
	// The browser's side of the same derivation: its private key, the sender's public.
	secret, err := key.ECDH(sender)
	if err != nil {
		return nil, err
	}
	browserKey := key.PublicKey().Bytes()
	var cek, nonce []byte
	switch subscription.Encoding {
	case "aes128gcm":
		ikm, err := hkdf.Key(sha256.New, secret, auth, "WebPush: info\x00"+string(browserKey)+string(senderKey), 32)
		if err != nil {
			return nil, err
		}
		cek, _ = hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
		nonce, _ = hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	default:
		ikm, err := hkdf.Key(sha256.New, secret, auth, "Content-Encoding: auth\x00", 32)
		if err != nil {
			return nil, err
		}
		context := "\x00\x00\x41" + string(browserKey) + "\x00\x41" + string(senderKey)
		cek, _ = hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aesgcm\x00P-256"+context, 16)
		nonce, _ = hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00P-256"+context, 12)
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		return nil, err
	}
	if subscription.Encoding == "aesgcm" {
		if len(plain) < 2 || int(binary.BigEndian.Uint16(plain))+2 > len(plain) {
			return nil, errors.New("the padding is malformed")
		}

		return plain[2+int(binary.BigEndian.Uint16(plain)):], nil
	}
	end := strings.LastIndexByte(string(plain), 0x02)
	if end < 0 {
		return nil, errors.New("the record has no delimiter")
	}

	return plain[:end], nil
}

// Verify checks a VAPID token against the public key it names, and answers its claims.
func Verify(token, public string) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.New("the token is not a JWT")
	}
	point, err := decode(public)
	if err != nil {
		return nil, err
	}
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point)
	if err != nil {
		return nil, err
	}
	signature, err := decode(parts[2])
	if err != nil || len(signature) != 64 {
		return nil, errors.New("the signature is malformed")
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])
	if !ecdsa.Verify(key, digest[:], r, s) {
		return nil, errors.New("the signature does not verify")
	}
	raw, err := decode(parts[1])
	if err != nil {
		return nil, err
	}
	var claims map[string]any

	return claims, json.Unmarshal(raw, &claims)
}

// decode reads base64url with or without padding, and the standard alphabet some
// clients send.
func decode(value string) ([]byte, error) {
	value = strings.TrimRight(strings.NewReplacer("+", "-", "/", "_").Replace(strings.TrimSpace(value)), "=")

	return base64.RawURLEncoding.DecodeString(value)
}

func encode(value []byte) string { return base64.RawURLEncoding.EncodeToString(value) }
