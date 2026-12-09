package feature_test

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"math"
	osexec "os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.laravel.com/laraveltest"

	"app/support/passport"
	"app/tests"
)

// The OAuth server agents and partner applications get their tokens from (spec 041,
// Part 12a, T075), replayed in the order the PHP application was asked. Codes and
// refresh tokens were sealed by the recording as league seals them, with the key both
// applications are given; access tokens are signed with a key pair the recording made,
// whose halves this build is given too. A token is made while answering, so each one
// this build issues is opened and held against the one PHP issued for the same
// request, and PHP opens this build's (Go to PHP); this build redeems a refresh token
// PHP issued (PHP to Go).

type oauthKeyPair struct {
	Private string `json:"private"`
	Public  string `json:"public"`
}

func oauthKeys(t *testing.T) oauthKeyPair {
	t.Helper()
	var keys oauthKeyPair
	if err := json.Unmarshal(tests.Recorded(t, "oauth.key").Request.Body, &keys); err != nil {
		t.Fatal(err)
	}

	return keys
}

// oauthBuild is a build with agents and partner applications switched as given.
func oauthBuild(t *testing.T, keys oauthKeyPair, agents, partners, domains string) *laraveltest.Client {
	t.Helper()

	return tests.NewWithEnv(t, map[string]string{"IOT_AGENTS_ENABLED": agents, "IOT_PARTNER_CONNECTIONS_ENABLED": partners,
		"IOT_AGENTS_REDIRECT_DOMAINS": domains, "PASSPORT_PRIVATE_KEY": keys.Private, "PASSPORT_PUBLIC_KEY": keys.Public})
}

func recordedOrder(t *testing.T, name string) []string {
	t.Helper()
	var order []string
	if err := json.Unmarshal(tests.Recorded(t, name).Request.Body, &order); err != nil {
		t.Fatal(err)
	}

	return order
}

// issuedTokens is a token endpoint's answer that gave tokens.
type issuedTokens struct {
	Access    string  `json:"access_token"`
	Refresh   string  `json:"refresh_token"`
	ExpiresIn float64 `json:"expires_in"`
}

func issuedIn(t *testing.T, body []byte) issuedTokens {
	t.Helper()
	var tokens issuedTokens
	if err := json.Unmarshal(body, &tokens); err != nil {
		t.Fatal(err)
	}

	return tokens
}

// signed opens an access token, checking its signature with the public key.
func signed(t *testing.T, token string, key *rsa.PublicKey) (header, claims map[string]any) {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWT: %s", token)
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature); err != nil {
		t.Fatalf("the token's signature: %v", err)
	}
	for i, into := range []*map[string]any{&header, &claims} {
		raw, err := base64.RawURLEncoding.DecodeString(parts[i])
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, into); err != nil {
			t.Fatal(err)
		}
	}

	return header, claims
}

// opened opens a refresh token with the application key.
func opened(t *testing.T, token string) map[string]any {
	t.Helper()
	plain, err := passport.Open(token, passport.Key(tests.AppKey))
	if err != nil {
		t.Fatalf("the refresh token does not open: %v", err)
	}
	var payload map[string]any
	if err := json.Unmarshal(plain, &payload); err != nil {
		t.Fatal(err)
	}

	return payload
}

func number(value any) float64 {
	n, _ := value.(float64)

	return n
}

