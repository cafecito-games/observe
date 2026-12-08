// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"context"
	"math"
	"sync"
	"testing"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadCollectorCoreCountEdgeCases(t *testing.T) {
	t.Run("zero_cores_omits_per_core_without_div_by_zero", func(t *testing.T) {
		collector := &LoadCollector{
			readLoad: func(context.Context) (*load.AvgStat, error) {
				return &load.AvgStat{Load1: 2.5, Load5: 1.5, Load15: 1.0}, nil
			},
			numCPU: func() int { return 0 },
		}
		sink := NewRecordingSink()

		require.NoError(t, collector.Collect(context.Background(), sink))
		assert.Equal(t, 3, sink.Len())
		assert.Empty(t, sink.ByName("host.load.1m_per_core"))

		l1, ok := sink.Find("host.load.1m", nil)
		require.True(t, ok)
		assert.Equal(t, 2.5, l1.Value)
	})

	t.Run("single_core_host", func(t *testing.T) {
		collector := &LoadCollector{
			readLoad: func(context.Context) (*load.AvgStat, error) {
				return &load.AvgStat{Load1: 1.75, Load5: 1.25, Load15: 0.90}, nil
			},
			numCPU: func() int { return 1 },
		}
		sink := NewRecordingSink()

		require.NoError(t, collector.Collect(context.Background(), sink))
		assert.Equal(t, 4, sink.Len())

		perCore, ok := sink.Find("host.load.1m_per_core", nil)
		require.True(t, ok)
		assert.InDelta(t, 1.75, perCore.Value, 0.0001)
	})

	t.Run("non_finite_load_omitted_and_returns_error", func(t *testing.T) {
		collector := &LoadCollector{
			readLoad: func(context.Context) (*load.AvgStat, error) {
				return &load.AvgStat{Load1: math.NaN(), Load5: 1.2, Load15: math.Inf(1)}, nil
			},
			numCPU: func() int { return 4 },
		}
		sink := NewRecordingSink()

		err := collector.Collect(context.Background(), sink)
		require.Error(t, err)
		assert.Empty(t, sink.ByName("host.load.1m"))
		assert.Empty(t, sink.ByName("host.load.1m_per_core"))
		assert.Empty(t, sink.ByName("host.load.15m"))

		l5, ok := sink.Find("host.load.5m", nil)
		require.True(t, ok)
		assert.Equal(t, 1.2, l5.Value)
	})
}

