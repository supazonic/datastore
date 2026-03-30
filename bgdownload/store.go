package bgdownload

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	_ "github.com/lib/pq" // register postgres driver
)

// ErrJobNotFound is returned by Get when the requested job ID does not exist.
var ErrJobNotFound = errors.New("bgdownload: job not found")

// JobStore is the persistence layer for job state.
// Swap in a different implementation (e.g. Redis) by satisfying this interface.
type JobStore interface {
	Create(ctx context.Context, job *Job) error
	Update(ctx context.Context, job *Job) error
	Get(ctx context.Context, id string) (*Job, error)
	Close() error
}

type pgStore struct {
	db        *sql.DB
	tableName string
}

func newPGStore(dsn, tableName string) (JobStore, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)
	return &pgStore{db: db, tableName: tableName}, nil
}

func (s *pgStore) Create(ctx context.Context, job *Job) error {
	params, err := json.Marshal(job.Params)
	if err != nil {
		return fmt.Errorf("marshal params: %w", err)
	}
	q := fmt.Sprintf(`
		INSERT INTO %s (id, status, file_path, error_message, params, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, s.tableName) // #nosec G201 — tableName comes from trusted Config, not user input
	_, err = s.db.ExecContext(ctx, q,
		job.ID, string(job.Status), job.FilePath, job.ErrMsg,
		params, job.CreatedAt, job.UpdatedAt,
	)
	return err
}

func (s *pgStore) Update(ctx context.Context, job *Job) error {
	q := fmt.Sprintf(`
		UPDATE %s
		SET status        = $1,
		    file_path     = $2,
		    error_message = $3,
		    updated_at    = $4
		WHERE id = $5
	`, s.tableName) // #nosec G201
	_, err := s.db.ExecContext(ctx, q,
		string(job.Status), job.FilePath, job.ErrMsg,
		time.Now().UTC(), job.ID,
	)
	return err
}

func (s *pgStore) Get(ctx context.Context, id string) (*Job, error) {
	q := fmt.Sprintf(`
		SELECT id, status, file_path, error_message, params, created_at, updated_at
		FROM %s
		WHERE id = $1
	`, s.tableName) // #nosec G201

	row := s.db.QueryRowContext(ctx, q, id)

	var job Job
	var status string
	var rawParams []byte

	err := row.Scan(
		&job.ID, &status, &job.FilePath, &job.ErrMsg,
		&rawParams, &job.CreatedAt, &job.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrJobNotFound
	}
	if err != nil {
		return nil, err
	}

	job.Status = Status(status)
	if len(rawParams) > 0 {
		_ = json.Unmarshal(rawParams, &job.Params)
	}
	return &job, nil
}

func (s *pgStore) Close() error {
	return s.db.Close()
}
