package db

import (
	"cmp"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"errors"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

var (
	ErrNotFound  = errors.New("not found")
	ErrDuplicate = errors.New("duplicate title")
)

type Title struct {
	ID          int64
	Type        string
	Name        string
	Year        sql.NullInt64
	CoverURL    sql.NullString
	ExternalID  string
	CreatedAt   time.Time
	AvgRating   sql.NullFloat64
	ReviewCount int64
}

func OpenDB(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// Escaping keeps characters like "?" in the path from being read as options.
	// The pragmas are part of the DSN so that every pooled connection gets them.
	dsn := "file://" + (&url.URL{Path: abs}).EscapedPath() +
		"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate"

	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(schema); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// AddTitle stores a new title. Without an ExternalID a unique one is generated.
func AddTitle(conn *sql.DB, title Title) (int64, error) {
	if title.ExternalID == "" {
		title.ExternalID = "manual:" + rand.Text()
	}

	// Transactions take the write lock right away (_txlock=immediate), so
	// nobody can insert the same title between the check and the insert.
	tx, err := conn.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	if err := checkDuplicate(tx, title); err != nil {
		return 0, err
	}
	res, err := tx.Exec(
		"INSERT INTO titles (type, name, year, external_id) VALUES (?, ?, ?, ?)",
		title.Type,
		title.Name,
		title.Year,
		title.ExternalID,
	)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// UpdateTitle changes type, name and year of the title with title.ID.
func UpdateTitle(conn *sql.DB, title Title) error {
	tx, err := conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	err = tx.QueryRow("SELECT external_id FROM titles WHERE id = ?", title.ID).Scan(&title.ExternalID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := checkDuplicate(tx, title); err != nil {
		return err
	}
	_, err = tx.Exec(
		"UPDATE titles SET type = ?, name = ?, year = ? WHERE id = ?",
		title.Type, title.Name, title.Year, title.ID,
	)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// checkDuplicate returns ErrDuplicate if another title has the same external id
// or the same name and year. Names are compared in Go because SQLite only
// ignores case for ASCII letters, not for umlauts.
func checkDuplicate(tx *sql.Tx, title Title) error {
	rows, err := tx.Query(
		"SELECT name, year, external_id FROM titles WHERE type = ? AND id <> ?",
		title.Type, title.ID,
	)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var other Title
		if err := rows.Scan(&other.Name, &other.Year, &other.ExternalID); err != nil {
			return err
		}
		sameName := strings.EqualFold(other.Name, title.Name) && other.Year == title.Year
		if sameName || other.ExternalID == title.ExternalID {
			return ErrDuplicate
		}
	}
	return rows.Err()
}

const selectTitles = `
SELECT t.id, t.type, t.name, t.year, t.cover_url, t.external_id, t.created_at,
       AVG(r.rating), COUNT(r.id)
FROM titles t
LEFT JOIN reviews r ON r.title_id = t.id`

// ListTitles returns all titles sorted by name.
func ListTitles(conn *sql.DB) ([]Title, error) {
	rows, err := conn.Query(selectTitles + " GROUP BY t.id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var titles []Title
	for rows.Next() {
		t, err := scanTitle(rows)
		if err != nil {
			return nil, err
		}
		titles = append(titles, t)
	}
	slices.SortFunc(titles, func(a, b Title) int {
		return cmp.Or(cmp.Compare(sortKey(a.Name), sortKey(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return titles, rows.Err()
}

func GetTitle(conn *sql.DB, id int64) (Title, error) {
	t, err := scanTitle(conn.QueryRow(selectTitles+" WHERE t.id = ? GROUP BY t.id", id))
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// DeleteTitle also removes reviews and cover (ON DELETE CASCADE).
func DeleteTitle(conn *sql.DB, id int64) error {
	return expectRow(conn.Exec("DELETE FROM titles WHERE id = ?", id))
}

// scanner is implemented by *sql.Row and *sql.Rows.
type scanner interface {
	Scan(dest ...any) error
}

func scanTitle(row scanner) (Title, error) {
	var t Title
	var created string
	err := row.Scan(&t.ID, &t.Type, &t.Name, &t.Year, &t.CoverURL, &t.ExternalID,
		&created, &t.AvgRating, &t.ReviewCount)
	if err != nil {
		return t, err
	}
	t.CreatedAt, err = parseTime(created)
	return t, err
}

// parseTime reads the format of CURRENT_TIMESTAMP, which is always UTC.
func parseTime(s string) (time.Time, error) {
	return time.Parse(time.DateTime, s)
}

// expectRow turns "no row was changed" into ErrNotFound.
func expectRow(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

var umlauts = strings.NewReplacer("ä", "a", "ö", "o", "ü", "u", "ß", "ss", "é", "e", "è", "e", "à", "a")

// sortKey ignores case and places umlauts next to their base letter.
func sortKey(name string) string {
	return umlauts.Replace(strings.ToLower(name))
}
