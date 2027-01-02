// Package decode turns raw Levykeep contract events into rows.
package decode

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/levykeep/levykeep-indexer/internal/rpc"
)

// ErrUnknownEvent marks an event this version does not understand.
var ErrUnknownEvent = errors.New("unknown event")

// Event is a decoded event. Amounts in Data are decimal strings because they
// are 128-bit integers.
type Event struct {
	ID         string         `json:"id"`
	Ledger     uint32         `json:"ledger"`
	ClosedAt   time.Time      `json:"closedAt"`
	TxHash     string         `json:"txHash"`
	ContractID string         `json:"contractId"`
	Name       string         `json:"name"`
	EstateID   int64          `json:"estateId"`
	WorkID     *int64         `json:"workId,omitempty"`
	UnitID     *int64         `json:"unitId,omitempty"`
	Data       map[string]any `json:"data"`
}

// What the topic after the estate id holds, if there is one.
const (
	none = ""
	unit = "unit"
	work = "work"
)

var secondTopic = map[string]string{
	"estate_created":       none,
	"unit_added":           unit,
	"weight_set":           unit,
	"units_sealed":         none,
	"unit_transferred":     unit,
	"recovery_requested":   unit,
	"recovery_stopped":     unit,
	"unit_recovered":       unit,
	"manager_changed":      none,
	"chair_vote_cast":      unit,
	"chair_changed":        none,
	"fund_opened":          none,
	"reserve_share_raised": none,
	"levy_set":             none,
	"levy_paid":            unit,
	"operating_spent":      none,
	"reserve_released":     none,
	"work_proposed":        work,
	"quote_added":          work,
	"vote_opened":          work,
	"vote_cast":            work,
	"status_changed":       work,
	"stage_paid":           work,
}

// Known reports whether name is an event this version understands.
func Known(name string) bool {
	_, known := secondTopic[name]
	return known
}

// FromRPC decodes one event.
func FromRPC(raw rpc.Event) (Event, error) {
	topics := make([]any, len(raw.Topic))
	for i, encoded := range raw.Topic {
		value, err := parse(encoded)
		if err != nil {
			return Event{}, fmt.Errorf("event %s topic %d: %w", raw.ID, i, err)
		}
		topics[i] = value
	}
	if len(topics) == 0 {
		return Event{}, fmt.Errorf("event %s: %w", raw.ID, ErrUnknownEvent)
	}
	name, _ := topics[0].(string)
	kind, known := secondTopic[name]
	if !known {
		return Event{}, fmt.Errorf("event %s %q: %w", raw.ID, name, ErrUnknownEvent)
	}
	want := 2
	if kind != none {
		want = 3
	}
	if len(topics) != want {
		return Event{}, fmt.Errorf("event %s %q: got %d topics, want %d", raw.ID, name, len(topics), want)
	}

	event := Event{
		ID: raw.ID, Ledger: raw.Ledger, ClosedAt: raw.ClosedAt,
		TxHash: raw.TxHash, ContractID: raw.ContractID, Name: name,
	}
	var err error
	if event.EstateID, err = id(topics[1]); err != nil {
		return Event{}, fmt.Errorf("event %s estate id: %w", raw.ID, err)
	}
	if kind != none {
		second, err := id(topics[2])
		if err != nil {
			return Event{}, fmt.Errorf("event %s %s id: %w", raw.ID, kind, err)
		}
		if kind == unit {
			event.UnitID = &second
		} else {
			event.WorkID = &second
		}
	}

	value, err := parse(raw.Value)
	if err != nil {
		return Event{}, fmt.Errorf("event %s value: %w", raw.ID, err)
	}
	data, ok := value.(map[string]any)
	if !ok {
		return Event{}, fmt.Errorf("event %s value: got %T, want a map", raw.ID, value)
	}
	event.Data = data
	return event, nil
}

func id(value any) (int64, error) {
	switch v := value.(type) {
	case string:
		return strconv.ParseInt(v, 10, 64)
	case uint32:
		return int64(v), nil
	default:
		return 0, fmt.Errorf("got %T, want an integer", value)
	}
}

func parse(encoded string) (any, error) {
	var value xdr.ScVal
	if err := xdr.SafeUnmarshalBase64(encoded, &value); err != nil {
		return nil, fmt.Errorf("decode xdr: %w", err)
	}
	return native(value)
}

// native converts the value types Levykeep emits. 64-bit and wider integers
// become decimal strings so JSON clients do not lose precision.
func native(value xdr.ScVal) (any, error) {
	switch value.Type {
	case xdr.ScValTypeScvBool:
		return value.MustB(), nil
	case xdr.ScValTypeScvU32:
		return uint32(value.MustU32()), nil
	case xdr.ScValTypeScvU64:
		return strconv.FormatUint(uint64(value.MustU64()), 10), nil
	case xdr.ScValTypeScvI128:
		parts := value.MustI128()
		n := new(big.Int).Lsh(big.NewInt(int64(parts.Hi)), 64)
		return n.Add(n, new(big.Int).SetUint64(uint64(parts.Lo))).String(), nil
	case xdr.ScValTypeScvSymbol:
		return string(value.MustSym()), nil
	case xdr.ScValTypeScvString:
		return string(value.MustStr()), nil
	case xdr.ScValTypeScvBytes:
		return hex.EncodeToString(value.MustBytes()), nil
	case xdr.ScValTypeScvAddress:
		return value.MustAddress().String()
	case xdr.ScValTypeScvMap:
		entries := value.MustMap()
		out := map[string]any{}
		if entries == nil {
			return out, nil
		}
		for _, entry := range *entries {
			key, err := native(entry.Key)
			if err != nil {
				return nil, err
			}
			name, ok := key.(string)
			if !ok {
				return nil, fmt.Errorf("map key is %T, want a string", key)
			}
			if out[name], err = native(entry.Val); err != nil {
				return nil, fmt.Errorf("field %s: %w", name, err)
			}
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported value type %s", value.Type)
	}
}
