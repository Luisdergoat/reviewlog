package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reviewlog/db"
)

const (
	png  = "\x89PNG\r\n\x1a\n-test"
	jpeg = "\xff\xd8\xff-test"
	gif  = "GIF89a-test"
	webp = "RIFF\x00\x00\x00\x00WEBPVP8 -test"
)

// fakeNetwork replaces the internet: every outgoing request ends up here.
type fakeNetwork func(r *http.Request) (*http.Response, error)

func (f fakeNetwork) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func noNetwork(r *http.Request) (*http.Response, error) {
	return nil, errors.New("network is disabled in tests")
}

func response(r *http.Request, status int, body string, header http.Header) *http.Response {
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{
		StatusCode: status, Status: http.StatusText(status), Header: header,
		Body: io.NopCloser(strings.NewReader(body)), Request: r,
	}
}

type testApp struct {
	t       *testing.T
	handler http.Handler
}

func newApp(t *testing.T, network fakeNetwork) testApp {
	t.Helper()
	conn, err := db.OpenDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return testApp{t, newServer(conn, network).routes()}
}

func (a testApp) send(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	a.handler.ServeHTTP(w, r)
	return w
}

// want sends a request, checks the status and that errors have the agreed form.
func (a testApp) want(status int, method, path, body string) *httptest.ResponseRecorder {
	a.t.Helper()
	w := a.send(httptest.NewRequest(method, path, strings.NewReader(body)))
	a.check(w, status, method+" "+path+" "+body[:min(len(body), 80)])
	return w
}

func (a testApp) check(w *httptest.ResponseRecorder, status int, what string) {
	a.t.Helper()
	if w.Code != status {
		a.t.Fatalf("%s: status %d, want %d; body: %s", what, w.Code, status, w.Body)
	}
	if status >= 400 {
		if message := decode[map[string]string](a.t, w)["error"]; message == "" {
			a.t.Errorf("%s: no error message in %s", what, w.Body)
		}
	}
}

func (a testApp) upload(path, field string, data []byte) *httptest.ResponseRecorder {
	a.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile(field, "cover.png")
	if err != nil {
		a.t.Fatal(err)
	}
	part.Write(data)
	form.Close()
	r := httptest.NewRequest("PUT", path, &body)
	r.Header.Set("Content-Type", form.FormDataContentType())
	return a.send(r)
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
		t.Fatalf("invalid JSON %q: %v", w.Body, err)
	}
	return value
}

type created struct {
	Title   titleDetailJSON
	Warning string
}

func TestTitleCRUD(t *testing.T) {
	app := newApp(t, noNetwork)

	if got := app.want(200, "GET", "/api/titles", "").Body.String(); got != "{\"titles\":[]}\n" {
		t.Errorf("empty list: %s", got)
	}

	w := app.want(201, "POST", "/api/titles", `{"type":"film","name":"  Dune ","year":2021}`)
	if strings.Contains(w.Body.String(), "warning") {
		t.Errorf("unexpected warning: %s", w.Body)
	}
	title := decode[created](t, w).Title
	if title.ID != 1 || title.Name != "Dune" || *title.Year != 2021 {
		t.Errorf("unexpected title: %+v", title)
	}
	if _, offset := title.CreatedAt.Zone(); offset != 0 || time.Since(title.CreatedAt).Abs() > time.Minute {
		t.Errorf("created_at is not the current time in UTC: %v", title.CreatedAt)
	}

	body := app.want(200, "GET", "/api/titles/1", "").Body.String()
	for _, part := range []string{`"cover_url":null`, `"avg_rating":null`, `"review_count":0`, `"reviews":[]`} {
		if !strings.Contains(body, part) {
			t.Errorf("%s is missing in %s", part, body)
		}
	}

	w = app.want(200, "PUT", "/api/titles/1", `{"type":"game","name":"Dune II","year":null}`)
	if got := decode[titleDetailJSON](t, w); got.Type != "game" || got.Name != "Dune II" || got.Year != nil {
		t.Errorf("unexpected title after update: %+v", got)
	}
	// Saving without changes must not count as a duplicate of itself.
	app.want(200, "PUT", "/api/titles/1", `{"type":"game","name":"Dune II","year":null}`)

	if w := app.want(204, "DELETE", "/api/titles/1", ""); w.Body.Len() != 0 {
		t.Errorf("204 with body: %s", w.Body)
	}
	app.want(404, "GET", "/api/titles/1", "")
	app.want(404, "DELETE", "/api/titles/1", "")
	app.want(404, "PUT", "/api/titles/1", `{"type":"game","name":"Dune II"}`)
	app.want(404, "GET", "/api/titles/abc", "")
}

