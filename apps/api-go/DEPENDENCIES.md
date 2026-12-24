# Dependencies of the Go API

One row per direct dependency in [`go.mod`](go.mod), added in the pull request that
needs the module (spec 041, FR-023 and FR-024;
[research R13](../../specs/041-laravel-go-api/research.md#r13-third-party-modules)).
Versions are exact, `go.sum` is committed, and CI runs `go mod verify` and
`govulncheck` on every change and every night
([`api-go.yml`](../../.github/workflows/api-go.yml)).

A module that touches sign-in, tokens, authorization, encryption or payments is
**sensitive**: its source is read for the paths we use before it is adopted, and the
row says who read it.

| Module | Version | Maintainer | Stores, signs or sends | Sensitive | Reviewed | Decision |
| --- | --- | --- | --- | --- | --- | --- |
| `go.laravel.com` | v0.5.0 | Laravel | The framework: HTTP server, router, database layer, queue, scheduler, sessions, cache, console. Phase 1 uses the server, the database layer, the scheduler and the console; sign-in by session since pull request 2b | Yes, from the phase that ports sign-in | 2026-12-03, pull request 1b: the paths Phase 1 uses were read (boot, middleware order, `db`, migrations, ticks, the scheduler, `laraveltest`). 2026-12-04, pull request 2b, the first sign-in: read `auth` (session sign-in, sign-out, the check that ends a session when the password changes), `hash`, `cookie` and the `EncryptCookies`, `StartSession`, `ValidateCSRFToken` and `HandleCORS` middleware, the database session store and the cache's counters. Found and handled: `HandleCORS`'s zero value answers `/api` to every origin with `*` (replaced by `support/api.CORS`); the CSRF check passes any request a browser marks `Sec-Fetch-Site: same-origin`, which the portal on its own origin never is; it parses the body first, so a broken JSON body is `400` before the application sees it (`support/api.BrokenJSON`). A cookie the PHP application encrypted decrypts here, shown by a test | Adopted for the experiment (ADR-057). A 0.x release: pinned exactly, upgraded on purpose. 2026-12-11, v0.1.1 → v0.3.0 by the module's `docs/upgrade.md`: `User` implements `auth.Authenticatable` (the same identifier text, so sessions keep matching), `cache.Lock` lost its context, and a CSRF mismatch, now `403` with `X-CSRF-Error`, is answered `419` as in PHP (`support/api.Errors`). Trusted proxies are listed by address, so the new meaning of `*` does not apply. 2026-12-20, v0.3.0 → v0.4.0 by the same guide: `authentication.Users` implements the new `FindByEmail` (the sign-in match; this application sends no framework password reset). Nothing else applies here: no relationship helpers, `Attach`, `OnFinish` or `ValidateInInto` calls, no model embeds `model.Model`, no generated ULIDs, and no framework input middleware is registered, so `r.JSON` now applying it changes nothing (the PHP trimming stays in `support/input`). New: requests whose body stops for 60 s end (`SERVER_BODY_TIMEOUT`). 2026-12-24, v0.4.0 → v0.5.0 by the same guide: a notification's `Messages` takes the context first; no mailables and no `Input.Mismatches` calls here. New: a statement outside a transaction that loses its connection is sent once more, so it can apply twice. The writes of money (the assistant's budget, invoice numbers, overage) run in transactions, which are not retried; the additive ones outside are counters. Our own rate limits (`support/api.Throttle`) keep counting each IPv6 address by itself: the framework's now count a /64 together, with `r.IPNetwork()` |
| `github.com/jackc/pgx/v5` | v5.13.0 | Jack Christensen | The PostgreSQL driver. The framework already needs it; the tests use it directly to prepare their database as a superuser | No | 2026-12-03, pull request 1b. The runtime uses the same driver. 2026-12-24, v5.13.0: its changelog read; fixes a panic on malformed server responses (GHSA-w9rp-vfrh-q8vv) | Adopted |
| `github.com/santhosh-tekuri/jsonschema/v6` | v6.0.3 | Santhosh Kumar Tekuri | JSON Schema validation of responses against `contracts/internal`. Tests only: nothing in the served binary imports it | No | 2026-12-03, pull request 1b | Adopted for tests |
| `rsc.io/qr` | v0.2.0 | Russ Cox (the Go authors' licence, BSD) | Draws the QR code a person scans to set up two-step sign-in: the authenticator address, secret included, as a grid of modules. Nothing leaves the process | No: it encodes what it is given and keeps nothing | 2026-12-06, pull request 4a: the root package and `coding` read; pure Go, no cgo (only the unused `libqrencode` package needs C); it uses mask 0 every time, which the QR standard allows and scanners read | Adopted. The PHP application draws the same address with BaconQrCode; the two pictures differ, the address does not |
| `github.com/go-webauthn/webauthn` | v0.18.2 | The go-webauthn project (BSD-3-Clause) | Checks passkey ceremonies: parses what the browser posts (CBOR attestation, client data), checks the challenge, origin, relying party, user presence and verification, and the signature against the stored key. Stores and sends nothing: this application stores the credential in the PHP library's JSON itself | Yes: sign-in | 2026-12-06, pull request 4c: read `protocol` for the paths used, `ParseCredentialCreationResponseBytes` and `ParseCredentialRequestResponseBytes`, `ParsedCredentialCreationData.Verify` (client data, the attestation object, the attested id equal to `rawId`), `ParsedCredentialAssertionData.Verify` (client data, authenticator data, the signature over it and the client data hash), `CollectedClientData.Verify` (ceremony type, the challenge compared in constant time, the origin) and the `none` attestation format. The `webauthn` package (its own sessions and user interface) and the metadata service are not used. Counters, backup flags, the user handle and duplicates are checked here, in the PHP library's order. A passkey either build added signs in on the other, shown by tests that drive the PHP-side software authenticator | Adopted. The PHP application uses web-auth/webauthn-lib through laravel/passkeys |

Not adopted for the OAuth server (pull request 421, T075): a Go OAuth server or JWT
module. The tokens PHP already issued have to keep working, so this build writes
Passport's own formats, which only the standard library needs: RS256 over SHA-256
(`crypto/rsa`) for access tokens, and Defuse's password format (PBKDF2, HKDF,
AES-256-CTR and HMAC-SHA256, all in the standard library since Go 1.24) for codes
and refresh tokens ([`support/passport`](support/passport/passport.go)). Tests have
PHP's lcobucci/jwt and defuse/php-encryption open what this build writes, and this
build open what they wrote.

Not adopted: the Go port of the PHP application's permission package, published by
that package's maintainers. Its source has **not** been read. Pull request 3a reads
the permission and role tables with its own queries
([`domain/authorization`](domain/authorization/authorization.go)), checked against
what the PHP application answers the same people. The port is reviewed before
anything here depends on it (spec 041, T034).

The Go toolchain is pinned in `go.mod` too: `go 1.27.3` is the language version the
runtime also uses, and `toolchain go1.27.5` is what builds this application, because
`govulncheck` reports GO-2026-6859 in `net/http` of 1.27.3 and six more advisories in
`encoding/json`, `net/http` and `mime/multipart` of 1.27.4 (GO-2026-7037 among them).
| `github.com/yuin/goldmark` | v1.8.8 | Yusuke Inuzuka (MIT) | Renders the Help library's Markdown as HTML, as the PHP application does with League CommonMark (`html_input: strip`, no unsafe links). Stores and sends nothing | No | 2026-12-09, pull request 13h: the parser, the HTML renderer and its raw HTML and dangerous address handling read; pure Go, no cgo. Its output equalled League CommonMark 2.10's on all 213 sections of the library; raw HTML is left out by a renderer of our own, as `strip` does | Adopted |
| `golang.org/x/image` | v0.49.0 | The Go authors (BSD-3-Clause) | Decodes WebP uploads and resamples brand images into their stored sizes. Stores and sends nothing: the application stores the PNGs it encodes with the standard library | No | 2026-12-13, pull request 471: `webp` (decoder only) and `draw` (`CatmullRom.Scale`) read; pure Go | Adopted. The PHP application uses GD; the two builds' pixels differ slightly, the sizes do not |
| `golang.org/x/net` | v0.65.0 | The Go authors (BSD-3-Clause) | `idna` turns a custom domain written in another script into the ASCII host it is stored as, as PHP's `idn_to_ascii` does. Sends nothing | No | 2026-12-13, Part 13d: only `idna` (UTS #46, transitional) read; pure Go; already in the module graph through other dependencies | Adopted |
| `codeberg.org/go-pdf/fpdf` | v0.12.0 | The Go-PDF authors (MIT) | Writes invoices and credit notes as PDF (`support/pdf`): pages, text, rules and the part of each font used. Stores and sends nothing | No | 2026-12-14, T079: the paths used were read (TrueType fonts from memory, text output and measuring); pure Go, no cgo, and only its root package is built, so its barcode and PDF import modules are not. A character past U+FFFE would index outside its width table, so `pdf.Clean` replaces those first | Adopted (research R17). DejaVu Sans 2.37, the fonts dompdf uses, is embedded with its licence ([`support/pdf/fonts`](support/pdf/fonts/LICENSE)) |

Not adopted for card payments (pull request 531, T078): stripe-go. This build asks Stripe
a dozen things, form-encoded over HTTPS, and checks one HMAC-SHA256 signature, which the
standard library does ([`support/stripe`](support/stripe/stripe.go)). It sends the API
version the PHP application's stripe-php pins, so both builds read the same answers;
stripe-go pins its own. Tests hold each request to the one stripe-php sends.
