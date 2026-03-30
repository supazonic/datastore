// Package main is a self-contained example showing how to wire up the bgdownload
// package with a real PostgreSQL query and a standard net/http server.
package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/supazonic/datastore/bgdownload"
	_ "github.com/lib/pq"
)

func main() {
	dsn := envOr("DATABASE_URL", "postgres://postgres:postgres@localhost:5432/mydb?sslmode=disable")

	mgr, err := bgdownload.New(bgdownload.Config{
		DSN:       dsn,
		OutputDir: envOr("DOWNLOAD_DIR", "/tmp/downloads"),
		Workers:   5,
		QueueSize: 200,
		SheetName: "Report",
		TableName: "download_jobs",
		Fetcher:   fetchUsers(dsn),
	})
	if err != nil {
		log.Fatalf("bgdownload.New: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	mgr.Start(ctx)
	defer mgr.Stop()

	mux := http.NewServeMux()

	// Mount the bgdownload handler under /downloads/.
	// Available routes after stripping the prefix:
	//   POST   /downloads/enqueue
	//   GET    /downloads/status/{job_id}
	//   GET    /downloads/download/{job_id}
	mux.Handle("/downloads/", http.StripPrefix("/downloads", mgr.HTTPHandler()))

	srv := &http.Server{
		Addr:         ":8080",
		Handler:      mux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 60 * time.Second,
	}

	go func() {
		log.Println("listening on :8080")
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down…")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

// fetchUsers returns a DataFetcher that queries the "users" table.
// The returned function is called by a background worker for each job.
// params come directly from the JSON body of POST /enqueue.
//
// Example enqueue body:
//
//	{ "params": { "department": "engineering" } }
func fetchUsers(dsn string) bgdownload.DataFetcher {
	return func(ctx context.Context, params map[string]any) ([]string, [][]any, error) {
		db, err := sql.Open("postgres", dsn)
		if err != nil {
			return nil, nil, fmt.Errorf("open db: %w", err)
		}
		defer db.Close()

		// Build a simple query. In production, use a proper query builder or
		// parameterised filters derived from params.
		rows, err := db.QueryContext(ctx, `
			SELECT id, name, email, created_at
			FROM   users
			ORDER  BY id
		`)
		if err != nil {
			return nil, nil, fmt.Errorf("query: %w", err)
		}
		defer rows.Close()

		headers := []string{"ID", "Name", "Email", "Created At"}
		var data [][]any

		for rows.Next() {
			var (
				id        int64
				name      string
				email     string
				createdAt time.Time
			)
			if err := rows.Scan(&id, &name, &email, &createdAt); err != nil {
				return nil, nil, fmt.Errorf("scan: %w", err)
			}
			data = append(data, []any{id, name, email, createdAt})
		}
		if err := rows.Err(); err != nil {
			return nil, nil, err
		}
		return headers, data, nil
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
