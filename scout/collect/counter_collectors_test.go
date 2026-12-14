// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shirou/gopsutil/v4/disk"
	gopsutilnet "github.com/shirou/gopsutil/v4/net"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/scout/collect"
	"github.com/cafecito-games/observe/scout/collect/delta"
	"github.com/cafecito-games/observe/scout/config"
)

type fakeDiskReader struct {
	mu         sync.Mutex
	partitions []disk.PartitionStat
	partErr    error
	usageFn    func(ctx context.Context, path string) (*disk.UsageStat, error)
	ioCounters map[string]disk.IOCountersStat
	ioErr      error
}

func (f *fakeDiskReader) Partitions(_ context.Context, _ bool) ([]disk.PartitionStat, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.partErr != nil {
		return nil, f.partErr
	}
	out := make([]disk.PartitionStat, len(f.partitions))
	copy(out, f.partitions)
	return out, nil
}

func (f *fakeDiskReader) Usage(ctx context.Context, path string) (*disk.UsageStat, error) {
	f.mu.Lock()
	fn := f.usageFn
	f.mu.Unlock()
	if fn == nil {
		return nil, errors.New("usage reader not configured")
	}
	return fn(ctx, path)
}

func (f *fakeDiskReader) IOCounters(_ context.Context) (map[string]disk.IOCountersStat, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ioErr != nil {
		return nil, f.ioErr
	}
	out := make(map[string]disk.IOCountersStat, len(f.ioCounters))
	maps.Copy(out, f.ioCounters)
	return out, nil
}

type fakeNetworkReader struct {
	mu    sync.Mutex
	stats []gopsutilnet.IOCountersStat
	err   error
}

func (f *fakeNetworkReader) IOCounters(_ context.Context, _ bool) ([]gopsutilnet.IOCountersStat, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	out := make([]gopsutilnet.IOCountersStat, len(f.stats))
	copy(out, f.stats)
	return out, nil
}

func writeProcFile(t *testing.T, procDir, relPath, content string) {
	t.Helper()
	full := filepath.Join(procDir, relPath)
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
	require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
}

func diskstatsLine(major, minor int, device string, readSectors, writeSectors uint64) string {
	return fmt.Sprintf("%4d %7d %s 10 0 %d 5 20 0 %d 8 0 12 20\n",
		major, minor, device, readSectors, writeSectors)
}

func netDevHeader() string {
	return "Inter-|   Receive                                                |  Transmit\n" +
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n"
}

func netDevLine(iface string, rxBytes, rxErrs, rxDrops, txBytes, txErrs, txDrops uint64) string {
	return fmt.Sprintf("%6s: %d 100 %d %d 0 0 0 0 %d 200 %d %d 0 0 0 0\n",
		iface, rxBytes, rxErrs, rxDrops, txBytes, txErrs, txDrops)
}

func TestCounterCollectorsHoldNoPreviousValueState(t *testing.T) {
	trackerType := reflect.TypeFor[*delta.Tracker]()
	durationType := reflect.TypeFor[time.Duration]()
	diskReaderType := reflect.TypeFor[collect.DiskReader]()
	netReaderType := reflect.TypeFor[collect.NetworkReader]()
	stringSetType := reflect.TypeFor[map[string]struct{}]()
	stringSliceType := reflect.TypeFor[[]string]()
	mutexType := reflect.TypeFor[sync.Mutex]()

	diskType := reflect.TypeFor[collect.DiskCollector]()
	for field := range diskType.Fields() {
		allowed := field.Type == trackerType ||
			field.Type == stringSetType ||
			field.Type == durationType ||
			field.Type == diskReaderType ||
			field.Type == mutexType
		assert.Truef(t, allowed, "DiskCollector has unexpected state field %q of type %s", field.Name, field.Type)
	}

	netType := reflect.TypeFor[collect.NetworkCollector]()
	for field := range netType.Fields() {
		allowed := field.Type == trackerType ||
			field.Type == stringSliceType ||
			field.Type == netReaderType
		assert.Truef(t, allowed, "NetworkCollector has unexpected state field %q of type %s", field.Name, field.Type)
	}
}

func TestCounterCollectorsConstructorValidation(t *testing.T) {
	tracker := delta.New()

	_, err := collect.NewDiskCollector(collect.DiskConfig{})
	require.Error(t, err)

	_, err = collect.NewDiskCollector(collect.DiskConfig{
		Tracker:      tracker,
		MountTimeout: -time.Second,
	})
	require.Error(t, err)

	_, err = collect.NewNetworkCollector(collect.NetworkConfig{})
	require.Error(t, err)

	_, err = collect.NewNetworkCollector(collect.NetworkConfig{
		Tracker:          tracker,
		IgnoreInterfaces: []string{"lo", "[invalid"},
	})
	require.Error(t, err)

	_, err = collect.NewNetworkCollector(collect.NetworkConfig{
		Tracker:          tracker,
		IgnoreInterfaces: []string{"  "},
	})
	require.Error(t, err)
}

