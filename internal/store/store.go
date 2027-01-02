// Package store keeps decoded events in PostgreSQL.
package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/levykeep/levykeep-indexer/internal/decode"
	"github.com/levykeep/levykeep-indexer/internal/rpc"
)

//go:embed schema.sql
var schema string

const columns = "id, ledger, closed_at, tx_hash, contract_id, name, estate_id, work_id, unit_id, data"

// Store reads and writes events.
type Store struct{ pool *pgxpool.Pool }

// Progress says how far ingestion has got.
type Progress struct {
	LastLedger       uint32 `json:"lastLedger"`
	CursorAgeSeconds int64  `json:"cursorAgeSeconds"`
}

// Totals adds up money that moved through a fund. Amounts are decimal strings
// in the token's smallest unit.
type Totals struct {
	Payments        int64  `json:"payments"`
	ToOperating     string `json:"toOperating"`
	ToReserve       string `json:"toReserve"`
	OperatingSpent  string `json:"operatingSpent"`
	ReserveReleased string `json:"reserveReleased"`
}

// Summary is everything that moved through one estate's fund.
type Summary struct {
	EstateID int64 `json:"estateId"`
	Totals
}

// Month is what moved in one calendar month, in UTC.
type Month struct {
	Month string `json:"month"`
	Totals
}

const totals = `
	count(*) FILTER (WHERE name = 'levy_paid'),
	coalesce(sum((data->>'to_operating')::numeric) FILTER (WHERE name = 'levy_paid'), 0)::text,
	coalesce(sum((data->>'to_reserve')::numeric) FILTER (WHERE name = 'levy_paid'), 0)::text,
	coalesce(sum((data->>'amount')::numeric) FILTER (WHERE name = 'operating_spent'), 0)::text,
	coalesce(sum((data->>'amount')::numeric) FILTER (WHERE name = 'reserve_released'), 0)::text`

func (t *Totals) fields() []any {
	return []any{&t.Payments, &t.ToOperating, &t.ToReserve, &t.OperatingSpent, &t.ReserveReleased}
}

// Open connects to the database and creates the tables if they are missing.
func Open(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	if _, err := pool.Exec(ctx, schema); err != nil {
		pool.Close()
		return nil, fmt.Errorf("create tables: %w", err)
	}
	return &Store{pool: pool}, nil
}

// Close releases every connection.
func (s *Store) Close() { s.pool.Close() }

// Progress returns how far ingestion has got, or nil before the first save.
func (s *Store) Progress(ctx context.Context) (*Progress, error) {
	var cursor string
	var age float64
	err := s.pool.QueryRow(ctx, "SELECT cursor, extract(epoch FROM now() - updated_at)::float8 FROM progress").Scan(&cursor, &age)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read progress: %w", err)
	}
	ledger, err := rpc.CursorLedger(cursor)
	if err != nil {
		return nil, err
	}
	return &Progress{LastLedger: ledger, CursorAgeSeconds: int64(age)}, nil
}

// Cursor returns the saved position, or an empty string on the first run.
func (s *Store) Cursor(ctx context.Context) (string, error) {
	var cursor string
	err := s.pool.QueryRow(ctx, "SELECT cursor FROM progress").Scan(&cursor)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read cursor: %w", err)
	}
	return cursor, nil
}

