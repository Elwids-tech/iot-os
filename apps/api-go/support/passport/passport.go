// Package passport writes and reads what the PHP application's OAuth server
// (laravel/passport over league/oauth2-server) issues, in the same form, so a code, an
// access token or a refresh token either build issued works on the other (spec 041,
// T075).
//
//   - Authorization codes and refresh tokens are JSON sealed by defuse/php-encryption's
//     Crypto::encryptWithPassword, with the application's key as the password:
//     Passport hands league its encrypter's key, a string, and league seals with a
//     password when its key is one.
//   - Access tokens are JWTs signed RS256 with the platform's private key, written as
//     lcobucci/jwt writes them.
package passport

import (
	"bytes"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"app/support/php"
)

// defuse/php-encryption's Core constants (version 2).
var version = []byte{0xDE, 0xF5, 0x02, 0x00}

const (
	saltSize       = 32
	blockSize      = 16
	keySize        = 32
	macSize        = 32
	minimumSize    = 84
	iterations     = 100000
	encryptionInfo = "DefusePHP|V2|KeyForEncryption"
	authInfo       = "DefusePHP|V2|KeyForAuthentication"
)

// ErrSealed is any sealed text that does not open: bad hex, too short, another
// version, another key or changed bytes. Defuse says no more than that either.
var ErrSealed = errors.New("passport: the sealed text does not open with this key")

// keys derives Defuse's authentication and encryption keys from a password and salt
// (KeyOrPassword::deriveKeys): PBKDF2 over the password's SHA-256, then HKDF twice.
func keys(password, salt []byte) (auth, encryption []byte, err error) {
	prehash := sha256.Sum256(password)
	prekey, err := pbkdf2.Key(sha256.New, string(prehash[:]), salt, iterations, keySize)
	if err != nil {
		return nil, nil, err
	}
	if auth, err = hkdf.Key(sha256.New, prekey, salt, authInfo, keySize); err != nil {
		return nil, nil, err
	}
	encryption, err = hkdf.Key(sha256.New, prekey, salt, encryptionInfo, keySize)

	return auth, encryption, err
}

// Seal is Crypto::encryptWithPassword: version, salt, IV, AES-256-CTR, HMAC-SHA256,
// written in lower-case hex.
func Seal(plaintext, password []byte) (string, error) {
	head := make([]byte, len(version)+saltSize+blockSize)
	copy(head, version)
	if _, err := rand.Read(head[len(version):]); err != nil {
		return "", err
	}
	salt, iv := head[len(version):len(version)+saltSize], head[len(version)+saltSize:]
	auth, encryption, err := keys(password, salt)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(encryption)
	if err != nil {
		return "", err
	}
	sealed := make([]byte, len(head)+len(plaintext), len(head)+len(plaintext)+macSize)
	copy(sealed, head)
	cipher.NewCTR(block, iv).XORKeyStream(sealed[len(head):], plaintext)
	mac := hmac.New(sha256.New, auth)
	mac.Write(sealed)

	return hex.EncodeToString(mac.Sum(sealed)), nil
}

// Open is Crypto::decryptWithPassword.
func Open(text string, password []byte) ([]byte, error) {
	sealed, err := hex.DecodeString(text)
	if err != nil || len(sealed) < minimumSize || !bytes.Equal(sealed[:len(version)], version) {
		return nil, ErrSealed
	}
	salt := sealed[len(version) : len(version)+saltSize]
	iv := sealed[len(version)+saltSize : len(version)+saltSize+blockSize]
	body, given := sealed[:len(sealed)-macSize], sealed[len(sealed)-macSize:]
	auth, encryption, err := keys(password, salt)
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, auth)
	mac.Write(body)
	if !hmac.Equal(mac.Sum(nil), given) {
		return nil, ErrSealed
	}
	block, err := aes.NewCipher(encryption)
	if err != nil {
		return nil, err
	}
	plaintext := make([]byte, len(body)-len(version)-saltSize-blockSize)
	cipher.NewCTR(block, iv).XORKeyStream(plaintext, body[len(version)+saltSize+blockSize:])

	return plaintext, nil
}

// Key is the application's key as Laravel's encrypter holds it: APP_KEY, base64
// decoded after a `base64:` prefix.
func Key(appKey string) []byte {
	if encoded, found := strings.CutPrefix(appKey, "base64:"); found {
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err == nil {
			return decoded
		}
	}

	return []byte(appKey)
}

// Identifier is AbstractGrant::generateUniqueIdentifier: 40 random bytes in hex.
func Identifier() (string, error) {
	random := make([]byte, 40)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}

	return hex.EncodeToString(random), nil
}

// Token is what an access token says (AccessTokenTrait::convertToJWT).
type Token struct {
	// Client is the audience, the client the token was issued to.
	Client string
	// ID is the token's row in oauth_access_tokens.
	ID string
	// Issued is both `iat` and `nbf`; league reads the clock once for each, which is
	// the same second and a microsecond or so apart.
	Issued  time.Time
	Expires time.Time
	// Subject is the person's id, or the client's for a client's own token.
	Subject string
	Scopes  []string
}