func TestDiskCollectorHostProcFixturesDeltaResetAndIdle(t *testing.T) {
	// The fixtures below are /proc-format and reach gopsutil through HOST_PROC,
	// which only has a /proc implementation on Linux. Elsewhere gopsutil reads
	// platform APIs and never sees them.
	if runtime.GOOS != "linux" {
		t.Skip("HOST_PROC fixture collection is exercised on Linux hosts only")
	}

	procDir := t.TempDir()
	mountDir := t.TempDir()
	t.Setenv("HOST_PROC", procDir)

	writeProcFile(t, procDir, "filesystems", strings.Join([]string{
		"ext4",
		"nodev\ttmpfs",
		"nodev\tdevtmpfs",
		"nodev\toverlay",
		"squashfs",
		"",
	}, "\n"))

	mounts := strings.Join([]string{
		fmt.Sprintf("/dev/sda1 %s ext4 rw,relatime 0 0", mountDir),
		"tmpfs /run tmpfs rw,nosuid,nodev 0 0",
		"udev /dev devtmpfs rw,nosuid 0 0",
		"overlay /var/lib/docker/overlay2/abc/merged overlay rw 0 0",
		"/dev/loop0 /snap/core/1 squashfs ro 0 0",
		"",
	}, "\n")
	writeProcFile(t, procDir, "1/mounts", mounts)

	// Tick 1: initial monotonic totals (sectors; gopsutil multiplies by 512).
	writeProcFile(t, procDir, "diskstats",
		diskstatsLine(8, 0, "sda", 1000, 2000)+
			diskstatsLine(259, 0, "nvme0n1", 500, 800))

	tracker := delta.New()
	collector, err := collect.NewDiskCollector(collect.DiskConfig{
		Tracker:       tracker,
		IgnoreFSTypes: config.DefaultDiskIgnoreFSTypes(),
	})
	require.NoError(t, err)
	assert.Equal(t, "disk", collector.Name())

	sink := collect.NewRecordingSink()

	// Tick 1: gauges published, no counter deltas, no ignored FS types.
	require.NoError(t, collector.Collect(context.Background(), sink))
	require.NoError(t, sink.ValidateNoReservedAttributes())

	usedSample, ok := sink.Find(collect.MetricDiskUsedBytes, map[string]string{"mountpoint": mountDir})
	require.True(t, ok, "expected host.disk.used_bytes gauge for %s on first tick", mountDir)
	assert.Equal(t, collect.SampleKindGauge, usedSample.Kind)
	assert.Equal(t, "byte", usedSample.Unit)

	utilSample, ok := sink.Find(collect.MetricDiskUtilization, map[string]string{"mountpoint": mountDir})
	require.True(t, ok, "expected host.disk.utilization gauge for %s on first tick", mountDir)
	assert.Equal(t, collect.SampleKindGauge, utilSample.Kind)
	assert.Equal(t, "percent", utilSample.Unit)

	for _, ignoredMount := range []string{"/run", "/dev", "/var/lib/docker/overlay2/abc/merged", "/snap/core/1"} {
		_, found := sink.Find(collect.MetricDiskUsedBytes, map[string]string{"mountpoint": ignoredMount})
		assert.Falsef(t, found, "ignored mountpoint %s should not be published", ignoredMount)
	}
	assert.Empty(t, sink.ByName(collect.MetricDiskIOReadBytes), "first tick must publish no counter deltas")
	assert.Empty(t, sink.ByName(collect.MetricDiskIOWriteBytes), "first tick must publish no counter deltas")
	assert.Equal(t, uint64(0), tracker.Resets())

	// Tick 2: increasing counters -> exact deltas (sectors * 512).
	sink.Reset()
	writeProcFile(t, procDir, "diskstats",
		diskstatsLine(8, 0, "sda", 1010, 2025)+
			diskstatsLine(259, 0, "nvme0n1", 504, 808))

	require.NoError(t, collector.Collect(context.Background(), sink))
	require.NoError(t, sink.ValidateNoReservedAttributes())

	sdaRead, ok := sink.Find(collect.MetricDiskIOReadBytes, map[string]string{"device": "sda"})
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindCounter, sdaRead.Kind)
	assert.Equal(t, int64(10*512), sdaRead.Delta)

	sdaWrite, ok := sink.Find(collect.MetricDiskIOWriteBytes, map[string]string{"device": "sda"})
	require.True(t, ok)
	assert.Equal(t, int64(25*512), sdaWrite.Delta)

	nvmeRead, ok := sink.Find(collect.MetricDiskIOReadBytes, map[string]string{"device": "nvme0n1"})
	require.True(t, ok)
	assert.Equal(t, int64(4*512), nvmeRead.Delta)

	nvmeWrite, ok := sink.Find(collect.MetricDiskIOWriteBytes, map[string]string{"device": "nvme0n1"})
	require.True(t, ok)
	assert.Equal(t, int64(8*512), nvmeWrite.Delta)

	// Tick 3: identical counters (idle disks) -> zero deltas published.
	sink.Reset()
	require.NoError(t, collector.Collect(context.Background(), sink))
	sdaRead, ok = sink.Find(collect.MetricDiskIOReadBytes, map[string]string{"device": "sda"})
	require.True(t, ok)
	assert.Equal(t, int64(0), sdaRead.Delta)

	// Tick 4: simulated reboot (counters reset to small values) -> nothing published, resets counted.
	sink.Reset()
	writeProcFile(t, procDir, "diskstats",
		diskstatsLine(8, 0, "sda", 5, 10)+
			diskstatsLine(259, 0, "nvme0n1", 2, 3))

	require.NoError(t, collector.Collect(context.Background(), sink))
	assert.Empty(t, sink.ByName(collect.MetricDiskIOReadBytes), "reset tick must publish no read_bytes deltas")
	assert.Empty(t, sink.ByName(collect.MetricDiskIOWriteBytes), "reset tick must publish no write_bytes deltas")
	assert.Equal(t, uint64(4), tracker.Resets())

	// Tick 5: small increment after reboot -> exact small delta published.
	sink.Reset()
	writeProcFile(t, procDir, "diskstats",
		diskstatsLine(8, 0, "sda", 8, 15)+
			diskstatsLine(259, 0, "nvme0n1", 4, 7))

	require.NoError(t, collector.Collect(context.Background(), sink))
	sdaRead, ok = sink.Find(collect.MetricDiskIOReadBytes, map[string]string{"device": "sda"})
	require.True(t, ok)
	assert.Equal(t, int64(3*512), sdaRead.Delta)

	sdaWrite, ok = sink.Find(collect.MetricDiskIOWriteBytes, map[string]string{"device": "sda"})
	require.True(t, ok)
	assert.Equal(t, int64(5*512), sdaWrite.Delta)
}

