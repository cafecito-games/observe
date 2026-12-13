// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/sketch"
)

// Keep only occupied slices until ranking determines which groups and range
// to project. Bound both the number and the size of retained sketches.
type distributionGrid struct {
	first, step         int64
	columns, limit      int
	rowsLeft, bytesLeft int
	groups              map[string]map[int64]*sketch.DDSketch
}

func newDistributionGrid(from, to time.Time, step time.Duration, maxPoints int) (*distributionGrid, error) {
	if step == 0 {
		return nil, nil
	}
	if step < 0 || step%(10*time.Second) != 0 {
		return nil, fmt.Errorf("%w: step must be a positive duration divisible by 10s", ErrInvalidQuery)
	}
	if from.Year() < 0 || to.Year() > 9999 {
		return nil, fmt.Errorf("%w: distribution time range must fit RFC3339", ErrInvalidQuery)
	}
	seconds := int64(step / time.Second)
	first := distributionSliceStart(from.Unix(), seconds)
	if time.Unix(first, 0).UTC().Year() < 0 {
		return nil, fmt.Errorf("%w: aligned step starts before year zero", ErrInvalidQuery)
	}
	columns := (to.Unix()-first)/seconds + 1
	// OpenArchive has no server configuration. Keep the hard cap there too.
	limit := config.DefaultMaxQueryPoints
	if maxPoints > 0 {
		limit = min(limit, maxPoints)
	}
	// At least one header and one value bin per slice for a single group.
	if columns > int64(limit/2) {
		return nil, distributionGridBudgetError(limit)
	}
	return &distributionGrid{
		first:     first,
		step:      seconds,
		columns:   int(columns),
		limit:     limit,
		rowsLeft:  limit,
		bytesLeft: 16 << 20,
		groups:    make(map[string]map[int64]*sketch.DDSketch),
	}, nil
}

func distributionSliceStart(timestamp, step int64) int64 {
	offset := timestamp % step
	if offset < 0 {
		offset += step
	}
	return timestamp - offset
}

func distributionGridBudgetError(limit int) error {
	return fmt.Errorf("%w: distribution grid exceeds %d points; increase step, shorten the range or reduce the number of groups", ErrQueryBudgetExceeded, limit)
}

func (g *distributionGrid) add(key string, ts int64, decoded *sketch.DDSketch, bytes int) error {
	if g.rowsLeft == 0 || bytes > g.bytesLeft {
		return fmt.Errorf("%w: distribution scan exceeds %d buckets or 16 MiB of sketches; shorten the range or narrow filters", ErrQueryBudgetExceeded, g.limit)
	}
	g.rowsLeft--
	g.bytesLeft -= bytes
	columns := g.groups[key]
	if columns == nil {
		columns = make(map[int64]*sketch.DDSketch)
		g.groups[key] = columns
	}
	start := distributionSliceStart(ts, g.step)
	if merged := columns[start]; merged != nil {
		merged.Merge(decoded)
	} else {
		columns[start] = decoded.Clone()
	}
	return nil
}

func (g *distributionGrid) project(ctx context.Context, result *model.MetricDistributionResult, points int, keys []string) error {
	lower, upper := result.Series[0].Min, result.Series[0].Max
	for i := range result.Series {
		lower = min(lower, result.Series[i].Min)
		upper = max(upper, result.Series[i].Max)
	}
	edges := distributionBoundaries(lower, upper)
	// Every slice costs one timestamp/total plus len(edges)-1 cells, even
	// when missing. Divide before multiplying to avoid overflow on large grids.
	remaining := g.limit - points - len(edges)
	if remaining < 0 || g.columns > remaining/len(edges)/len(keys) {
		return distributionGridBudgetError(g.limit)
	}
	result.Boundaries = edges
	for index, key := range keys {
		series := &result.Series[index]
		series.Slices = make([]model.MetricDistributionSlice, g.columns)
		for col := range series.Slices {
			if err := ctx.Err(); err != nil {
				return err
			}
			start := g.first + int64(col)*g.step
			slice := &series.Slices[col]
			slice.Start = time.Unix(start, 0).UTC()
			merged := g.groups[key][start]
			if merged == nil {
				continue
			}
			dist, err := merged.Distribution()
			if err != nil {
				return fmt.Errorf("project distribution slice: %w", err)
			}
			slice.Count = dist.Count
			slice.Counts = make([]int64, len(edges)-1)
			for _, bin := range dist.Bins {
				// A sketch cannot split an adaptive bin. Assign all its weight to
				// the interval containing its midpoint, including the last endpoint.
				midpoint := bin.Lower/2 + bin.Upper/2
				cell := sort.Search(len(edges)-2, func(i int) bool { return edges[i+1] > midpoint })
				slice.Counts[cell] += bin.Count
			}
		}
	}
	return nil
}

func distributionBoundaries(lower, upper float64) []float64 {
	if lower == upper {
		if upper == math.MaxFloat64 {
			return []float64{math.Nextafter(lower, 0), upper}
		}
		return []float64{lower, math.Nextafter(upper, math.Inf(1))}
	}
	const bins = 32
	edges := make([]float64, 1, bins+1)
	edges[0] = lower
	for i := 1; i < bins; i++ {
		// A weighted sum avoids overflowing upper-lower for mixed signs.
		weight := float64(i) / bins
		edge := lower*(1-weight) + upper*weight
		if edge > edges[len(edges)-1] && edge < upper {
			edges = append(edges, edge)
		}
	}
	return append(edges, upper)
}