// Sign writes the token as lcobucci/jwt does for league: the header `typ` then `alg`,
// the claims in the builder's order, a single audience as text, a time as a whole
// number of seconds or with its microseconds, slashes and Unicode unescaped.
func Sign(token Token, key *rsa.PrivateKey) (string, error) {
	scopes, err := json.Marshal(nonNil(token.Scopes))
	if err != nil {
		return "", err
	}
	var claims strings.Builder
	claims.WriteString(`{"aud":` + text(token.Client) + `,"jti":` + text(token.ID))
	claims.WriteString(`,"iat":` + seconds(token.Issued) + `,"nbf":` + seconds(token.Issued))
	claims.WriteString(`,"exp":` + seconds(token.Expires) + `,"sub":` + text(token.Subject))
	claims.WriteString(`,"scopes":` + string(scopes) + `}`)

	signing := base64.RawURLEncoding.EncodeToString([]byte(`{"typ":"JWT","alg":"RS256"}`)) + "." +
		base64.RawURLEncoding.EncodeToString([]byte(claims.String()))
	digest := sha256.Sum256([]byte(signing))
	signature, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}

	return signing + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}

	return list
}

// text is a JSON string with slashes and Unicode as they are.
func text(value string) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)

	return strings.TrimSuffix(out.String(), "\n")
}

// seconds is MicrosecondBasedDateConversion: whole seconds, or seconds and microseconds
// as PHP writes the float.
func seconds(at time.Time) string {
	micro := at.Nanosecond() / 1000
	if micro == 0 {
		return strconv.FormatInt(at.Unix(), 10)
	}

	return php.FormatFloat(float64(at.Unix()) + float64(micro)/1e6)
}

// PrivateKey reads the platform's private key, PEM, as PKCS #8 or PKCS #1 (Passport
// reads a key written on one line with `\n` for its line breaks too).
func PrivateKey(text string) *rsa.PrivateKey {
	block, _ := pem.Decode([]byte(strings.ReplaceAll(text, `\n`, "\n")))
	if block == nil {
		return nil
	}
	if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		key, _ := parsed.(*rsa.PrivateKey)

		return key
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		return nil
	}

	return key
}

// PublicKey reads the platform's public key, PEM, as PKIX or PKCS #1.
func PublicKey(text string) *rsa.PublicKey {
	block, _ := pem.Decode([]byte(strings.ReplaceAll(text, `\n`, "\n")))
	if block == nil {
		return nil
	}
	if parsed, err := x509.ParsePKIXPublicKey(block.Bytes); err == nil {
		key, _ := parsed.(*rsa.PublicKey)

		return key
	}
	key, err := x509.ParsePKCS1PublicKey(block.Bytes)
	if err != nil {
		return nil
	}

	return key
}

// JWK is a public key as an application reads it (RFC 7517).
type JWK struct {
	Type      string `json:"kty"`
	Use       string `json:"use"`
	Algorithm string `json:"alg"`
	ID        string `json:"kid"`
	Modulus   string `json:"n"`
	Exponent  string `json:"e"`
}

// PublicJWK is the key named by its thumbprint (RFC 7638), so the same key always has
// the same name and another one never does.
func PublicJWK(key *rsa.PublicKey) JWK {
	n := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())
	thumbprint := sha256.Sum256([]byte(`{"e":"` + e + `","kty":"RSA","n":"` + n + `"}`))

	return JWK{Type: "RSA", Use: "sig", Algorithm: "RS256", ID: base64.RawURLEncoding.EncodeToString(thumbprint[:]), Modulus: n, Exponent: e}
}

// SignClaims signs claims for an application to check against the published key: a JWT of
// the given `typ` that names the key.
func SignClaims(kind string, claims []byte, key *rsa.PrivateKey) (string, error) {
	header, err := json.Marshal(struct {
		Type      string `json:"typ"`
		Algorithm string `json:"alg"`
		Key       string `json:"kid"`
	}{kind, "RS256", PublicJWK(&key.PublicKey).ID})
	if err != nil {
		return "", err
	}
	signing := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	signature, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}

	return signing + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// Signed parses a JWT and checks its RS256 signature by the key, and nothing else: it may
// be long past its time.
func Signed(token string, key *rsa.PublicKey) (header, claims map[string]any, ok bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, nil, false
	}
	if !decodePart(parts[0], &header) || header["enc"] != nil || header["alg"] != "RS256" {
		return nil, nil, false
	}
	if !decodePart(parts[1], &claims) {
		return nil, nil, false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, nil, false
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) != nil {
		return nil, nil, false
	}

	return header, claims, true
}

// Verify parses and checks a JWT as lcobucci/jwt does for league/oauth2-server: three
// parts, an RS256 signature by the key, issued and usable by now and not yet expired.
func Verify(token string, key *rsa.PublicKey, now time.Time) (map[string]any, bool) {
	_, claims, ok := Signed(token, key)
	if !ok {
		return nil, false
	}
	at := func(name string) (time.Time, bool, bool) {
		value, present := claims[name]
		if !present {
			return time.Time{}, false, true
		}
		seconds, isNumber := value.(float64)
		if !isNumber {
			text, isText := value.(string)
			parsed, err := strconv.ParseFloat(text, 64)
			if !isText || err != nil {
				return time.Time{}, true, false
			}
			seconds = parsed
		}
		whole, fraction := math.Modf(seconds)

		return time.Unix(int64(whole), int64(math.Round(fraction*1e6))*1e3), true, true
	}
	for _, name := range []string{"iat", "nbf"} {
		moment, present, ok := at(name)
		if !ok || (present && now.Before(moment)) {
			return nil, false
		}
	}
	expires, present, ok := at("exp")
	if !ok || (present && !now.Before(expires)) {
		return nil, false
	}

	return claims, true
}

func decodePart(part string, into *map[string]any) bool {
	raw, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		return false
	}

	return json.Unmarshal(raw, into) == nil && *into != nil
}

// Audience is the token's first audience, the client it was issued to.
func Audience(value any) string {
	switch aud := value.(type) {
	case string:
		return aud
	case []any:
		if len(aud) > 0 {
			first, _ := aud[0].(string)

			return first
		}
	}

	return ""
}
