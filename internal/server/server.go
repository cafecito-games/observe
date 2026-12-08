// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cafecito-games/observe/internal/alerts"
	"github.com/cafecito-games/observe/internal/archive"
	"github.com/cafecito-games/observe/internal/config"
	"github.com/cafecito-games/observe/internal/model"
	"github.com/cafecito-games/observe/internal/storage"
)

const (
	defaultIngestWorkers        = 2
	defaultMaintenanceInterval  = time.Hour
	defaultSSEKeepaliveInterval = 15 * time.Second
	defaultShutdownTimeout      = 15 * time.Second
	defaultReadHeaderTimeout    = 10 * time.Second
	defaultIdleTimeout          = 60 * time.Second
)

// Option configures a Server instance.
type Option func(*Server)

// WithLogger attaches a structured logger to the server.
func WithLogger(logger *slog.Logger) Option {
	return func(s *Server) {
		if logger != nil {
			s.logger = logger
		}
	}
}

// WithEvaluator attaches an alert evaluator managed by the server lifecycle.
func WithEvaluator(evaluator *alerts.Evaluator) Option {
	return func(s *Server) { s.evaluator = evaluator }
}

// WithArchiver attaches an optional cold-storage archiver for daily maintenance.
func WithArchiver(archiver archive.Archiver) Option {
	return func(s *Server) { s.archiver = archiver }
}

// Server wires Observe's split Ingest and Query HTTP servers and background loops.
type Server struct {
	cfg       *config.Config
	store     *storage.Store
	logger    *slog.Logger
	evaluator *alerts.Evaluator
	archiver  archive.Archiver
	limiter   *rateLimiter

	maintenanceInterval  time.Duration
	sseKeepaliveInterval time.Duration
	ingestWorkers        int

	mu         sync.Mutex
	ruleSetMu  sync.Mutex
	started    bool
	stopped    bool
	startedAt  time.Time
	ingestAddr string
	queryAddr  string
	ingestSrv  *http.Server
	querySrv   *http.Server
	bgCancel   context.CancelFunc
	shutdownCh chan struct{}

	ingestQueue           chan *model.DecodedEnvelope
	drainMu               sync.Mutex
	drainCond             *sync.Cond
	pendingIngest         int
	queueClosed           bool
	droppedOnBackpressure atomic.Int64

	workerWG sync.WaitGroup
	bgWG     sync.WaitGroup
	httpWG   sync.WaitGroup
}

// New constructs a Server with the given configuration and storage backend.
func New(cfg *config.Config, store *storage.Store, opts ...Option) (*Server, error) {
	if cfg == nil {
		return nil, errors.New("server config is required")
	}
	if store == nil {
		return nil, errors.New("storage backend is required")
	}

	srv := &Server{
		cfg:                  cfg,
		store:                store,
		logger:               slog.Default(),
		limiter:              newRateLimiter(cfg.Projects, nil),
		maintenanceInterval:  defaultMaintenanceInterval,
		sseKeepaliveInterval: defaultSSEKeepaliveInterval,
		ingestWorkers:        defaultIngestWorkers,
	}
	srv.drainCond = sync.NewCond(&srv.drainMu)

	for _, opt := range opts {
		if opt != nil {
			opt(srv)
		}
	}
	return srv, nil
}

// Start binds listeners and begins serving requests.
func (s *Server) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started {
		return errors.New("server already started")
	}

	if s.evaluator != nil {
		if err := s.evaluator.ValidateStoredRuleSets(ctx); err != nil {
			return fmt.Errorf("validate stored alert rule sets: %w", err)
		}
	}

	ingestAddr := s.cfg.Server.IngestAddr
	if ingestAddr == "" {
		ingestAddr = config.DefaultIngestAddr
	}
	queryAddr := s.cfg.Server.QueryAddr
	if queryAddr == "" {
		queryAddr = config.DefaultQueryAddr
	}

	var listenConfig net.ListenConfig
	ingestListener, err := listenConfig.Listen(ctx, "tcp", ingestAddr)
	if err != nil {
		return fmt.Errorf("listen ingest %q: %w", ingestAddr, err)
	}

	queryListener, err := listenConfig.Listen(ctx, "tcp", queryAddr)
	if err != nil {
		_ = ingestListener.Close()
		return fmt.Errorf("listen query %q: %w", queryAddr, err)
	}

	queueSize := s.cfg.Server.QueueSize
	if queueSize <= 0 {
		queueSize = config.DefaultQueueSize
	}

	s.drainMu.Lock()
	s.ingestQueue = make(chan *model.DecodedEnvelope, queueSize)
	s.pendingIngest = 0
	s.queueClosed = false
	s.drainMu.Unlock()

	s.started = true
	s.stopped = false
	s.startedAt = time.Now().UTC()
	s.ingestAddr = ingestListener.Addr().String()
	s.queryAddr = queryListener.Addr().String()
	s.shutdownCh = make(chan struct{})

	bgCtx, bgCancel := context.WithCancel(context.Background())
	s.bgCancel = bgCancel

	workerCount := s.ingestWorkers
	if workerCount <= 0 {
		workerCount = defaultIngestWorkers
	}
	for range workerCount {
		s.workerWG.Add(1)
		go s.ingestWorkerLoop()
	}

	if s.evaluator != nil {
		s.bgWG.Go(func() {
			s.evaluator.Run(bgCtx)
		})
	}

	s.bgWG.Add(1)
	go s.maintenanceLoop(bgCtx)

	s.ingestSrv = &http.Server{
		Handler:           s.ingestHandler(),
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		IdleTimeout:       defaultIdleTimeout,
	}
	s.querySrv = &http.Server{
		Handler:           s.queryHandler(),
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		IdleTimeout:       defaultIdleTimeout,
	}

	s.httpWG.Add(2)
	go s.serveHTTP("ingest", s.ingestSrv, ingestListener)
	go s.serveHTTP("query", s.querySrv, queryListener)

	if strings.TrimSpace(s.cfg.Server.QueryToken) == "" && strings.TrimSpace(s.cfg.Server.QueryAuth) == config.QueryAuthNone {
		s.logger.Warn("query API authentication is disabled; all query endpoints (/v1/*, /prom/api/v1/*, /loki/api/v1/*) are served without authentication",
			"query_addr", s.queryAddr,
			"query_auth", config.QueryAuthNone,
		)
	}

	return nil
}

