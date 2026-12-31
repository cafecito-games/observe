// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cafecito-games/observe/server/internal/archive"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/metadb"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/rollupdb"
	"github.com/cafecito-games/observe/server/internal/selfmetrics"
)

const (
	dayLayout                = "2006-01-02"
	defaultMaxOpenReadParts  = 16
	maxAutoOpenReadParts     = 90
	defaultBatchFlushSize    = 2000
	defaultMetricFlushPeriod = 2 * time.Second
	defaultIngestQueueCap    = 4096
	defaultLogSubBuffer      = 256
)

var (
	// ErrNotFound is returned when a requested issue, event, attachment, or trace does not exist.
	ErrNotFound = errors.New("not found")

	// ErrReadOnly is returned when attempting to mutate an archive or closed store.
	ErrReadOnly = errors.New("storage is read-only")

	// ErrQueryBudgetExceeded is returned when a query would scan or materialize
	// more than the configured budget allows. It is the QueryBackend contract's
	// sentinel, re-exported here for callers that already depend on storage.
	ErrQueryBudgetExceeded = model.ErrQueryBudgetExceeded

	// ErrResolutionUnavailable is returned when an explicit step cannot be
	// tiled by any retained resolution covering the requested window. It is
	// re-exported from model for callers that depend on storage.
	ErrResolutionUnavailable = model.ErrResolutionUnavailable
)

var (
	_ model.QueryBackend      = (*Store)(nil)
	_ model.AlertStore        = (*Store)(nil)
	_ model.AlertRuleSetStore = (*Store)(nil)
	_ model.EnrollStore       = (*Store)(nil)
	_ model.GitHubStore       = (*Store)(nil)
)

type readPartitionOpenCall struct {
	done   chan struct{}
	handle *readPartitionHandle
	err    error
}

type readPartitionHandle struct {
	mu                         sync.RWMutex
	day                        string
	path                       string
	db                         *sql.DB
	hasSymbolicationCols       bool
	hasTransactionSummaryCols  bool
	hasTxTimeOrderIndex        bool
	hasTxProjectTimeOrderIndex bool
	lastUsed                   int64
	closed                     bool
}

func (h *readPartitionHandle) close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil
	}
	h.closed = true
	if h.db != nil {
		return h.db.Close()
	}
	return nil
}

type ingestRequest struct {
	envelope *model.DecodedEnvelope

	// approxBytes is the weight this envelope holds in the writer queue's byte
	// gate; the writer releases exactly this many bytes once it has folded the
	// envelope into a write batch.
	approxBytes int64

	// callbacks receives partial storage release notifications and final
	// completion once the writer finishes persisting or draining the envelope.
	callbacks IngestCallbacks
}

type flushRequest struct {
	done chan error
}

type writerBarrierRequest struct {
	fn   func() error
	done chan error
}

type seriesKey struct {
	projectID  string
	name       string
	metricType model.MetricType
	unit       string
	attrsHash  [16]byte
}

// seriesNameKey indexes cached series metadata by the project and metric name
// a metric query filters on.
type seriesNameKey struct {
	projectID string
	name      string
}

type seriesMeta struct {
	id             int64
	projectID      string
	name           string
	metricType     model.MetricType
	unit           string
	service        string
	serverID       string
	environment    string
	release        string
	attrsCanonical string
	attrs          map[string]string
}

type metricBucketKey struct {
	seriesID int64
	bucketTS int64
}

type metricAccumulator struct {
	day    string
	count  int64
	sum    float64
	min    float64
	max    float64
	last   float64
	lastTS time.Time
	sketch *metricSketchState
}

// Store implements Observe's daily-partitioned pure-Go SQLite storage engine,
// satisfying model.QueryBackend, model.AlertStore, model.AlertRuleSetStore, and model.EnrollStore.
type Store struct {
	cfg           config.StorageConfig
	projects      []config.ProjectConfig
	projectByID   map[string]config.ProjectConfig
	projectBySlug map[string]config.ProjectConfig

	startedAt                 time.Time
	nowFunc                   func() time.Time
	logSearchInitialSliceSize int
	logSearchMaxSliceSize     int
	readOnly                  bool
	archiveMode               bool
	archiveCoarse             bool
	archiveResolution         config.MetricResolution
	archivePeriodStart        time.Time
	archivePeriodEnd          time.Time
	archiveDay                string
	archivePath               string
	tempCleanup               string
	metaTempCleanup           func()

	dirLock *dataDirLock

	metaWriteMu     sync.Mutex
	maintenanceMu   sync.Mutex
	debugFileMu     sync.Mutex
	resymbolicateMu sync.Mutex
	metaWriteDB     *sql.DB
	metaReadDB      *sql.DB

	secretKeyMu sync.Mutex
	secretKey   []byte

	partWriteMu sync.Mutex
	writeDBs    map[string]*sql.DB
	closingDays map[string]struct{}

	rollupWriteMu     sync.Mutex
	rollupWriteDBs    map[string]*sql.DB
	rollupLifecycleMu sync.RWMutex

	warnedRollupPathsMu sync.Mutex
	warnedRollupPaths   map[string]struct{}

	// Counts of sealed partitions repacked, and of the repacks that failed and
	// were skipped so the seal could still complete.
	sealCompactions       atomic.Int64
	sealCompactionsFailed atomic.Int64

	// Counts of explicit write-ahead log restarts and of the attempts that
	// found no gap between readers before busy_timeout expired.
	writeAheadRestarts     atomic.Int64
	writeAheadRestartsBusy atomic.Int64

	partReadMu       sync.Mutex
	readDBs          map[string]*readPartitionHandle
	readOpenInflight map[string]*readPartitionOpenCall
	readPartGen      map[string]uint64
	maxOpenReadParts int
	lruCounter       atomic.Int64

	seriesMu       sync.RWMutex
	seriesCache    map[seriesKey]int64
	seriesPerProj  map[string]int
	totalSeriesCnt int

	// Cached metric series metadata, read by every metric query and written
	// only when a new series appears. metric_series rows in meta.db are
	// insert-only, so a cached entry can never go stale, and the cache is
	// bounded by the same MaxSeriesPerProject ceiling as seriesCache.
	// seriesMetaOrder keeps series_id order so query results stay identical to
	// those of a table scan; the two maps are indexes into it.
	seriesMetaOrder     []*seriesMeta
	seriesMetaByID      map[int64]*seriesMeta
	seriesMetaByName    map[seriesNameKey][]*seriesMeta
	seriesMetaByProject map[string][]*seriesMeta

	ingestCh        chan ingestRequest
	ingestGate      *byteGate
	flushCh         chan flushRequest
	writerBarrierCh chan writerBarrierRequest
	stopCh          chan struct{}
	writerDone      chan struct{}
	usageWarmupDone chan struct{}

	closeOnce sync.Once
	closed    atomic.Bool

	subMu       sync.RWMutex
	nextSubID   int64
	subscribers map[int64]chan model.LogRecord

	envelopesAccepted  atomic.Int64
	envelopesRejected  atomic.Int64
	metricsIngested    atomic.Int64
	logsIngested       atomic.Int64
	eventsIngested     atomic.Int64
	attachmentsStored  atomic.Int64
	feedbackIngested   atomic.Int64
	transactionsStored atomic.Int64
	sessionsIngested   atomic.Int64
	sdkDiscardedEvents atomic.Int64
	discardMu          sync.Mutex
	sdkDiscards        map[sdkDiscardKey]int64
	unknownItems       atomic.Int64
	droppedOnBackpress atomic.Int64

	sealDurationMs           *selfmetrics.Distribution
	archiveSyncOK            atomic.Int64
	archiveSyncFailed        atomic.Int64
	retentionPruned          *selfmetrics.LabeledCounter
	spanMetricsDerived       *selfmetrics.LabeledCounter
	spanMetricsDropped       *selfmetrics.LabeledCounter
	spanRoutes               *spanRouteTracker
	rollupBuildDurationMs    *selfmetrics.LabeledDistribution
	rollupRowsWritten        *selfmetrics.LabeledCounter
	rollupSketchDecodeFailed *selfmetrics.LabeledCounter
	rollupWriteOps           atomic.Int64
	storageEnvelopesRejected *selfmetrics.LabeledCounter
	storageItemsRejected     *selfmetrics.LabeledCounter

	spanMetricDedupeCapacity int

	projectUsage    *projectUsageTracker
	usageWarmup     *projectUsageWarmupState
	skipUsageWarmup bool

	log *slog.Logger
}

