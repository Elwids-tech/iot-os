package feature_test

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"app/tests"
)

// Brands where only the PHP application's own tests checked them.

// An uploaded image is stored as its pixels only: what else the file says, such as
// where a photo was taken, is not published with it.
func Test_v1_billing_accounts_brand_images_KeepsNothingButPixels(t *testing.T) {
	client := tests.New(t)
	const secret = "secret-location-51.5,-0.1"
	var drawn bytes.Buffer
	if err := png.Encode(&drawn, image.NewNRGBA(image.Rect(0, 0, 100, 40))); err != nil {
		t.Fatal(err)
	}
	// A tEXt chunk after the header: its length, its type and text, and their checksum.
	chunk := []byte("tEXtComment\x00" + secret)
	text := append(binary.BigEndian.AppendUint32(nil, uint32(len(chunk)-4)), chunk...)
	text = binary.BigEndian.AppendUint32(text, crc32.ChecksumIEEE(chunk))
	const header = 33
	picture := bytes.Join([][]byte{drawn.Bytes()[:header], text, drawn.Bytes()[header:]}, nil)

	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	part, err := writer.CreateFormFile("image", "logo.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(picture)
	writer.Close()
	owner := signedInPerson(t, client, "admin@example.test")
	res := owner.Send(http.MethodPost, acmeGroup+"/brand/images/logo", json.RawMessage(form.Bytes()),
		map[string]string{"Origin": tests.Origin, "Content-Type": writer.FormDataContentType()})
	answers(t, res, http.StatusOK)

	key := value[string](t, client, `select a.uuid::text || left(a.content_hash, 12) from public.brand_assets a join public.brands b on b.logo_asset_id = a.id where b.billing_account_id = 1`)
	stored := tests.NewBrowser(t, client.Client).Send(http.MethodGet, "/api/v1/brand-assets/"+key+"/logo", nil, nil)
	if size, err := png.DecodeConfig(strings.NewReader(stored.Body)); err != nil || size.Width != 100 || size.Height != 40 {
		t.Fatalf("stored %+v: %v", size, err)
	}
	if strings.Contains(stored.Body, secret) || strings.Contains(stored.Body, "tEXt") {
		t.Error("the stored image keeps the upload's text")
	}
}

// The brand's name goes into generated C comments, and cannot end one.
func Test_v1_firmware_starters_AProductNameCannotCloseAComment(t *testing.T) {
	client := tests.NewWithEnv(t, map[string]string{
		"IOT_FIRMWARE_PATH":  filepath.Join(tests.Root(), "firmware"),
		"IOT_CONTRACTS_PATH": filepath.Join(tests.Root(), "contracts"),
	})
	exec(t, client, recordedSQL(t, "firmware-starters.setup"))
	exec(t, client, `update public.brands set product_name = 'Acme */ Monitor' where billing_account_id = 1`)
	starter := tests.Recorded(t, "firmware-starters.direct.linux").Request
	res := signedInPerson(t, client, "admin@example.test").Send(starter.Method, starter.Path, starter.Body, nil)
	answers(t, res, http.StatusOK)
	var body struct {
		Data struct {
			Archive string `json:"archive_base64"`
		}
	}
	if err := json.Unmarshal([]byte(res.Body), &body); err != nil {
		t.Fatal(err)
	}
	archive, err := base64.StdEncoding.DecodeString(body.Data.Archive)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	named := 0
	for _, file := range reader.File {
		if !strings.HasSuffix(file.Name, ".c") && !strings.HasSuffix(file.Name, ".h") {
			continue
		}
		opened, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		source, err := io.ReadAll(opened)
		opened.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(source), "Acme */") {
			t.Errorf("%s lets the name close a comment", file.Name)
		}
		if strings.Contains(string(source), "Acme * / Monitor") {
			named++
		}
	}
	if named == 0 {
		t.Error("no file names the product")
	}
}

// The manifest an address answers is the one the portal is built with, under the
// brand's name: the two are written in different places and must agree.
func Test_v1_portal_manifest_IsThePortalBuilds(t *testing.T) {
	config, err := os.ReadFile(filepath.Join(tests.Root(), "apps/portal/vite.config.ts"))
	if err != nil {
		t.Fatal(err)
	}
	res := tests.NewBrowser(t, addressClient(t, nil).Client).Send(http.MethodGet, "/api/v1/portal/manifest.webmanifest", nil, onDomain)
	answers(t, res, http.StatusOK, `"name":"Acme Monitor"`)
	var manifest map[string]any
	if err := json.Unmarshal([]byte(res.Body), &manifest); err != nil {
		t.Fatal(err)
	}
	icons, _ := manifest["icons"].([]any)
	if len(icons) != 4 {
		t.Errorf("%d icons", len(icons))
	}
	for _, icon := range icons {
		entry := icon.(map[string]any)
		if line := fmt.Sprintf(`src: "%s", sizes: "%s"`, entry["src"], entry["sizes"]); !strings.Contains(string(config), line) {
			t.Errorf("the portal's build has no icon %s", line)
		}
	}
	for member, value := range manifest {
		if member == "name" || member == "short_name" || member == "icons" || member == "lang" {
			continue
		}
		if line := fmt.Sprintf(`%s: "%s"`, member, value); !strings.Contains(string(config), line) {
			t.Errorf("the portal's build does not say %s", line)
		}
	}
}