func TestNetworkCollectorHostProcFixturesDeltaResetAndIdle(t *testing.T) {
	// The fixtures below are /proc-format and reach gopsutil through HOST_PROC,
	// which only has a /proc implementation on Linux. Elsewhere gopsutil reads
	// platform APIs and never sees them.
	if runtime.GOOS != "linux" {
		t.Skip("HOST_PROC fixture collection is exercised on Linux hosts only")
	}

	procDir := t.TempDir()
	t.Setenv("HOST_PROC", procDir)

	writeProcFile(t, procDir, "net/dev",
		netDevHeader()+
			netDevLine("lo", 90000, 0, 0, 90000, 0, 0)+
			netDevLine("eth0", 10000, 2, 1, 20000, 3, 4)+
			netDevLine("ens3", 5000, 0, 0, 6000, 0, 0)+
			netDevLine("veth1a2b3c", 7000, 0, 0, 8000, 0, 0)+
			netDevLine("docker0", 3000, 0, 0, 4000, 0, 0))

	tracker := delta.New()
	collector, err := collect.NewNetworkCollector(collect.NetworkConfig{
		Tracker:          tracker,
		IgnoreInterfaces: config.DefaultNetworkIgnoreInterfaces(),
	})
	require.NoError(t, err)
	assert.Equal(t, "network", collector.Name())

	sink := collect.NewRecordingSink()

	// Tick 1: first sample publishes no deltas; ignored interfaces create zero tracker keys.
	require.NoError(t, collector.Collect(context.Background(), sink))
	assert.Equal(t, 0, sink.Len(), "first tick must publish no network counter deltas")
	assert.Equal(t, 8, tracker.Len(), "expected 2 tracked interfaces * 4 series = 8 tracker keys")
	assert.Equal(t, uint64(0), tracker.Resets())

	// Tick 2: increasing counters -> exact deltas, ignored interfaces absent.
	writeProcFile(t, procDir, "net/dev",
		netDevHeader()+
			netDevLine("lo", 99999, 5, 5, 99999, 5, 5)+
			netDevLine("eth0", 12500, 4, 2, 23000, 5, 7)+
			netDevLine("ens3", 5000, 0, 0, 6000, 0, 0)+
			netDevLine("veth1a2b3c", 9900, 1, 1, 9900, 1, 1)+
			netDevLine("docker0", 8800, 0, 0, 8800, 0, 0))

	require.NoError(t, collector.Collect(context.Background(), sink))
	require.NoError(t, sink.ValidateNoReservedAttributes())
	assert.Equal(t, 8, tracker.Len(), "ignored interfaces must never create tracker keys")

	eth0Attrs := map[string]string{"interface": "eth0"}
	rx, ok := sink.Find(collect.MetricNetworkRxBytes, eth0Attrs)
	require.True(t, ok)
	assert.Equal(t, collect.SampleKindCounter, rx.Kind)
	assert.Equal(t, int64(2500), rx.Delta)

	tx, ok := sink.Find(collect.MetricNetworkTxBytes, eth0Attrs)
	require.True(t, ok)
	assert.Equal(t, int64(3000), tx.Delta)

	errsSample, ok := sink.Find(collect.MetricNetworkErrors, eth0Attrs)
	require.True(t, ok)
	assert.Equal(t, int64(4), errsSample.Delta) // (4+5) - (2+3) = 4

	dropsSample, ok := sink.Find(collect.MetricNetworkDrops, eth0Attrs)
	require.True(t, ok)
	assert.Equal(t, int64(4), dropsSample.Delta) // (2+7) - (1+4) = 4

	// Idle interface (ens3 had identical consecutive readings) must publish zero deltas, not nothing.
	ens3Attrs := map[string]string{"interface": "ens3"}
	for _, metric := range []string{
		collect.MetricNetworkRxBytes,
		collect.MetricNetworkTxBytes,
		collect.MetricNetworkErrors,
		collect.MetricNetworkDrops,
	} {
		sample, found := sink.Find(metric, ens3Attrs)
		require.Truef(t, found, "idle interface ens3 must publish 0 delta for %s", metric)
		assert.Equal(t, int64(0), sample.Delta)
	}

	// Ignored interfaces must never appear in output.
	for _, ignored := range []string{"lo", "veth1a2b3c", "docker0"} {
		_, found := sink.Find(collect.MetricNetworkRxBytes, map[string]string{"interface": ignored})
		assert.Falsef(t, found, "ignored interface %s must not be published", ignored)
	}

	// Tick 3: simulated reboot/reset on eth0 (smaller values) -> eth0 absent, resets incremented.
	sink.Reset()
	writeProcFile(t, procDir, "net/dev",
		netDevHeader()+
			netDevLine("eth0", 100, 0, 0, 200, 0, 0)+
			netDevLine("ens3", 5500, 0, 0, 6500, 0, 0))

	require.NoError(t, collector.Collect(context.Background(), sink))
	_, eth0Found := sink.Find(collect.MetricNetworkRxBytes, eth0Attrs)
	assert.False(t, eth0Found, "reset interface must publish nothing on reset tick")
	assert.Equal(t, uint64(4), tracker.Resets())

	ens3Rx, ok := sink.Find(collect.MetricNetworkRxBytes, ens3Attrs)
	require.True(t, ok)
	assert.Equal(t, int64(500), ens3Rx.Delta)

	// Tick 4: following tick publishes correct small delta for eth0 after reset.
	sink.Reset()
	writeProcFile(t, procDir, "net/dev",
		netDevHeader()+
			netDevLine("eth0", 175, 1, 0, 250, 0, 2)+
			netDevLine("ens3", 5500, 0, 0, 6500, 0, 0))

	require.NoError(t, collector.Collect(context.Background(), sink))
	rx, ok = sink.Find(collect.MetricNetworkRxBytes, eth0Attrs)
	require.True(t, ok)
	assert.Equal(t, int64(75), rx.Delta)

	tx, ok = sink.Find(collect.MetricNetworkTxBytes, eth0Attrs)
	require.True(t, ok)
	assert.Equal(t, int64(50), tx.Delta)

	errsSample, ok = sink.Find(collect.MetricNetworkErrors, eth0Attrs)
	require.True(t, ok)
	assert.Equal(t, int64(1), errsSample.Delta)

	dropsSample, ok = sink.Find(collect.MetricNetworkDrops, eth0Attrs)
	require.True(t, ok)
	assert.Equal(t, int64(2), dropsSample.Delta)
}

