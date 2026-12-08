// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package collect

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/shirou/gopsutil/v4/common"
)

// Metric unit labels emitted by built-in collectors. These match Observe SDK
// unit constants without importing sdk/go into scout/collect.
const (
	// UnitNone represents a dimensionless count or ratio.
	UnitNone = ""
	// UnitPercent represents a ratio expressed as a percentage (0-100).
	UnitPercent = "percent"
	// UnitByte represents a size measured in bytes.
	UnitByte = "byte"
	// UnitSecond represents a duration measured in seconds.
	UnitSecond = "second"
)

func emitGauge(sink Sink, name string, value float64, unit string, attributes map[string]string) error {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fmt.Errorf("%s: non-finite gauge value %v", name, value)
	}
	sink.Gauge(name, value, unit, attributes)
	return nil
}

// hostProcRoot resolves the effective /proc directory root, honoring gopsutil's
// common.EnvKey context value first, then the HOST_PROC environment variable,
// and finally defaulting to "/proc".
func hostProcRoot(ctx context.Context) (root string, overridden bool) {
	if ctx != nil {
		if envMap, ok := ctx.Value(common.EnvKey).(common.EnvMap); ok {
			if value := strings.TrimSpace(envMap[common.HostProcEnvKey]); value != "" {
				return value, true
			}
		}
	}
	if value := strings.TrimSpace(os.Getenv(string(common.HostProcEnvKey))); value != "" {
		return value, true
	}
	return "/proc", false
}

func hostProcPath(ctx context.Context, elements ...string) string {
	root, _ := hostProcRoot(ctx)
	parts := make([]string, 0, len(elements)+1)
	parts = append(parts, root)
	parts = append(parts, elements...)
	return filepath.Join(parts...)
}
