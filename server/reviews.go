package server

import (
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"reviewlog/db"
)

type reviewJSON struct {
	ID        int64     `json:"id"`
	TitleID   int64     `json:"title_id"`
	Rating    int64     `json:"rating"`
	Review    string    `json:"review"`
	CreatedAt time.Time `json:"created_at"`
}

func toReviewJSON(r db.Review) reviewJSON {
	return reviewJSON(r)
}

// readReview reads and validates the body of a review request.
func readReview(w http.ResponseWriter, r *http.Request) (rating int64, text string, err error) {
	var input struct {
		Rating *int64 `json:"rating"` // a pointer tells "missing" apart from 0
		Review string `json:"review"`
	}
	if err := readJSON(w, r, &input); err != nil {
		return 0, "", err
	}
	if input.Rating == nil {
		return 0, "", badRequest("Bitte gib eine Bewertung ab.")
	}
	if *input.Rating < 0 || *input.Rating > 10 {
		return 0, "", badRequest("Die Bewertung muss zwischen 0 und 10 liegen.")
	}
	text = strings.TrimSpace(input.Review)
	if utf8.RuneCountInString(text) > 10000 {
		return 0, "", badRequest("Der Text darf höchstens 10000 Zeichen lang sein.")
	}
	return *input.Rating, text, nil
}

func (s *server) createReview(w http.ResponseWriter, r *http.Request) {
	s.saveReview(w, r, http.StatusCreated, func(titleID, rating int64, text string) (db.Review, error) {
		return db.AddReview(s.db, titleID, rating, text)
	})
}

func (s *server) updateReview(w http.ResponseWriter, r *http.Request) {
	s.saveReview(w, r, http.StatusOK, func(id, rating int64, text string) (db.Review, error) {
		return db.UpdateReview(s.db, id, rating, text)
	})
}

func (s *server) saveReview(w http.ResponseWriter, r *http.Request, status int,
	save func(id, rating int64, text string) (db.Review, error)) {
	id, err := pathID(r)
	if err != nil {
		fail(w, r, err)
		return
	}
	rating, text, err := readReview(w, r)
	if err != nil {
		fail(w, r, err)
		return
	}
	review, err := save(id, rating, text)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeJSON(w, status, toReviewJSON(review))
}

func (s *server) deleteReview(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err == nil {
		err = db.DeleteReview(s.db, id)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