// Save writes a page of events and the new cursor in one transaction, so a
// crash can neither lose a page nor store it twice.
func (s *Store) Save(ctx context.Context, events []decode.Event, cursor string) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, e := range events {
			_, err := tx.Exec(ctx, "INSERT INTO events ("+columns+`)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT (id) DO NOTHING`,
				e.ID, e.Ledger, e.ClosedAt, e.TxHash, e.ContractID, e.Name, e.EstateID, e.WorkID, e.UnitID, e.Data)
			if err != nil {
				return fmt.Errorf("insert event %s: %w", e.ID, err)
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO progress (cursor) VALUES ($1)
			ON CONFLICT (only_row) DO UPDATE SET cursor = EXCLUDED.cursor, updated_at = now()`, cursor)
		return err
	})
	if err != nil {
		return fmt.Errorf("save page: %w", err)
	}
	return nil
}

// EstateEvents returns an estate's events, newest first. Pass the last id of
// one page as before to get the next page. With names, only those events count.
func (s *Store) EstateEvents(ctx context.Context, estateID int64, names []string, before string, limit int) ([]decode.Event, error) {
	return s.query(ctx, "SELECT "+columns+` FROM events
		WHERE estate_id = $1 AND ($2 = '' OR id < $2) AND ($3::text[] IS NULL OR name = ANY($3))
		ORDER BY id DESC LIMIT $4`, estateID, before, names, limit)
}

// WorkEvents returns everything that happened to one job, oldest first.
func (s *Store) WorkEvents(ctx context.Context, workID int64) ([]decode.Event, error) {
	return s.query(ctx, "SELECT "+columns+" FROM events WHERE work_id = $1 ORDER BY id", workID)
}

func (s *Store) query(ctx context.Context, sql string, args ...any) ([]decode.Event, error) {
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query events: %w", err)
	}
	events, err := pgx.CollectRows(rows, scanEvent)
	if err != nil {
		return nil, fmt.Errorf("read events: %w", err)
	}
	return events, nil
}

func scanEvent(row pgx.CollectableRow) (decode.Event, error) {
	var e decode.Event
	err := row.Scan(&e.ID, &e.Ledger, &e.ClosedAt, &e.TxHash, &e.ContractID, &e.Name, &e.EstateID, &e.WorkID, &e.UnitID, &e.Data)
	e.ClosedAt = e.ClosedAt.UTC()
	return e, err
}

// Ledger calls each for every event that moved an estate's money, oldest
// first. It holds one event in memory at a time.
func (s *Store) Ledger(ctx context.Context, estateID int64, each func(decode.Event) error) error {
	rows, err := s.pool.Query(ctx, "SELECT "+columns+` FROM events
		WHERE estate_id = $1 AND name IN ('levy_paid', 'operating_spent', 'reserve_released') ORDER BY id`, estateID)
	if err != nil {
		return fmt.Errorf("query ledger of estate %d: %w", estateID, err)
	}
	defer rows.Close()
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return fmt.Errorf("read ledger of estate %d: %w", estateID, err)
		}
		if err := each(event); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read ledger of estate %d: %w", estateID, err)
	}
	return nil
}

// Summary adds up an estate's money events.
func (s *Store) Summary(ctx context.Context, estateID int64) (Summary, error) {
	out := Summary{EstateID: estateID}
	err := s.pool.QueryRow(ctx, "SELECT"+totals+" FROM events WHERE estate_id = $1", estateID).Scan(out.fields()...)
	if err != nil {
		return Summary{}, fmt.Errorf("summarise estate %d: %w", estateID, err)
	}
	return out, nil
}

// Months returns an estate's totals for every UTC month from its first event to
// the current one, oldest first. Quiet months are zero.
func (s *Store) Months(ctx context.Context, estateID int64) ([]Month, error) {
	rows, err := s.pool.Query(ctx, `WITH mine AS (
			SELECT name, data, date_trunc('month', closed_at AT TIME ZONE 'UTC') AS month FROM events WHERE estate_id = $1
		), calendar AS (
			SELECT generate_series(min(month), now() AT TIME ZONE 'UTC', interval '1 month') AS month FROM mine
		)
		SELECT to_char(month, 'YYYY-MM'),`+totals+`
		FROM calendar LEFT JOIN mine USING (month) GROUP BY month ORDER BY month`, estateID)
	if err != nil {
		return nil, fmt.Errorf("query months of estate %d: %w", estateID, err)
	}
	months, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Month, error) {
		var m Month
		err := row.Scan(append([]any{&m.Month}, m.fields()...)...)
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("read months of estate %d: %w", estateID, err)
	}
	return months, nil
}
