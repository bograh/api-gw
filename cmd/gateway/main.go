package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/errgroup"

	"dev.ograh/internal/config"
	"dev.ograh/internal/runtime"
	"dev.ograh/internal/server"
)

func main() {
	configPath := flag.String("config", "configs/gateway.example.yaml", "path to gateway YAML config")
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load config: %v\n", err)
		os.Exit(1)
	}

	log := newLogger(cfg)
	reg := prometheus.NewRegistry()
	_ = reg.Register(collectors.NewGoCollector())
	_ = reg.Register(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))

	var redisClient redis.UniversalClient
	if cfg.Redis.Enabled {
		redisClient = redis.NewClient(&redis.Options{
			Addr:     cfg.Redis.Addr,
			Password: cfg.Redis.Password,
			DB:       cfg.Redis.DB,
		})
		if err := redisClient.Ping(context.Background()).Err(); err != nil {
			log.Warn("redis unavailable, continuing with local fallbacks", "error", err)
		}
	}

	gw, err := runtime.NewGateway(cfg, redisClient, log, reg)
	if err != nil {
		log.Error("gateway init failed", "error", err)
		os.Exit(1)
	}
	defer gw.Close()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	gw.AccessLogger().Start(ctx)

	watcher := config.NewWatcher(*configPath, log)
	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		watcher.Run(ctx)
		return nil
	})
	g.Go(func() error {
		for {
			select {
			case <-ctx.Done():
				return nil
			case newCfg := <-watcher.Updates:
				if err := gw.Swap(newCfg); err != nil {
					log.Error("hot reload failed", "error", err)
					continue
				}
				log.Info("hot reload applied")
			case err := <-watcher.Errors:
				log.Error("config watcher error", "error", err)
			}
		}
	})

	admin := server.AdminHandler(reg, gw.Ready(), gw.Cache())
	srv := server.New(cfg, gw, admin, gw.Ready(), log)
	if err := srv.Listen(); err != nil {
		log.Error("listen failed", "error", err)
		os.Exit(1)
	}

	g.Go(func() error {
		return srv.Run(ctx)
	})

	if err := g.Wait(); err != nil && err != context.Canceled {
		log.Error("gateway stopped", "error", err)
		os.Exit(1)
	}
}

func newLogger(cfg *config.Config) *slog.Logger {
	level := slog.LevelInfo
	switch cfg.Logging.Level {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}
	var h slog.Handler
	if cfg.Logging.Format == "text" {
		h = slog.NewTextHandler(os.Stdout, opts)
	} else {
		h = slog.NewJSONHandler(os.Stdout, opts)
	}
	return slog.New(h)
}
