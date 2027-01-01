package db

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
)

type Cover struct {
	Mime    string
	Data    []byte
	Version string
}

// SetCover stores or replaces the cover image of a title. The version is a hash
// of the image, so the cover URL changes whenever the image does.
func SetCover(conn *sql.DB, titleID int64, mime string, data []byte) error {
	version := fmt.Sprintf("%x", sha256.Sum256(data))[:16]

	tx, err := conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	coverURL := fmt.Sprintf("/covers/%d?v=%s", titleID, version)
	err = expectRow(tx.Exec("UPDATE titles SET cover_url = ? WHERE id = ?", coverURL, titleID))
	if err != nil {
		return err
	}
	_, err = tx.Exec(
		"INSERT OR REPLACE INTO covers (title_id, mime, data, version) VALUES (?, ?, ?, ?)",
		titleID, mime, data, version,
	)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func GetCover(conn *sql.DB, titleID int64) (Cover, error) {
	var c Cover
	err := conn.QueryRow("SELECT mime, data, version FROM covers WHERE title_id = ?", titleID).
		Scan(&c.Mime, &c.Data, &c.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// DeleteCover removes the cover. A title without a cover is not an error.
func DeleteCover(conn *sql.DB, titleID int64) error {
	tx, err := conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	err = expectRow(tx.Exec("UPDATE titles SET cover_url = NULL WHERE id = ?", titleID))
	if err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM covers WHERE title_id = ?", titleID); err != nil {
		return err
	}
	return tx.Commit()
}