func TestTitleValidation(t *testing.T) {
	app := newApp(t, noNetwork)
	invalid := []string{
		``, `{`, `[]`, `null`, `{"type":"film","name":"A"} x`,
		`{"type":"book","name":"A"}`,
		`{"name":"A"}`,
		`{"type":"film"}`,
		`{"type":"film","name":"   "}`,
		`{"type":"film","name":"` + strings.Repeat("ä", 201) + `"}`,
		`{"type":"film","name":"A","year":1869}`,
		`{"type":"film","name":"A","year":2101}`,
		`{"type":"film","name":"A","year":2000.5}`,
		`{"type":"film","name":"A","year":"2000"}`,
		`{"type":"film","name":"A","image_url":"https://example.com/a.png"}`,
	}
	for _, body := range invalid {
		app.want(400, "POST", "/api/titles", body)
	}
	app.want(413, "POST", "/api/titles", `{"type":"film","name":"`+strings.Repeat("a", maxJSONSize)+`"}`)
	app.want(201, "POST", "/api/titles", `{"type":"film","name":"`+strings.Repeat("ä", 200)+`","year":1870}`)
	app.want(201, "POST", "/api/titles", `{"type":"film","name":"B","year":2100}`)
}

func TestDuplicateTitles(t *testing.T) {
	app := newApp(t, noNetwork)
	app.want(201, "POST", "/api/titles", `{"type":"film","name":"Über uns","year":2014,"external_id":"wiki:1"}`)
	app.want(409, "POST", "/api/titles", `{"type":"film","name":"ÜBER UNS","year":2014}`)
	app.want(409, "POST", "/api/titles", `{"type":"film","name":"Other","external_id":"wiki:1"}`)
	app.want(201, "POST", "/api/titles", `{"type":"film","name":"Über uns","year":2015}`)
	app.want(409, "PUT", "/api/titles/2", `{"type":"film","name":"über uns","year":2014}`)
}

func TestReviews(t *testing.T) {
	app := newApp(t, noNetwork)
	app.want(201, "POST", "/api/titles", `{"type":"film","name":"Dune"}`)

	const reviews = "/api/titles/1/reviews"
	for _, body := range []string{
		`{"review":"no rating"}`, `{"rating":null}`, `{"rating":-1}`, `{"rating":11}`, `{"rating":7.5}`, `{"rating":"7"}`,
		`{"rating":5,"review":"` + strings.Repeat("ü", 10001) + `"}`,
	} {
		app.want(400, "POST", reviews, body)
	}

	// 0 is a valid rating and must not be mistaken for a missing one.
	zero := decode[reviewJSON](t, app.want(201, "POST", reviews, `{"rating":0}`))
	if zero.ID != 1 || zero.TitleID != 1 || zero.Rating != 0 || zero.Review != "" {
		t.Errorf("unexpected review: %+v", zero)
	}
	app.want(201, "POST", reviews, `{"rating":9,"review":"`+strings.Repeat("ü", 10000)+`"}`)

	detail := decode[titleDetailJSON](t, app.want(200, "GET", "/api/titles/1", ""))
	if *detail.AvgRating != 4.5 || detail.ReviewCount != 2 || detail.Reviews[0].ID != 2 {
		t.Errorf("average %v, count %d, first review %d", *detail.AvgRating, detail.ReviewCount, detail.Reviews[0].ID)
	}

	updated := decode[reviewJSON](t, app.want(200, "PUT", "/api/reviews/1", `{"rating":10,"review":"besser"}`))
	if updated.Rating != 10 || updated.Review != "besser" || !updated.CreatedAt.Equal(zero.CreatedAt) {
		t.Errorf("unexpected review after update: %+v", updated)
	}
	app.want(204, "DELETE", "/api/reviews/1", "")
	app.want(404, "DELETE", "/api/reviews/1", "")
	app.want(404, "PUT", "/api/reviews/1", `{"rating":1}`)
	app.want(404, "POST", "/api/titles/99/reviews", `{"rating":1}`)

	app.want(204, "DELETE", "/api/titles/1", "")
	app.want(404, "PUT", "/api/reviews/2", `{"rating":1}`)
}

func TestCoverUpload(t *testing.T) {
	app := newApp(t, noNetwork)
	app.want(201, "POST", "/api/titles", `{"type":"film","name":"Dune"}`)
	const cover = "/api/titles/1/cover"
	app.want(404, "GET", "/covers/1", "")

	var urls []string
	for _, tt := range []struct{ data, mime string }{
		{png, "image/png"}, {jpeg, "image/jpeg"}, {gif, "image/gif"}, {webp, "image/webp"},
	} {
		w := app.upload(cover, "file", []byte(tt.data))
		app.check(w, 200, tt.mime)
		coverURL := *decode[titleDetailJSON](t, w).CoverURL
		urls = append(urls, coverURL)

		w = app.want(200, "GET", coverURL, "")
		if w.Body.String() != tt.data || w.Header().Get("Content-Type") != tt.mime {
			t.Errorf("%s: got type %q, body %q", tt.mime, w.Header().Get("Content-Type"), w.Body)
		}
		if w.Header().Get("X-Content-Type-Options") != "nosniff" ||
			!strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("%s: unexpected headers %v", tt.mime, w.Header())
		}
	}
	if urls[0] == urls[1] {
		t.Error("the cover URL must change with the image")
	}
	for _, path := range []string{"/covers/1", urls[0]} { // no version, old version
		if got := app.want(200, "GET", path, "").Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%s: Cache-Control %q", path, got)
		}
	}

	app.check(app.upload(cover, "file", []byte("<svg xmlns='http://www.w3.org/2000/svg'/>")), 415, "svg")
	app.check(app.upload(cover, "file", nil), 415, "empty file")
	app.check(app.upload(cover, "other", []byte(png)), 400, "wrong field")
	app.check(app.upload("/api/titles/99/cover", "file", []byte(png)), 404, "unknown title")

	big := append([]byte(png), make([]byte, maxImageSize)...)
	app.check(app.upload(cover, "file", big), 413, "too large")
	app.check(app.upload(cover, "file", big[:maxImageSize]), 200, "exactly the maximum")

	w := app.want(200, "DELETE", cover, "")
	if decode[titleDetailJSON](t, w).CoverURL != nil {
		t.Errorf("cover_url is still set: %s", w.Body)
	}
	app.want(404, "GET", "/covers/1", "")
	app.want(200, "DELETE", cover, "")
	app.want(404, "DELETE", "/api/titles/99/cover", "")
}

