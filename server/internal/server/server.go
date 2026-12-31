// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cafecito-games/observe/server/internal/alerts"
	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/batchmetrics"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/dashboardstore"
	"github.com/cafecito-games/observe/server/internal/difstore"
	"github.com/cafecito-games/observe/server/internal/githubapp"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/protocol"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
	"github.com/cafecito-games/observe/server/internal/storage"
	"github.com/cafecito-games/observe/server/internal/symbolicate"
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

// WithQueryTLSConfig attaches a TLS configuration to the Query HTTP server.
func WithQueryTLSConfig(tlsConfig *tls.Config) Option {
	return func(s *Server) {
		if tlsConfig != nil {
			s.queryTLSConfig = tlsConfig.Clone()
		}
	}
}

// WithDeviceAuthCacheTTL sets the cache TTL for authenticated device token lookups.
func WithDeviceAuthCacheTTL(ttl time.Duration) Option {
	return func(s *Server) {
		if ttl > 0 {
			s.deviceAuthCacheTTL = ttl
		}
	}
}

// WithGitHubClient overrides the GitHub App HTTP client used for Manifest, OAuth, and REST calls.
func WithGitHubClient(client *githubapp.Client) Option {
	return func(s *Server) {
		if client != nil {
			s.githubClient = client
		}
	}
}

// WithSymbolicator overrides the writer-stage symbolicator and enrichment stage.
func WithSymbolicator(sym *symbolicate.Symbolicator) Option {
	return func(s *Server) {
		if sym != nil {
			s.symbolicator = sym
		}
	}
}

// WithMetricContractClock overrides the clock used for metric contract
// timestamp skew validation and series-budget window rollovers.
func WithMetricContractClock(clock func() time.Time) Option {
	return func(s *Server) {
		if clock != nil {
			s.metricContractClock = clock
		}
	}
}

// WithAnomalyQuarantineClock overrides the clock used for anomaly baseline
// window rollovers, quarantine sample timestamps, and TTL expiration checks.
func WithAnomalyQuarantineClock(clock func() time.Time) Option {
	return func(s *Server) {
		if clock != nil {
			s.anomalyQuarantineClock = clock
		}
	}
}