// sameTokens holds the tokens this build issued against those PHP issued for the same
// request: the same claims and payload, but for what names or times the token itself.
func sameTokens(t *testing.T, name string, got, want issuedTokens, key *rsa.PublicKey) {
	t.Helper()
	gotHeader, gotClaims := signed(t, got.Access, key)
	wantHeader, wantClaims := signed(t, want.Access, key)
	if !reflect.DeepEqual(gotHeader, wantHeader) {
		t.Errorf("%s: the token's header is %v, PHP's %v", name, gotHeader, wantHeader)
	}
	if id, _ := gotClaims["jti"].(string); len(id) != 80 {
		t.Errorf("%s: the token's id is %q", name, id)
	}
	if got.ExpiresIn < 3599 || got.ExpiresIn > 3600 {
		t.Errorf("%s: the answer says the token lasts %v seconds", name, got.ExpiresIn)
	}
	if lasts := number(gotClaims["exp"]) - number(gotClaims["iat"]); math.Abs(lasts-3600) > 1 {
		t.Errorf("%s: the token lasts %v seconds", name, lasts)
	}
	gotSame, wantSame := maps.Clone(gotClaims), maps.Clone(wantClaims)
	for _, made := range []string{"jti", "iat", "nbf", "exp"} {
		delete(gotSame, made)
		delete(wantSame, made)
	}
	if !reflect.DeepEqual(gotSame, wantSame) {
		t.Errorf("%s: the token's claims are %v, PHP's %v", name, gotSame, wantSame)
	}
	if (got.Refresh == "") != (want.Refresh == "") {
		t.Fatalf("%s: a refresh token %q, PHP's %q", name, got.Refresh, want.Refresh)
	}
	if got.Refresh == "" {
		return
	}
	gotPayload, wantPayload := opened(t, got.Refresh), opened(t, want.Refresh)
	if gotPayload["access_token_id"] != gotClaims["jti"] {
		t.Errorf("%s: the refresh token is for %v, not %v", name, gotPayload["access_token_id"], gotClaims["jti"])
	}
	if lasts := number(gotPayload["expire_time"]) - number(gotClaims["iat"]); math.Abs(lasts-90*86400) > 5 {
		t.Errorf("%s: the refresh token lasts %v seconds", name, lasts)
	}
	for _, made := range []string{"refresh_token_id", "access_token_id", "expire_time"} {
		delete(gotPayload, made)
		delete(wantPayload, made)
	}
	if !reflect.DeepEqual(gotPayload, wantPayload) {
		t.Errorf("%s: the refresh token holds %v, PHP's %v", name, gotPayload, wantPayload)
	}
}

func Test_passport_token(t *testing.T) {
	keys := oauthKeys(t)
	public := passport.PublicKey(keys.Public)
	var made []issuedTokens

	t.Run("agents", func(t *testing.T) {
		client := oauthBuild(t, keys, "true", "false", "*")
		exec(t, client, recordedSQL(t, "oauth.setup"))
		agent := tests.NewBrowser(t, client.Client)
		for _, name := range recordedOrder(t, "oauth.order") {
			res := agent.Replay(name)
			if recorded := tests.Recorded(t, name); recorded.Response.Status == 200 && res.Status == 200 {
				got := issuedIn(t, []byte(res.Body))
				sameTokens(t, name, got, issuedIn(t, recorded.Response.Body), public)
				made = append(made, got)
			}
		}
		organizationEffects(t, client, "oauth.effects")
	})

	t.Run("a refresh token PHP issued", func(t *testing.T) {
		client := oauthBuild(t, keys, "true", "false", "*")
		exec(t, client, recordedSQL(t, "oauth.setup"))
		exec(t, client, recordedSQL(t, "oauth.issued"))
		php := issuedIn(t, tests.Recorded(t, "oauth.token.code").Response.Body)
		res := tests.NewBrowser(t, client.Client).Send("POST", "/oauth/token", map[string]string{
			"grant_type": "refresh_token", "client_id": "00000000-0000-4000-8000-00000000ac01", "refresh_token": php.Refresh,
		}, map[string]string{})
		if res.Status != 200 {
			t.Fatalf("PHP's refresh token: %d %s", res.Status, res.Body)
		}
		// As PHP answered refreshing a token of its own.
		sameTokens(t, "PHP's refresh token", issuedIn(t, []byte(res.Body)), issuedIn(t, tests.Recorded(t, "oauth.token.refresh").Response.Body), public)
		_, claims := signed(t, php.Access, public)
		if revoked := value[bool](t, client, "select revoked from public.oauth_access_tokens where id = $1", claims["jti"]); !revoked {
			t.Error("the access token PHP issued is not revoked once refreshed")
		}
	})

	t.Run("PHP opens what this build issued", func(t *testing.T) {
		if len(made) == 0 {
			t.Skip("no tokens issued")
		}
		tokens, err := json.Marshal(made)
		if err != nil {
			t.Fatal(err)
		}
		pair, err := json.Marshal(keys)
		if err != nil {
			t.Fatal(err)
		}
		// Passport's own reading: lcobucci checks the signature and the times, league
		// opens the refresh token with the key Passport gives it.
		script := `require $argv[1];
$keys = json_decode($argv[2]);
$config = Lcobucci\JWT\Configuration::forAsymmetricSigner(new Lcobucci\JWT\Signer\Rsa\Sha256,
    Lcobucci\JWT\Signer\Key\InMemory::plainText($keys->private), Lcobucci\JWT\Signer\Key\InMemory::plainText($keys->public));
$constraints = [new Lcobucci\JWT\Validation\Constraint\SignedWith($config->signer(), $config->verificationKey()),
    new Lcobucci\JWT\Validation\Constraint\LooseValidAt(new class implements Psr\Clock\ClockInterface { public function now(): DateTimeImmutable { return new DateTimeImmutable(); } })];
$read = [];
foreach (json_decode($argv[3]) as $token) {
    $jwt = $config->parser()->parse($token->access_token);
    $read[] = ['valid' => $config->validator()->validate($jwt, ...$constraints), 'jti' => $jwt->claims()->get('jti'),
        'sub' => $jwt->claims()->get('sub'), 'aud' => $jwt->claims()->get('aud'), 'scopes' => $jwt->claims()->get('scopes'),
        'refresh' => $token->refresh_token === '' ? null : json_decode(Defuse\Crypto\Crypto::decryptWithPassword($token->refresh_token,
            base64_decode('AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=')), true)];
}
echo json_encode($read);`
		command := osexec.Command("php", "-r", script, "--", filepath.Join(tests.Root(), "apps", "api", "vendor", "autoload.php"), string(pair), string(tokens))
		out, err := command.Output()
		if err != nil {
			t.Fatalf("PHP failed: %v\n%s", err, out)
		}
		var read []struct {
			Valid   bool           `json:"valid"`
			ID      string         `json:"jti"`
			Subject string         `json:"sub"`
			Scopes  []any          `json:"scopes"`
			Refresh map[string]any `json:"refresh"`
		}
		if err := json.Unmarshal(out, &read); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		for i, token := range made {
			_, claims := signed(t, token.Access, public)
			if !read[i].Valid || read[i].ID != claims["jti"] || read[i].Subject != claims["sub"] {
				t.Errorf("PHP reads token %d as %+v; it holds %v", i, read[i], claims)
			}
			if token.Refresh != "" && !reflect.DeepEqual(read[i].Refresh, opened(t, token.Refresh)) {
				t.Errorf("PHP opens refresh token %d as %v", i, read[i].Refresh)
			}
		}
	})

	t.Run("partner applications only", func(t *testing.T) {
		client := oauthBuild(t, keys, "false", "true", "*")
		tests.NewBrowser(t, client.Client).Replay("oauth.token.partners-only")
	})
	t.Run("neither", func(t *testing.T) {
		client := oauthBuild(t, keys, "false", "false", "*")
		tests.NewBrowser(t, client.Client).Replay("oauth.token.off")
	})
}