type sdkDiscardKey struct {
	projectID string
	reason    string
	category  string
}

// Open initializes meta.db, daily partition directories, and the background
// batching writer goroutine. It does no work proportional to the volume of
// stored data: per-project retained usage accounting is rebuilt by a background
// goroutine after Open returns, so callers can bind listeners immediately.
func Open(cfg config.StorageConfig, projects []config.ProjectConfig, opts ...Option) (*Store, error) {
	if strings.TrimSpace(cfg.DataDir) == "" {
		cfg.DataDir = config.DefaultDataDir
	}
	if cfg.RetentionDays <= 0 {
		cfg.RetentionDays = config.DefaultRetentionDays
	}
	if cfg.MaxSeriesPerProject <= 0 {
		cfg.MaxSeriesPerProject = config.DefaultMaxSeriesPerProject
	}
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = config.DefaultFlushInterval
	}
	if cfg.MaxQueuedBytes <= 0 {
		cfg.MaxQueuedBytes = config.DefaultMaxQueuedBytes
	}
	if cfg.MaxDiskBytes > 0 && cfg.ResumeDiskBytes <= 0 {
		cfg.ResumeDiskBytes = config.DefaultResumeDiskBytes(cfg.MaxDiskBytes)
	}
	if cfg.MaxQueryWindow <= 0 {
		cfg.MaxQueryWindow = cfg.EffectiveMaxQueryWindow()
	}
	if cfg.MaxQueryMatchedSeries <= 0 {
		cfg.MaxQueryMatchedSeries = config.DefaultMaxQueryMatchedSeries
	}
	if cfg.MaxQueryPoints <= 0 {
		cfg.MaxQueryPoints = config.DefaultMaxQueryPoints
	}
	if cfg.MaxLogFacetScanRows <= 0 {
		cfg.MaxLogFacetScanRows = config.DefaultMaxLogFacetScanRows
	}
	if cfg.MaxLogFacetDistinctValues <= 0 {
		cfg.MaxLogFacetDistinctValues = config.DefaultMaxLogFacetDistinctValues
	}
	if cfg.MaxTraceScanRows <= 0 {
		cfg.MaxTraceScanRows = config.DefaultMaxTraceScanRows
	}
	if cfg.MaxTraceMaterializedTraces <= 0 {
		cfg.MaxTraceMaterializedTraces = config.DefaultMaxTraceMaterializedTraces
	}
	if cfg.MaxTraceFacetDistinctValues <= 0 {
		cfg.MaxTraceFacetDistinctValues = config.DefaultMaxTraceFacetDistinctValues
	}

	partitionsDir := filepath.Join(cfg.DataDir, "partitions")
	rollupsDir := filepath.Join(cfg.DataDir, "rollups")
	attachmentsDir := filepath.Join(cfg.DataDir, "attachments")
	symcachesDir := filepath.Join(cfg.DataDir, "symcaches")
	if err := ensurePrivateDir(cfg.DataDir); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	if err := ensurePrivateDir(partitionsDir); err != nil {
		return nil, fmt.Errorf("create partitions directory: %w", err)
	}
	if err := ensurePrivateDir(rollupsDir); err != nil {
		return nil, fmt.Errorf("create rollups directory: %w", err)
	}
	if err := ensurePrivateDir(attachmentsDir); err != nil {
		return nil, fmt.Errorf("create attachments directory: %w", err)
	}
	if err := ensurePrivateDir(symcachesDir); err != nil {
		return nil, fmt.Errorf("create symcaches directory: %w", err)
	}
	// Repair a store left group- or world-readable by an older release or a
	// permissive umask before any database handle is opened.
	if err := tightenStorageTree(cfg.DataDir); err != nil {
		return nil, fmt.Errorf("restrict data directory permissions: %w", err)
	}

	dirLock, err := acquireDataDirLock(cfg.DataDir)
	if err != nil {
		return nil, err
	}

	metaPath := filepath.Join(cfg.DataDir, "meta.db")
	metaWriteDB, err := openWriterDB(metaPath)
	if err != nil {
		_ = dirLock.release()
		return nil, fmt.Errorf("open meta writer db: %w", err)
	}
	if chmodErr := os.Chmod(metaPath, 0o600); chmodErr != nil {
		_ = metaWriteDB.Close()
		_ = dirLock.release()
		return nil, fmt.Errorf("restrict meta.db permissions: %w", chmodErr)
	}
	if _, err := metaWriteDB.Exec(metaSchemaSQL); err != nil {
		_ = metaWriteDB.Close()
		_ = dirLock.release()
		return nil, fmt.Errorf("initialize meta schema: %w", err)
	}
	if _, err := ensureDevicePushColumns(metaWriteDB); err != nil {
		_ = metaWriteDB.Close()
		_ = dirLock.release()
		return nil, fmt.Errorf("migrate devices schema: %w", err)
	}

	metaReadDB, err := openReaderDB(metaPath, false)
	if err != nil {
		_ = metaWriteDB.Close()
		_ = dirLock.release()
		return nil, fmt.Errorf("open meta reader db: %w", err)
	}

	store := &Store{
		cfg:               cfg,
		projects:          slices.Clone(projects),
		projectByID:       make(map[string]config.ProjectConfig, len(projects)),
		projectBySlug:     make(map[string]config.ProjectConfig, len(projects)),
		startedAt:         time.Now().UTC(),
		dirLock:           dirLock,
		metaWriteDB:       metaWriteDB,
		metaReadDB:        metaReadDB,
		writeDBs:          make(map[string]*sql.DB),
		closingDays:       make(map[string]struct{}),
		rollupWriteDBs:    make(map[string]*sql.DB),
		warnedRollupPaths: make(map[string]struct{}),
		readDBs:           make(map[string]*readPartitionHandle),
		readOpenInflight:  make(map[string]*readPartitionOpenCall),
		readPartGen:       make(map[string]uint64),
		maxOpenReadParts:  effectiveMaxOpenReadPartsForConfig(cfg),
		seriesCache:       make(map[seriesKey]int64),
		seriesPerProj:     make(map[string]int),

		seriesMetaByID:           make(map[int64]*seriesMeta),
		seriesMetaByName:         make(map[seriesNameKey][]*seriesMeta),
		seriesMetaByProject:      make(map[string][]*seriesMeta),
		ingestCh:                 make(chan ingestRequest, defaultIngestQueueCap),
		ingestGate:               newByteGate(cfg.MaxQueuedBytes),
		flushCh:                  make(chan flushRequest, 32),
		writerBarrierCh:          make(chan writerBarrierRequest, 8),
		stopCh:                   make(chan struct{}),
		writerDone:               make(chan struct{}),
		subscribers:              make(map[int64]chan model.LogRecord),
		sdkDiscards:              make(map[sdkDiscardKey]int64),
		sealDurationMs:           selfmetrics.NewDistribution(nil),
		retentionPruned:          selfmetrics.NewLabeledCounter(),
		spanMetricsDerived:       selfmetrics.NewLabeledCounter(),
		spanMetricsDropped:       selfmetrics.NewLabeledCounter(),
		spanRoutes:               newSpanRouteTracker(max(cfg.MaxSeriesPerProject, config.DefaultSpanMetricsMaxRoutes)),
		rollupBuildDurationMs:    selfmetrics.NewLabeledDistribution(nil),
		rollupRowsWritten:        selfmetrics.NewLabeledCounter(),
		rollupSketchDecodeFailed: selfmetrics.NewLabeledCounter(),
		storageEnvelopesRejected: selfmetrics.NewLabeledCounter(),
		storageItemsRejected:     selfmetrics.NewLabeledCounter(),
		projectUsage:             newProjectUsageTracker(),
		usageWarmup:              newProjectUsageWarmupState(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(store)
		}
	}
	for _, project := range projects {
		store.projectByID[project.ID] = project
		if project.Slug != "" {
			store.projectBySlug[project.Slug] = project
		}
	}

	preloadStartedAt := time.Now()
	store.logger().Info("preloading metric series cache", "data_dir", cfg.DataDir)
	if err := store.preloadSeriesCache(); err != nil {
		_ = metaReadDB.Close()
		_ = metaWriteDB.Close()
		_ = dirLock.release()
		return nil, fmt.Errorf("preload metric_series cache: %w", err)
	}
	store.logger().Info("preloaded metric series cache",
		"series", store.totalSeriesCount(),
		"duration", time.Since(preloadStartedAt).String(),
	)

	go store.writerLoop()

	// Per-project retained byte totals are rebuilt by scanning every daily
	// partition, which is proportional to stored data and can take minutes on a
	// large store. Running it here would make Open, and therefore the listener
	// bind and the first log line, wait on it, so it runs in the background and
	// accounting stays unavailable until it completes. That fails
	// quota-enforced projects closed, which is the behaviour the tracker is
	// already designed for: reporting partially rebuilt totals as exact would
	// let such a project over-ingest on every restart.
	if store.skipUsageWarmup {
		store.projectUsage.markUnavailable(errProjectUsageWarmupSkipped)
		store.usageWarmup.fail(errProjectUsageWarmupSkipped)
	} else {
		store.projectUsage.markUnavailable(errProjectUsageWarmupPending)
		store.usageWarmupDone = make(chan struct{})
		go func() {
			defer close(store.usageWarmupDone)
			ctx, cancel := store.lifetimeContext()
			defer cancel()
			_ = store.warmProjectUsage(ctx)
		}()

		// A store with no partitions has nothing to scan, so the rebuild is not
		// proportional to stored data and completing it here keeps Open fast
		// while sparing every caller on a fresh data directory a window in
		// which accounting is briefly unavailable.
		if days, listErr := store.listPartitionDays(); listErr == nil && len(days) == 0 {
			if coarse, coarseErr := store.listAllKnownRollupPeriods(); coarseErr == nil && len(coarse) == 0 {
				<-store.usageWarmupDone
			}
		}
	}

	return store, nil
}

