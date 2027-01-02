package decode

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/levykeep/levykeep-indexer/internal/rpc"
)

// The fixture is a real getEvents reply from the testnet deployment.
func fixture(t *testing.T) []rpc.Event {
	t.Helper()
	raw, err := os.ReadFile("testdata/events.json")
	if err != nil {
		t.Fatal(err)
	}
	var reply struct {
		Result rpc.Page `json:"result"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		t.Fatal(err)
	}
	if len(reply.Result.Events) == 0 {
		t.Fatal("fixture has no events")
	}
	return reply.Result.Events
}

func TestDecodesEveryRecordedEvent(t *testing.T) {
	seen := map[string]Event{}
	for _, raw := range fixture(t) {
		event, err := FromRPC(raw)
		if err != nil {
			t.Fatal(err)
		}
		if event.EstateID != 1 {
			t.Errorf("%s: estate id %d, want 1", event.Name, event.EstateID)
		}
		seen[event.Name] = event
	}
	if got := seen["estate_created"].Data["name"]; got != "Palm Court (demo)" {
		t.Errorf("estate name %v", got)
	}
	paid := seen["levy_paid"]
	if paid.UnitID == nil || paid.Data["to_reserve"] != "250000000" || paid.Data["to_operating"] != "750000000" {
		t.Errorf("levy_paid decoded as %+v", paid)
	}
	if got := seen["reserve_released"].Data["amount"]; got != "500000000" {
		t.Errorf("released amount %v", got)
	}
	if seen["status_changed"].WorkID == nil {
		t.Error("status_changed has no work id")
	}
	if got, ok := seen["operating_spent"].Data["document_hash"].(string); !ok || len(got) != 64 {
		t.Errorf("document hash %v", got)
	}
}

// Recorded from a testnet run, after the fixture was made.
func TestDecodesRecoveries(t *testing.T) {
	for _, test := range []struct {
		name, account string
		unit          int64
		topic         []string
		value         string
	}{
		{"recovery_requested", "new_owner", 2, []string{"AAAADwAAABJyZWNvdmVyeV9yZXF1ZXN0ZWQAAA==", "AAAABQAAAAAAAAAB", "AAAAAwAAAAI="}, "AAAAEQAAAAEAAAACAAAADwAAAAluZXdfb3duZXIAAAAAAAASAAAAAAAAAAC5blqfnMWgOVe3AZnLRqVtxDq8QN0Hr+2nciJ00aVXcQAAAA8AAAAIcmVhZHlfYXQAAAAFAAAAAGs4wGw="},
		{"recovery_stopped", "by", 1, []string{"AAAADwAAABByZWNvdmVyeV9zdG9wcGVk", "AAAABQAAAAAAAAAB", "AAAAAwAAAAE="}, "AAAAEQAAAAEAAAABAAAADwAAAAJieQAAAAAAEgAAAAAAAAAAwSkDXhFqmFlb+0+xx2N3rvtvFvpwlKLxhQ6ejfH55+I="},
		{"unit_recovered", "to", 2, []string{"AAAADwAAAA51bml0X3JlY292ZXJlZAAA", "AAAABQAAAAAAAAAB", "AAAAAwAAAAI="}, "AAAAEQAAAAEAAAACAAAADwAAAARmcm9tAAAAEgAAAAAAAAAA62dZMzdZm7f4S7bDKV2eDmqaUb2AEXAcjsfsXj/QuFEAAAAPAAAAAnRvAAAAAAASAAAAAAAAAAC5blqfnMWgOVe3AZnLRqVtxDq8QN0Hr+2nciJ00aVXcQ=="},
	} {
		event, err := FromRPC(rpc.Event{Topic: test.topic, Value: test.value})
		if err != nil {
			t.Fatal(err)
		}
		account, _ := event.Data[test.account].(string)
		if event.Name != test.name || event.EstateID != 1 || event.UnitID == nil || *event.UnitID != test.unit || len(account) != 56 {
			t.Errorf("%s decoded as %+v", test.name, event)
		}
	}
}

func TestUnknownEventsAreMarked(t *testing.T) {
	raw := fixture(t)[0]
	raw.Topic = []string{"AAAADwAAAAVvdGhlcgAAAA==", raw.Topic[1]}
	if _, err := FromRPC(raw); !errors.Is(err, ErrUnknownEvent) {
		t.Errorf("got %v, want ErrUnknownEvent", err)
	}
}

// Recorded from a testnet run, after the fixture was made.
func TestDecodesAWeight(t *testing.T) {
	event, err := FromRPC(rpc.Event{
		Topic: []string{"AAAADwAAAAp3ZWlnaHRfc2V0AAA=", "AAAABQAAAAAAAAAB", "AAAAAwAAAAM="},
		Value: "AAAAEQAAAAEAAAABAAAADwAAAAZ3ZWlnaHQAAAAAAAMAAGGo",
	})
	if err != nil {
		t.Fatal(err)
	}
	if event.Name != "weight_set" || event.UnitID == nil || *event.UnitID != 3 || event.Data["weight"] != uint32(25_000) {
		t.Errorf("decoded as %+v", event)
	}
}

func TestBadInputReturnsAnError(t *testing.T) {
	raw := fixture(t)[0]
	raw.Value = "not xdr"
	if _, err := FromRPC(raw); err == nil {
		t.Error("expected an error")
	}
}

// Recorded from a testnet run, after the fixture was made.
func TestDecodesAPaidStage(t *testing.T) {
	event, err := FromRPC(rpc.Event{
		ID:    "0028223703275851776-0000000000",
		Topic: []string{"AAAADwAAAApzdGFnZV9wYWlkAAA=", "AAAABQAAAAAAAAAB", "AAAABQAAAAAAAAAB"},
		Value: "AAAAEQAAAAEAAAACAAAADwAAAAZhbW91bnQAAAAAAAoAAAAAAAAAAAAAAAAL68IAAAAADwAAAAVzdGFnZQAAAAAAAAMAAAAB",
	})
	if err != nil {
		t.Fatal(err)
	}
	if event.WorkID == nil || *event.WorkID != 1 || event.Data["stage"] != uint32(1) || event.Data["amount"] != "200000000" {
		t.Errorf("decoded as %+v", event)
	}
}