func TestCardinalityRegressionVethAndOverlayChurn(t *testing.T) {
	runHostFixture := func(extraVeths, extraOverlays int) (int, int) {
		partitions := []disk.PartitionStat{
			{Device: "/dev/sda1", Mountpoint: "/", Fstype: "ext4"},
		}
		for i := range extraOverlays {
			partitions = append(partitions, disk.PartitionStat{
				Device:     "overlay",
				Mountpoint: fmt.Sprintf("/var/lib/docker/overlay2/layer-%d/merged", i),
				Fstype:     "overlay",
			})
		}
		if extraOverlays > 0 {
			partitions = append(partitions,
				disk.PartitionStat{Device: "tmpfs", Mountpoint: "/run", Fstype: "tmpfs"},
				disk.PartitionStat{Device: "udev", Mountpoint: "/dev", Fstype: "devtmpfs"},
				disk.PartitionStat{Device: "/dev/loop0", Mountpoint: "/snap/core", Fstype: "squashfs"},
			)
		}

		diskReader := &fakeDiskReader{
			partitions: partitions,
			usageFn: func(_ context.Context, path string) (*disk.UsageStat, error) {
				return &disk.UsageStat{Path: path, Total: 1000, Used: 400, UsedPercent: 40.0}, nil
			},
			ioCounters: map[string]disk.IOCountersStat{
				"sda": {Name: "sda", ReadBytes: 1000, WriteBytes: 2000},
			},
		}

		netStats := []gopsutilnet.IOCountersStat{
			{Name: "eth0", BytesRecv: 1000, BytesSent: 2000},
		}
		if extraVeths > 0 {
			netStats = append(netStats,
				gopsutilnet.IOCountersStat{Name: "lo", BytesRecv: 500, BytesSent: 500},
				gopsutilnet.IOCountersStat{Name: "docker0", BytesRecv: 500, BytesSent: 500},
			)
		}
		for i := range extraVeths {
			netStats = append(netStats, gopsutilnet.IOCountersStat{
				Name:      fmt.Sprintf("veth%04x", i),
				BytesRecv: uint64(i * 100),
				BytesSent: uint64(i * 200),
			})
		}
		netReader := &fakeNetworkReader{stats: netStats}

		tracker := delta.New()
		diskCollector, err := collect.NewDiskCollector(collect.DiskConfig{
			Tracker:       tracker,
			IgnoreFSTypes: config.DefaultDiskIgnoreFSTypes(),
			Reader:        diskReader,
		})
		require.NoError(t, err)

		netCollector, err := collect.NewNetworkCollector(collect.NetworkConfig{
			Tracker:          tracker,
			IgnoreInterfaces: config.DefaultNetworkIgnoreInterfaces(),
			Reader:           netReader,
		})
		require.NoError(t, err)

		sink := collect.NewRecordingSink()

		// Tick 1: prime counters.
		require.NoError(t, diskCollector.Collect(context.Background(), sink))
		require.NoError(t, netCollector.Collect(context.Background(), sink))

		// Advance counters for tick 2.
		diskReader.ioCounters["sda"] = disk.IOCountersStat{Name: "sda", ReadBytes: 1500, WriteBytes: 2500}
		netReader.stats[0].BytesRecv = 1500
		netReader.stats[0].BytesSent = 2500

		sink.Reset()
		require.NoError(t, diskCollector.Collect(context.Background(), sink))
		require.NoError(t, netCollector.Collect(context.Background(), sink))
		require.NoError(t, sink.ValidateNoReservedAttributes())

		return sink.Len(), tracker.Len()
	}

	cleanSeries, cleanKeys := runHostFixture(0, 0)
	noisySeries, noisyKeys := runHostFixture(50, 30)

	assert.Equal(t, cleanSeries, noisySeries, "50 veth interfaces and 30 overlay mounts must not increase published series count")
	assert.Equal(t, cleanKeys, noisyKeys, "ignored veth interfaces must not add tracker keys")
}