// lifetimeContext returns a context cancelled when the store closes, so
// background work started at Open cannot outlive it or block shutdown.
func (s *Store) lifetimeContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		select {
		case <-s.stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// OpenReadOnly opens an existing data directory strictly read-only for dry-run
// previews without creating directories, creating meta.db.lock, tightening
// permissions, running schema migrations, or starting background goroutines.
// It still refuses to open if another live writer currently holds the data
// directory's write lock.
func OpenReadOnly(cfg config.StorageConfig, projects []config.ProjectConfig, opts ...Option) (*Store, error) {
	if strings.TrimSpace(cfg.DataDir) == "" {
		cfg.DataDir = config.DefaultDataDir
	}
	if cfg.RetentionDays <= 0 {
		cfg.RetentionDays = config.DefaultRetentionDays
	}
	if cfg.MaxSeriesPerProject <= 0 {
		cfg.MaxSeriesPerProject = config.DefaultMaxSeriesPerProject
	}
	if cfg.MaxQueryWindow <= 0 {
		cfg.MaxQueryWindow = cfg.EffectiveMaxQueryWindow()
	}

	if err := checkDataDirLock(cfg.DataDir); err != nil {
		return nil, err
	}

	var (
		metaReadDB      *sql.DB
		metaTempCleanup func()
	)
	metaPath := filepath.Join(cfg.DataDir, "meta.db")
	if _, statErr := os.Stat(metaPath); statErr == nil {
		opened, cleanup, openErr := openZeroMutationReadDB(metaPath)
		if openErr != nil {
			return nil, fmt.Errorf("open meta reader db: %w", openErr)
		}
		metaReadDB = opened
		metaTempCleanup = cleanup
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return nil, fmt.Errorf("stat meta.db: %w", statErr)
	}

	store := &Store{
		cfg:                      cfg,
		projects:                 slices.Clone(projects),
		projectByID:              make(map[string]config.ProjectConfig, len(projects)),
		projectBySlug:            make(map[string]config.ProjectConfig, len(projects)),
		startedAt:                time.Now().UTC(),
		readOnly:                 true,
		metaReadDB:               metaReadDB,
		metaTempCleanup:          metaTempCleanup,
		warnedRollupPaths:        make(map[string]struct{}),
		readDBs:                  make(map[string]*readPartitionHandle),
		readOpenInflight:         make(map[string]*readPartitionOpenCall),
		readPartGen:              make(map[string]uint64),
		maxOpenReadParts:         effectiveMaxOpenReadPartsForConfig(cfg),
		subscribers:              make(map[int64]chan model.LogRecord),
		sdkDiscards:              make(map[sdkDiscardKey]int64),
		sealDurationMs:           selfmetrics.NewDistribution(nil),
		retentionPruned:          selfmetrics.NewLabeledCounter(),
		spanMetricsDerived:       selfmetrics.NewLabeledCounter(),
		spanMetricsDropped:       selfmetrics.NewLabeledCounter(),
		rollupBuildDurationMs:    selfmetrics.NewLabeledDistribution(nil),
		rollupRowsWritten:        selfmetrics.NewLabeledCounter(),
		rollupSketchDecodeFailed: selfmetrics.NewLabeledCounter(),
		storageEnvelopesRejected: selfmetrics.NewLabeledCounter(),
		storageItemsRejected:     selfmetrics.NewLabeledCounter(),
		projectUsage:             newProjectUsageTracker(),
		usageWarmup:              newProjectUsageWarmupState(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(store)
		}
	}
	for _, project := range projects {
		store.projectByID[project.ID] = project
		if project.Slug != "" {
			store.projectBySlug[project.Slug] = project
		}
	}
	store.projectUsage.markUnavailable(errProjectUsageWarmupSkipped)
	store.usageWarmup.fail(errProjectUsageWarmupSkipped)
	return store, nil
}

// OpenArchive opens a standalone .db or .db.zst daily or coarse rollup
// partition archive in read-only mode for offline CLI and TUI queries. Any
// decompressed temporary file is removed on Close or on any open error.
func OpenArchive(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("archive path is required")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("stat archive %q: %w", path, err)
	}

	dbPath := path
	var tempCleanup string
	cleanupTemp := func() {
		if tempCleanup != "" {
			_ = os.Remove(tempCleanup)
		}
	}
	if strings.HasSuffix(strings.ToLower(path), ".zst") {
		tmpFile, err := os.CreateTemp("", "observe-archive-*.db")
		if err != nil {
			return nil, fmt.Errorf("create temp archive file: %w", err)
		}
		tempCleanup = tmpFile.Name()
		_ = tmpFile.Close()
		if err := archive.DecompressFile(path, tempCleanup); err != nil {
			cleanupTemp()
			return nil, fmt.Errorf("decompress archive %q: %w", path, err)
		}
		dbPath = tempCleanup
	}

	readDB, err := openReaderDB(dbPath, true)
	if err != nil {
		cleanupTemp()
		return nil, fmt.Errorf("open archive sqlite %q: %w", path, err)
	}

	tables, err := listPartitionTables(context.Background(), readDB)
	if err != nil {
		_ = readDB.Close()
		cleanupTemp()
		return nil, fmt.Errorf("inspect archive sqlite %q tables: %w", path, err)
	}

	isCoarseCandidate := tables["rollup_meta"] ||
		((tables["metric_buckets"] || tables["rollup_source_days"]) && !tables["metric_buckets_10s"] && !tables["metric_buckets_1m"])
	if isCoarseCandidate {
		res, periodKey, periodStart, periodEnd, metaErr := validateArchiveRollupMeta(context.Background(), readDB, path)
		if metaErr != nil {
			_ = readDB.Close()
			cleanupTemp()
			return nil, metaErr
		}

		handle := &readPartitionHandle{
			day:      periodKey,
			path:     dbPath,
			db:       readDB,
			lastUsed: 1,
		}
		store := &Store{
			startedAt:          time.Now().UTC(),
			readOnly:           true,
			archiveMode:        true,
			archiveCoarse:      true,
			archiveResolution:  res,
			archivePeriodStart: periodStart,
			archivePeriodEnd:   periodEnd,
			archiveDay:         periodKey,
			archivePath:        dbPath,
			tempCleanup:        tempCleanup,
			projectByID:        make(map[string]config.ProjectConfig),
			projectBySlug:      make(map[string]config.ProjectConfig),
			readDBs:            map[string]*readPartitionHandle{periodKey: handle},
			readOpenInflight:   make(map[string]*readPartitionOpenCall),
			readPartGen:        make(map[string]uint64),
			maxOpenReadParts:   defaultMaxOpenReadParts,
			subscribers:        make(map[int64]chan model.LogRecord),
			projectUsage:       newProjectUsageTracker(),
			usageWarmup:        newProjectUsageWarmupState(),
		}
		store.projectUsage.markUnavailable(errProjectUsageWarmupSkipped)
		store.usageWarmup.fail(errProjectUsageWarmupSkipped)
		return store, nil
	}

	hasSymbolicationCols, err := partitionHasSymbolicationColumns(readDB)
	if err != nil {
		_ = readDB.Close()
		cleanupTemp()
		return nil, fmt.Errorf("inspect archive sqlite %q: %w", path, err)
	}
	hasTxTimeOrderIndex, hasTxProjectTimeOrderIndex, err := partitionTransactionOrderIndexes(readDB)
	if err != nil {
		_ = readDB.Close()
		cleanupTemp()
		return nil, fmt.Errorf("inspect archive sqlite %q indexes: %w", path, err)
	}

	day := inferArchiveDay(path)
	handle := &readPartitionHandle{
		day:                        day,
		path:                       dbPath,
		db:                         readDB,
		hasSymbolicationCols:       hasSymbolicationCols,
		hasTransactionSummaryCols:  partitionHasTransactionSummaryColumns(readDB),
		hasTxTimeOrderIndex:        hasTxTimeOrderIndex,
		hasTxProjectTimeOrderIndex: hasTxProjectTimeOrderIndex,
		lastUsed:                   1,
	}

	store := &Store{
		startedAt:        time.Now().UTC(),
		readOnly:         true,
		archiveMode:      true,
		archiveDay:       day,
		archivePath:      dbPath,
		tempCleanup:      tempCleanup,
		projectByID:      make(map[string]config.ProjectConfig),
		projectBySlug:    make(map[string]config.ProjectConfig),
		readDBs:          map[string]*readPartitionHandle{day: handle},
		readOpenInflight: make(map[string]*readPartitionOpenCall),
		readPartGen:      make(map[string]uint64),
		maxOpenReadParts: defaultMaxOpenReadParts,
		subscribers:      make(map[int64]chan model.LogRecord),
		projectUsage:     newProjectUsageTracker(),
		usageWarmup:      newProjectUsageWarmupState(),
	}
	// An archive is a single read-only partition with no quota enforcement, so
	// per-project accounting is never rebuilt for it.
	store.projectUsage.markUnavailable(errProjectUsageWarmupSkipped)
	store.usageWarmup.fail(errProjectUsageWarmupSkipped)
	return store, nil
}

