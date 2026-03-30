// Package bgdownload provides a background job system for generating large Excel
// downloads from a PostgreSQL data source.
//
// Typical usage:
//
//	mgr, err := bgdownload.New(bgdownload.Config{
//	    DSN:       "postgres://...",
//	    OutputDir: "/tmp/downloads",
//	    Workers:   5,
//	    Fetcher:   myDataFetcher,
//	})
//	mgr.Start(ctx)
//	defer mgr.Stop()
//
//	// Mount the HTTP handlers somewhere in your router.
//	http.Handle("/downloads/", http.StripPrefix("/downloads", mgr.HTTPHandler()))
//
// The client flow is:
//  1. POST /enqueue        → receives a job_id
//  2. Poll GET /status/:id → watches status transition: pending → processing → completed | failed
//  3. GET  /download/:id   → streams the finished .xlsx file
package bgdownload

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Status represents the lifecycle state of a download job.
type Status string

const (
	StatusPending    Status = "pending"
	StatusProcessing Status = "processing"
	StatusCompleted  Status = "completed"
	StatusFailed     Status = "failed"
)

// Job holds the full state of a single download job.
type Job struct {
	ID        string
	Status    Status
	FilePath  string
	ErrMsg    string
	Params    map[string]any
	CreatedAt time.Time
	UpdatedAt time.Time
}

// DataFetcher is the function callers supply to provide data for a job.
// It receives the params that were passed to Enqueue and must return:
//   - headers: column names written as the first row of the Excel sheet.
//   - rows:    each inner slice is one data row; values are written with their native types.
type DataFetcher func(ctx context.Context, params map[string]any) (headers []string, rows [][]any, err error)

// Config holds all options for a Manager.
type Config struct {
	// DSN is the libpq-style PostgreSQL connection string.
	// e.g. "postgres://user:pass@localhost:5432/mydb?sslmode=disable"
	DSN string

	// OutputDir is the directory where finished .xlsx files are stored.
	// Defaults to os.TempDir().
	OutputDir string

	// Workers is the number of concurrent background workers. Defaults to 5.
	Workers int

	// QueueSize is the buffer depth of the in-memory job channel. Defaults to 100.
	QueueSize int

	// Fetcher is the function called to obtain data for every job. Required.
	Fetcher DataFetcher

	// SheetName is the worksheet name inside the generated Excel file.
	// Defaults to "Sheet1".
	SheetName string

	// TableName is the PostgreSQL table used to persist job state.
	// Defaults to "download_jobs".
	TableName string
}

// Manager orchestrates background download jobs.
// Create one with New, start it with Start, and stop it gracefully with Stop.
type Manager struct {
	cfg    Config
	store  JobStore
	queue  chan *Job
	wg     sync.WaitGroup
	once   sync.Once
	cancel context.CancelFunc
}

// New creates a Manager, validates config, and opens the database connection.
// Call Start to begin processing jobs.
func New(cfg Config) (*Manager, error) {
	if cfg.Fetcher == nil {
		return nil, fmt.Errorf("bgdownload: Config.Fetcher must not be nil")
	}
	if cfg.DSN == "" {
		return nil, fmt.Errorf("bgdownload: Config.DSN must not be empty")
	}
	if cfg.Workers <= 0 {
		cfg.Workers = 5
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 100
	}
	if cfg.SheetName == "" {
		cfg.SheetName = "Sheet1"
	}
	if cfg.TableName == "" {
		cfg.TableName = "download_jobs"
	}
	if cfg.OutputDir == "" {
		cfg.OutputDir = os.TempDir()
	}

	if err := os.MkdirAll(cfg.OutputDir, 0o755); err != nil {
		return nil, fmt.Errorf("bgdownload: create output dir: %w", err)
	}

	store, err := newPGStore(cfg.DSN, cfg.TableName)
	if err != nil {
		return nil, fmt.Errorf("bgdownload: connect to postgres: %w", err)
	}

	return &Manager{
		cfg:   cfg,
		store: store,
		queue: make(chan *Job, cfg.QueueSize),
	}, nil
}

// Start launches the worker pool. Safe to call only once; subsequent calls are no-ops.
func (m *Manager) Start(ctx context.Context) {
	m.once.Do(func() {
		ctx, m.cancel = context.WithCancel(ctx)
		for i := 0; i < m.cfg.Workers; i++ {
			m.wg.Add(1)
			go m.runWorker(ctx)
		}
	})
}

// Stop signals all workers to exit, waits for in-flight jobs to finish, and
// closes the database connection. After Stop returns the Manager must not be used.
func (m *Manager) Stop() {
	if m.cancel != nil {
		m.cancel()
	}
	close(m.queue)
	m.wg.Wait()
	_ = m.store.Close()
}

// Enqueue persists a new job with StatusPending and schedules it for processing.
// It returns the job ID that the client should use to poll for status.
//
// Returns an error if the queue is full (backpressure) or the DB write fails.
func (m *Manager) Enqueue(ctx context.Context, params map[string]any) (string, error) {
	job := &Job{
		ID:        uuid.NewString(),
		Status:    StatusPending,
		Params:    params,
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	if err := m.store.Create(ctx, job); err != nil {
		return "", fmt.Errorf("bgdownload: persist job: %w", err)
	}
	select {
	case m.queue <- job:
		return job.ID, nil
	default:
		return "", fmt.Errorf("bgdownload: job queue is full, try again later")
	}
}

// GetJob returns the current state of a job. Returns an error wrapping
// ErrJobNotFound when the ID does not exist.
func (m *Manager) GetJob(ctx context.Context, id string) (*Job, error) {
	return m.store.Get(ctx, id)
}
