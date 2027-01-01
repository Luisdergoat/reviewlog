package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"time"

	"reviewlog/db"
)

const (
	maxImageSize  = 10 << 20
	maxUploadSize = 64 << 20 // read limit for oversized uploads, see readUpload
)

var (
	errImageTooLarge = apiError{http.StatusRequestEntityTooLarge, "Das Bild darf höchstens 10 MB groß sein."}
	errImageType     = apiError{http.StatusUnsupportedMediaType, "Bitte wähle ein Bild im Format JPEG, PNG, WebP oder GIF."}
)

func (s *server) getCover(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, r, err)
		return
	}
	cover, err := db.GetCover(s.db, id)
	if err != nil {
		fail(w, r, err)
		return
	}
	// A versioned URL never changes its content, so browsers may keep it.
	cache := "no-cache"
	if r.URL.Query().Get("v") == cover.Version {
		cache = "public, max-age=31536000, immutable"
	}
	w.Header().Set("Cache-Control", cache)
	w.Header().Set("Content-Type", cover.Mime)
	w.Header().Set("ETag", `"`+cover.Version+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(cover.Data))
}

// setCover accepts an uploaded file or JSON with an image_url from the search.
func (s *server) setCover(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err == nil {
		_, err = db.GetTitle(s.db, id) // do not download images for unknown titles
	}
	if err != nil {
		fail(w, r, err)
		return
	}

	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType == "multipart/form-data" {
		err = s.uploadCover(w, r, id)
	} else {
		var input struct {
			ImageURL string `json:"image_url"`
		}
		if err = readJSON(w, r, &input); err == nil {
			err = s.importCover(r.Context(), id, input.ImageURL)
		}
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	s.sendTitle(w, r, id)
}

func (s *server) deleteCover(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err == nil {
		err = db.DeleteCover(s.db, id)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	s.sendTitle(w, r, id)
}

func (s *server) uploadCover(w http.ResponseWriter, r *http.Request, id int64) error {
	data, err := readUpload(w, r)
	if err != nil {
		return err
	}
	imageType, err := detectImage(data)
	if err != nil {
		return err
	}
	return db.SetCover(s.db, id, imageType, data)
}

// readUpload returns the content of the multipart field "file".
func readUpload(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadSize)
	form, err := r.MultipartReader()
	if err != nil {
		return nil, badRequest("Der Upload ist ungültig.")
	}
	for {
		part, err := form.NextPart()
		if err == io.EOF {
			return nil, badRequest("Bitte wähle eine Bilddatei aus.")
		}
		if err != nil {
			return nil, uploadError(err)
		}
		if part.FormName() != "file" {
			continue
		}
		data, err := readLimited(part)
		if errors.Is(err, errImageTooLarge) {
			// Browsers only show our error once they have sent everything.
			io.Copy(io.Discard, r.Body)
		}
		if err != nil {
			return nil, uploadError(err)
		}
		return data, nil
	}
}

func uploadError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || errors.Is(err, errImageTooLarge) {
		return errImageTooLarge
	}
	return badRequest("Der Upload ist unvollständig oder ungültig.")
}

// readLimited reads an image of at most maxImageSize bytes.
func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxImageSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxImageSize {
		return nil, errImageTooLarge
	}
	return data, nil
}

// detectImage looks at the bytes, not at the file name or the sent type.
func detectImage(data []byte) (string, error) {
	switch t := http.DetectContentType(data); t {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return t, nil
	}
	return "", errImageType
}

// importCover downloads an image from Wikimedia and stores it as the cover.
func (s *server) importCover(ctx context.Context, id int64, imageURL string) error {
	u, err := parseImageURL(imageURL)
	if err != nil {
		return err
	}
	data, imageType, err := s.downloadImage(ctx, u)
	if err != nil {
		log.Printf("download %s: %v", u, err)
		return apiError{http.StatusBadGateway, "Das Cover konnte nicht geladen werden."}
	}
	return db.SetCover(s.db, id, imageType, data)
}

func (s *server) downloadImage(ctx context.Context, u *url.URL) (data []byte, imageType string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.imageClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("unexpected status %s", resp.Status)
	}
	if data, err = readLimited(resp.Body); err != nil {
		return nil, "", err
	}
	imageType, err = detectImage(data)
	return data, imageType, err
}

func parseImageURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || !allowedImageURL(u) {
		return nil, badRequest("Diese Bildadresse ist nicht erlaubt.")
	}
	return u, nil
}

// allowedImageURL keeps the server from being used to fetch arbitrary addresses.
func allowedImageURL(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil &&
		(u.Host == "upload.wikimedia.org" || u.Host == "thumb.wikimedia.org")
}

func checkImageRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	if !allowedImageURL(req.URL) {
		return fmt.Errorf("redirect to forbidden address %s", req.URL)
	}
	return nil
}