func validateArchiveRollupMeta(
	ctx context.Context,
	db *sql.DB,
	path string,
) (res config.MetricResolution, periodKey string, periodStart, periodEnd time.Time, err error) {
	meta, getErr := rollupdb.New(db).GetRollupMeta(ctx)
	if getErr != nil {
		if errors.Is(getErr, sql.ErrNoRows) || strings.Contains(getErr.Error(), "no such table") {
			return config.MetricResolution{}, "", time.Time{}, time.Time{}, fmt.Errorf("%w in %q", errRollupMetaMissing, path)
		}
		return config.MetricResolution{}, "", time.Time{}, time.Time{}, fmt.Errorf("read rollup_meta from %q: %w", path, getErr)
	}

	res, ok := lookupCoarseResolutionExact(meta.ResolutionName)
	if !ok || res.Seconds != meta.ResolutionSeconds {
		return config.MetricResolution{}, "", time.Time{}, time.Time{}, fmt.Errorf(
			"%w in %q: unsupported resolution %q (%ds)",
			errRollupMetaMismatch, path, meta.ResolutionName, meta.ResolutionSeconds,
		)
	}
	if meta.SchemaVersion > currentRollupSchemaVersion {
		return config.MetricResolution{}, "", time.Time{}, time.Time{}, fmt.Errorf(
			"%w in %q: schema_version %d exceeds supported version %d",
			errRollupSchemaVersionFuture, path, meta.SchemaVersion, currentRollupSchemaVersion,
		)
	}
	if meta.SchemaVersion <= 0 {
		return config.MetricResolution{}, "", time.Time{}, time.Time{}, fmt.Errorf(
			"%w in %q: invalid schema_version %d",
			errRollupMetaMismatch, path, meta.SchemaVersion,
		)
	}
	if meta.PeriodStartTs <= 0 || meta.PeriodEndTs <= meta.PeriodStartTs {
		return config.MetricResolution{}, "", time.Time{}, time.Time{}, fmt.Errorf(
			"%w in %q: invalid period bounds [%d, %d)",
			errRollupMetaMismatch, path, meta.PeriodStartTs, meta.PeriodEndTs,
		)
	}

	periodKey = periodKeyFor(res, time.Unix(meta.PeriodStartTs, 0).UTC())
	expectedStart, expectedEnd, valid := parseRollupPeriodBounds(res.PartitionPeriod, periodKey)
	if !valid || meta.PeriodStartTs != expectedStart.Unix() || meta.PeriodEndTs != expectedEnd.Unix() {
		return config.MetricResolution{}, "", time.Time{}, time.Time{}, fmt.Errorf(
			"%w in %q: period %q expects [%d, %d), got [%d, %d)",
			errRollupMetaMismatch, path, periodKey,
			expectedStart.Unix(), expectedEnd.Unix(),
			meta.PeriodStartTs, meta.PeriodEndTs,
		)
	}
	return res, periodKey, expectedStart, expectedEnd, nil
}

