package tests

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"testing"
)

// Passkey is a passkey in software (spec 041, T045): it answers WebAuthn options as a
// browser's authenticator does, with "none" attestation and an ES256 key, in the JSON a
// browser posts (`PublicKeyCredential.toJSON()`). The key comes from a fixed phrase, so the
// zero Passkey is the one the recorded examples were made with. It signs nothing but tests.
type Passkey struct {
	// Phrase makes the key and ID is the credential's id; the recorded passkey's when empty.
	Phrase, ID string
}

const passkeyOrigin = "http://localhost:5173"

type passkeyOptions struct {
	Challenge string `json:"challenge"`
	RPID      string `json:"rpId"`
	RP        struct {
		ID string `json:"id"`
	} `json:"rp"`
}

func readPasskeyOptions(t testing.TB, text string) passkeyOptions {
	t.Helper()
	var wrapped struct {
		Options *passkeyOptions `json:"options"`
	}
	var options passkeyOptions
	if err := json.Unmarshal([]byte(text), &wrapped); err != nil {
		t.Fatalf("the passkey's options: %v: %s", err, text)
	}
	if wrapped.Options != nil {
		return *wrapped.Options
	}
	if err := json.Unmarshal([]byte(text), &options); err != nil {
		t.Fatalf("the passkey's options: %v: %s", err, text)
	}

	return options
}

// Register answers creation options (`navigator.credentials.create`).
func (p Passkey) Register(t testing.TB, options string) json.RawMessage {
	t.Helper()
	asked := readPasskeyOptions(t, options)
	id := p.id()
	key := p.key(t)
	public, err := key.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	// The public key as COSE: EC2, ES256, P-256.
	cose := append([]byte{0xa5, 0x01, 0x02, 0x03, 0x26, 0x20, 0x01, 0x21, 0x58, 0x20}, public[1:33]...)
	cose = append(append(cose, 0x22, 0x58, 0x20), public[33:]...)

	data := append(authenticatorData(asked.RP.ID, 0x45, 0), make([]byte, 16)...)
	data = binary.BigEndian.AppendUint16(data, uint16(len(id)))
	data = append(append(data, id...), cose...)
	attestation := append([]byte{0xa3}, cborText("fmt")...)
	attestation = append(append(attestation, cborText("none")...), cborText("attStmt")...)
	attestation = append(append(attestation, 0xa0), cborText("authData")...)
	attestation = append(append(attestation, 0x58, byte(len(data))), data...)
	if len(data) > 0xff {
		t.Fatalf("the authenticator data has %d bytes; cbor here writes up to 255", len(data))
	}

	return p.credential(t, map[string]any{
		"clientDataJSON": url64(clientData("webauthn.create", asked.Challenge)), "attestationObject": url64(attestation), "transports": []string{"internal"},
	})
}

// Sign answers request options (`navigator.credentials.get`) for the person the passkey
// was made for, whose handle it gives back.
func (p Passkey) Sign(t testing.TB, options, handle string, counter uint32) json.RawMessage {
	t.Helper()
	asked := readPasskeyOptions(t, options)
	client, data := clientData("webauthn.get", asked.Challenge), authenticatorData(asked.RPID, 0x05, counter)
	hashed := sha256.Sum256(client)
	digest := sha256.Sum256(append(data, hashed[:]...))
	signature, err := p.key(t).Sign(rand.Reader, digest[:], crypto.SHA256)
	if err != nil {
		t.Fatal(err)
	}

	return p.credential(t, map[string]any{
		"clientDataJSON": url64(client), "authenticatorData": url64(data), "signature": url64(signature), "userHandle": url64([]byte(handle)),
	})
}

func (p Passkey) id() string {
	if p.ID == "" {
		return "recorded-passkey-credential"
	}

	return p.ID
}

func (p Passkey) key(t testing.TB) *ecdsa.PrivateKey {
	t.Helper()
	phrase := p.Phrase
	if phrase == "" {
		phrase = "iot-os recorded passkey"
	}
	secret := sha256.Sum256([]byte(phrase))
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), secret[:])
	if err != nil {
		t.Fatal(err)
	}

	return key
}

func (p Passkey) credential(t testing.TB, response map[string]any) json.RawMessage {
	t.Helper()
	id := url64([]byte(p.id()))
	encoded, err := json.Marshal(map[string]any{"id": id, "rawId": id, "type": "public-key", "response": response,
		"clientExtensionResults": map[string]any{}, "authenticatorAttachment": "platform"})
	if err != nil {
		t.Fatal(err)
	}

	return encoded
}

func url64(bytes []byte) string { return base64.RawURLEncoding.EncodeToString(bytes) }

func clientData(ceremony, challenge string) []byte {
	return []byte(`{"type":"` + ceremony + `","challenge":"` + challenge + `","origin":"` + passkeyOrigin + `","crossOrigin":false}`)
}

// authenticatorData is the relying party's hash, the flags (user present and verified,
// and more) and the counter.
func authenticatorData(relyingParty string, flags byte, counter uint32) []byte {
	if relyingParty == "" {
		relyingParty = "localhost"
	}
	hash := sha256.Sum256([]byte(relyingParty))

	return binary.BigEndian.AppendUint32(append(hash[:], flags), counter)
}

func cborText(text string) []byte { return append([]byte{0x60 | byte(len(text))}, text...) }
