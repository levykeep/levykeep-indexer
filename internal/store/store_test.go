package store

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/levykeep/levykeep-indexer/internal/decode"
	"github.com/levykeep/levykeep-indexer/internal/rpc"
)

// Needs an empty database: set TEST_DATABASE_URL to run it.
func TestStoreRoundTrip(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	s, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if cursor, err := s.Cursor(ctx); err != nil || cursor != "" {
		t.Fatalf("first cursor %q, err %v", cursor, err)
	}

	if progress, err := s.Progress(ctx); err != nil || progress != nil {
		t.Fatalf("first progress %v, err %v", progress, err)
	}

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
	var events []decode.Event
	for _, r := range reply.Result.Events {
		event, err := decode.FromRPC(r)
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}
	// Saving the same page twice must not duplicate anything.
	for range 2 {
		if err := s.Save(ctx, events, reply.Result.Cursor); err != nil {
			t.Fatal(err)
		}
	}
	if cursor, _ := s.Cursor(ctx); cursor != reply.Result.Cursor {
		t.Errorf("cursor %q", cursor)
	}

	ledger, err := rpc.CursorLedger(reply.Result.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	progress, err := s.Progress(ctx)
	if err != nil || progress == nil || progress.LastLedger != ledger || progress.CursorAgeSeconds < 0 || progress.CursorAgeSeconds > 60 {
		t.Errorf("progress %+v, err %v, want ledger %d", progress, err, ledger)
	}

	summary, err := s.Summary(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := Summary{EstateID: 1, Payments: 3, ToOperating: "2250000000", ToReserve: "750000000", OperatingSpent: "400000000", ReserveReleased: "500000000"}
	if summary != want {
		t.Errorf("summary %+v, want %+v", summary, want)
	}

	first, err := s.EstateEvents(ctx, 1, nil, "", 10)
	if err != nil || len(first) != 10 {
		t.Fatalf("first page has %d events, err %v", len(first), err)
	}
	rest, err := s.EstateEvents(ctx, 1, nil, first[9].ID, 200)
	if err != nil || len(rest) != len(events)-10 {
		t.Errorf("second page has %d events, err %v", len(rest), err)
	}
	paid, err := s.EstateEvents(ctx, 1, []string{"levy_paid", "operating_spent"}, "", 3)
	if err != nil || len(paid) != 3 {
		t.Fatalf("filtered page has %d events, err %v", len(paid), err)
	}
	last, err := s.EstateEvents(ctx, 1, []string{"levy_paid", "operating_spent"}, paid[2].ID, 3)
	if err != nil || len(last) != 1 || last[0].Name != "levy_paid" {
		t.Errorf("second filtered page %v, err %v", last, err)
	}
	work, err := s.WorkEvents(ctx, 1)
	if err != nil || len(work) == 0 || work[0].Name != "work_proposed" {
		t.Errorf("work events %v, err %v", work, err)
	}
}
