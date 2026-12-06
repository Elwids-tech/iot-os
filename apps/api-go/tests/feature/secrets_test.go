package feature_test

import (
	"encoding/json"
	osexec "os/exec"
	"path/filepath"
	"slices"
	"testing"

	"app/domain/authentication"
	"app/tests"
)

// Two-step secrets and recovery codes (spec 041, T043): what one build seals, the other
// opens. The PHP side is the PHP application's own encrypter, run with the test key.

// encrypterPHP runs PHP with the PHP application's packages and an encrypter holding
// the key the Go tests use, as `$e`.
func encrypterPHP(t *testing.T, code string, args ...string) []byte {
	t.Helper()
	script := `require $argv[1]; $e = new Illuminate\Encryption\Encrypter(base64_decode('AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA='), 'AES-256-CBC'); ` + code
	command := osexec.Command("php", append([]string{"-r", script, "--", filepath.Join(tests.Root(), "apps", "api", "vendor", "autoload.php")}, args...)...)
	out, err := command.Output()
	if err != nil {
		t.Fatalf("PHP failed: %v\n%s", err, out)
	}

	return out
}

var (
	secret = "JBSWY3DPEHPK3PXP"
	codes  = []string{"abcdefghij-klmnopqrst", "UVWXYZ0123-4567abcdef", "a/b-é"}
)

func TestTwoStepSecretsSealedByPHPOpenHere(t *testing.T) {
	ctx := tests.New(t).Context()
	var sealed struct{ Secret, Codes string }
	if err := json.Unmarshal(encrypterPHP(t, `echo json_encode(['Secret' => $e->encrypt($argv[2]), 'Codes' => $e->encrypt(json_encode(json_decode($argv[3])))]);`,
		secret, `["abcdefghij-klmnopqrst","UVWXYZ0123-4567abcdef","a/b-é"]`), &sealed); err != nil {
		t.Fatal(err)
	}

	if opened, err := authentication.OpenSecret(ctx, sealed.Secret); err != nil || opened != secret {
		t.Errorf("PHP's sealed secret opens as %q (%v)", opened, err)
	}
	if opened, err := authentication.OpenRecoveryCodes(ctx, sealed.Codes); err != nil || !slices.Equal(opened, codes) {
		t.Errorf("PHP's sealed recovery codes open as %q (%v)", opened, err)
	}
}

func TestTwoStepSecretsSealedHereOpenInPHP(t *testing.T) {
	ctx := tests.New(t).Context()
	sealedSecret, err := authentication.SealSecret(ctx, secret)
	if err != nil {
		t.Fatal(err)
	}
	sealedCodes, err := authentication.SealRecoveryCodes(ctx, codes)
	if err != nil {
		t.Fatal(err)
	}

	var opened struct {
		Secret string
		Codes  []string
	}
	if err := json.Unmarshal(encrypterPHP(t, `echo json_encode(['Secret' => $e->decrypt($argv[2]), 'Codes' => json_decode($e->decrypt($argv[3]), true)]);`,
		sealedSecret, sealedCodes), &opened); err != nil {
		t.Fatal(err)
	}
	if opened.Secret != secret || !slices.Equal(opened.Codes, codes) {
		t.Errorf("PHP opens %+v", opened)
	}
}

func TestASecretSealedWithAnotherKeyDoesNotOpen(t *testing.T) {
	ctx := tests.New(t).Context()
	other := encrypterPHP(t, `echo (new Illuminate\Encryption\Encrypter(random_bytes(32), 'AES-256-CBC'))->encrypt($argv[2]);`, secret)
	if _, err := authentication.OpenSecret(ctx, string(other)); err == nil {
		t.Error("a secret sealed with another key opens")
	}
}