// Dynamic client registration (RFC 7591), as laravel/mcp answers it: each from an
// address of its own.
func Test_mcp_oauth_register(t *testing.T) {
	keys := oauthKeys(t)
	t.Run("any return address", func(t *testing.T) {
		client := oauthBuild(t, keys, "true", "false", "*")
		for _, name := range []string{"oauth.register", "oauth.register.no-name", "oauth.register.named", "oauth.register.empty",
			"oauth.register.not-a-list", "oauth.register.none", "oauth.register.too-many", "oauth.register.not-a-url",
			"oauth.register.custom-scheme", "oauth.register.user-info", "oauth.register.row-type", "oauth.register.second-row",
			"oauth.register.long-name", "oauth.register.name-type", "oauth.register.bad-logo", "oauth.register.bad-logo-and-row",
			"oauth.register.logo"} {
			tests.NewBrowser(t, client.Client).Replay(name)
		}
		organizationEffects(t, client, "oauth.registered")
	})
	t.Run("some domains", func(t *testing.T) {
		client := oauthBuild(t, keys, "true", "false", "https://claude.example.test,http://localhost")
		for _, name := range []string{"oauth.register.domains.claude", "oauth.register.domains.local", "oauth.register.domains.elsewhere",
			"oauth.register.domains.prefix"} {
			tests.NewBrowser(t, client.Client).Replay(name)
		}
	})
	t.Run("partner applications only", func(t *testing.T) {
		client := oauthBuild(t, keys, "false", "true", "*")
		tests.NewBrowser(t, client.Client).Replay("oauth.register.partners-only")
	})
}

// What an agent reads to find the server (RFC 9728, RFC 8414).
func Test_mcp_oauth_discovery(t *testing.T) {
	keys := oauthKeys(t)
	t.Run("agents", func(t *testing.T) {
		client := oauthBuild(t, keys, "true", "false", "*")
		for _, name := range []string{"oauth.discovery.resource", "oauth.discovery.resource.nested", "oauth.discovery.server", "oauth.discovery.server.nested"} {
			tests.NewBrowser(t, client.Client).Replay(name)
		}
	})
	t.Run("partner applications only", func(t *testing.T) {
		tests.NewBrowser(t, oauthBuild(t, keys, "false", "true", "*").Client).Replay("oauth.discovery.partners-only")
	})
	t.Run("neither", func(t *testing.T) {
		tests.NewBrowser(t, oauthBuild(t, keys, "false", "false", "*").Client).Replay("oauth.discovery.off")
	})
}
