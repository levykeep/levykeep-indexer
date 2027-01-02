package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/levykeep/levykeep-indexer/internal/decode"
	"github.com/levykeep/levykeep-indexer/internal/rpc"
)

func recorded(t *testing.T) []decode.Event {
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
	var events []decode.Event
	for _, r := range reply.Result.Events {
		event, err := decode.FromRPC(r)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains([]string{"levy_paid", "operating_spent", "reserve_released"}, event.Name) {
			events = append(events, event)
		}
	}
	return events
}

func TestLedgerMatchesTheRecordedEvents(t *testing.T) {
	events := recorded(t)
	code, body := get(t, &fakeReader{ledger: events}, "/v1/estates/1/ledger.csv")
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if code != 200 || err != nil || len(rows) != len(events)+1 {
		t.Fatalf("got %d with %d rows, err %v", code, len(rows), err)
	}
	if got := strings.Join(rows[0], ","); got != "date,type,unit,account,amount,transaction" {
		t.Errorf("header %s", got)
	}
	amounts := map[string][]string{}
	for i, row := range rows[1:] {
		if row[5] != events[i].TxHash || len(row[3]) != 56 || !strings.HasPrefix(row[0], "2027-01-01 12:") {
			t.Errorf("row %v", row)
		}
		if (row[2] != "") != (row[1] == "levy_paid") {
			t.Errorf("only payments have a unit: %v", row)
		}
		amounts[row[1]] = append(amounts[row[1]], row[4])
	}
	for name, want := range map[string]string{
		"levy_paid": "100.0000000 100.0000000 100.0000000", "operating_spent": "40.0000000", "reserve_released": "50.0000000",
	} {
		if got := strings.Join(amounts[name], " "); got != want {
			t.Errorf("%s amounts %q, want %q", name, got, want)
		}
	}
}

func TestEmptyLedgerStillHasAHeader(t *testing.T) {
	code, body := get(t, &fakeReader{}, "/v1/estates/1/ledger.csv")
	if code != 200 || body != "date,type,unit,account,amount,transaction\n" {
		t.Errorf("got %d %q", code, body)
	}
}

func TestLedgerFailures(t *testing.T) {
	if code, _ := get(t, &fakeReader{err: errors.New("down")}, "/v1/estates/1/ledger.csv"); code != 500 {
		t.Errorf("failure before the first row: got %d", code)
	}
	defer func() {
		if got := recover(); got != http.ErrAbortHandler {
			t.Errorf("failure after the first row: recovered %v", got)
		}
	}()
	get(t, &fakeReader{ledger: recorded(t), err: errors.New("down")}, "/v1/estates/1/ledger.csv")
	t.Error("failure after the first row ended normally")
}

func TestCellsCannotRunAsFormulas(t *testing.T) {
	for _, text := range []string{"=1+1", "+1", "-1", "@SUM(A1)", "\t=1"} {
		if got := safeCell(text); got != "'"+text {
			t.Errorf("%q became %q", text, got)
		}
	}
	if got := safeCell("levy_paid"); got != "levy_paid" {
		t.Errorf("got %q", got)
	}
}

func TestFormatAmount(t *testing.T) {
	for in, want := range map[string]string{
		"0": "0.0000000", "1": "0.0000001", "12345678": "1.2345678",
		"170141183460469231731687303715884105727": "17014118346046923173168730371588.4105727",
	} {
		n, _ := new(big.Int).SetString(in, 10)
		if got := formatAmount(n); got != want {
			t.Errorf("%s became %s, want %s", in, got, want)
		}
	}
}

func (f *fakeReader) Ledger(_ context.Context, _ int64, each func(decode.Event) error) error {
	for _, e := range f.ledger {
		if err := each(e); err != nil {
			return err
		}
	}
	return f.err
}
