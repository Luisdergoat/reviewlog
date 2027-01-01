package db

import (
	"database/sql"
	"errors"
	"time"
)

type Review struct {
	ID        int64
	TitleID   int64
	Rating    int64
	Review    string
	CreatedAt time.Time
}

// ListReviews returns the reviews of one title, newest first.
func ListReviews(conn *sql.DB, titleID int64) ([]Review, error) {
	rows, err := conn.Query(
		`SELECT id, title_id, rating, review, created_at FROM reviews
		 WHERE title_id = ? ORDER BY created_at DESC, id DESC`, titleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var reviews []Review
	for rows.Next() {
		r, err := scanReview(rows)
		if err != nil {
			return nil, err
		}
		reviews = append(reviews, r)
	}
	return reviews, rows.Err()
}

// AddReview returns ErrNotFound if the title does not exist: the SELECT then
// yields no row, so nothing is inserted.
func AddReview(conn *sql.DB, titleID, rating int64, text string) (Review, error) {
	return scanReview(conn.QueryRow(
		`INSERT INTO reviews (title_id, rating, review)
		 SELECT id, ?, ? FROM titles WHERE id = ?
		 RETURNING id, title_id, rating, review, created_at`, rating, text, titleID))
}

func UpdateReview(conn *sql.DB, id, rating int64, text string) (Review, error) {
	return scanReview(conn.QueryRow(
		`UPDATE reviews SET rating = ?, review = ? WHERE id = ?
		 RETURNING id, title_id, rating, review, created_at`, rating, text, id))
}

func DeleteReview(conn *sql.DB, id int64) error {
	return expectRow(conn.Exec("DELETE FROM reviews WHERE id = ?", id))
}

func scanReview(row scanner) (Review, error) {
	var r Review
	var created string
	err := row.Scan(&r.ID, &r.TitleID, &r.Rating, &r.Review, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	r.CreatedAt, err = parseTime(created)
	return r, err
}
