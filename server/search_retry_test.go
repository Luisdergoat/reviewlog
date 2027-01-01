package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestSearchRetriesWhenBusy(t *testing.T) {
	const busy = `{"error":{"code":"cirrussearch-too-busy-error"}}`
	const found = `{"query":{"pages":[{"pageid":1,"title":"Dune (2021 film)","index":1,"description":"2021 film"}]}}`

	tests := []struct {
		name      string
		busyCount int
		want      []string // generators in the order they are requested
	}{
		{"not busy", 0, []string{"search"}},
		{"retry works", 1, []string{"search", "search"}},
		{"title search as fallback", 2, []string{"search", "search", "prefixsearch"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = append(got, r.URL.Query().Get("generator"))
				if len(got) <= tt.busyCount {
					fmt.Fprint(w, busy)
					return
				}
				fmt.Fprint(w, found)
			}))
			defer upstream.Close()

			s := newServer(nil, http.DefaultTransport)
			s.searchURL = upstream.URL
			pages, err := s.searchWikipedia(t.Context(), "film", "Dune")
			if err != nil || len(pages) != 1 {
				t.Fatalf("pages = %v, err = %v", pages, err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("requests = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSearchRateLimited(t *testing.T) {
	requests := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer upstream.Close()

	s := newServer(nil, http.DefaultTransport)
	s.searchURL = upstream.URL
	recorder := httptest.NewRecorder()
	s.routes().ServeHTTP(recorder, httptest.NewRequest("GET", "/api/search?type=film&q=Dune", nil))

	if recorder.Code != http.StatusBadGateway || !strings.Contains(recorder.Body.String(), "Zu viele Suchanfragen") {
		t.Errorf("got %d %s", recorder.Code, recorder.Body)
	}
	if requests != 1 { // retrying would only prolong the limit
		t.Errorf("requests = %d, want 1", requests)
	}
}
