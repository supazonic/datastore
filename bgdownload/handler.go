package bgdownload

import (
	"encoding/json"
	"errors"
	"net/http"
)

// HTTPHandler returns an http.Handler that exposes three endpoints:
//
//	POST   /enqueue          – creates a new job; body: {"params": {...}}
//	GET    /status/{job_id}  – polls the current state of a job
//	GET    /download/{job_id} – streams the finished .xlsx file (only when completed)
//
// Mount it in your router with a prefix strip, for example:
//
//	http.Handle("/downloads/", http.StripPrefix("/downloads", mgr.HTTPHandler()))
//
// Requires Go 1.22+ for method-specific patterns and PathValue.
func (m *Manager) HTTPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /enqueue", m.handleEnqueue)
	mux.HandleFunc("GET /status/{id}", m.handleStatus)
	mux.HandleFunc("GET /download/{id}", m.handleDownload)
	return mux
}

// ---- request / response types ------------------------------------------------

type enqueueRequest struct {
	Params map[string]any `json:"params"`
}

// EnqueueResponse is the JSON body returned by POST /enqueue.
type EnqueueResponse struct {
	JobID string `json:"job_id"`
}

// StatusResponse is the JSON body returned by GET /status/:id.
type StatusResponse struct {
	JobID     string `json:"job_id"`
	Status    Status `json:"status"`
	Error     string `json:"error,omitempty"`
	UpdatedAt string `json:"updated_at"`
}

// ---- handlers ----------------------------------------------------------------

// handleEnqueue accepts a JSON body and creates a new background download job.
//
//	Request:  POST /enqueue
//	          Content-Type: application/json
//	          { "params": { "report_id": 42, "from": "2024-01-01" } }
//
//	Response: 202 Accepted
//	          { "job_id": "550e8400-e29b-41d4-a716-446655440000" }
func (m *Manager) handleEnqueue(w http.ResponseWriter, r *http.Request) {
	var req enqueueRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}

	id, err := m.Enqueue(r.Context(), req.Params)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusAccepted, EnqueueResponse{JobID: id})
}

// handleStatus returns the current state of a job.
//
//	Request:  GET /status/{job_id}
//
//	Response: 200 OK
//	          {
//	            "job_id":     "550e8400-...",
//	            "status":     "processing",   // pending | processing | completed | failed
//	            "error":      "",             // non-empty only when status=failed
//	            "updated_at": "2024-03-15T10:05:00Z"
//	          }
func (m *Manager) handleStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, err := m.GetJob(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrJobNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "job not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, StatusResponse{
		JobID:     job.ID,
		Status:    job.Status,
		Error:     job.ErrMsg,
		UpdatedAt: job.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	})
}

// handleDownload streams the finished .xlsx file to the client.
// Returns 409 Conflict if the file is not ready yet.
//
//	Request:  GET /download/{job_id}
//
//	Response: 200 OK
//	          Content-Type: application/vnd.openxmlformats-officedocument.spreadsheetml.sheet
//	          Content-Disposition: attachment; filename="<job_id>.xlsx"
func (m *Manager) handleDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, err := m.GetJob(r.Context(), id)
	if err != nil {
		if errors.Is(err, ErrJobNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "job not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	if job.Status != StatusCompleted {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error":  "file not ready",
			"status": string(job.Status),
		})
		return
	}

	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="`+id+`.xlsx"`)
	http.ServeFile(w, r, job.FilePath)
}

// ---- helpers -----------------------------------------------------------------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