// ArchiveDay returns the inferred day or coarse period key when the store was
// opened via OpenArchive, or empty string for live stores.
func (s *Store) ArchiveDay() string {
	if s == nil || !s.archiveMode {
		return ""
	}
	return s.archiveDay
}

// ArchiveResolution returns the coarse MetricResolution declared by rollup_meta
// when the store was opened via OpenArchive against a coarse rollup file.
func (s *Store) ArchiveResolution() (config.MetricResolution, bool) {
	if s == nil || !s.archiveMode || !s.archiveCoarse {
		return config.MetricResolution{}, false
	}
	return s.archiveResolution, true
}

// ArchivePeriodBounds returns the half-open UTC [start, end) period bounds
// declared by rollup_meta for a coarse archive, or the UTC day bounds when a
// daily archive's filename parses as YYYY-MM-DD.
func (s *Store) ArchivePeriodBounds() (start, end time.Time, ok bool) {
	if s == nil || !s.archiveMode {
		return time.Time{}, time.Time{}, false
	}
	if s.archiveCoarse && !s.archivePeriodStart.IsZero() && s.archivePeriodEnd.After(s.archivePeriodStart) {
		return s.archivePeriodStart, s.archivePeriodEnd, true
	}
	if parsed, err := time.Parse(dayLayout, s.archiveDay); err == nil && parsed.Format(dayLayout) == s.archiveDay {
		dayStart := parsed.UTC()
		return dayStart, dayStart.AddDate(0, 0, 1), true
	}
	return time.Time{}, time.Time{}, false
}

func inferArchiveDay(path string) string {
	base := filepath.Base(path)
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, ".zst") {
		base = base[:len(base)-len(".zst")]
		lower = strings.ToLower(base)
	}
	if strings.HasSuffix(lower, ".db") {
		base = base[:len(base)-len(".db")]
	}
	if parsed, err := time.Parse(dayLayout, base); err == nil && parsed.Format(dayLayout) == base {
		return base
	}

	candidate := base
	if rest, hasPrefix := strings.CutPrefix(candidate, "rollups-"); hasPrefix {
		for _, res := range config.SupportedCoarseResolutions() {
			if stripped, ok := strings.CutPrefix(rest, res.Name+"-"); ok {
				candidate = stripped
				break
			}
		}
	}

	if parsed, err := time.Parse(rollupMonthLayout, candidate); err == nil && parsed.Format(rollupMonthLayout) == candidate {
		return candidate
	}
	if parsed, err := time.Parse(rollupYearLayout, candidate); err == nil && parsed.Format(rollupYearLayout) == candidate {
		return candidate
	}
	return "archive"
}

// Close gracefully flushes pending batches and in-memory 10s metric accumulators,
// closes all SQLite connections, and removes any temporary archive file.
func (s *Store) Close() error {
	var closeErr error
	s.closeOnce.Do(func() {
		s.closed.Store(true)

		if !s.readOnly {
			close(s.stopCh)
			<-s.writerDone
			// The background usage rebuild reads partition handles, so it must
			// stop before they close. Closing stopCh cancels its context.
			if s.usageWarmupDone != nil {
				<-s.usageWarmupDone
			}
		}

		// Close all subscriber channels.
		s.subMu.Lock()
		for id, ch := range s.subscribers {
			close(ch)
			delete(s.subscribers, id)
		}
		s.subMu.Unlock()

		// Close writer partition DBs.
		s.partWriteMu.Lock()
		for day, db := range s.writeDBs {
			if err := db.Close(); err != nil {
				closeErr = errors.Join(closeErr, err)
			}
			delete(s.writeDBs, day)
		}
		s.partWriteMu.Unlock()

		// Close coarse rollup writer DBs.
		s.rollupWriteMu.Lock()
		for key, db := range s.rollupWriteDBs {
			if err := db.Close(); err != nil {
				closeErr = errors.Join(closeErr, err)
			}
			delete(s.rollupWriteDBs, key)
		}
		s.rollupWriteMu.Unlock()

		// Close reader partition DBs.
		s.partReadMu.Lock()
		for day, handle := range s.readDBs {
			if err := handle.close(); err != nil {
				closeErr = errors.Join(closeErr, err)
			}
			delete(s.readDBs, day)
		}
		s.partReadMu.Unlock()

		if s.metaReadDB != nil {
			if err := s.metaReadDB.Close(); err != nil {
				closeErr = errors.Join(closeErr, err)
			}
		}
		if s.metaWriteDB != nil {
			s.metaWriteMu.Lock()
			if err := s.metaWriteDB.Close(); err != nil {
				closeErr = errors.Join(closeErr, err)
			}
			s.metaWriteMu.Unlock()
		}

		if s.dirLock != nil {
			if err := s.dirLock.release(); err != nil {
				closeErr = errors.Join(closeErr, err)
			}
		}

		if s.tempCleanup != "" {
			if err := os.Remove(s.tempCleanup); err != nil && !errors.Is(err, os.ErrNotExist) {
				closeErr = errors.Join(closeErr, err)
			}
		}
		if s.metaTempCleanup != nil {
			s.metaTempCleanup()
		}
	})
	return closeErr
}