func TestMemoryCollectorPartialStructAndNonFinite(t *testing.T) {
	t.Run("partial_struct_without_swap_publishes_only_ram", func(t *testing.T) {
		collector := &MemoryCollector{
			readMemory: func(context.Context) (*mem.VirtualMemoryStat, error) {
				return &mem.VirtualMemoryStat{
					Total:       8 * 1024 * 1024 * 1024,
					Available:   6 * 1024 * 1024 * 1024,
					Used:        2 * 1024 * 1024 * 1024,
					UsedPercent: 25.0,
				}, nil
			},
		}
		sink := NewRecordingSink()

		require.NoError(t, collector.Collect(context.Background(), sink))
		assert.Equal(t, 3, sink.Len())
		assert.NotEmpty(t, sink.ByName("host.memory.used_bytes"))
		assert.NotEmpty(t, sink.ByName("host.memory.available_bytes"))
		assert.NotEmpty(t, sink.ByName("host.memory.utilization"))
		assert.Empty(t, sink.ByName("host.swap.used_bytes"))
		assert.Empty(t, sink.ByName("host.swap.utilization"))
	})

	t.Run("missing_mem_total_returns_error_and_publishes_no_ram_zeros", func(t *testing.T) {
		collector := &MemoryCollector{
			readMemory: func(context.Context) (*mem.VirtualMemoryStat, error) {
				return &mem.VirtualMemoryStat{
					SwapTotal: 1024,
					SwapFree:  512,
				}, nil
			},
		}
		sink := NewRecordingSink()

		err := collector.Collect(context.Background(), sink)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "meminfo")
		assert.Empty(t, sink.ByName("host.memory.used_bytes"))
		assert.Empty(t, sink.ByName("host.memory.utilization"))
		assert.NotEmpty(t, sink.ByName("host.swap.used_bytes"))
		assert.NotEmpty(t, sink.ByName("host.swap.utilization"))
	})

	t.Run("nan_used_percent_omitted_and_returns_error", func(t *testing.T) {
		collector := &MemoryCollector{
			readMemory: func(context.Context) (*mem.VirtualMemoryStat, error) {
				return &mem.VirtualMemoryStat{
					Total:       4096,
					Available:   2048,
					Used:        2048,
					UsedPercent: math.NaN(),
				}, nil
			},
		}
		sink := NewRecordingSink()

		err := collector.Collect(context.Background(), sink)
		require.Error(t, err)
		assert.Empty(t, sink.ByName("host.memory.utilization"))
		assert.NotEmpty(t, sink.ByName("host.memory.used_bytes"))
		assert.NotEmpty(t, sink.ByName("host.memory.available_bytes"))
	})

	t.Run("inconsistent_swap_free_exceeds_total_fails_closed", func(t *testing.T) {
		collector := &MemoryCollector{
			readMemory: func(context.Context) (*mem.VirtualMemoryStat, error) {
				return &mem.VirtualMemoryStat{
					Total:       4096,
					Available:   2048,
					Used:        2048,
					UsedPercent: 50.0,
					SwapTotal:   1024,
					SwapFree:    2048,
				}, nil
			},
		}
		sink := NewRecordingSink()

		err := collector.Collect(context.Background(), sink)
		require.Error(t, err)
		assert.Empty(t, sink.ByName("host.swap.used_bytes"))
		assert.Empty(t, sink.ByName("host.swap.utilization"))
		assert.NotEmpty(t, sink.ByName("host.memory.utilization"))
	})
}

func TestCPUCollectorNonFiniteAndConcurrentAccess(t *testing.T) {
	t.Run("nan_reading_rejected", func(t *testing.T) {
		collector := &CPUCollector{
			readTimes: func(context.Context) (cpu.TimesStat, error) {
				return cpu.TimesStat{User: math.NaN(), Idle: 100}, nil
			},
		}
		sink := NewRecordingSink()

		err := collector.Collect(context.Background(), sink)
		require.Error(t, err)
		assert.Equal(t, 0, sink.Len())
	})

	t.Run("negative_mode_delta_publishes_nothing", func(t *testing.T) {
		tick := 0
		samples := []cpu.TimesStat{
			{User: 100, System: 50, Idle: 500},
			{User: 90, System: 60, Idle: 600}, // User regressed
		}
		collector := &CPUCollector{
			readTimes: func(context.Context) (cpu.TimesStat, error) {
				stat := samples[tick]
				tick++
				return stat, nil
			},
		}
		sink := NewRecordingSink()

		require.NoError(t, collector.Collect(context.Background(), sink))
		require.NoError(t, collector.Collect(context.Background(), sink))
		assert.Equal(t, 0, sink.Len())
	})

	t.Run("concurrent_collect_is_race_free", func(t *testing.T) {
		var mu sync.Mutex
		step := 0.0
		collector := &CPUCollector{
			readTimes: func(context.Context) (cpu.TimesStat, error) {
				mu.Lock()
				step += 10
				val := step
				mu.Unlock()
				return cpu.TimesStat{User: val, System: val / 2, Idle: val * 2}, nil
			},
		}
		sink := NewRecordingSink()

		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				for range 10 {
					assert.NoError(t, collector.Collect(context.Background(), sink))
				}
			})
		}
		wg.Wait()
		assert.NoError(t, sink.ValidateNoReservedAttributes())
	})
}
