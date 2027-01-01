package server

import (
	"errors"
	"net/http"
	"testing"
)

func TestIsKind(t *testing.T) {
	tests := []struct {
		title, description string
		film, game         bool
	}{
		{"Interstellar (film)", "2014 film by Christopher Nolan", true, false},
		{"Stowaway", "2021 American science fiction film", true, false},
		{"Big Hero 6 (film)", "2014 Disney animated film", true, false},
		{"Dune (2021 film)", "Film by Denis Villeneuve", true, false},
		{"Dune (1984 film)", "American space opera by David Lynch", true, false},
		{"Jodorowsky's Dune", "2013 documentary by Frank Pavich", true, false},
		{"Dune (cancelled film)", "Cancelled film by Alejandro Jodorowsky", false, false},
		{"The Godfather (film series)", "1972–1990 film series directed by Francis Ford Coppola", false, false},
		{"Interstellar (soundtrack)", "2014 soundtrack album by Hans Zimmer", false, false},
		{"Music of Dune (2021 film)", "2021 soundtrack albums", false, false},
		{"The Godfather (novel)", "1969 novel by Mario Puzo", false, false},
		{"Casey Affleck", "American actor (born 1975)", false, false},
		{"54th Venice International Film Festival", "Italian film festival in 1997", false, false},
		{"List of Barbie films", "", false, false},
		{"Elden Ring", "2022 video game", false, true},
		{"Elden Ring Shadow of the Erdtree", "2024 video game expansion pack", false, true},
		{"The Legend of Zelda: Oracle of Seasons and Oracle of Ages", "2001 video games", false, true},
		{"Link's Awakening (2019 video game)", "Action-adventure game", false, true},
		{"The Witcher (video game series)", "Video game series by CD Projekt Red", false, false},
		{"Princess Zelda", "Video game character", false, false},
		{"Ranni the Witch", "Fictional character from the video game Elden Ring", false, false},
		{"The Game Awards 2022", "American video game awards", false, false},
		{"FromSoftware", "Japanese video game developer", false, false},
		{"Minecraft (franchise)", "Multimedia franchise", false, false},
	}
	for _, tt := range tests {
		page := wikiPage{Title: tt.title, Description: tt.description}
		if got := isKind("film", page); got != tt.film {
			t.Errorf("%s (%s): film = %v", tt.title, tt.description, got)
		}
		if got := isKind("game", page); got != tt.game {
			t.Errorf("%s (%s): game = %v", tt.title, tt.description, got)
		}
	}
}

func TestSearch(t *testing.T) {
	// The API returns pages unordered; "index" is the actual rank.
	const answer = `{"query":{"pages":[
		{"pageid":5,"index":5,"title":"Barbie Film","description":"Upcoming film","extract":"It is an upcoming film based on the 2011 book."},
		{"pageid":3,"index":3,"title":"Dune: Part Two","description":"Film by Denis Villeneuve","extract":"Dune: Part Two is a 2024 American film based on the 1965 novel."},
		{"pageid":1,"index":2,"title":"Dune (2021 film)","description":"Film by Denis Villeneuve",
		 "thumbnail":{"source":"https://upload.wikimedia.org/a/Dune_%282021%29.jpg?utm_source=x"}},
		{"pageid":2,"index":4,"title":"Dune (novel)","description":"1965 novel by Frank Herbert"},
		{"pageid":4,"index":1,"title":"Arrival (film)","description":"2016 film","thumbnail":{"source":"https://example.com/a.jpg"}}
	]}}`
	app := newApp(t, func(r *http.Request) (*http.Response, error) {
		if got := r.URL.Query().Get("gsrsearch"); got != "dune & co=1 film" && got != "dune film" {
			t.Errorf("gsrsearch %q", got)
		}
		if r.URL.Host != "en.wikipedia.org" || r.Header.Get("User-Agent") != "reviewlog/1.0" {
			t.Errorf("unexpected request %s %v", r.URL, r.Header)
		}
		return response(r, 200, answer, nil), nil
	})
	app.want(200, "GET", "/api/search?type=film&q=dune+%26+co%3D1", "")

	w := app.want(200, "GET", "/api/search?type=film&q=dune", "")
	results := decode[map[string][]searchResult](t, w)["results"]
	want := []struct {
		id, name string
		year     int64 // 0 = unknown
	}{{"wiki:1", "Dune", 2021}, {"wiki:3", "Dune: Part Two", 2024}, {"wiki:4", "Arrival", 2016}, {"wiki:5", "Barbie Film", 0}}
	if len(results) != len(want) {
		t.Fatalf("got %d results: %s", len(results), w.Body)
	}
	for i, got := range results {
		var year int64
		if got.Year != nil {
			year = *got.Year
		}
		if got.ExternalID != want[i].id || got.Name != want[i].name || year != want[i].year {
			t.Errorf("result %d: got %s %q %d, want %+v", i, got.ExternalID, got.Name, year, want[i])
		}
	}
	if got := *results[0].ImageURL; got != "https://upload.wikimedia.org/a/Dune_%282021%29.jpg" {
		t.Errorf("image_url %q", got)
	}
	if results[2].ImageURL != nil {
		t.Errorf("image of a foreign host: %q", *results[2].ImageURL)
	}
}

func TestSearchErrors(t *testing.T) {
	app := newApp(t, noNetwork)
	app.want(400, "GET", "/api/search?type=book&q=a", "")
	app.want(400, "GET", "/api/search?type=film&q=+", "")

	tests := []struct {
		name, body   string
		status, want int
	}{
		{"no hits", `{"batchcomplete":true}`, 200, 200},
		{"error with status 200", `{"error":{"code":"cirrussearch-too-busy-error"}}`, 200, 502},
		{"rate limit", `slow down`, 429, 502},
		{"no JSON", `<html>`, 200, 502},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := newApp(t, func(r *http.Request) (*http.Response, error) {
				return response(r, tt.status, tt.body, nil), nil
			})
			w := app.want(tt.want, "GET", "/api/search?type=game&q=a", "")
			if tt.want == 200 && w.Body.String() != "{\"results\":[]}\n" {
				t.Errorf("body %s", w.Body)
			}
		})
	}
	offline := newApp(t, func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	offline.want(502, "GET", "/api/search?type=game&q=a", "")
}