// Server wires Observe's split Ingest and Query HTTP servers and background loops.
type Server struct {
	cfg                         *config.Config
	store                       *storage.Store
	batchMetrics                *batchmetrics.Service
	dashboards                  *dashboardstore.Store
	difstore                    *difstore.Store
	symbolicator                *symbolicate.Symbolicator
	logger                      *slog.Logger
	evaluator                   *alerts.Evaluator
	archiver                    archive.Archiver
	limiter                     *rateLimiter
	ingressLimiter              *ingressLimiter
	ingressClock                func() time.Time
	categoryPolicies            map[string]map[string]struct{}
	subjectQuotas               *subjectQuotaLimiter
	subjectQuotaClock           func() time.Time
	claimLimiter                *ipRateLimiter
	oauthLimiter                *ipRateLimiter
	githubClient                *githubapp.Client
	githubClock                 func() time.Time
	queryMetricDistributionFunc func(context.Context, model.MetricDistributionQuery) (*model.MetricDistributionResult, error)
	batchQueryMetricsFunc       func(context.Context, model.BatchMetricsRequest) (*model.BatchMetricsResult, error)
	queryLogsFunc               func(context.Context, model.LogQuery) (*model.LogPage, error)
	queryTraceSummariesFunc     func(context.Context, model.TraceSummaryQuery) (*model.TracePage, error)
	queryTraceFacetsFunc        func(context.Context, model.TraceFacetQuery) (*model.TraceFacetsResponse, error)
	storeQuarantineSampleFunc   func(context.Context, model.QuarantineSample, int64, time.Time) (model.QuarantineSample, error)
	githubRefreshMu             sync.Mutex
	githubRefreshLocks          map[string]*sync.Mutex
	githubFilingMu              sync.Mutex
	githubFilingLocks           map[string]*keyedMutex
	githubAppReplaceMu          sync.Mutex
	githubReconcileMu           sync.Mutex
	reconciledGitHubAppID       int64
	reconciledGitHubClientID    string
	queryTLSConfig              *tls.Config
	advertisedURL               string
	enrollmentURL               string
	enrollmentURLError          error
	configuredCertFingerprint   string
	tlsCertFingerprint          string

	maintenanceInterval    time.Duration
	diskSampleInterval     time.Duration
	diskClock              func() time.Time
	metricContractClock    func() time.Time
	anomalyQuarantineClock func() time.Time
	sseKeepaliveInterval   time.Duration
	deviceAuthCacheTTL     time.Duration
	deviceTouchInterval    time.Duration
	deviceAuthClock        func() time.Time
	deviceAuth             *deviceAuthCache
	ingestAuthClock        func() time.Time
	ingestAuth             *ingestAuthenticator
	incidentControlClock   func() time.Time
	incidentControl        *incidentController
	ingestWorkers          int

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

	budget                 *ingestBudget
	ingestTelemetry        *ingestTelemetry
	diskBudget             *diskBudget
	projectIsolation       *projectIsolationManager
	metricContracts        *metricContractEnforcer
	anomalyQuarantine      *anomalyQuarantineManager
	selfMetrics            *selfmetrics.Registry
	selfIngester           *selfmetrics.SelfIngester
	queryRequestDurationMs *selfmetrics.LabeledDistribution
	queryRequests          *selfmetrics.LabeledCounter
	alertSubmitWarnings    *selfmetrics.LabeledCounter
	ingestQueue            chan queuedEnvelope
	drainMu                sync.Mutex
	drainCond              *sync.Cond
	pendingIngest          int
	queueClosed            bool
	droppedOnBackpressure  atomic.Int64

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

	advertisedURL, err := config.NormalizeAdvertiseURL(cfg.Server.AdvertiseURL)
	if err != nil {
		return nil, fmt.Errorf("server.advertise_url: %w", err)
	}

	// Enrollment advertisement is validated separately and more strictly than
	// the general advertised URL, which may legitimately be http:// for local
	// development of everything other than enrollment. A failure here is held
	// rather than returned so that a server configured for cleartext local use
	// still starts; only enrollment is refused.
	enrollmentURL, enrollmentURLError := config.NormalizeEnrollmentURL(
		cfg.Server.AdvertiseURL,
		cfg.Server.EnrollmentAllowInsecureLoopback,
	)
	configuredFingerprint, err := config.NormalizeCertFingerprint(cfg.Server.TLSCertFingerprint)
	if err != nil {
		return nil, fmt.Errorf("server.tls_cert_fingerprint: %w", err)
	}
	certFile := strings.TrimSpace(cfg.Server.TLSCertFile)
	keyFile := strings.TrimSpace(cfg.Server.TLSKeyFile)
	if (certFile == "") != (keyFile == "") {
		return nil, errors.New("server.tls_cert_file and server.tls_key_file must both be set when configuring TLS")
	}
	ingressPolicy, err := cfg.BuildIngressPolicy()
	if err != nil {
		return nil, err
	}
	subjectQuotaPolicy, err := cfg.BuildSubjectQuotaPolicy()
	if err != nil {
		return nil, err
	}

	projectIsolation, err := newProjectIsolationManager(cfg, store, slog.Default())
	if err != nil {
		return nil, err
	}

	categoryPolicies := make(map[string]map[string]struct{}, len(cfg.Projects))
	for index, project := range cfg.Projects {
		allowed, policyErr := project.AllowedCategorySet()
		if policyErr != nil {
			return nil, fmt.Errorf("projects[%d] (%s): %w", index, project.ID, policyErr)
		}
		if allowed != nil {
			categoryPolicies[project.ID] = allowed
		}
	}

	telemetry := newIngestTelemetry(cfg.Projects)
	budget := newIngestBudget(maxInflightBytes(cfg), maxProjectInflightBytes(cfg))
	budget.telemetry = telemetry

	srv := &Server{
		cfg:                       cfg,
		store:                     store,
		batchMetrics:              batchmetrics.NewServiceFromStore(store),
		dashboards:                dashboardstore.NewStore(store),
		difstore:                  difstore.New(store, difstore.WithMaxSymcacheBytes(cfg.Server.MaxSymcacheBytes)),
		logger:                    slog.Default(),
		limiter:                   newRateLimiter(cfg.Projects, nil),
		categoryPolicies:          categoryPolicies,
		claimLimiter:              newIPRateLimiter(defaultClaimRatePerSec, defaultClaimBurst, defaultMaxTrackedIPs, defaultIPIdleExpiry, nil),
		oauthLimiter:              newIPRateLimiter(defaultClaimRatePerSec, defaultClaimBurst, defaultMaxTrackedIPs, defaultIPIdleExpiry, nil),
		githubClient:              githubapp.NewClient(githubapp.WithAPIBaseURL(cfg.GitHub.EffectiveAPIBaseURL()), githubapp.WithWebBaseURL(cfg.GitHub.EffectiveWebBaseURL())),
		githubRefreshLocks:        make(map[string]*sync.Mutex),
		githubFilingLocks:         make(map[string]*keyedMutex),
		advertisedURL:             advertisedURL,
		enrollmentURL:             enrollmentURL,
		enrollmentURLError:        enrollmentURLError,
		configuredCertFingerprint: configuredFingerprint,
		maintenanceInterval:       defaultMaintenanceInterval,
		diskSampleInterval:        defaultDiskSampleInterval,
		sseKeepaliveInterval:      defaultSSEKeepaliveInterval,
		deviceAuthCacheTTL:        defaultDeviceAuthCacheTTL,
		deviceTouchInterval:       defaultDeviceTouchInterval,
		ingestWorkers:             defaultIngestWorkers,
		budget:                    budget,
		ingestTelemetry:           telemetry,
		diskBudget:                newDiskBudget(cfg.Storage.MaxDiskBytes, cfg.Storage.EffectiveResumeDiskBytes()),
		projectIsolation:          projectIsolation,
		selfMetrics:               selfmetrics.NewRegistry(),
		queryRequestDurationMs:    selfmetrics.NewLabeledDistribution(nil),
		queryRequests:             selfmetrics.NewLabeledCounter(),
		alertSubmitWarnings:       selfmetrics.NewLabeledCounter(),
	}
	srv.drainCond = sync.NewCond(&srv.drainMu)

	for _, opt := range opts {
		if opt != nil {
			opt(srv)
		}
	}
	if srv.projectIsolation != nil {
		srv.projectIsolation.logger = srv.logger
		store.SetProjectUsageObserver(srv.projectIsolation.ObserveCommitted)
		srv.refreshProjectStorageQuotas()
	}

	metricContracts, err := newMetricContractEnforcer(cfg.Projects, cfg.Storage.MaxSeriesPerProject, srv.metricContractClock)
	if err != nil {
		return nil, err
	}
	srv.metricContracts = metricContracts

	anomalyQuarantine, err := newAnomalyQuarantineManager(cfg.Projects, srv.anomalyQuarantineClock)
	if err != nil {
		return nil, err
	}
	srv.anomalyQuarantine = anomalyQuarantine

	if srv.symbolicator == nil {
		srv.symbolicator = symbolicate.New(srv.difstore, symbolicate.WithLogger(srv.logger))
	}

	srv.deviceAuth = newDeviceAuthCache(store, srv.deviceAuthCacheTTL, srv.deviceTouchInterval, srv.deviceAuthClock)
	if ingressPolicy.Enabled() || len(ingressPolicy.TrustedProxies) > 0 {
		srv.ingressLimiter = newIngressLimiter(ingressPolicy, srv.ingressClock)
	}
	if subjectQuotaPolicy.Enabled() {
		srv.subjectQuotas = newSubjectQuotaLimiter(subjectQuotaPolicy, srv.subjectQuotaClock)
	}
	ingestAuth, err := newIngestAuthenticator(cfg, srv.ingestAuthClock)
	if err != nil {
		return nil, fmt.Errorf("configure ingest policy: %w", err)
	}
	srv.ingestAuth = ingestAuth
	incidentControl, err := newIncidentController(cfg, srv.incidentControlClock)
	if err != nil {
		return nil, fmt.Errorf("configure incident control: %w", err)
	}
	srv.incidentControl = incidentControl
	if srv.evaluator != nil {
		srv.evaluator.BindNotifierDependencies(srv.store, srv.logger)
	}
	srv.registerSelfMetrics()
	if !store.IsArchiveMode() && cfg.SelfTelemetry.IsEnabled() {
		srv.selfIngester = selfmetrics.NewSelfIngester(
			srv.selfMetrics,
			store,
			cfg.SelfTelemetry.EffectiveInterval(),
			selfmetrics.WithLogger(srv.logger),
		)
	}

	if srv.queryTLSConfig == nil && certFile != "" && keyFile != "" {
		certificate, loadErr := tls.LoadX509KeyPair(certFile, keyFile)
		if loadErr != nil {
			return nil, fmt.Errorf("load server tls certificate: %w", loadErr)
		}
		srv.queryTLSConfig = &tls.Config{
			Certificates: []tls.Certificate{certificate},
			MinVersion:   tls.VersionTLS12,
		}
	}
	if srv.queryTLSConfig != nil {
		if srv.queryTLSConfig.MinVersion < tls.VersionTLS12 {
			srv.queryTLSConfig.MinVersion = tls.VersionTLS12
		}
		if len(srv.queryTLSConfig.Certificates) > 0 {
			fingerprint, fingerprintErr := leafCertFingerprint(srv.queryTLSConfig.Certificates[0])
			if fingerprintErr != nil {
				return nil, fmt.Errorf("compute server tls certificate fingerprint: %w", fingerprintErr)
			}
			srv.tlsCertFingerprint = fingerprint
		}
	}
	return srv, nil
}

