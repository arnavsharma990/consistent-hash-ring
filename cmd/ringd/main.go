// Command ringd runs the RingMesh replicated cache cluster and serves the
// RingScope dashboard and JSON API over HTTP.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/arnavsharma990/consistent-hash-ring/pkg/api"
	"github.com/arnavsharma990/consistent-hash-ring/pkg/cluster"
	"github.com/arnavsharma990/consistent-hash-ring/pkg/metrics"
)

// Injected at build time with -ldflags "-X main.version=... -X main.commit=...".
var (
	version = "dev"
	commit  = "none"
)

func main() {
	if err := run(); err != nil {
		slog.Error("ringd exited", slog.Any("error", err))
		os.Exit(1)
	}
}

func run() error {
	var (
		addr       = flag.String("addr", ":8080", "HTTP listen address")
		replicas   = flag.Int("replicas", 150, "virtual nodes per unit of weight")
		rf         = flag.Int("rf", 3, "replication factor")
		capacity   = flag.Int("capacity", 1024, "per-node cache capacity")
		ttl        = flag.Duration("ttl", 0, "cache entry TTL, 0 disables expiry")
		loadFactor = flag.Float64("load-factor", 0, "bounded-load factor; >1 enables bounded routing")
		seedNodes  = flag.String("nodes", "cache-a,cache-b,cache-c,cache-d,cache-e", "comma-separated node ids to seed (empty for none)")
		seedZones  = flag.String("zones", "zone-1,zone-2,zone-3", "comma-separated zones cycled across seeded nodes")
		logLevel   = flag.String("log-level", "info", "log level: debug, info, warn or error")
		showVer    = flag.Bool("version", false, "print version and exit")
	)
	flag.Parse()

	if *showVer {
		fmt.Printf("ringd %s (%s)\n", version, commit)
		return nil
	}

	level := slog.LevelInfo
	switch strings.ToLower(*logLevel) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	registry := metrics.NewRegistry()
	cl := cluster.New(cluster.Config{
		Replicas:          *replicas,
		ReplicationFactor: *rf,
		NodeCapacity:      *capacity,
		NodeTTL:           *ttl,
		LoadFactor:        *loadFactor,
		Registry:          registry,
	})

	zones := splitList(*seedZones)
	for i, id := range splitList(*seedNodes) {
		zone := "zone-1"
		if len(zones) > 0 {
			zone = zones[i%len(zones)]
		}
		if err := cl.AddNode(id, zone, 1); err != nil {
			return fmt.Errorf("seed node %q: %w", id, err)
		}
	}

	handler := api.New(api.Config{
		Cluster:  cl,
		Registry: registry,
		Logger:   logger,
		Version:  version,
		Commit:   commit,
	})

	srv := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("ringd listening",
			slog.String("addr", *addr),
			slog.String("version", version),
			slog.Int("nodes", cl.Stats().Nodes),
			slog.Int("replicas", *replicas),
			slog.Int("replication_factor", *rf),
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		logger.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// splitList parses a comma-separated flag value, trimming blanks.
func splitList(raw string) []string {
	out := make([]string, 0, 4)
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