func TestCoverImport(t *testing.T) {
	const base = "https://upload.wikimedia.org/"
	var requested []string
	redirect := func(r *http.Request, target string) (*http.Response, error) {
		return response(r, 302, "", http.Header{"Location": {target}}), nil
	}
	app := newApp(t, func(r *http.Request) (*http.Response, error) {
		requested = append(requested, r.URL.String())
		if got := r.Header.Get("User-Agent"); got != "reviewlog/1.0" {
			t.Errorf("User-Agent %q", got)
		}
		switch r.URL.Path {
		case "/ok.png":
			return response(r, 200, png, nil), nil
		case "/moved":
			return redirect(r, "https://thumb.wikimedia.org/ok.png")
		case "/evil":
			return redirect(r, "https://example.com/ok.png")
		case "/plain":
			return redirect(r, "http://upload.wikimedia.org/ok.png")
		case "/loop":
			return redirect(r, "/loop")
		case "/page":
			return response(r, 200, "<html>", nil), nil
		case "/big":
			return response(r, 200, png+strings.Repeat("x", maxImageSize), nil), nil
		}
		return response(r, 404, "", nil), nil
	})
	body := func(url string) string { return fmt.Sprintf(`{"image_url":%q}`, url) }

	w := app.want(201, "POST", "/api/titles", `{"type":"film","name":"A","image_url":"`+base+`ok.png"}`)
	if got := decode[created](t, w); got.Warning != "" || got.Title.CoverURL == nil {
		t.Errorf("cover was not imported: %s", w.Body)
	}
	w = app.want(201, "POST", "/api/titles", `{"type":"film","name":"B","image_url":"`+base+`missing"}`)
	if got := decode[created](t, w); got.Warning == "" || got.Title.CoverURL != nil {
		t.Errorf("expected a warning: %s", w.Body)
	}

	app.want(200, "PUT", "/api/titles/2/cover", body(base+"moved"))
	for _, path := range []string{"missing", "evil", "plain", "loop", "page", "big"} {
		app.want(502, "PUT", "/api/titles/2/cover", body(base+path))
	}
	for _, u := range requested {
		if strings.Contains(u, "example.com") || strings.HasPrefix(u, "http:") {
			t.Errorf("forbidden request to %s", u)
		}
	}

	requested = nil
	for _, u := range []string{
		"", "nonsense", "http://upload.wikimedia.org/ok.png", "https://example.com/ok.png",
		"https://127.0.0.1/ok.png", "https://upload.wikimedia.org.example.com/ok.png",
		"https://upload.wikimedia.org@example.com/ok.png", "https://user@upload.wikimedia.org/ok.png",
		"https://upload.wikimedia.org:8443/ok.png", "file:///etc/passwd",
	} {
		app.want(400, "PUT", "/api/titles/2/cover", body(u))
	}
	if len(requested) != 0 {
		t.Errorf("forbidden addresses were requested: %v", requested)
	}
}

func TestStaticAndHeaders(t *testing.T) {
	app := newApp(t, noNetwork)
	w := app.want(200, "GET", "/", "")
	if w.Header().Get("Cache-Control") != "no-cache" ||
		w.Header().Get("Content-Security-Policy") != contentSecurityPolicy ||
		!strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Errorf("unexpected headers: %v", w.Header())
	}
	app.want(405, "POST", "/", "")
	app.want(404, "GET", "/api/unknown", "")
	app.want(404, "PATCH", "/api/titles", "")

	r := httptest.NewRequest("POST", "/api/titles", strings.NewReader(`{"type":"film","name":"X"}`))
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	app.check(app.send(r), 403, "cross-origin write")
}

func TestInternalErrorsAreNotLeaked(t *testing.T) {
	conn, err := db.OpenDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	app := testApp{t, newServer(conn, fakeNetwork(noNetwork)).routes()}
	if body := app.want(500, "GET", "/api/titles", "").Body.String(); strings.Contains(body, "sql") {
		t.Errorf("internal details in %s", body)
	}
}
