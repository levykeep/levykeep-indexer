// Package ingest copies contract events from Stellar RPC into the store.
package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/levykeep/levykeep-indexer/internal/decode"
	"github.com/levykeep/levykeep-indexer/internal/rpc"
)

const pageSize = 200

// Source is where events come from.
type Source interface {
	Events(ctx context.Context, contracts []string, cursor string, startLedger uint32, limit int) (rpc.Page, error)
	OldestLedger(ctx context.Context) (uint32, error)
}

// Sink is where events go.
type Sink interface {
	Cursor(ctx context.Context) (string, error)
	Save(ctx context.Context, events []decode.Event, cursor string) error
}

// Ingester polls a source and saves what it finds.
type Ingester struct {
	Source      Source
	Sink        Sink
	Contracts   []string
	StartLedger uint32
	Interval    time.Duration
	Log         *slog.Logger
}

// Run polls until ctx is cancelled. Failures are logged and retried.
func (i *Ingester) Run(ctx context.Context) {
	for {
		more, err := i.Step(ctx)
		if err != nil && ctx.Err() == nil {
			i.Log.Error("ingest failed", "error", err)
		}
		if more && err == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(i.Interval):
		}
	}
}

// Step ingests one page. It reports whether there is more to fetch right away.
func (i *Ingester) Step(ctx context.Context) (bool, error) {
	cursor, err := i.Sink.Cursor(ctx)
	if err != nil {
		return false, err
	}
	oldest, err := i.Source.OldestLedger(ctx)
	if err != nil {
		return false, err
	}
	start := max(i.StartLedger, oldest)
	if cursor != "" {
		at, err := ledgerOf(cursor)
		if err != nil {
			return false, err
		}
		if at < oldest {
			// RPC servers only keep recent history, so this gap cannot be filled
			// from here.
			i.Log.Warn("events missed: cursor is older than the server's history", "cursor_ledger", at, "oldest_ledger", oldest)
			cursor = ""
		}
	}

	page, err := i.Source.Events(ctx, i.Contracts, cursor, start, pageSize)
	if err != nil {
		return false, err
	}
	events := make([]decode.Event, 0, len(page.Events))
	for _, raw := range page.Events {
		event, err := decode.FromRPC(raw)
		if errors.Is(err, decode.ErrUnknownEvent) {
			i.Log.Warn("skipped event", "error", err)
			continue
		}
		if err != nil {
			return false, err
		}
		events = append(events, event)
	}
	if page.Cursor == "" || page.Cursor == cursor {
		return false, nil
	}
	if err := i.Sink.Save(ctx, events, page.Cursor); err != nil {
		return false, err
	}
	if len(events) > 0 {
		i.Log.Info("saved events", "count", len(events), "cursor", page.Cursor)
	}
	reached, err := ledgerOf(page.Cursor)
	if err != nil {
		return false, err
	}
	return len(page.Events) == pageSize || reached < page.LatestLedger, nil
}

// ledgerOf reads the ledger number from the top 32 bits of a cursor.
func ledgerOf(cursor string) (uint32, error) {
	head, _, _ := strings.Cut(cursor, "-")
	position, err := strconv.ParseUint(head, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse cursor %q: %w", cursor, err)
	}
	return uint32(position >> 32), nil
}
