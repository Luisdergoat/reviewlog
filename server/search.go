package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	wikipediaAPI     = "https://en.wikipedia.org/w/api.php"
	maxSearchResults = 8
	maxSearchSize    = 2 << 20
)

type searchResult struct {
	ExternalID  string  `json:"external_id"`
	Name        string  `json:"name"`
	Year        *int64  `json:"year"`
	Description string  `json:"description"`
	ImageURL    *string `json:"image_url"`
}

// wikiPage is one search hit in the answer of the Wikipedia API.
type wikiPage struct {
	PageID      int64  `json:"pageid"`
	Title       string `json:"title"`
	Index       int    `json:"index"`       // rank in the search
	Description string `json:"description"` // e.g. "2014 film by Christopher Nolan"
	Extract     string `json:"extract"`     // beginning of the article
	Thumbnail   struct {
		Source string `json:"source"`
	} `json:"thumbnail"`
}

func (s *server) search(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("type")
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if kind != "film" && kind != "game" {
		fail(w, r, badRequest("Bitte wähle Film oder Spiel aus."))
		return
	}
	if n := utf8.RuneCountInString(query); n < 1 || n > 200 {
		fail(w, r, badRequest("Der Suchbegriff muss 1 bis 200 Zeichen lang sein."))
		return
	}
	pages, err := s.searchWikipedia(r.Context(), kind, query)
	if r.Context().Err() != nil {
		return // the user kept typing, nobody waits for this answer
	}
	if errors.Is(err, errRateLimited) {
		fail(w, r, apiError{http.StatusBadGateway,
			"Zu viele Suchanfragen an Wikipedia. Bitte warte kurz und versuche es dann noch einmal."})
		return
	}
	if err != nil {
		log.Printf("wikipedia search: %v", err)
		fail(w, r, apiError{http.StatusBadGateway,
			"Die Wikipedia-Suche ist gerade nicht erreichbar. Bitte versuche es gleich noch einmal."})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": toSearchResults(kind, query, pages)})
}

var (
	errSearchBusy  = errors.New("wikipedia search is too busy")
	errRateLimited = errors.New("too many requests to wikipedia")
)

// searchWikipedia retries once if the full-text search is overloaded, which
// happens now and then. After that it falls back to the simpler title search.
func (s *server) searchWikipedia(ctx context.Context, kind, query string) ([]wikiPage, error) {
	suffix := " film"
	if kind == "game" {
		suffix = " video game"
	}
	fullText := url.Values{
		"generator": {"search"},
		"gsrsearch": {query + suffix},
		"gsrlimit":  {"20"},
	}
	byTitle := url.Values{
		"generator": {"prefixsearch"},
		"gpssearch": {query},
		"gpslimit":  {"20"},
	}

	pages, err := s.queryWikipedia(ctx, fullText)
	if !errors.Is(err, errSearchBusy) {
		return pages, err
	}
	select {
	case <-time.After(500 * time.Millisecond):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	pages, err = s.queryWikipedia(ctx, fullText)
	if !errors.Is(err, errSearchBusy) {
		return pages, err
	}
	return s.queryWikipedia(ctx, byTitle)
}

// queryWikipedia sends one request. The generator parameters choose the pages,
// the rest says what we want to know about each page.
func (s *server) queryWikipedia(ctx context.Context, generator url.Values) ([]wikiPage, error) {
	params := url.Values{
		"action":        {"query"},
		"format":        {"json"},
		"formatversion": {"2"},
		"prop":          {"pageimages|description|extracts"},
		"piprop":        {"thumbnail"},
		"pithumbsize":   {"500"},
		"pilimit":       {"max"},
		"pilicense":     {"any"},
		"exintro":       {"1"},
		"explaintext":   {"1"},
		"exchars":       {"300"},
		"exlimit":       {"max"},
	}
	maps.Copy(params, generator)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.searchURL+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, errRateLimited
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %s", resp.Status)
	}

	var answer struct {
		Error *struct {
			Code string `json:"code"`
		} `json:"error"`
		Query struct {
			Pages []wikiPage `json:"pages"`
		} `json:"query"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSearchSize)).Decode(&answer); err != nil {
		return nil, err
	}
	// Wikipedia reports errors such as "search is too busy" with status 200.
	if answer.Error != nil {
		if answer.Error.Code == "cirrussearch-too-busy-error" {
			return nil, errSearchBusy
		}
		return nil, errors.New(answer.Error.Code)
	}
	return answer.Query.Pages, nil
}

// toSearchResults filters the pages and puts the best matches first.
func toSearchResults(kind, query string, pages []wikiPage) []searchResult {
	slices.SortFunc(pages, func(a, b wikiPage) int { return cmp.Compare(a.Index, b.Index) })

	results := []searchResult{}
	for _, page := range pages {
		if !isKind(kind, page) {
			continue
		}
		results = append(results, searchResult{
			ExternalID:  "wiki:" + strconv.FormatInt(page.PageID, 10),
			Name:        disambiguator.ReplaceAllString(page.Title, ""),
			Year:        findYear(page),
			Description: page.Description,
			ImageURL:    cleanImageURL(page.Thumbnail.Source),
		})
	}
	// The stable sort keeps Wikipedia's order among equally good names.
	slices.SortStableFunc(results, func(a, b searchResult) int {
		return cmp.Compare(matchRank(a.Name, query), matchRank(b.Name, query))
	})
	return results[:min(len(results), maxSearchResults)]
}

var (
	// "Dune (2021 film)", "Stray (video game)"
	disambiguator = regexp.MustCompile(`\s*\([^()]*\b(film|movie|video game)\)$`)

	// Everything after the actual noun: "2014 film | by Christopher Nolan"
	descriptionTail = regexp.MustCompile(`\s*(\(|,|\b(by|directed|written|produced|starring|based|from|about|developed|released|for|of|in|set)\b).*$`)

	filmNoun  = regexp.MustCompile(`\b(film|movie|documentary)$`)
	gameNoun  = regexp.MustCompile(`(\bvideo game|^\d{4} video games)( remake| remaster| expansion| expansion pack| compilation)?$`)
	otherNoun = regexp.MustCompile(`\b(cancelled|canceled|unproduced|unmade|fictional|soundtracks?|albums?|songs?|music|scores?|novels?|books?|characters?|series|franchise)\b`)

	yearPattern = regexp.MustCompile(`\b(18[7-9]\d|19\d\d|20\d\d)\b`)
	leadYear    = regexp.MustCompile(`\b(?:is|was|are|were) (?:an? |the )?(\d{4})\b`)
)

// isKind decides whether a page is about a film or a game itself, and not about
// its soundtrack, a character or an actor.
func isKind(kind string, page wikiPage) bool {
	// Reduce "2014 film by Christopher Nolan" to "2014 film", so that the last
	// word says what the page is about.
	noun := descriptionTail.ReplaceAllString(strings.ToLower(page.Description), "")
	if otherNoun.MatchString(noun) || strings.HasPrefix(page.Title, "List of ") {
		return false
	}
	// Some descriptions are unusual ("American space opera"), but then the title
	// often says it: "Dune (1984 film)".
	if kind == "film" {
		return filmNoun.MatchString(noun) || strings.HasSuffix(page.Title, "film)")
	}
	return gameNoun.MatchString(noun) || strings.HasSuffix(page.Title, "video game)")
}

// findYear looks in the description, then in the title, then in the first
// sentence of the article ("Dune: Part Two is a 2024 American ...").
func findYear(page wikiPage) *int64 {
	text := yearPattern.FindString(page.Description)
	if text == "" {
		text = yearPattern.FindString(disambiguator.FindString(page.Title))
	}
	if text == "" {
		if match := leadYear.FindStringSubmatch(page.Extract); match != nil {
			text = yearPattern.FindString(match[1])
		}
	}
	year, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return nil
	}
	return &year
}

// matchRank: 0 = same name, 1 = contains all words of the query, 2 = the rest.
func matchRank(name, query string) int {
	if strings.EqualFold(name, query) {
		return 0
	}
	name = strings.ToLower(name)
	for _, word := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(name, word) {
			return 2
		}
	}
	return 1
}

// cleanImageURL removes tracking parameters. It returns nil if there is no
// image or if it could not be imported later anyway.
func cleanImageURL(source string) *string {
	u, err := url.Parse(source)
	if err != nil || !allowedImageURL(u) {
		return nil
	}
	u.RawQuery = ""
	clean := u.String()
	return &clean
}
