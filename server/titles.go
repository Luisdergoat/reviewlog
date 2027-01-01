package server

import (
	"database/sql"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"reviewlog/db"
)

type titleJSON struct {
	ID          int64     `json:"id"`
	Type        string    `json:"type"`
	Name        string    `json:"name"`
	Year        *int64    `json:"year"`
	CoverURL    *string   `json:"cover_url"`
	CreatedAt   time.Time `json:"created_at"`
	AvgRating   *float64  `json:"avg_rating"`
	ReviewCount int64     `json:"review_count"`
}

type titleDetailJSON struct {
	titleJSON
	Reviews []reviewJSON `json:"reviews"`
}

// toTitleJSON turns SQL NULLs into nil pointers, which become null in JSON.
func toTitleJSON(t db.Title) titleJSON {
	result := titleJSON{
		ID:          t.ID,
		Type:        t.Type,
		Name:        t.Name,
		CreatedAt:   t.CreatedAt,
		ReviewCount: t.ReviewCount,
	}
	if t.Year.Valid {
		result.Year = &t.Year.Int64
	}
	if t.CoverURL.Valid {
		result.CoverURL = &t.CoverURL.String
	}
	if t.AvgRating.Valid {
		result.AvgRating = &t.AvgRating.Float64
	}
	return result
}

func (s *server) titleDetail(id int64) (titleDetailJSON, error) {
	title, err := db.GetTitle(s.db, id)
	if err != nil {
		return titleDetailJSON{}, err
	}
	reviews, err := db.ListReviews(s.db, id)
	if err != nil {
		return titleDetailJSON{}, err
	}
	detail := titleDetailJSON{titleJSON: toTitleJSON(title), Reviews: []reviewJSON{}}
	for _, review := range reviews {
		detail.Reviews = append(detail.Reviews, toReviewJSON(review))
	}
	return detail, nil
}

// sendTitle responds with the current state of a title.
func (s *server) sendTitle(w http.ResponseWriter, r *http.Request, id int64) {
	detail, err := s.titleDetail(id)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *server) listTitles(w http.ResponseWriter, r *http.Request) {
	titles, err := db.ListTitles(s.db)
	if err != nil {
		fail(w, r, err)
		return
	}
	result := []titleJSON{}
	for _, title := range titles {
		result = append(result, toTitleJSON(title))
	}
	writeJSON(w, http.StatusOK, map[string]any{"titles": result})
}

func (s *server) getTitle(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, r, err)
		return
	}
	s.sendTitle(w, r, id)
}

type titleInput struct {
	Type       string `json:"type"`
	Name       string `json:"name"`
	Year       *int64 `json:"year"`
	ExternalID string `json:"external_id"`
	ImageURL   string `json:"image_url"`
}

// readTitle reads and validates the body of POST and PUT /api/titles.
func readTitle(w http.ResponseWriter, r *http.Request) (db.Title, titleInput, error) {
	var input titleInput
	if err := readJSON(w, r, &input); err != nil {
		return db.Title{}, input, err
	}
	title := db.Title{
		Type:       input.Type,
		Name:       strings.TrimSpace(input.Name),
		ExternalID: strings.TrimSpace(input.ExternalID),
	}
	if title.Type != "film" && title.Type != "game" {
		return title, input, badRequest("Bitte wähle Film oder Spiel aus.")
	}
	if n := utf8.RuneCountInString(title.Name); n < 1 || n > 200 {
		return title, input, badRequest("Der Name muss 1 bis 200 Zeichen lang sein.")
	}
	if input.Year != nil {
		if *input.Year < 1870 || *input.Year > 2100 {
			return title, input, badRequest("Das Jahr muss zwischen 1870 und 2100 liegen.")
		}
		title.Year = sql.NullInt64{Int64: *input.Year, Valid: true}
	}
	if len(title.ExternalID) > 200 {
		return title, input, badRequest("Die externe ID ist zu lang.")
	}
	return title, input, nil
}

func (s *server) createTitle(w http.ResponseWriter, r *http.Request) {
	title, input, err := readTitle(w, r)
	if err != nil {
		fail(w, r, err)
		return
	}
	if input.ImageURL != "" {
		if _, err := parseImageURL(input.ImageURL); err != nil {
			fail(w, r, err)
			return
		}
	}
	id, err := db.AddTitle(s.db, title)
	if err != nil {
		fail(w, r, err)
		return
	}

	// The title is saved now; a missing cover is only worth a warning.
	warning := ""
	if input.ImageURL != "" {
		if err := s.importCover(r.Context(), id, input.ImageURL); err != nil {
			log.Printf("import cover for title %d: %v", id, err)
			warning = "Der Titel wurde gespeichert, aber das Cover konnte nicht geladen werden."
		}
	}
	detail, err := s.titleDetail(id)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		Title   titleDetailJSON `json:"title"`
		Warning string          `json:"warning,omitempty"`
	}{detail, warning})
}

func (s *server) updateTitle(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		fail(w, r, err)
		return
	}
	title, _, err := readTitle(w, r)
	if err != nil {
		fail(w, r, err)
		return
	}
	title.ID = id
	if err := db.UpdateTitle(s.db, title); err != nil {
		fail(w, r, err)
		return
	}
	s.sendTitle(w, r, id)
}

func (s *server) deleteTitle(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err == nil {
		err = db.DeleteTitle(s.db, id)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
