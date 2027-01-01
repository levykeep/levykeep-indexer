package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/levykeep/levykeep-indexer/internal/decode"
	"github.com/levykeep/levykeep-indexer/internal/rpc"
)

type fakeSource struct {
	page   rpc.Page
	oldest uint32
	cursor string
	start  uint32
}

func (f *fakeSource) Events(_ context.Context, _ []string, cursor string, start uint32, _ int) (rpc.Page, error) {
	f.cursor, f.start = cursor, start
	return f.page, nil
}
func (f *fakeSource) OldestLedger(context.Context) (uint32, error) { return f.oldest, nil }

type memory struct {
	events []decode.Event
	cursor string
}

func (m *memory) Cursor(context.Context) (string, error) { return m.cursor, nil }
func (m *memory) Save(_ context.Context, events []decode.Event, cursor string) error {
	m.events, m.cursor = append(m.events, events...), cursor
	return nil
}

func cursorAt(ledger uint32) string { return fmt.Sprintf("%019d-0000000000", uint64(ledger)<<32) }

func setup(t *testing.T) (*Ingester, *fakeSource, *memory) {
	t.Helper()
	raw, err := os.ReadFile("../decode/testdata/events.json")
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Result rpc.Page `json:"result"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatal(err)
	}
	source, sink := &fakeSource{page: reply.Result, oldest: 100}, &memory{}
	return &Ingester{Source: source, Sink: sink, StartLedger: 500, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, source, sink
}

func TestStepSavesAPageAndItsCursor(t *testing.T) {
	ingester, source, sink := setup(t)
	if _, err := ingester.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if source.start != 500 || source.cursor != "" {
		t.Errorf("started at ledger %d with cursor %q", source.start, source.cursor)
	}
	if len(sink.events) != len(source.page.Events) || sink.cursor != source.page.Cursor {
		t.Errorf("saved %d events, cursor %q", len(sink.events), sink.cursor)
	}
}

func TestStepResumesFromTheSavedCursor(t *testing.T) {
	ingester, source, sink := setup(t)
	sink.cursor = cursorAt(600)
	if _, err := ingester.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if source.cursor != cursorAt(600) {
		t.Errorf("used cursor %q", source.cursor)
	}
}

func TestStepRestartsWhenTheCursorHasExpired(t *testing.T) {
	ingester, source, sink := setup(t)
	sink.cursor, source.oldest = cursorAt(600), 700
	if _, err := ingester.Step(context.Background()); err != nil {
		t.Fatal(err)
	}
	if source.cursor != "" || source.start != 700 {
		t.Errorf("used cursor %q and ledger %d, want a restart at 700", source.cursor, source.start)
	}
}

func TestStepStopsWhenCaughtUp(t *testing.T) {
	ingester, source, _ := setup(t)
	source.page = rpc.Page{Cursor: cursorAt(900), LatestLedger: 900}
	more, err := ingester.Step(context.Background())
	if err != nil || more {
		t.Errorf("more = %v, err = %v", more, err)
	}
}