func TestDiskCollectorMountpointFailureAndHangingNFS(t *testing.T) {
	reader := &fakeDiskReader{
		partitions: []disk.PartitionStat{
			{Device: "/dev/sda1", Mountpoint: "/", Fstype: "ext4"},
			{Device: "nfs:/bad", Mountpoint: "/mnt/failing", Fstype: "nfs4"},
			{Device: "nfs:/hung", Mountpoint: "/mnt/hanging", Fstype: "nfs4"},
			{Device: "/dev/sdb1", Mountpoint: "/data", Fstype: "xfs"},
		},
		usageFn: func(ctx context.Context, path string) (*disk.UsageStat, error) {
			switch path {
			case "/mnt/failing":
				return nil, errors.New("stale NFS file handle")
			case "/mnt/hanging":
				<-ctx.Done()
				return nil, ctx.Err()
			default:
				return &disk.UsageStat{Path: path, Total: 2000, Used: 500, UsedPercent: 25.0}, nil
			}
		},
		ioCounters: map[string]disk.IOCountersStat{},
	}

	tracker := delta.New()
	diskCollector, err := collect.NewDiskCollector(collect.DiskConfig{
		Tracker:      tracker,
		MountTimeout: 30 * time.Millisecond,
		Reader:       reader,
	})
	require.NoError(t, err)

	sink := collect.NewRecordingSink()
	runner, err := collect.NewRunner(collect.RunnerConfig{
		Interval:         time.Second,
		CollectorTimeout: 500 * time.Millisecond,
		Collectors:       []collect.Collector{diskCollector},
		Sink:             sink,
	})
	require.NoError(t, err)

	start := time.Now()
	runner.RunOnce(context.Background())
	elapsed := time.Since(start)

	assert.Less(t, elapsed, 300*time.Millisecond, "hanging mountpoint must be bounded by MountTimeout, not full CollectorTimeout")
	assert.Equal(t, int64(1), runner.CollectorErrors("disk"))

	for _, healthyMount := range []string{"/", "/data"} {
		used, ok := sink.Find(collect.MetricDiskUsedBytes, map[string]string{"mountpoint": healthyMount})
		require.Truef(t, ok, "healthy mountpoint %s must publish used_bytes", healthyMount)
		assert.Equal(t, float64(500), used.Value)

		util, ok := sink.Find(collect.MetricDiskUtilization, map[string]string{"mountpoint": healthyMount})
		require.Truef(t, ok, "healthy mountpoint %s must publish utilization", healthyMount)
		assert.Equal(t, 25.0, util.Value)
	}

	for _, badMount := range []string{"/mnt/failing", "/mnt/hanging"} {
		_, found := sink.Find(collect.MetricDiskUsedBytes, map[string]string{"mountpoint": badMount})
		assert.Falsef(t, found, "failed/hanging mountpoint %s must not publish", badMount)
	}
}

