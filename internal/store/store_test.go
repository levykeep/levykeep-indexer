package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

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
	want := Summary{EstateID: 1, Totals: Totals{Payments: 3, ToOperating: "2250000000", ToReserve: "750000000", OperatingSpent: "400000000", ReserveReleased: "500000000"}}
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
	var ledger1 []string
	err = s.Ledger(ctx, 1, func(e decode.Event) error {
		ledger1 = append(ledger1, e.ID)
		return nil
	})
	if err != nil || len(ledger1) != 5 || !slices.IsSorted(ledger1) {
		t.Errorf("ledger %v, err %v", ledger1, err)
	}
	stop := errors.New("stop")
	if err := s.Ledger(ctx, 1, func(decode.Event) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("stopped ledger returned %v", err)
	}
	work, err := s.WorkEvents(ctx, 1)
	if err != nil || len(work) == 0 || work[0].Name != "work_proposed" {
		t.Errorf("work events %v, err %v", work, err)
	}

	// Half past midnight in Cairo on 1 December is still November in UTC.
	cairo := time.FixedZone("EET", 2*60*60)
	err = s.Save(ctx, []decode.Event{
		{ID: "m1", EstateID: 99, Name: "levy_paid", ClosedAt: time.Date(2026, 9, 15, 0, 0, 0, 0, time.UTC), Data: map[string]any{"to_operating": "75", "to_reserve": "25"}},
		{ID: "m2", EstateID: 99, Name: "operating_spent", ClosedAt: time.Date(2026, 12, 1, 0, 30, 0, 0, cairo), Data: map[string]any{"amount": "40"}},
	}, reply.Result.Cursor)
	if err != nil {
		t.Fatal(err)
	}
	months, err := s.Months(ctx, 99)
	if err != nil || len(months) < 4 {
		t.Fatalf("months %v, err %v", months, err)
	}
	zero := Totals{ToOperating: "0", ToReserve: "0", OperatingSpent: "0", ReserveReleased: "0"}
	paid9, spent11 := zero, zero
	paid9.Payments, paid9.ToOperating, paid9.ToReserve = 1, "75", "25"
	spent11.OperatingSpent = "40"
	for n, want := range []Month{{"2026-09", paid9}, {"2026-10", zero}, {"2026-11", spent11}, {"2026-12", zero}} {
		if months[n] != want {
			t.Errorf("month %d is %+v, want %+v", n, months[n], want)
		}
	}
	if months, err := s.Months(ctx, 12345); err != nil || len(months) != 0 {
		t.Errorf("unknown estate has months %v, err %v", months, err)
	}
}
