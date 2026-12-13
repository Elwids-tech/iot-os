package branding

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg" // decodes JPEG uploads
	"image/png"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/storage"
	"go.laravel.com/web"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // decodes WebP uploads

	"app/support/api"
	"app/support/finfo"
	"app/support/input"
	"app/support/rules"
)

// Brand images (spec 036, research R2), as the PHP application's BrandImages keeps
// them. The type comes from the content, never the name or the browser. Every image is
// decoded and encoded again as PNG, so nothing but pixels survives; SVG is never
// accepted. Files go to the private disk and are served only through the public route,
// under a name that changes with the content.

// The roles an image plays (BrandAsset::ROLES).
const (
	RoleLogo     = "logo"
	RoleLogoDark = "logo_dark"
	RoleIcon     = "icon"
)

// imagesDisk is where the files are kept (BrandImages::DISK).
const imagesDisk = "local"

// The limits of `branding.images`.
const (
	MaxImageBytes = 1048576
	IconMin       = 512
	logoMax       = 2000
	iconMax       = 2048
)

// A logo is scaled down to fit this box, never up.
const (
	logoWidth  = 480
	logoHeight = 160
)

// maskableFill is how much of a maskable icon the image fills, inside the safe zone.
const maskableFill = 0.8

// ImageTypes are the types an upload may be (BrandImages::TYPES).
var ImageTypes = []string{"image/png", "image/jpeg", "image/webp"}

// ImageOwner is who an image belongs to: a billing account's brand or an
// organization's own logo.
type ImageOwner struct {
	BillingAccount *int64
	Organization   *int64
}

// imageRefusal is a refusal of an upload with a code clients can act on
// (BrandingRefusal::image): a 422 that names the `image` field.
func imageRefusal(code, message string) error {
	return input.Refuse(Refusal(422, code, message, "image"))
}

// Refusal is BrandingRefusal: a message, a code and, for a 422, the field's errors.
func Refusal(status int, code, message, field string) *web.Response {
	type withErrors struct {
		Message string              `json:"message"`
		Code    string              `json:"code"`
		Errors  map[string][]string `json:"errors,omitempty"`
	}
	body := withErrors{Message: message, Code: code}
	if field != "" {
		body.Errors = map[string][]string{field: {message}}
	}

	return web.JSON(body).WithStatus(status)
}