func TestDiskCollectorHungMountDoesNotLeakGoroutinesAcrossTicks(t *testing.T) {
	release := make(chan struct{})
	var hungCalls atomic.Int32
	unblocked := make(chan struct{})

	reader := &fakeDiskReader{
		partitions: []disk.PartitionStat{
			{Device: "/dev/sda1", Mountpoint: "/", Fstype: "ext4"},
			{Device: "nfs:/stuck", Mountpoint: "/mnt/stuck", Fstype: "nfs4"},
		},
		usageFn: func(_ context.Context, path string) (*disk.UsageStat, error) {
			if path == "/mnt/stuck" {
				// Deliberately ignore ctx, mirroring Linux gopsutil unix.Statfs.
				if hungCalls.Add(1) == 1 {
					<-release
					close(unblocked)
				}
				return &disk.UsageStat{Path: path, Total: 4000, Used: 1000, UsedPercent: 25.0}, nil
			}
			return &disk.UsageStat{Path: path, Total: 2000, Used: 500, UsedPercent: 25.0}, nil
		},
		ioCounters: map[string]disk.IOCountersStat{},
	}

	collector, err := collect.NewDiskCollector(collect.DiskConfig{
		Tracker:      delta.New(),
		MountTimeout: 20 * time.Millisecond,
		Reader:       reader,
	})
	require.NoError(t, err)

	sink := collect.NewRecordingSink()

	// Run 5 ticks while /mnt/stuck is blocked: only one Usage call must be launched.
	for range 5 {
		sink.Reset()
		collectErr := collector.Collect(context.Background(), sink)
		require.Error(t, collectErr)
		_, ok := sink.Find(collect.MetricDiskUsedBytes, map[string]string{"mountpoint": "/"})
		assert.True(t, ok, "healthy mount must still publish on every tick")
		_, stuckFound := sink.Find(collect.MetricDiskUsedBytes, map[string]string{"mountpoint": "/mnt/stuck"})
		assert.False(t, stuckFound)
	}
	assert.Equal(t, int32(1), hungCalls.Load(), "permanently hung mount must not launch a new goroutine on subsequent ticks")

	// Unblock the original call and wait for its in-flight marker to clear.
	close(release)
	<-unblocked

	require.Eventually(t, func() bool {
		sink.Reset()
		if err := collector.Collect(context.Background(), sink); err != nil {
			return false
		}
		_, ok := sink.Find(collect.MetricDiskUsedBytes, map[string]string{"mountpoint": "/mnt/stuck"})
		return ok
	}, time.Second, 10*time.Millisecond, "mountpoint must recover once blocked Usage call finishes")
}

func TestDiskCollectorZeroCapacityMountpoint(t *testing.T) {
	reader := &fakeDiskReader{
		partitions: []disk.PartitionStat{
			{Device: "/dev/zero0", Mountpoint: "/mnt/zero", Fstype: "ext4"},
			{Device: "/dev/empty0", Mountpoint: "/mnt/empty", Fstype: "ext4"},
		},
		usageFn: func(_ context.Context, path string) (*disk.UsageStat, error) {
			if path == "/mnt/zero" {
				return &disk.UsageStat{Path: path, Total: 0, Used: 0, UsedPercent: math.NaN()}, nil
			}
			return &disk.UsageStat{Path: path, Total: 1000, Used: 0, UsedPercent: 0}, nil
		},
		ioCounters: map[string]disk.IOCountersStat{},
	}

	collector, err := collect.NewDiskCollector(collect.DiskConfig{
		Tracker: delta.New(),
		Reader:  reader,
	})
	require.NoError(t, err)

	sink := collect.NewRecordingSink()
	require.NoError(t, collector.Collect(context.Background(), sink))

	zeroUsed, ok := sink.Find(collect.MetricDiskUsedBytes, map[string]string{"mountpoint": "/mnt/zero"})
	require.True(t, ok)
	assert.Equal(t, float64(0), zeroUsed.Value)

	_, hasZeroUtil := sink.Find(collect.MetricDiskUtilization, map[string]string{"mountpoint": "/mnt/zero"})
	assert.False(t, hasZeroUtil, "zero-capacity mountpoint must not publish utilization")

	emptyUtil, ok := sink.Find(collect.MetricDiskUtilization, map[string]string{"mountpoint": "/mnt/empty"})
	require.True(t, ok)
	assert.Equal(t, float64(0), emptyUtil.Value)
}

func TestCounterCollectorsInt64OverflowDoesNotPublish(t *testing.T) {
	diskReader := &fakeDiskReader{
		partitions: []disk.PartitionStat{},
		ioCounters: map[string]disk.IOCountersStat{
			"sda": {Name: "sda", ReadBytes: 0, WriteBytes: 100},
		},
	}
	netReader := &fakeNetworkReader{
		stats: []gopsutilnet.IOCountersStat{
			{Name: "eth0", BytesRecv: 0, BytesSent: 500},
		},
	}

	tracker := delta.New()
	diskCollector, err := collect.NewDiskCollector(collect.DiskConfig{
		Tracker: tracker,
		Reader:  diskReader,
	})
	require.NoError(t, err)

	netCollector, err := collect.NewNetworkCollector(collect.NetworkConfig{
		Tracker: tracker,
		Reader:  netReader,
	})
	require.NoError(t, err)

	sink := collect.NewRecordingSink()

	// Prime tick.
	require.NoError(t, diskCollector.Collect(context.Background(), sink))
	require.NoError(t, netCollector.Collect(context.Background(), sink))

	// Tick 2: ReadBytes and BytesRecv jump by MaxUint64 (exceeds int64), while WriteBytes and BytesSent increase normally.
	diskReader.ioCounters["sda"] = disk.IOCountersStat{Name: "sda", ReadBytes: math.MaxUint64, WriteBytes: 600}
	netReader.stats[0] = gopsutilnet.IOCountersStat{Name: "eth0", BytesRecv: math.MaxUint64, BytesSent: 750}

	diskErr := diskCollector.Collect(context.Background(), sink)
	require.Error(t, diskErr)
	assert.Contains(t, diskErr.Error(), "exceeds int64 range")

	netErr := netCollector.Collect(context.Background(), sink)
	require.Error(t, netErr)
	assert.Contains(t, netErr.Error(), "exceeds int64 range")

	// Overflowing series must not be published.
	assert.Empty(t, sink.ByName(collect.MetricDiskIOReadBytes))
	assert.Empty(t, sink.ByName(collect.MetricNetworkRxBytes))

	// Sibling non-overflowing series must still publish.
	writeSample, ok := sink.Find(collect.MetricDiskIOWriteBytes, map[string]string{"device": "sda"})
	require.True(t, ok)
	assert.Equal(t, int64(500), writeSample.Delta)

	txSample, ok := sink.Find(collect.MetricNetworkTxBytes, map[string]string{"interface": "eth0"})
	require.True(t, ok)
	assert.Equal(t, int64(250), txSample.Delta)
}

