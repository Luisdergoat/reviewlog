// Package server provides the JSON API, the cover images and the frontend.
package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"time"

	"reviewlog/db"
	"reviewlog/web"
)

const (
	maxJSONSize = 256 << 10
	userAgent   = "reviewlog/1.0"

	contentSecurityPolicy = "default-src 'self'; img-src 'self' blob: data: " +
		"https://upload.wikimedia.org https://thumb.wikimedia.org"
)

type server struct {
	db          *sql.DB
	searchURL   string
	client      *http.Client // for the Wikipedia search
	imageClient *http.Client // only follows redirects to allowed image hosts
}

// New returns the handler for the whole application.
func New(conn *sql.DB) http.Handler {
	return newServer(conn, http.DefaultTransport).routes()
}

// newServer takes the transport as a parameter so tests can fake the network.
func newServer(conn *sql.DB, transport http.RoundTripper) *server {
	return &server{
		db:        conn,
		searchURL: wikipediaAPI,
		client:    &http.Client{Transport: transport, Timeout: 10 * time.Second},
		imageClient: &http.Client{
			Transport:     transport,
			Timeout:       20 * time.Second,
			CheckRedirect: checkImageRedirect,
		},
	}
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/titles", s.listTitles)
	mux.HandleFunc("POST /api/titles", s.createTitle)
	mux.HandleFunc("GET /api/titles/{id}", s.getTitle)
	mux.HandleFunc("PUT /api/titles/{id}", s.updateTitle)
	mux.HandleFunc("DELETE /api/titles/{id}", s.deleteTitle)
	mux.HandleFunc("PUT /api/titles/{id}/cover", s.setCover)
	mux.HandleFunc("DELETE /api/titles/{id}/cover", s.deleteCover)
	mux.HandleFunc("POST /api/titles/{id}/reviews", s.createReview)
	mux.HandleFunc("PUT /api/reviews/{id}", s.updateReview)
	mux.HandleFunc("DELETE /api/reviews/{id}", s.deleteReview)
	mux.HandleFunc("GET /api/search", s.search)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "Diese Adresse gibt es nicht.")
	})
	mux.HandleFunc("GET /covers/{id}", s.getCover)
	mux.Handle("/", staticFiles())

	// Blocks other websites from sending writes to this local server.
	protection := http.NewCrossOriginProtection()
	protection.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusForbidden, "Anfragen von anderen Webseiten sind nicht erlaubt.")
	}))
	return securityHeaders(protection.Handler(mux))
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func staticFiles() http.Handler {
	static, err := fs.Sub(web.Files, "static")
	if err != nil {
		panic(err) // only possible if the embedded path is misspelled
	}
	files := http.FileServerFS(static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeError(w, http.StatusMethodNotAllowed, "Diese Methode ist hier nicht erlaubt.")
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
}

// apiError is an error whose message may be shown to the user.
type apiError struct {
	status  int
	message string
}

func (e apiError) Error() string { return e.message }

func badRequest(message string) error {
	return apiError{http.StatusBadRequest, message}
}

// fail sends the fitting error response. Unexpected errors are only logged.
func fail(w http.ResponseWriter, r *http.Request, err error) {
	var known apiError
	switch {
	case errors.As(err, &known):
		writeError(w, known.status, known.message)
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "Der Eintrag wurde nicht gefunden.")
	case errors.Is(err, db.ErrDuplicate):
		writeError(w, http.StatusConflict, "Dieser Titel ist bereits in deiner Sammlung.")
	default:
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		writeError(w, http.StatusInternalServerError, "Interner Fehler. Bitte versuche es noch einmal.")
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("write response: %v", err)
	}
}

// readJSON decodes exactly one JSON value from the request body.
func readJSON(w http.ResponseWriter, r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONSize))
	err := decoder.Decode(target)
	if err == nil {
		// Anything but the end of the body here means trailing garbage.
		if _, err = decoder.Token(); err == io.EOF {
			return nil
		}
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return apiError{http.StatusRequestEntityTooLarge, "Die Anfrage ist zu groß."}
	}
	return badRequest("Die Anfrage enthält ungültige Daten.")
}

// pathID reads {id} from the path. Something like "abc" cannot exist: 404.
func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, db.ErrNotFound
	}
	return id, nil
}
