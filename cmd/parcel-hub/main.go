package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/foogwai/parcel-hub/internal/api"
	"github.com/foogwai/parcel-hub/internal/config"
	"github.com/foogwai/parcel-hub/internal/hubstore"
	"github.com/foogwai/parcel-hub/internal/ratecache"
)

func main() {
	cfg := config.FromEnv()

	cache := ratecache.NewStore(cfg.RedisAddr, cfg.RedisDB, cfg.RedisPoolIdleTime)
	defer cache.Close()

	hubs, err := hubstore.NewAerospikeRepo(cfg.AerospikeHost, cfg.AerospikePort, cfg.AerospikeNS)
	if err != nil {
		log.Fatalf("connect aerospike: %v", err)
	}
	defer hubs.Close()

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           api.NewServer(cache, hubs, cfg.QuoteCacheTTL),
		ReadHeaderTimeout: cfg.HTTPReadTimeout,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("parcel-hub %s listening on %s", config.ServiceVersion, cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http server: %v", err)
		}
	}()

	<-ctx.Done()
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
}
