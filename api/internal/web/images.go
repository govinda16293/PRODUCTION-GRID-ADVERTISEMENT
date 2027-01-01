package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"regexp"

	"github.com/jackc/pgx/v5"
)

const (
	maxImageBytes = 300_000
	maxImageSide  = 2000
)

var imageID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// uploadImage keeps a picture for an ad and returns its address. The same file
// always has the same address, so a reviewed picture cannot change.
func (a *App) uploadImage(w http.ResponseWriter, r *http.Request, advertiser string) error {
	kind := r.Header.Get("Content-Type")
	// Browsers ask first before another site may send these types.
	if kind != "image/png" && kind != "image/jpeg" {
		return userError{http.StatusUnsupportedMediaType, "Choose a PNG or JPEG image"}
	}
	file, err := io.ReadAll(io.LimitReader(r.Body, maxImageBytes+1))
	if err != nil {
		return bad("The image did not arrive. Try again.")
	}
	if len(file) > maxImageBytes {
		return userError{http.StatusRequestEntityTooLarge, "Choose an image of up to 300 KB"}
	}
	// The size comes first: a small file can claim to be a huge picture.
	size, format, err := image.DecodeConfig(bytes.NewReader(file))
	if err != nil || "image/"+format != kind {
		return bad("That file is not a PNG or JPEG image")
	}
	if size.Width < 1 || size.Height < 1 || size.Width > maxImageSide || size.Height > maxImageSide {
		return bad("Choose an image of up to 2,000 by 2,000 pixels")
	}
	if _, _, err := image.Decode(bytes.NewReader(file)); err != nil {
		return bad("That image is damaged")
	}
	sum := sha256.Sum256(file)
	id := hex.EncodeToString(sum[:])
	tag, err := a.db.Exec(r.Context(), `insert into images (id, kind, file, uploaded_by) select $1, $2, $3, $4
		where (select count(*) from images where uploaded_by = $4 and created_at > now() - interval '1 day') < 50
		on conflict (id) do nothing`, id, kind, file, advertiser)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var known bool
		if err := a.db.QueryRow(r.Context(), `select exists (select 1 from images where id = $1)`, id).Scan(&known); err != nil {
			return err
		}
		if !known {
			return userError{http.StatusTooManyRequests, "You can add 50 images a day. Try again tomorrow."}
		}
	}
	return reply(w, http.StatusCreated, map[string]string{"image_url": a.imageURL(id)})
}

func (a *App) imageURL(id string) string { return a.cfg.PublicURL + "/images/" + id }

func (a *App) showImage(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if !imageID.MatchString(id) {
		return errNotFound
	}
	var kind string
	var file []byte
	err := a.db.QueryRow(r.Context(), `select kind, file from images where id = $1`, id).Scan(&kind, &file)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", kind)
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin") // ads show on other sites
	_, err = w.Write(file)
	return err
}