// Shutdown gracefully drains the ingest pipeline and stops listeners.
func (s *Server) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	if !s.started || s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.stopped = true
	close(s.shutdownCh)
	ingestSrv := s.ingestSrv
	querySrv := s.querySrv
	bgCancel := s.bgCancel
	s.mu.Unlock()

	if bgCancel != nil {
		bgCancel()
	}

	var (
		shutdownErrMu sync.Mutex
		errs          []error
		srvWG         sync.WaitGroup
	)
	shutdownOne := func(name string, srv *http.Server) {
		defer srvWG.Done()
		if srv == nil {
			return
		}
		if err := srv.Shutdown(ctx); err != nil {
			shutdownErrMu.Lock()
			errs = append(errs, fmt.Errorf("shutdown %s server: %w", name, err))
			shutdownErrMu.Unlock()
		}
	}

	srvWG.Add(2)
	go shutdownOne("ingest", ingestSrv)
	go shutdownOne("query", querySrv)
	srvWG.Wait()
	s.httpWG.Wait()

	s.drainMu.Lock()
	if !s.queueClosed && s.ingestQueue != nil {
		s.queueClosed = true
		close(s.ingestQueue)
	}
	s.drainMu.Unlock()

	s.workerWG.Wait()
	s.bgWG.Wait()

	if err := s.store.Flush(ctx); err != nil {
		errs = append(errs, fmt.Errorf("flush storage: %w", err))
	}

	return errors.Join(errs...)
}

// Run starts the server, waits for ctx cancellation, and gracefully shuts down.
func (s *Server) Run(ctx context.Context) error {
	if err := s.Start(ctx); err != nil {
		return err
	}
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
	defer cancel()
	return s.Shutdown(shutdownCtx)
}

// Flush waits for all queued ingest envelopes to be handed off to storage and then flushes storage.
func (s *Server) Flush(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			s.drainMu.Lock()
			s.drainCond.Broadcast()
			s.drainMu.Unlock()
		case <-done:
		}
	}()

	s.drainMu.Lock()
	for s.pendingIngest > 0 && ctx.Err() == nil {
		s.drainCond.Wait()
	}
	s.drainMu.Unlock()
	close(done)

	if err := ctx.Err(); err != nil {
		return err
	}
	return s.store.Flush(ctx)
}

// IngestAddr returns the bound ingest listener address.
func (s *Server) IngestAddr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ingestAddr != "" {
		return s.ingestAddr
	}
	return s.cfg.Server.IngestAddr
}

// QueryAddr returns the bound query listener address.
func (s *Server) QueryAddr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.queryAddr != "" {
		return s.queryAddr
	}
	return s.cfg.Server.QueryAddr
}

func (s *Server) serveHTTP(name string, srv *http.Server, listener net.Listener) {
	defer s.httpWG.Done()
	if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		s.logger.Error("http server exited with error", "server", name, "error", err)
	}
}

func (s *Server) enqueueEnvelope(env *model.DecodedEnvelope) bool {
	s.drainMu.Lock()
	defer s.drainMu.Unlock()

	if s.queueClosed || s.ingestQueue == nil {
		return false
	}
	select {
	case s.ingestQueue <- env:
		s.pendingIngest++
		return true
	default:
		return false
	}
}

func (s *Server) queueDepth() int {
	s.drainMu.Lock()
	defer s.drainMu.Unlock()
	return s.pendingIngest
}

func (s *Server) ingestWorkerLoop() {
	defer s.workerWG.Done()
	for env := range s.ingestQueue {
		if err := s.store.Ingest(context.Background(), env); err != nil {
			s.logger.Error("failed to ingest envelope into storage", "project_id", env.ProjectID, "error", err)
		}
		s.drainMu.Lock()
		s.pendingIngest--
		if s.pendingIngest == 0 {
			s.drainCond.Broadcast()
		}
		s.drainMu.Unlock()
	}
}

func (s *Server) maintenanceLoop(ctx context.Context) {
	defer s.bgWG.Done()
	interval := s.maintenanceInterval
	if interval <= 0 {
		interval = defaultMaintenanceInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.store.RunMaintenance(ctx, time.Now().UTC(), s.archiver); err != nil && !errors.Is(err, context.Canceled) {
				s.logger.Error("storage maintenance failed", "error", err)
			}
		}
	}
}

func (s *Server) getShutdownCh() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shutdownCh
}

func (s *Server) maxEnvelopeBytes() int64 {
	if s.cfg.Server.MaxEnvelopeBytes > 0 {
		return s.cfg.Server.MaxEnvelopeBytes
	}
	return config.DefaultMaxEnvelopeBytes
}

func (s *Server) maxAttachmentBytes() int64 {
	if s.cfg.Server.MaxAttachmentBytes > 0 {
		return s.cfg.Server.MaxAttachmentBytes
	}
	return config.DefaultMaxAttachmentBytes
}
