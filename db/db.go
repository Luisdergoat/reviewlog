package db

import (
	"database/sql"
	_ "embed"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

type Title struct {
	ID         int64
	Type       string
	Name       string
	Year       sql.NullInt64
	CoverURL   sql.NullString
	ExternalID int64
}

func OpenDB(path string) (*sql.DB, error) {
	conn, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	if err := conn.Ping(); err != nil {
		return nil, err
	}
	if _, err := conn.Exec(schema); err != nil {
		return nil, err
	}
	return conn, nil
}

func AddTitle(conn *sql.DB, title Title) (int64, error) {
	res, err := conn.Exec(
		"INSERT INTO titles (type, name, year, cover_url, external_id) VALUES (?, ?, ?, ?, ?)",
		title.Type,
		title.Name,
		title.Year,
		title.CoverURL,
		title.ExternalID,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func ListTitles(conn *sql.DB) ([]Title, error) {
	rows, err := conn.Query(
		"Select id, type, name, year, cover_url, external_id FROM titles ORDER BY name",
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var titles []Title
	for rows.Next() {
		var t Title
		if err := rows.Scan(&t.ID, &t.Type, &t.Name, &t.Year, &t.CoverURL, &t.ExternalID); err != nil {
			return nil, err
		}
		titles = append(titles, t)
	}
	return titles, rows.Err()
}