func TestCounterCollectorsUnreadableAndTruncatedProcSources(t *testing.T) {
	// HOST_PROC redirects gopsutil's /proc parsing, which only has a /proc
	// implementation on Linux. Elsewhere the disk and network readers consult
	// platform APIs instead and never surface a /proc source in their errors.
	if runtime.GOOS != "linux" {
		t.Skip("/proc source error reporting is exercised on Linux hosts only")
	}

	t.Run("missing proc files return errors naming source and runner survives", func(t *testing.T) {
		emptyProc := t.TempDir()
		t.Setenv("HOST_PROC", emptyProc)

		tracker := delta.New()
		diskCollector, err := collect.NewDiskCollector(collect.DiskConfig{Tracker: tracker})
		require.NoError(t, err)
		netCollector, err := collect.NewNetworkCollector(collect.NetworkConfig{Tracker: tracker})
		require.NoError(t, err)

		var healthyTicks atomic.Int32
		healthy := funcCollector{
			name: "cpu",
			fn: func(_ context.Context, s collect.Sink) error {
				healthyTicks.Add(1)
				s.Gauge("host.cpu.utilization", 15.0, "percent", map[string]string{"mode": "user"})
				return nil
			},
		}

		var (
			errMu   sync.Mutex
			errMsgs = make(map[string]string)
		)
		sink := collect.NewRecordingSink()
		runner, err := collect.NewRunner(collect.RunnerConfig{
			Interval:   time.Second,
			Collectors: []collect.Collector{diskCollector, netCollector, healthy},
			Sink:       sink,
			OnError: func(name string, collectErr error) {
				errMu.Lock()
				errMsgs[name] = collectErr.Error()
				errMu.Unlock()
			},
		})
		require.NoError(t, err)

		runner.RunOnce(context.Background())

		assert.Equal(t, int64(1), runner.CollectorErrors("disk"))
		assert.Equal(t, int64(1), runner.CollectorErrors("network"))
		assert.Equal(t, int64(0), runner.CollectorErrors("cpu"))
		assert.Equal(t, int32(1), healthyTicks.Load())
		assert.Contains(t, errMsgs["disk"], "/proc/diskstats")
		assert.Contains(t, errMsgs["network"], "/proc/net/dev")
	})

	t.Run("truncated net dev and malformed diskstats return errors naming source", func(t *testing.T) {
		procDir := t.TempDir()
		t.Setenv("HOST_PROC", procDir)

		writeProcFile(t, procDir, "filesystems", "ext4\n")
		writeProcFile(t, procDir, "1/mounts", "")
		// Non-numeric field in diskstats triggers parse error in gopsutil.
		writeProcFile(t, procDir, "diskstats", "8 0 sda notanumber 0 0 0 0 0 0 0 0 0 0\n")
		// Truncated net/dev (only 1 header line instead of 2).
		writeProcFile(t, procDir, "net/dev", "Inter-| Receive | Transmit\n")

		tracker := delta.New()
		diskCollector, err := collect.NewDiskCollector(collect.DiskConfig{Tracker: tracker})
		require.NoError(t, err)
		netCollector, err := collect.NewNetworkCollector(collect.NetworkConfig{Tracker: tracker})
		require.NoError(t, err)

		sink := collect.NewRecordingSink()
		diskErr := diskCollector.Collect(context.Background(), sink)
		require.Error(t, diskErr)
		assert.Contains(t, diskErr.Error(), "/proc/diskstats")

		netErr := netCollector.Collect(context.Background(), sink)
		require.Error(t, netErr)
		assert.Contains(t, netErr.Error(), "/proc/net/dev")
	})
}