// SubscribeLogs registers a non-blocking live log subscriber and returns a channel plus an unsubscribe func.
func (s *Store) SubscribeLogs() (<-chan model.LogRecord, func()) {
	ch := make(chan model.LogRecord, defaultLogSubBuffer)
	if s.closed.Load() {
		close(ch)
		return ch, func() {}
	}

	s.subMu.Lock()
	s.nextSubID++
	id := s.nextSubID
	s.subscribers[id] = ch
	s.subMu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			s.subMu.Lock()
			if existing, ok := s.subscribers[id]; ok {
				delete(s.subscribers, id)
				close(existing)
			}
			s.subMu.Unlock()
		})
	}
	return ch, unsubscribe
}

func (s *Store) publishLog(record model.LogRecord) {
	s.subMu.RLock()
	defer s.subMu.RUnlock()
	for _, ch := range s.subscribers {
		select {
		case ch <- record:
		default:
			// Slow subscriber: drop rather than stall ingest.
		}
	}
}

// RecordRejectedEnvelope increments the rejected envelope self-metric counter.
func (s *Store) RecordRejectedEnvelope() {
	s.envelopesRejected.Add(1)
}

// ListProjects returns the configured projects known to this store, enriched with
// any dynamically linked GitHub repositories stored in meta.db.
func (s *Store) ListProjects(ctx context.Context) ([]model.ProjectSummary, error) {
	linkedRepos := make(map[string]string)
	if !s.archiveMode && s.metaReadDB != nil {
		links, err := s.ListProjectGitHubLinks(ctx)
		if err != nil {
			return nil, err
		}
		for _, link := range links {
			linkedRepos[link.ProjectID] = link.Repo
		}
	}

	result := make([]model.ProjectSummary, 0, len(s.projects))
	for _, project := range s.projects {
		linkedRepo := linkedRepos[project.ID]
		result = append(result, model.ProjectSummary{
			ID:               project.ID,
			Slug:             project.Slug,
			System:           project.System,
			StripIP:          project.ShouldStripIP(),
			AllowedOrigins:   slices.Clone(project.AllowedOrigins),
			GitHubRepo:       linkedRepo,
			GitHubConfigured: linkedRepo != "",
		})
	}
	return result, nil
}

func (s *Store) resolveProjectID(idOrSlug string) string {
	trimmed := strings.TrimSpace(idOrSlug)
	if trimmed == "" {
		return ""
	}
	if project, ok := s.projectByID[trimmed]; ok {
		return project.ID
	}
	if project, ok := s.projectBySlug[trimmed]; ok {
		return project.ID
	}
	if strings.EqualFold(trimmed, config.SelfTelemetryProjectSlug) {
		return config.SelfTelemetryProjectID
	}
	return trimmed
}

func (s *Store) partitionPath(day string) string {
	return filepath.Join(s.cfg.DataDir, "partitions", day+".db")
}

func (s *Store) attachmentsDirForDay(day string) string {
	return filepath.Join(s.cfg.DataDir, "attachments", day)
}

func (s *Store) getOrOpenWritePartition(day string) (*sql.DB, error) {
	s.partWriteMu.Lock()
	defer s.partWriteMu.Unlock()

	if db, ok := s.writeDBs[day]; ok {
		return db, nil
	}

	path := s.partitionPath(day)
	db, err := openWriterDB(path)
	if err != nil {
		return nil, err
	}
	if err := installPartitionSchema(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize partition schema for %q: %w", day, err)
	}
	_, err = ensureEventSymbolicationColumns(db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate partition events schema for %q: %w", day, err)
	}
	_, err = ensureTransactionSummaryColumns(db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate partition transactions schema for %q: %w", day, err)
	}
	// A query can observe the SQLite file after openWriterDB creates it but
	// before the schema above is installed. Always discard any cached reader so
	// its schema capabilities are detected again after initialization, even for
	// a brand-new partition where ensureEventSymbolicationColumns had nothing to
	// migrate.
	_ = s.closeReadPartition(day)
	s.writeDBs[day] = db
	return db, nil
}

func (s *Store) closeWritePartition(day string) error {
	s.partWriteMu.Lock()
	defer s.partWriteMu.Unlock()
	db, ok := s.writeDBs[day]
	if !ok {
		return nil
	}
	delete(s.writeDBs, day)
	return db.Close()
}

func effectiveMaxOpenReadPartsForRetention(retentionDays int) int {
	limit := defaultMaxOpenReadParts
	if needed := retentionDays + 2; needed > limit {
		limit = needed
	}
	if limit > maxAutoOpenReadParts {
		limit = maxAutoOpenReadParts
	}
	return limit
}

func coarsePeriodBudget(tiers []config.ResolvedMetricTier) int {
	total := 0
	for _, tier := range tiers {
		if tier.RetentionDays <= 0 {
			continue
		}
		switch tier.Resolution.PartitionPeriod {
		case config.PeriodMonth:
			total += (tier.RetentionDays+29)/30 + 1
		case config.PeriodYear:
			total += (tier.RetentionDays+364)/365 + 1
		case config.PeriodDay:
			total += tier.RetentionDays + 1
		}
	}
	return total
}

func effectiveMaxOpenReadPartsForConfig(cfg config.StorageConfig) int {
	retentionDays := cfg.RetentionDays
	if retentionDays <= 0 {
		retentionDays = config.DefaultRetentionDays
	}
	limit := defaultMaxOpenReadParts
	if needed := retentionDays + 2 + coarsePeriodBudget(cfg.EffectiveMetricRollupTiers()); needed > limit {
		limit = needed
	}
	if limit > maxAutoOpenReadParts {
		limit = maxAutoOpenReadParts
	}
	return limit
}

func (s *Store) effectiveMaxOpenReadParts() int {
	if s.maxOpenReadParts > 0 {
		return s.maxOpenReadParts
	}
	return defaultMaxOpenReadParts
}

