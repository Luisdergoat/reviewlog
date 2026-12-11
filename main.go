package main

import (
	"database/sql"
	"fmt"
	"log"
	"reviewlog/db"
)

func main() {
	conn, err := db.OpenDB("reviewlog.db")
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()

	id, err := db.AddTitle(conn, db.Title{
		Type:       "film",
		Name:       "Interstellar",
		Year:       sql.NullInt64{Int64: 2014, Valid: true},
		ExternalID: 157336,
	})
	if err != nil {
		fmt.Println("Error:", err)
	} else {
		fmt.Println("Added title with ID:", id)
	}

	titles, err := db.ListTitles(conn)
	if err != nil {
		log.Fatal(err)
	}
	for _, t := range titles {
		fmt.Println(t.ID, t.Type, t.Name, t.Year.Int64)
	}
}