// Difstore returns the server's debug-file store.
func (s *Server) Difstore() *difstore.Store {
	return s.difstore
}

func leafCertFingerprint(certificate tls.Certificate) (string, error) {
	if len(certificate.Certificate) == 0 {
		return "", errors.New("tls certificate has no certificate bytes")
	}
	leaf := certificate.Leaf
	if leaf == nil {
		var err error
		leaf, err = x509.ParseCertificate(certificate.Certificate[0])
		if err != nil {
			return "", fmt.Errorf("parse leaf certificate: %w", err)
		}
	}
	sum := sha256.Sum256(leaf.Raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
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

	if _, err := s.resolveGitHubApp(ctx); err != nil {
		return fmt.Errorf("reconcile github app configuration: %w", err)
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
	s.ingestQueue = make(chan queuedEnvelope, queueSize)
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

	if s.diskBudget.enabled() {
		s.bgWG.Add(1)
		go s.diskBudgetLoop(bgCtx)
	}

	if s.selfIngester != nil {
		s.bgWG.Go(func() {
			s.selfIngester.Run(bgCtx)
		})
	}

	// The body deadline is a read deadline on body-carrying methods only, so
	// SSE and the Loki tail WebSocket (both GET) stream without interruption.
	bodyDeadline := s.maxRequestBodyDuration()
	s.ingestSrv = &http.Server{
		Handler:           withRequestBodyDeadline(bodyDeadline, s.ingestHandler()),
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		IdleTimeout:       defaultIdleTimeout,
	}
	s.querySrv = &http.Server{
		Handler:           withRequestBodyDeadline(bodyDeadline, s.queryHandler()),
		TLSConfig:         s.queryTLSConfig,
		ReadHeaderTimeout: defaultReadHeaderTimeout,
		IdleTimeout:       defaultIdleTimeout,
	}

	// Cap concurrently served ingest connections so a flood of slow peers stays
	// in the kernel backlog instead of each holding a goroutine and buffers.
	ingestListener = newLimitListener(ingestListener, s.maxIngestConnections())

	s.httpWG.Add(2)
	go s.serveHTTP("ingest", s.ingestSrv, ingestListener)
	go s.serveHTTP("query", s.querySrv, queryListener)

	if strings.TrimSpace(s.cfg.Server.QueryToken) == "" && strings.TrimSpace(s.cfg.Server.QueryAuth) == config.QueryAuthNone {
		s.logger.Warn("query API authentication is disabled; all query endpoints (/v1/*, /prom/api/v1/*, /loki/api/v1/*) are served without authentication",
			"query_addr", s.queryAddr,
			"query_auth", config.QueryAuthNone,
		)
	}
	if s.incidentControl != nil {
		s.incidentControl.logStartupAudit(s.logger)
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

	if s.symbolicator != nil {
		if err := s.symbolicator.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close symbolicator: %w", err))
		}
	}

	if s.evaluator != nil {
		if err := s.evaluator.Close(ctx); err != nil {
			errs = append(errs, fmt.Errorf("close alert notifiers: %w", err))
		}
	}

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
	var err error
	if srv.TLSConfig != nil {
		err = srv.ServeTLS(listener, "", "")
	} else {
		err = srv.Serve(listener)
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		s.logger.Error("http server exited with error", "server", name, "error", err)
	}
}

// queuedEnvelope pairs a decoded envelope with the ingest byte reservation held
// on its behalf. The reservation is released once storage has taken the
// envelope, or when the queue is drained at shutdown.
type queuedEnvelope struct {
	envelope             *model.DecodedEnvelope
	reservation          *budgetReservation
	isolationReservation *projectIsolationReservation
}

func (s *Server) enqueueEnvelope(queued queuedEnvelope) bool {
	s.drainMu.Lock()
	defer s.drainMu.Unlock()

	if s.queueClosed || s.ingestQueue == nil {
		return false
	}
	select {
	case s.ingestQueue <- queued:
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
	for queued := range s.ingestQueue {
		s.symbolicator.EnrichEnvelope(context.Background(), queued.envelope)
		var callbacks storage.IngestCallbacks
		if queued.isolationReservation != nil {
			callbacks = storage.IngestCallbacks{
				OnStorageRelease: queued.isolationReservation.releaseStorage,
				OnComplete:       queued.isolationReservation.release,
			}
		}
		if err := s.store.IngestWithCallbacks(context.Background(), queued.envelope, callbacks); err != nil {
			s.logger.Error("failed to ingest envelope into storage", "project_id", queued.envelope.ProjectID, "error", err)
			if callbacks.OnComplete != nil {
				callbacks.OnComplete()
			}
		}
		// Released on success and on failure alike: storage either owns the
		// envelope now or has dropped it, and either way the ingest pipeline no
		// longer holds it.
		queued.reservation.release()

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
			s.refreshDiskBudget()
			s.refreshProjectStorageQuotas()
		}
	}
}

func (s *Server) getShutdownCh() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.shutdownCh
}

func (s *Server) metricContractNow() time.Time {
	if s != nil && s.metricContracts != nil {
		return s.metricContracts.now()
	}
	return time.Now().UTC()
}

func (s *Server) anomalyQuarantineNow() time.Time {
	if s != nil && s.anomalyQuarantine != nil {
		return s.anomalyQuarantine.now()
	}
	if s != nil && s.anomalyQuarantineClock != nil {
		return s.anomalyQuarantineClock().UTC()
	}
	return time.Now().UTC()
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

func (s *Server) maxRequestBodyDuration() time.Duration {
	if s.cfg.Server.MaxRequestBodyDuration != 0 {
		return s.cfg.Server.MaxRequestBodyDuration
	}
	return config.DefaultMaxRequestBodyDuration
}

func (s *Server) maxIngestConnections() int {
	if s.cfg.Server.MaxIngestConnections != 0 {
		return s.cfg.Server.MaxIngestConnections
	}
	return config.DefaultMaxIngestConnections
}

// envelopeShapeLimits returns the configured bounds on envelope item count,
// decoded record count, total attachment bytes, and JSON structure.
func (s *Server) envelopeShapeLimits() protocol.EnvelopeLimits {
	return protocol.EnvelopeLimits{
		MaxItems:                 s.cfg.Server.MaxEnvelopeItems,
		MaxRecords:               s.cfg.Server.MaxEnvelopeRecords,
		MaxAttachmentsTotalBytes: s.cfg.Server.MaxAttachmentsTotalBytes,
		MaxJSONNodes:             s.cfg.Server.MaxEnvelopeJSONNodes,
		MaxJSONObjectMembers:     s.cfg.Server.MaxEnvelopeJSONObjectMembers,
		MaxJSONArrayElements:     s.cfg.Server.MaxEnvelopeJSONArrayElements,
		MaxJSONDepth:             s.cfg.Server.MaxEnvelopeJSONDepth,
	}
}

func maxInflightBytes(cfg *config.Config) int64 {
	if cfg.Server.MaxInflightBytes > 0 {
		return cfg.Server.MaxInflightBytes
	}
	return config.DefaultMaxInflightBytes
}

func maxProjectInflightBytes(cfg *config.Config) int64 {
	if cfg.Server.MaxProjectInflightBytes > 0 {
		return cfg.Server.MaxProjectInflightBytes
	}
	return config.DefaultMaxProjectInflightBytes
}
