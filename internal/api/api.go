// Package api serves indexed events over HTTP.
package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/levykeep/levykeep-indexer/internal/decode"
	"github.com/levykeep/levykeep-indexer/internal/store"
)

const (
	defaultLimit = 50
	maxLimit     = 200
)

// Reader is the part of the store the API needs.
type Reader interface {
	Progress(ctx context.Context) (*store.Progress, error)
	EstateEvents(ctx context.Context, estateID int64, names []string, before string, limit int) ([]decode.Event, error)
	WorkEvents(ctx context.Context, workID int64) ([]decode.Event, error)
	Summary(ctx context.Context, estateID int64) (store.Summary, error)
	Months(ctx context.Context, estateID int64) ([]store.Month, error)
	Ledger(ctx context.Context, estateID int64, each func(decode.Event) error) error
}

type server struct {
	reader Reader
	log    *slog.Logger
}

// Handler returns the HTTP API. Everything it serves is public chain data, so
// any origin may read it.
func Handler(reader Reader, log *slog.Logger) http.Handler {
	s := &server{reader: reader, log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /v1/estates/{id}/events", s.estateEvents)
	mux.HandleFunc("GET /v1/estates/{id}/summary", s.summary)
	mux.HandleFunc("GET /v1/estates/{id}/months", s.months)
	mux.HandleFunc("GET /v1/estates/{id}/ledger.csv", s.ledger)
	mux.HandleFunc("GET /v1/works/{id}/events", s.workEvents)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		mux.ServeHTTP(w, r)
	})
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	progress, err := s.reader.Progress(r.Context())
	if err != nil {
		s.log.Error("health check failed", "error", err)
		reply(w, http.StatusServiceUnavailable, map[string]string{"status": "database unavailable"})
		return
	}
	// Lag does not change the status: a restart would not fix a slow RPC server.
	reply(w, http.StatusOK, struct {
		Status string `json:"status"`
		*store.Progress
	}{"ok", progress})
}

func (s *server) estateEvents(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	limit := defaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxLimit {
			fail(w, http.StatusBadRequest, "limit must be between 1 and 200")
			return
		}
		limit = n
	}
	names := r.URL.Query()["name"]
	for _, name := range names {
		if !decode.Known(name) {
			fail(w, http.StatusBadRequest, "unknown event name")
			return
		}
	}
	events, err := s.reader.EstateEvents(r.Context(), id, names, r.URL.Query().Get("before"), limit)
	s.events(w, events, err)
}

func (s *server) workEvents(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	events, err := s.reader.WorkEvents(r.Context(), id)
	s.events(w, events, err)
}

func (s *server) events(w http.ResponseWriter, events []decode.Event, err error) {
	if err != nil {
		s.internal(w, err)
		return
	}
	if events == nil {
		events = []decode.Event{}
	}
	reply(w, http.StatusOK, map[string]any{"events": events})
}

func (s *server) summary(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	summary, err := s.reader.Summary(r.Context(), id)
	if err != nil {
		s.internal(w, err)
		return
	}
	reply(w, http.StatusOK, summary)
}

func (s *server) months(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	months, err := s.reader.Months(r.Context(), id)
	if err != nil {
		s.internal(w, err)
		return
	}
	if months == nil {
		months = []store.Month{}
	}
	reply(w, http.StatusOK, map[string]any{"months": months})
}

func (s *server) internal(w http.ResponseWriter, err error) {
	s.log.Error("request failed", "error", err)
	fail(w, http.StatusInternalServerError, "internal error")
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		fail(w, http.StatusBadRequest, "id must be a positive integer")
		return 0, false
	}
	return id, true
}

func fail(w http.ResponseWriter, status int, message string) {
	reply(w, status, map[string]string{"error": message})
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	// The client has gone away if this fails, so there is nobody to tell.
	_ = json.NewEncoder(w).Encode(body)
}
