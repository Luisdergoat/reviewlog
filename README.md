# reviewlog

Persönliche Sammlung für Filme und Spiele mit Bewertungen und Covern.
Go und SQLite, das Frontend steckt mit im Programm.

## Starten

    go run .

Dann http://127.0.0.1:8080 öffnen. Beenden mit Ctrl+C.

Optionen: `-addr 127.0.0.1:9000` (andere Adresse), `-db pfad.db` (andere Datenbank).

## Aufbau

- `main.go` – startet den Server
- `db/` – Schema und SQL-Abfragen
- `server/` – JSON-API, Wikipedia-Suche, Cover
- `web/static/` – HTML, CSS und JavaScript (nach Änderungen neu starten)

Titel und Cover kommen aus der englischen Wikipedia, ein API-Key ist nicht nötig.
Die Bilder werden in der Datenbank gespeichert.

## Tests

    go test ./...
