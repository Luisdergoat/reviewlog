package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

func openTemp(t *testing.T, name string) *sql.DB {
	t.Helper()
	conn, err := OpenDB(filepath.Join(t.TempDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func year(y int64) sql.NullInt64 { return sql.NullInt64{Int64: y, Valid: true} }

func mustAdd(t *testing.T, conn *sql.DB, title Title) int64 {
	t.Helper()
	id, err := AddTitle(conn, title)
	if err != nil {
		t.Fatalf("AddTitle(%q): %v", title.Name, err)
	}
	return id
}

// The schema as it was before covers existed.
const oldSchema = `
CREATE TABLE titles (
    id INTEGER PRIMARY KEY,
    type TEXT NOT NULL CHECK (type IN ('game', 'film')),
    name TEXT NOT NULL,
    year INTEGER,
    cover_url TEXT,
    external_id TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (type, external_id)
);
CREATE TABLE reviews (
    id INTEGER PRIMARY KEY,
    title_id INTEGER NOT NULL REFERENCES titles(id) ON DELETE CASCADE,
    rating INTEGER NOT NULL CHECK (rating BETWEEN 0 AND 10),
    review TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO titles VALUES (1, 'film', 'Interstellar', 2014, NULL, 157336, '2026-12-11 14:12:22');
INSERT INTO reviews (title_id, rating, review) VALUES (1, 9, 'Stark');`

func TestOpenOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(oldSchema); err != nil {
		t.Fatal(err)
	}
	old.Close()

	for range 2 { // opening twice must be harmless
		conn, err := OpenDB(path)
		if err != nil {
			t.Fatal(err)
		}
		title, err := GetTitle(conn, 1)
		if err != nil {
			t.Fatal(err)
		}
		if title.Name != "Interstellar" || title.ExternalID != "157336" ||
			title.ReviewCount != 1 || title.AvgRating.Float64 != 9 {
			t.Errorf("unexpected title: %+v", title)
		}
		_, err = AddTitle(conn, Title{Type: "film", Name: "Interstellar", Year: year(2014), ExternalID: "wiki:6009939"})
		if !errors.Is(err, ErrDuplicate) {
			t.Errorf("got %v, want ErrDuplicate", err)
		}
		if err := SetCover(conn, 1, "image/png", []byte("x")); err != nil {
			t.Errorf("SetCover: %v", err)
		}
		conn.Close()
	}
}

func TestOpenPathWithSpecialCharacters(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a b?mode=ro#ü%20.db")
	conn, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	mustAdd(t, conn, Title{Type: "film", Name: "Dune"})
	if files, _ := filepath.Glob(filepath.Join(dir, "*")); len(files) != 1 || files[0] != path {
		t.Errorf("unexpected files: %q", files)
	}
}

func TestPragmasOnEveryConnection(t *testing.T) {
	conn := openTemp(t, "test.db")
	for i := range 5 { // held open, so each one is a new connection
		c, err := conn.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		var foreignKeys, timeout int
		c.QueryRowContext(context.Background(), "PRAGMA foreign_keys").Scan(&foreignKeys)
		c.QueryRowContext(context.Background(), "PRAGMA busy_timeout").Scan(&timeout)
		if foreignKeys != 1 || timeout != 5000 {
			t.Errorf("connection %d: foreign_keys=%d busy_timeout=%d", i, foreignKeys, timeout)
		}
	}
}

func TestDuplicates(t *testing.T) {
	conn := openTemp(t, "test.db")
	mustAdd(t, conn, Title{Type: "film", Name: "Die Ärzte", Year: year(2000), ExternalID: "wiki:1"})
	mustAdd(t, conn, Title{Type: "film", Name: "Ohne Jahr"})

	tests := []struct {
		name  string
		title Title
		want  error
	}{
		{"umlaut in other case", Title{Type: "film", Name: "DIE ÄRZTE", Year: year(2000)}, ErrDuplicate},
		{"same external id", Title{Type: "film", Name: "Anders", ExternalID: "wiki:1"}, ErrDuplicate},
		{"both without year", Title{Type: "film", Name: "ohne jahr"}, ErrDuplicate},
		{"other year", Title{Type: "film", Name: "Die Ärzte", Year: year(2001)}, nil},
		{"other type", Title{Type: "game", Name: "Die Ärzte", Year: year(2000), ExternalID: "wiki:1"}, nil},
	}
	for _, tt := range tests {
		if _, err := AddTitle(conn, tt.title); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, err, tt.want)
		}
	}
}

func TestConcurrentAddCreatesOneTitle(t *testing.T) {
	conn := openTemp(t, "test.db")
	var wg sync.WaitGroup
	errs := make([]error, 20)
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = AddTitle(conn, Title{Type: "film", Name: "Dune", Year: year(2021)})
		})
	}
	wg.Wait()

	added := 0
	for _, err := range errs {
		if err == nil {
			added++
		} else if !errors.Is(err, ErrDuplicate) {
			t.Errorf("unexpected error: %v", err)
		}
	}
	if added != 1 {
		t.Errorf("%d titles added, want 1", added)
	}
}

func TestListTitlesSorting(t *testing.T) {
	conn := openTemp(t, "test.db")
	for _, name := range []string{"Zelda", "alien", "Übermorgen", "Tron", "Ärger", "Barbie", "Vertigo"} {
		mustAdd(t, conn, Title{Type: "film", Name: name})
	}
	titles, err := ListTitles(conn)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"alien", "Ärger", "Barbie", "Tron", "Übermorgen", "Vertigo", "Zelda"}
	for i, title := range titles {
		if title.Name != want[i] {
			t.Errorf("position %d: got %q, want %q", i, title.Name, want[i])
		}
	}
}

func TestDeleteTitleCascades(t *testing.T) {
	conn := openTemp(t, "test.db")
	id := mustAdd(t, conn, Title{Type: "film", Name: "Dune"})
	if _, err := AddReview(conn, id, 8, ""); err != nil {
		t.Fatal(err)
	}
	if err := SetCover(conn, id, "image/png", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := DeleteTitle(conn, id); err != nil {
		t.Fatal(err)
	}
	var left int
	err := conn.QueryRow("SELECT (SELECT COUNT(*) FROM reviews) + (SELECT COUNT(*) FROM covers)").Scan(&left)
	if err != nil || left != 0 {
		t.Errorf("%d rows left, error %v", left, err)
	}
	if err := DeleteTitle(conn, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: got %v, want ErrNotFound", err)
	}
}