func TestCounterCollectorsConcurrentRaceWithSharedTracker(t *testing.T) {
	var tick atomic.Uint64

	diskReader := &fakeDiskReader{
		partitions: []disk.PartitionStat{
			{Device: "/dev/sda1", Mountpoint: "/", Fstype: "ext4"},
		},
		usageFn: func(_ context.Context, path string) (*disk.UsageStat, error) {
			return &disk.UsageStat{Path: path, Total: 10000, Used: 2500, UsedPercent: 25.0}, nil
		},
		ioCounters: map[string]disk.IOCountersStat{},
	}
	netReader := &fakeNetworkReader{}

	tracker := delta.New()
	diskCollector, err := collect.NewDiskCollector(collect.DiskConfig{
		Tracker:       tracker,
		IgnoreFSTypes: config.DefaultDiskIgnoreFSTypes(),
		Reader:        diskReader,
	})
	require.NoError(t, err)

	netCollector, err := collect.NewNetworkCollector(collect.NetworkConfig{
		Tracker:          tracker,
		IgnoreInterfaces: config.DefaultNetworkIgnoreInterfaces(),
		Reader:           netReader,
	})
	require.NoError(t, err)

	sink := collect.NewRecordingSink()
	runner, err := collect.NewRunner(collect.RunnerConfig{
		Interval:   time.Second,
		Collectors: []collect.Collector{diskCollector, netCollector},
		Sink:       sink,
		AfterTick: func() {
			tracker.Tick()
		},
	})
	require.NoError(t, err)

	for range 10 {
		n := tick.Add(1)
		diskReader.mu.Lock()
		diskReader.ioCounters["sda"] = disk.IOCountersStat{
			Name:       "sda",
			ReadBytes:  n * 4096,
			WriteBytes: n * 8192,
		}
		diskReader.mu.Unlock()

		netReader.mu.Lock()
		netReader.stats = []gopsutilnet.IOCountersStat{
			{Name: "eth0", BytesRecv: n * 1024, BytesSent: n * 2048, Errin: n, Dropin: n},
			{Name: "veth99", BytesRecv: n * 9999, BytesSent: n * 9999},
		}
		netReader.mu.Unlock()

		runner.RunOnce(context.Background())
	}

	assert.Equal(t, int64(0), runner.CollectorErrors("disk"))
	assert.Equal(t, int64(0), runner.CollectorErrors("network"))
	require.NoError(t, sink.ValidateNoReservedAttributes())
	assert.Equal(t, 9, len(sink.ByName(collect.MetricDiskIOReadBytes)))
	assert.Equal(t, 9, len(sink.ByName(collect.MetricNetworkRxBytes)))
	assert.Equal(t, 6, tracker.Len(), "expected 2 disk + 4 network keys, zero veth keys")
}

// A filesystem runs out of inodes independently of its bytes, so the inode
// gauges must track the inode fields rather than being derived from the byte
// ones. The fixture is deliberately lopsided — 2% of bytes used, 80% of inodes
// — which is the shape of the host these metrics exist to catch, and which a
// byte-derived or copy-pasted implementation cannot reproduce.
func TestDiskCollectorPublishesInodeCapacitySeparatelyFromBytes(t *testing.T) {
	t.Parallel()

	tracker := delta.New()

	reader := &fakeDiskReader{
		partitions: []disk.PartitionStat{
			{Mountpoint: "/", Fstype: "ext4"},
			{Mountpoint: "/dynamic", Fstype: "btrfs"},
		},
		usageFn: func(_ context.Context, path string) (*disk.UsageStat, error) {
			switch path {
			case "/":
				return &disk.UsageStat{
					Path:              path,
					Total:             1000,
					Used:              20,
					UsedPercent:       2,
					InodesTotal:       500,
					InodesUsed:        400,
					InodesUsedPercent: 80,
				}, nil
			case "/dynamic":
				// btrfs and XFS allocate inodes dynamically and report no
				// total. There is no utilization to report for such a
				// filesystem, and 0% would read as abundant free capacity.
				return &disk.UsageStat{
					Path:        path,
					Total:       1000,
					Used:        500,
					UsedPercent: 50,
					InodesTotal: 0,
					InodesUsed:  0,
				}, nil
			}
			return nil, fmt.Errorf("unexpected mountpoint %q", path)
		},
	}

	collector, err := collect.NewDiskCollector(collect.DiskConfig{
		Tracker: tracker,
		Reader:  reader,
	})
	require.NoError(t, err)

	sink := collect.NewRecordingSink()
	require.NoError(t, collector.Collect(context.Background(), sink))

	rootAttrs := map[string]string{"mountpoint": "/"}

	bytesUtilization, ok := sink.Find(collect.MetricDiskUtilization, rootAttrs)
	require.True(t, ok, "expected a byte utilization gauge for /")
	assert.InDelta(t, 2.0, bytesUtilization.Value, 1e-9)

	inodesUtilization, ok := sink.Find(collect.MetricDiskInodesUtilization, rootAttrs)
	require.True(t, ok, "expected an inode utilization gauge for /")
	assert.InDelta(t, 80.0, inodesUtilization.Value, 1e-9,
		"inode utilization must come from the inode fields, not the byte ones")
	assert.Equal(t, collect.UnitPercent, inodesUtilization.Unit)

	inodesUsed, ok := sink.Find(collect.MetricDiskInodesUsed, rootAttrs)
	require.True(t, ok, "expected an inode count gauge for /")
	assert.InDelta(t, 400.0, inodesUsed.Value, 1e-9)

	dynamicAttrs := map[string]string{"mountpoint": "/dynamic"}

	_, ok = sink.Find(collect.MetricDiskUtilization, dynamicAttrs)
	assert.True(t, ok, "a dynamic-inode filesystem still reports byte utilization")

	_, ok = sink.Find(collect.MetricDiskInodesUtilization, dynamicAttrs)
	assert.False(t, ok,
		"a filesystem reporting no inode total must publish no inode utilization")
	_, ok = sink.Find(collect.MetricDiskInodesUsed, dynamicAttrs)
	assert.False(t, ok,
		"a filesystem reporting no inode total must publish no inode count")
}
