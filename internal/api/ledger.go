package api

import (
	"encoding/csv"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/levykeep/levykeep-indexer/internal/decode"
)

const (
	// Every asset issued on Stellar has seven decimal places.
	decimals      = 7
	exportTimeout = 2 * time.Minute
)

// ledger streams an estate's money events as CSV, oldest first.
func (s *server) ledger(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	// A large export takes longer than the server's usual limit. Writers that
	// cannot change the deadline keep the usual one.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(exportTimeout))

	out := csv.NewWriter(w)
	started := false
	start := func() error {
		started = true
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="estate-%d-ledger.csv"`, id))
		return out.Write([]string{"date", "type", "unit", "account", "amount", "transaction"})
	}
	err := s.reader.Ledger(r.Context(), id, func(e decode.Event) error {
		row, err := ledgerRow(e)
		if err != nil {
			return err
		}
		if !started {
			if err := start(); err != nil {
				return err
			}
		}
		return out.Write(row)
	})
	if err != nil && !started {
		s.internal(w, err)
		return
	}
	if err == nil && !started {
		err = start()
	}
	if err == nil {
		out.Flush()
		err = out.Error()
	}
	if err != nil {
		s.log.Error("ledger export stopped", "estate", id, "error", err)
		// Cut the connection so that a partial file is not taken for a whole one.
		panic(http.ErrAbortHandler)
	}
}

func ledgerRow(e decode.Event) ([]string, error) {
	account, amounts := "to", []string{"amount"}
	if e.Name == "levy_paid" {
		account, amounts = "payer", []string{"to_operating", "to_reserve"}
	}
	total := new(big.Int)
	for _, field := range amounts {
		n, ok := new(big.Int).SetString(fmt.Sprint(e.Data[field]), 10)
		if !ok {
			return nil, fmt.Errorf("event %s: %s is %v, want an integer", e.ID, field, e.Data[field])
		}
		total.Add(total, n)
	}
	who, _ := e.Data[account].(string)
	unit := ""
	if e.UnitID != nil {
		unit = strconv.FormatInt(*e.UnitID, 10)
	}
	row := []string{e.ClosedAt.UTC().Format(time.DateTime), e.Name, unit, who, formatAmount(total), e.TxHash}
	for i := range row {
		row[i] = safeCell(row[i])
	}
	return row, nil
}

// safeCell stops spreadsheets from running a cell as a formula.
func safeCell(text string) string {
	if text != "" && strings.ContainsRune("=+-@\t\r", rune(text[0])) {
		return "'" + text
	}
	return text
}

// formatAmount writes a non-negative amount of the smallest unit in whole units.
func formatAmount(n *big.Int) string {
	digits := fmt.Sprintf("%0*s", decimals+1, n.String())
	point := len(digits) - decimals
	return digits[:point] + "." + digits[point:]
}
