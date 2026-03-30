package bgdownload

import (
	"context"
	"path/filepath"
	"time"
)

// runWorker drains the job queue and processes each job until the channel is
// closed or the context is cancelled.
func (m *Manager) runWorker(ctx context.Context) {
	defer m.wg.Done()
	for {
		select {
		case job, ok := <-m.queue:
			if !ok {
				// Channel closed by Stop(); exit cleanly.
				return
			}
			m.process(ctx, job)
		case <-ctx.Done():
			// Drain remaining jobs that are already in the buffer before exiting so
			// we don't leave them permanently stuck in "pending".
			for {
				select {
				case job, ok := <-m.queue:
					if !ok {
						return
					}
					m.process(ctx, job)
				default:
					return
				}
			}
		}
	}
}

// process runs a single job end-to-end:
//  1. Mark as processing in the DB.
//  2. Call the user-supplied DataFetcher to retrieve data.
//  3. Write the data to an Excel file.
//  4. Mark as completed (or failed) and record the file path / error.
func (m *Manager) process(ctx context.Context, job *Job) {
	m.markProcessing(ctx, job)

	headers, rows, err := m.cfg.Fetcher(ctx, job.Params)
	if err != nil {
		m.markFailed(ctx, job, err)
		return
	}

	filePath := filepath.Join(m.cfg.OutputDir, job.ID+".xlsx")
	if err := writeExcel(filePath, m.cfg.SheetName, headers, rows); err != nil {
		m.markFailed(ctx, job, err)
		return
	}

	m.markCompleted(ctx, job, filePath)
}

func (m *Manager) markProcessing(ctx context.Context, job *Job) {
	job.Status = StatusProcessing
	job.UpdatedAt = time.Now().UTC()
	_ = m.store.Update(ctx, job)
}

func (m *Manager) markCompleted(ctx context.Context, job *Job, filePath string) {
	job.Status = StatusCompleted
	job.FilePath = filePath
	job.UpdatedAt = time.Now().UTC()
	_ = m.store.Update(ctx, job)
}

func (m *Manager) markFailed(ctx context.Context, job *Job, err error) {
	job.Status = StatusFailed
	job.ErrMsg = err.Error()
	job.UpdatedAt = time.Now().UTC()
	_ = m.store.Update(ctx, job)
}