// EffectiveLogRetention returns the store's effective retention horizon for
// daily partitions (logs, events, and daily metric buckets).
func (s *Store) EffectiveLogRetention() time.Duration {
	if s == nil {
		return 0
	}
	days := s.cfg.RetentionDays
	if days <= 0 {
		days = config.DefaultRetentionDays
	}
	return retentionDaysDuration(days)
}

// EffectiveMetricRetention returns the store's longest retained metric history
// horizon across hot daily partitions and enabled coarse metric rollup tiers.
// When coarse rollup tiers are disabled (or configured with an empty tier
// list), or when hot retention exceeds every tier, hot daily retention is
// returned.
func (s *Store) EffectiveMetricRetention() time.Duration {
	if s == nil {
		return 0
	}
	days := s.cfg.RetentionDays
	if days <= 0 {
		days = config.DefaultRetentionDays
	}
	for _, tier := range s.cfg.EffectiveMetricRollupTiers() {
		if tier.RetentionDays > days {
			days = tier.RetentionDays
		}
	}
	return retentionDaysDuration(days)
}

func retentionDaysDuration(days int) time.Duration {
	const maxDays = int(math.MaxInt64 / (24 * time.Hour))
	if days <= 0 {
		return 0
	}
	if days >= maxDays {
		return math.MaxInt64
	}
	return time.Duration(days) * 24 * time.Hour
}

func (s *Store) closeReadPartition(day string) error {
	s.partReadMu.Lock()
	if s.readPartGen != nil {
		s.readPartGen[day]++
	}
	handle, ok := s.readDBs[day]
	if ok {
		delete(s.readDBs, day)
	}
	s.partReadMu.Unlock()
	if handle != nil {
		return handle.close()
	}
	return nil
}

// withReadPartition acquires an RLock on the day's read-only partition pool and runs fn.
func (s *Store) withReadPartition(day string, fn func(db *sql.DB) error) error {
	return s.withReadPartitionHandle(day, func(handle *readPartitionHandle) error {
		return fn(handle.db)
	})
}

func (s *Store) withReadPartitionHandle(day string, fn func(handle *readPartitionHandle) error) error {
	for range maxReadHandleAcquireAttempts {
		handle, err := s.getOrOpenReadPartition(day)
		if err != nil {
			if errors.Is(err, errPartitionNotReady) {
				// A day whose partition is still being created, or was pruned
				// while the query ran, contributes no rows. fn is not called,
				// so a caller accumulating results keeps what it has and a
				// caller scanning a single value keeps its zero value, which is
				// what an empty day means for both.
				return nil
			}
			return err
		}
		handle.mu.RLock()
		if handle.closed || handle.db == nil {
			handle.mu.RUnlock()
			continue
		}
		return func() error {
			defer handle.mu.RUnlock()
			return fn(handle)
		}()
	}
	return fmt.Errorf("partition %q closed during query", day)
}

func (s *Store) getOrOpenReadPartition(day string) (*readPartitionHandle, error) {
	s.partReadMu.Lock()
	if handle, ok := s.readDBs[day]; ok {
		handle.lastUsed = s.lruCounter.Add(1)
		s.partReadMu.Unlock()
		return handle, nil
	}
	if s.archiveMode {
		s.partReadMu.Unlock()
		return nil, fmt.Errorf("archive partition %q not found", day)
	}
	if s.closed.Load() {
		s.partReadMu.Unlock()
		return nil, ErrReadOnly
	}
	if call, ok := s.readOpenInflight[day]; ok {
		s.partReadMu.Unlock()
		<-call.done
		return call.handle, call.err
	}
	if s.readOpenInflight == nil {
		s.readOpenInflight = make(map[string]*readPartitionOpenCall)
	}
	if s.readPartGen == nil {
		s.readPartGen = make(map[string]uint64)
	}
	call := &readPartitionOpenCall{done: make(chan struct{})}
	startGen := s.readPartGen[day]
	s.readOpenInflight[day] = call
	s.partReadMu.Unlock()

	var (
		handle *readPartitionHandle
		err    error
	)
	defer func() {
		s.partReadMu.Lock()
		delete(s.readOpenInflight, day)
		call.handle = handle
		call.err = err
		close(call.done)
		s.partReadMu.Unlock()
	}()

	handle, err = s.openAndCacheReadPartition(day, startGen)
	return handle, err
}

func (s *Store) openAndCacheReadPartition(day string, startGen uint64) (*readPartitionHandle, error) {
	path := s.partitionPath(day)

	for attempt := range 3 {
		if attempt > 0 {
			s.partReadMu.Lock()
			if existing, ok := s.readDBs[day]; ok {
				existing.lastUsed = s.lruCounter.Add(1)
				s.partReadMu.Unlock()
				return existing, nil
			}
			if s.closed.Load() {
				s.partReadMu.Unlock()
				return nil, ErrReadOnly
			}
			startGen = s.readPartGen[day]
			s.partReadMu.Unlock()
		}

		handle, err := openAndProbeReadPartition(day, path)
		if err != nil {
			return nil, err
		}

		s.partReadMu.Lock()
		if s.closed.Load() {
			s.partReadMu.Unlock()
			_ = handle.close()
			return nil, ErrReadOnly
		}
		if s.readPartGen[day] != startGen {
			// closeReadPartition invalidated this day (migration, seal, or prune)
			// while we were opening and probing outside partReadMu. Discard the
			// potentially stale handle and re-probe.
			s.partReadMu.Unlock()
			_ = handle.close()
			continue
		}
		if existing, ok := s.readDBs[day]; ok {
			existing.lastUsed = s.lruCounter.Add(1)
			s.partReadMu.Unlock()
			_ = handle.close()
			return existing, nil
		}

		handle.lastUsed = s.lruCounter.Add(1)
		s.readDBs[day] = handle
		evicted := s.evictReadPartitionsLocked(day)
		s.partReadMu.Unlock()

		for _, old := range evicted {
			_ = old.close()
		}
		return handle, nil
	}

	return nil, errPartitionNotReady
}

func openAndProbeReadPartition(day, path string) (*readPartitionHandle, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// The partition was pruned between listing the days and opening
			// this one, which is an empty day and not a query failure.
			return nil, errPartitionNotReady
		}
		return nil, err
	}

	db, err := openReaderDB(path, false)
	if err != nil {
		return nil, err
	}
	// openWriterDB creates the partition file before its schema is installed,
	// so the file existing does not mean it holds any tables. A reader that
	// cached a handle here would also probe its schema capabilities against
	// that empty database and keep the wrong answer for the handle's lifetime.
	ready, err := partitionSchemaInstalled(db)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if !ready {
		_ = db.Close()
		return nil, errPartitionNotReady
	}

	hasSymbolicationCols, err := partitionHasSymbolicationColumns(db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("inspect partition %q events schema: %w", day, err)
	}
	hasTxTimeOrderIndex, hasTxProjectTimeOrderIndex, err := partitionTransactionOrderIndexes(db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("inspect partition %q transactions indexes: %w", day, err)
	}

	return &readPartitionHandle{
		day:                        day,
		path:                       path,
		db:                         db,
		hasSymbolicationCols:       hasSymbolicationCols,
		hasTransactionSummaryCols:  partitionHasTransactionSummaryColumns(db),
		hasTxTimeOrderIndex:        hasTxTimeOrderIndex,
		hasTxProjectTimeOrderIndex: hasTxProjectTimeOrderIndex,
	}, nil
}

