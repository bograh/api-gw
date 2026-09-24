package config

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Watcher watches a config file and emits reloaded configs on Updates.
type Watcher struct {
	path    string
	log     *slog.Logger
	Updates chan *Config
	Errors  chan error
}

func NewWatcher(path string, log *slog.Logger) *Watcher {
	if log == nil {
		log = slog.Default()
	}
	return &Watcher{
		path:    path,
		log:     log,
		Updates: make(chan *Config, 1),
		Errors:  make(chan error, 1),
	}
}

// Run blocks until ctx is cancelled. It watches the file via fsnotify and
// also reloads on SIGHUP. Debounces rapid write events.
func (w *Watcher) Run(ctx context.Context) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		w.sendErr(err)
		return
	}
	defer watcher.Close()

	dir := filepath.Dir(w.path)
	if err := watcher.Add(dir); err != nil {
		w.sendErr(err)
		return
	}

	sighup := make(chan os.Signal, 1)
	signal.Notify(sighup, syscall.SIGHUP)
	defer signal.Stop(sighup)

	var debounce *time.Timer
	const debounceDelay = 200 * time.Millisecond

	reload := func() {
		cfg, err := Load(w.path)
		if err != nil {
			w.log.Error("config reload failed", "error", err)
			w.sendErr(err)
			return
		}
		w.log.Info("config reloaded", "path", w.path)
		select {
		case w.Updates <- cfg:
		default:
			// drop previous pending update
			select {
			case <-w.Updates:
			default:
			}
			w.Updates <- cfg
		}
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-sighup:
			reload()
		case ev, ok := <-watcher.Events:
			if !ok {
				return
			}
			if filepath.Clean(ev.Name) != filepath.Clean(w.path) {
				continue
			}
			if ev.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Rename) == 0 {
				continue
			}
			if debounce != nil {
				debounce.Stop()
			}
			debounce = time.AfterFunc(debounceDelay, reload)
		case err, ok := <-watcher.Errors:
			if !ok {
				return
			}
			w.sendErr(err)
		}
	}
}

func (w *Watcher) sendErr(err error) {
	select {
	case w.Errors <- err:
	default:
	}
}
