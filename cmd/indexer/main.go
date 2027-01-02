// Command indexer copies Levykeep contract events into PostgreSQL and serves
// them over HTTP.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/levykeep/levykeep-indexer/internal/api"
	"github.com/levykeep/levykeep-indexer/internal/ingest"
	"github.com/levykeep/levykeep-indexer/internal/rpc"
	"github.com/levykeep/levykeep-indexer/internal/store"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("indexer stopped", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var missing []string
	need := func(name string) string {
		value := os.Getenv(name)
		if value == "" {
			missing = append(missing, name)
		}
		return value
	}
	databaseURL := need("DATABASE_URL")
	rpcURL := need("STELLAR_RPC_URL")
	contracts := []string{need("REGISTRY_CONTRACT_ID"), need("FUND_CONTRACT_ID"), need("WORKS_CONTRACT_ID")}
	if len(missing) > 0 {
		return fmt.Errorf("missing environment variables: %s", strings.Join(missing, ", "))
	}
	start, err := strconv.ParseUint(envOr("START_LEDGER", "0"), 10, 32)
	if err != nil {
		return fmt.Errorf("parse START_LEDGER: %w", err)
	}

	perMinute, err := strconv.ParseUint(envOr("RATE_LIMIT_PER_MINUTE", "120"), 10, 31)
	if err != nil {
		return fmt.Errorf("parse RATE_LIMIT_PER_MINUTE: %w", err)
	}

	db, err := store.Open(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	ingester := &ingest.Ingester{
		Source: rpc.New(rpcURL), Sink: db, Contracts: contracts,
		StartLedger: uint32(start), Interval: 5 * time.Second, Log: log,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		ingester.Run(ctx)
	}()

	handler := api.Handler(db, log)
	if perMinute > 0 {
		handler = api.NewLimiter(int(perMinute), os.Getenv("CLIENT_IP_HEADER")).Wrap(handler)
	}
	server := &http.Server{
		Addr:              ":" + envOr("PORT", "8080"),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      15 * time.Second,
	}
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()
	log.Info("listening", "address", server.Addr)

	select {
	case err = <-failed:
		stop()
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = server.Shutdown(shutdown)
	}
	<-done
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