// variant is one stored size of an image.
type variant struct {
	Path   string `json:"path"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Bytes  int    `json:"bytes"`
}

// StoreImage checks an upload, stores its sizes and records the asset, returning its
// id. A refused image changes nothing; stored files are taken away again when the row
// cannot be written.
func StoreImage(ctx context.Context, upload *rules.Upload, role string, owner ImageOwner, actor *int64) (int64, error) {
	source, err := readImage(ctx, upload, role == RoleIcon)
	if err != nil {
		return 0, err
	}
	id := uuid.NewString()
	directory := "branding/" + id
	disk := storage.Use(imagesDisk)

	stored, err := func() (int64, error) {
		names, variants := renderImage(source, role == RoleIcon)
		kept := map[string]variant{}
		order := []string{}
		for i, name := range names {
			encoded, err := encodePNG(variants[i])
			if err != nil {
				return 0, err
			}
			path := directory + "/" + name + ".png"
			if err := disk.Put(ctx, path, encoded); err != nil {
				return 0, err
			}
			bounds := variants[i].Bounds()
			kept[name] = variant{Path: path, Width: bounds.Dx(), Height: bounds.Dy(), Bytes: len(encoded)}
			order = append(order, name)
		}
		original, err := encodePNG(source)
		if err != nil {
			return 0, err
		}
		hash := sha256.Sum256(original)
		at := date.Now(ctx).UTC().Format("2006-01-02 15:04:05")
		found, err := db.Select[int64](ctx, `insert into public.brand_assets (uuid, billing_account_id, organization_id, role, content_hash, variants,
				uploaded_by, created_at, updated_at) values (?, ?, ?, ?, ?, ?, ?, ?, ?) returning id`,
			id, owner.BillingAccount, owner.Organization, role, hex.EncodeToString(hash[:]), orderedJSON(order, kept), actor, at, at)
		if err != nil {
			return 0, err
		}

		return found[0], nil
	}()
	if err != nil {
		_ = disk.DeleteDirectory(ctx, directory)

		return 0, err
	}

	return stored, nil
}

// orderedJSON writes the variants in the order they were made, as PHP's array keeps
// them.
func orderedJSON(order []string, variants map[string]variant) string {
	var out strings.Builder
	out.WriteByte('{')
	for i, name := range order {
		if i > 0 {
			out.WriteByte(',')
		}
		key, _ := json.Marshal(name)
		value, _ := json.Marshal(variants[name])
		out.Write(key)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')

	return out.String()
}

// RetireImage marks a replaced or removed image: it is served for a day more, for pages
// already open, and then pruned.
func RetireImage(ctx context.Context, id *int64) error {
	if id == nil {
		return nil
	}
	_, err := db.Exec(ctx, `update public.brand_assets set replaced_at = ?, updated_at = ? where id = ?`,
		date.Now(ctx).UTC().Format("2006-01-02 15:04:05"), date.Now(ctx).UTC().Format("2006-01-02 15:04:05"), *id)

	return err
}

// readImage checks the upload and decodes it. Size and dimensions are checked before
// decoding, so a small file cannot expand into a huge bitmap.
func readImage(ctx context.Context, upload *rules.Upload, icon bool) (image.Image, error) {
	if len(upload.Content) > MaxImageBytes {
		return nil, imageRefusal("image_too_large", fmt.Sprintf("The image is larger than %s MB.", megabytes(MaxImageBytes)))
	}
	kind, err := finfo.MimeType(ctx, upload.Content)
	if err != nil {
		return nil, err
	}
	refusedType := imageRefusal("image_type", "Upload a PNG, JPEG or WebP image.")
	if !slices.Contains(ImageTypes, kind) {
		return nil, refusedType
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(upload.Content))
	if err != nil || config.Width < 1 || config.Height < 1 {
		return nil, refusedType
	}
	width, height := config.Width, config.Height

	if icon {
		if math.Abs(float64(width-height))/float64(max(width, height)) > 0.02 {
			return nil, imageRefusal("image_not_square", "The icon must be square.")
		}
		if min(width, height) < IconMin {
			return nil, imageRefusal("image_too_small", fmt.Sprintf("The icon must be at least %[1]d × %[1]d pixels.", IconMin))
		}
	}
	largest := logoMax
	if icon {
		largest = iconMax
	}
	if max(width, height) > largest {
		return nil, imageRefusal("image_too_large", fmt.Sprintf("The image is larger than %[1]d × %[1]d pixels.", largest))
	}

	decoded, _, err := image.Decode(bytes.NewReader(upload.Content))
	if err != nil {
		return nil, refusedType
	}
	source := image.NewNRGBA(decoded.Bounds())
	draw.Draw(source, source.Bounds(), decoded, decoded.Bounds().Min, draw.Src)

	return source, nil
}

// megabytes is PHP's `rtrim(rtrim(number_format($bytes / 1048576, 1), '0'), '.')`.
func megabytes(size int) string {
	text := strconv.FormatFloat(float64(size)/1048576, 'f', 1, 64)

	return strings.TrimRight(strings.TrimRight(text, "0"), ".")
}

// renderImage makes the stored sizes: a logo scaled to fit its box, or an icon's square
// sizes, the 180 one on white (iOS shows transparency as black) and a maskable one that
// fills its square.
func renderImage(source image.Image, icon bool) ([]string, []image.Image) {
	bounds := source.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if !icon {
		scale := math.Min(math.Min(float64(logoWidth)/float64(width), float64(logoHeight)/float64(height)), 1)
		to := image.Rect(0, 0, max(1, int(math.Round(float64(width)*scale))), max(1, int(math.Round(float64(height)*scale))))

		return []string{"logo"}, []image.Image{resample(source, bounds, to, 1, false)}
	}

	// An icon up to 2% off square is cropped to its centre.
	side := min(width, height)
	x, y := (width-side)/2, (height-side)/2
	crop := image.Rect(bounds.Min.X+x, bounds.Min.Y+y, bounds.Min.X+x+side, bounds.Min.Y+y+side)
	names, images := []string{}, []image.Image{}
	for _, size := range []int{512, 192, 64} {
		names = append(names, strconv.Itoa(size))
		images = append(images, resample(source, crop, image.Rect(0, 0, size, size), 1, false))
	}
	names = append(names, "180", "maskable")
	images = append(images, resample(source, crop, image.Rect(0, 0, 180, 180), 1, true),
		resample(source, crop, image.Rect(0, 0, 512, 512), maskableFill, true))

	return names, images
}

// resample draws part of the source into a new picture of the given size, filling
// only `fill` of it, centred: on white when opaque, else on transparency.
func resample(source image.Image, from, to image.Rectangle, fill float64, opaque bool) image.Image {
	target := image.NewNRGBA(to)
	operation := xdraw.Src
	if opaque {
		draw.Draw(target, to, image.NewUniform(color.White), image.Point{}, draw.Src)
		operation = xdraw.Over
	}
	drawWidth := int(math.Round(float64(to.Dx()) * fill))
	drawHeight := int(math.Round(float64(to.Dy()) * fill))
	left, top := (to.Dx()-drawWidth)/2, (to.Dy()-drawHeight)/2
	xdraw.CatmullRom.Scale(target, image.Rect(left, top, left+drawWidth, top+drawHeight), source, from, operation, nil)

	return target
}

func encodePNG(picture image.Image) ([]byte, error) {
	var out bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestCompression}
	if err := encoder.Encode(&out, picture); err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}

// ServeImage answers `GET /v1/brand-assets/{asset}/{variant}` (`v1.brand-assets.show`):
// a stored size of an image, public because the sign-in page shows it before anyone
// signs in. Its name carries the start of its content hash, so it is cached for a year
// and a changed image gets a new address. Unknown, pruned and mismatched names answer
// 404.
func ServeImage(r *web.Request) *web.Response {
	asset, named := r.PathValue("asset"), r.PathValue("variant")
	notFound := api.Message(404, "")
	found, err := db.Select[struct {
		UUID        string
		ContentHash string
		Variants    string
	}](r, `select uuid::text as uuid, content_hash, variants::text as variants from public.brand_assets where uuid = ? limit 1`, asset[:36])
	if err != nil {
		return web.Fail(err)
	}
	if len(found) == 0 || found[0].UUID+found[0].ContentHash[:min(hashLength, len(found[0].ContentHash))] != asset {
		return notFound
	}
	res, err := imageResponse(r, found[0].Variants, named)
	if err != nil {
		return web.Fail(err)
	}
	if res == nil {
		return notFound
	}

	return res.WithHeader("Cache-Control", "immutable, max-age=31536000, public")
}

// imageResponse is BrandImages::response: one stored size of an image, or nil when the
// size or its file is missing. The caller says how long it may be cached.
func imageResponse(r *web.Request, stored, named string) (*web.Response, error) {
	var variants map[string]variant
	if err := json.Unmarshal([]byte(stored), &variants); err != nil {
		return nil, err
	}
	size, known := variants[named]
	if !known || size.Path == "" {
		return nil, nil
	}
	content, err := storage.Use(imagesDisk).Get(r, size.Path)
	if err != nil {
		return nil, nil
	}

	return web.Text(string(content)).
		WithHeader("Content-Type", "image/png").
		WithHeader("Content-Length", strconv.Itoa(len(content))).
		WithHeader("Content-Disposition", api.Disposition("inline", named+".png")).
		WithHeader("X-Content-Type-Options", "nosniff").
		WithHeader("Content-Security-Policy", "default-src 'none'; sandbox"), nil
}
