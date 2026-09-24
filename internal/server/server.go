package server

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/net/http2"
	"golang.org/x/net/http2/h2c"

	"dev.ograh/internal/config"
	"dev.ograh/internal/observability"
)

const (
	envListenFD   = "GATEWAY_LISTEN_FD"
	envAdminFD    = "GATEWAY_ADMIN_FD"
	envUpgrade    = "GATEWAY_UPGRADE"
)

// Server manages public and admin listeners with graceful shutdown and upgrades.
type Server struct {
	cfg    *config.Config
	public http.Handler
	admin  http.Handler
	log    *slog.Logger
	ready  *observability.Ready

	publicLn net.Listener
	adminLn  net.Listener
	publicS  *http.Server
	adminS   *http.Server
}

func New(cfg *config.Config, public, admin http.Handler, ready *observability.Ready, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	return &Server{cfg: cfg, public: public, admin: admin, ready: ready, log: log}
}

func (s *Server) Listen() error {
	var err error
	if fd := os.Getenv(envListenFD); fd != "" && os.Getenv(envUpgrade) == "1" {
		s.publicLn, err = listenerFromFD(fd)
		if err != nil {
			return fmt.Errorf("inherit public fd: %w", err)
		}
		s.log.Info("inherited public listener fd", "fd", fd)
	} else {
		s.publicLn, err = net.Listen("tcp", s.cfg.Server.Listen)
		if err != nil {
			return err
		}
	}

	if fd := os.Getenv(envAdminFD); fd != "" && os.Getenv(envUpgrade) == "1" {
		s.adminLn, err = listenerFromFD(fd)
		if err != nil {
			return fmt.Errorf("inherit admin fd: %w", err)
		}
	} else {
		s.adminLn, err = net.Listen("tcp", s.cfg.Admin.Listen)
		if err != nil {
			return err
		}
	}
	return nil
}

func listenerFromFD(fdStr string) (net.Listener, error) {
	fd, err := strconv.Atoi(fdStr)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "listener")
	ln, err := net.FileListener(f)
	_ = f.Close()
	return ln, err
}

func (s *Server) Run(ctx context.Context) error {
	handler := s.public
	if s.cfg.Server.EnableH2C {
		h2s := &http2.Server{}
		handler = h2c.NewHandler(handler, h2s)
	}

	s.publicS = &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: s.cfg.Server.ReadHeaderTimeout.Duration(),
		IdleTimeout:       s.cfg.Server.IdleTimeout.Duration(),
		MaxHeaderBytes:    s.cfg.Server.MaxHeaderBytes,
	}
	s.adminS = &http.Server{
		Handler:           s.admin,
		ReadHeaderTimeout: 5 * time.Second,
	}

	if s.cfg.Server.TLSCertFile != "" && s.cfg.Server.TLSKeyFile != "" {
		s.publicS.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"h2", "http/1.1"}}
	}

	errCh := make(chan error, 2)
	go func() {
		s.log.Info("public listening", "addr", s.publicLn.Addr().String())
		var err error
		if s.publicS.TLSConfig != nil {
			err = s.publicS.ServeTLS(s.publicLn, s.cfg.Server.TLSCertFile, s.cfg.Server.TLSKeyFile)
		} else {
			err = s.publicS.Serve(s.publicLn)
		}
		if err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()
	go func() {
		s.log.Info("admin listening", "addr", s.adminLn.Addr().String())
		if err := s.adminS.Serve(s.adminLn); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGUSR2)
	defer signal.Stop(sigCh)

	select {
	case <-ctx.Done():
		return s.shutdown()
	case err := <-errCh:
		return err
	case sig := <-sigCh:
		if sig == syscall.SIGUSR2 {
			return s.upgrade()
		}
		s.log.Info("shutdown signal", "signal", sig.String())
		return s.shutdown()
	}
}

func (s *Server) shutdown() error {
	if s.ready != nil {
		s.ready.Set(false)
	}
	delay := s.cfg.Server.DrainDelay.Duration()
	if delay > 0 {
		s.log.Info("draining", "delay", delay)
		time.Sleep(delay)
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.cfg.Server.ShutdownTimeout.Duration())
	defer cancel()
	_ = s.adminS.Shutdown(ctx)
	return s.publicS.Shutdown(ctx)
}

func (s *Server) upgrade() error {
	s.log.Info("starting zero-downtime upgrade")
	publicFile, err := s.publicLn.(*net.TCPListener).File()
	if err != nil {
		return err
	}
	defer publicFile.Close()
	adminFile, err := s.adminLn.(*net.TCPListener).File()
	if err != nil {
		return err
	}
	defer adminFile.Close()

	cmd := exec.Command(os.Args[0], os.Args[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.ExtraFiles = []*os.File{publicFile, adminFile}
	cmd.Env = append(os.Environ(),
		envUpgrade+"=1",
		envListenFD+"=3",
		envAdminFD+"=4",
	)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start child: %w", err)
	}
	s.log.Info("child started", "pid", cmd.Process.Pid)
	// Give child a moment to bind, then drain parent.
	time.Sleep(500 * time.Millisecond)
	return s.shutdown()
}
