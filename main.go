package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"reviewlog/db"
	"reviewlog/server"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8000", "address to listen on")
	dbPath := flag.String("db", "reviewlog.db", "path to the SQLite database")
	flag.Parse()

	if err := run(*addr, *dbPath); err != nil {
		log.Fatal(err)
	}
}

func run(addr, dbPath string) error {
	conn, err := db.OpenDB(dbPath)
	if err != nil {
		return err
	}
	defer conn.Close()

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           server.New(conn),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       60 * time.Second, // enough for a 10 MiB upload
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	// Ctrl+C lets running requests finish before the database is closed.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(listener) }()
	log.Printf("reviewlog läuft auf http://%s (Datenbank: %s)", listener.Addr(), dbPath)

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}
	stop() // a second Ctrl+C now quits immediately

	log.Println("Server wird beendet ...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