func (s *Store) evictReadPartitionsLocked(keepDay string) []*readPartitionHandle {
	maxOpen := s.effectiveMaxOpenReadParts()
	var evicted []*readPartitionHandle
	for len(s.readDBs) > maxOpen {
		var oldestDay string
		var oldestHandle *readPartitionHandle
		for candidateDay, candidate := range s.readDBs {
			if candidateDay == keepDay {
				continue
			}
			if oldestHandle == nil || candidate.lastUsed < oldestHandle.lastUsed {
				oldestDay = candidateDay
				oldestHandle = candidate
			}
		}
		if oldestHandle == nil {
			break
		}
		delete(s.readDBs, oldestDay)
		evicted = append(evicted, oldestHandle)
	}
	return evicted
}

// listPartitionDays returns available partition days sorted newest-first (descending).
func (s *Store) listPartitionDays() ([]string, error) {
	if s.archiveMode {
		return []string{s.archiveDay}, nil
	}
	entries, err := os.ReadDir(filepath.Join(s.cfg.DataDir, "partitions"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read partitions directory: %w", err)
	}
	days := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasSuffix(name, ".db") {
			continue
		}
		day := strings.TrimSuffix(name, ".db")
		if _, parseErr := time.Parse(dayLayout, day); parseErr != nil {
			continue
		}
		days = append(days, day)
	}
	slices.Sort(days)
	slices.Reverse(days)
	return days, nil
}

// partitionDaysInRange returns available partition days overlapping [from, to], sorted newest-first.
// When both from and to are zero, all available partitions are returned.
func (s *Store) partitionDaysInRange(from, to time.Time) ([]string, error) {
	allDays, err := s.listPartitionDays()
	if err != nil {
		return nil, err
	}
	return filterPartitionDaysInRange(allDays, s.archiveMode, from, to), nil
}

func filterPartitionDaysInRange(allDays []string, archiveMode bool, from, to time.Time) []string {
	if archiveMode || (from.IsZero() && to.IsZero()) {
		return allDays
	}

	var fromDay, toDay string
	if !from.IsZero() {
		fromDay = from.UTC().Format(dayLayout)
	}
	if !to.IsZero() {
		toDay = to.UTC().Format(dayLayout)
	}

	filtered := make([]string, 0, len(allDays))
	for _, day := range allDays {
		if fromDay != "" && day < fromDay {
			continue
		}
		if toDay != "" && day > toDay {
			continue
		}
		filtered = append(filtered, day)
	}
	return filtered
}

// preloadSeriesCache fills both series caches from meta.db in one scan: the
// write-path identity cache keyed by attribute hash, and the query-path
// metadata cache read by every metric query.
func (s *Store) preloadSeriesCache() error {
	rows, err := s.metaReadDB.Query(metadb.PreloadSeriesCache)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	s.seriesMu.Lock()
	defer s.seriesMu.Unlock()

	for rows.Next() {
		var (
			meta       seriesMeta
			metricType string
			hashBytes  []byte
		)
		if err := rows.Scan(
			&meta.id, &meta.projectID, &meta.name, &metricType, &meta.unit,
			&meta.service, &meta.serverID, &meta.environment, &meta.release,
			&meta.attrsCanonical, &hashBytes,
		); err != nil {
			return err
		}
		meta.metricType = model.MetricType(metricType)
		meta.attrs = parseCanonicalSeriesAttrs(meta.attrsCanonical)
		s.registerSeriesMetaLocked(&meta)

		if len(hashBytes) != 16 {
			continue
		}
		var hash16 [16]byte
		copy(hash16[:], hashBytes)
		key := seriesKey{
			projectID:  meta.projectID,
			name:       meta.name,
			metricType: meta.metricType,
			unit:       meta.unit,
			attrsHash:  hash16,
		}
		s.seriesCache[key] = meta.id
		s.seriesPerProj[meta.projectID]++
		s.totalSeriesCnt++
	}
	return rows.Err()
}

// parseCanonicalSeriesAttrs decodes a series' canonical attribute JSON. It
// returns nil for the empty object so a cached entry is indistinguishable from
// one read back out of metric_series.
func parseCanonicalSeriesAttrs(canonical string) map[string]string {
	if canonical == "" || canonical == "{}" {
		return nil
	}
	var parsed map[string]string
	if err := json.Unmarshal([]byte(canonical), &parsed); err != nil {
		return nil
	}
	return parsed
}

// registerSeriesMetaLocked adds one series' metadata to the query cache. The
// caller must hold seriesMu for writing. The entry is treated as immutable from
// here on, so readers may share it without copying.
func (s *Store) registerSeriesMetaLocked(meta *seriesMeta) {
	if meta == nil || meta.id == 0 {
		return
	}
	if _, exists := s.seriesMetaByID[meta.id]; exists {
		return
	}
	s.seriesMetaByID[meta.id] = meta
	s.seriesMetaOrder = append(s.seriesMetaOrder, meta)
	nameKey := seriesNameKey{projectID: meta.projectID, name: meta.name}
	s.seriesMetaByName[nameKey] = append(s.seriesMetaByName[nameKey], meta)
	s.seriesMetaByProject[meta.projectID] = append(s.seriesMetaByProject[meta.projectID], meta)
}

// cachedSeriesMatching returns the cached series metadata matching projectID,
// metricName, and where; an empty projectID or metricName matches any. The
// filtering runs under the read lock so the returned slice is the only
// allocation, and the entries it points at are immutable.
func (s *Store) cachedSeriesMatching(projectID, metricName string, where map[string]string) []*seriesMeta {
	s.seriesMu.RLock()
	defer s.seriesMu.RUnlock()

	var candidates []*seriesMeta
	switch {
	case projectID != "" && metricName != "":
		candidates = s.seriesMetaByName[seriesNameKey{projectID: projectID, name: metricName}]
	case projectID != "":
		candidates = s.seriesMetaByProject[projectID]
	default:
		candidates = s.seriesMetaOrder
	}
	if len(candidates) == 0 {
		return nil
	}

	matched := make([]*seriesMeta, 0, len(candidates))
	for _, meta := range candidates {
		if metricName != "" && meta.name != metricName {
			continue
		}
		if !matchesWhere(meta, where) {
			continue
		}
		matched = append(matched, meta)
	}
	return matched
}
