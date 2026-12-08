// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package grafana

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	defaultPromRange      = time.Hour
	defaultPromStep       = time.Minute
	maxSyntheticStepCount = 11000
	maxSeriesExpansion    = 512
)

type promMatrixSeries struct {
	Metric map[string]string `json:"metric"`
	Values [][2]any          `json:"values"`
}

type promVectorSample struct {
	Metric map[string]string `json:"metric"`
	Value  [2]any            `json:"value"`
}

func (h *handler) handlePromQueryRange(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("parse form: %v", err))
		return
	}

	rawQuery := strings.TrimSpace(r.FormValue("query"))
	if rawQuery == "" {
		writePromError(w, http.StatusBadRequest, "bad_data", "missing required parameter 'query'")
		return
	}

	now := time.Now().UTC()
	end, err := parsePromTime(r.FormValue("end"), now)
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'end': %v", err))
		return
	}
	start, err := parsePromTime(r.FormValue("start"), end.Add(-defaultPromRange))
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'start': %v", err))
		return
	}
	if end.Before(start) {
		writePromError(w, http.StatusBadRequest, "bad_data", "'end' timestamp must not be before 'start'")
		return
	}

	step := defaultPromStep
	if rawStep := strings.TrimSpace(r.FormValue("step")); rawStep != "" {
		step, err = parsePromDuration(rawStep)
		if err != nil {
			writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'step': %v", err))
			return
		}
	}

	expr, err := parsePromQL(rawQuery)
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("parse query: %v", err))
		return
	}

	evalCtx := &promEvalContext{
		backend: h.backend,
		start:   start,
		end:     end,
		step:    step,
	}
	res, err := evalCtx.eval(r.Context(), expr, nil)
	if err != nil {
		writePromError(w, http.StatusInternalServerError, "execution", err.Error())
		return
	}

	matrix := make([]promMatrixSeries, 0, len(res.series))
	if res.isScalar {
		values := make([][2]any, 0)
		valStr := formatPromSampleValue(res.scalar)
		for ts := start; !ts.After(end) && len(values) < maxSyntheticStepCount; ts = ts.Add(step) {
			values = append(values, [2]any{float64(ts.UnixMilli()) / 1000.0, valStr})
		}
		matrix = append(matrix, promMatrixSeries{
			Metric: map[string]string{},
			Values: values,
		})
	} else {
		for _, s := range res.series {
			values := make([][2]any, 0, len(s.samples))
			for _, pt := range s.samples {
				values = append(values, [2]any{float64(pt.ts) / 1000.0, formatPromSampleValue(pt.val)})
			}
			labels := s.labels
			if labels == nil {
				labels = map[string]string{}
			}
			matrix = append(matrix, promMatrixSeries{
				Metric: labels,
				Values: values,
			})
		}
	}

	writePromSuccess(w, map[string]any{
		"resultType": "matrix",
		"result":     matrix,
	})
}

func (h *handler) handlePromQuery(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("parse form: %v", err))
		return
	}

	rawQuery := strings.TrimSpace(r.FormValue("query"))
	if rawQuery == "" {
		writePromError(w, http.StatusBadRequest, "bad_data", "missing required parameter 'query'")
		return
	}

	evalTime, err := parsePromTime(r.FormValue("time"), time.Now().UTC())
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("invalid 'time': %v", err))
		return
	}

	expr, err := parsePromQL(rawQuery)
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("parse query: %v", err))
		return
	}

	evalCtx := &promEvalContext{
		backend:   h.backend,
		start:     evalTime.Add(-5 * time.Minute),
		end:       evalTime,
		step:      5 * time.Minute,
		isInstant: true,
	}
	res, err := evalCtx.eval(r.Context(), expr, nil)
	if err != nil {
		writePromError(w, http.StatusInternalServerError, "execution", err.Error())
		return
	}

	if res.isScalar {
		writePromSuccess(w, map[string]any{
			"resultType": "scalar",
			"result":     [2]any{float64(evalTime.UnixMilli()) / 1000.0, formatPromSampleValue(res.scalar)},
		})
		return
	}

	vector := make([]promVectorSample, 0, len(res.series))
	for _, s := range res.series {
		if len(s.samples) == 0 {
			continue
		}
		latest := s.samples[len(s.samples)-1]
		labels := s.labels
		if labels == nil {
			labels = map[string]string{}
		}
		vector = append(vector, promVectorSample{
			Metric: labels,
			Value:  [2]any{float64(latest.ts) / 1000.0, formatPromSampleValue(latest.val)},
		})
	}

	writePromSuccess(w, map[string]any{
		"resultType": "vector",
		"result":     vector,
	})
}

func (h *handler) handlePromLabels(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("parse form: %v", err))
		return
	}

	selectors, err := parseMatchSelectors(r.Form["match[]"])
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", err.Error())
		return
	}

	infos, err := h.backend.ListMetricNames(r.Context(), "")
	if err != nil {
		writePromError(w, http.StatusInternalServerError, "execution", err.Error())
		return
	}

	labelSet := make(map[string]struct{})
	for _, series := range expandMetricSeries(infos, selectors) {
		for k := range series {
			labelSet[k] = struct{}{}
		}
	}

	labels := slices.Sorted(maps.Keys(labelSet))
	if labels == nil {
		labels = []string{}
	}
	writePromSuccess(w, labels)
}

func (h *handler) handlePromLabelValues(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("parse form: %v", err))
		return
	}

	labelName := r.PathValue("name")
	if labelName == "" {
		writePromError(w, http.StatusBadRequest, "bad_data", "missing label name")
		return
	}

	selectors, err := parseMatchSelectors(r.Form["match[]"])
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", err.Error())
		return
	}

	infos, err := h.backend.ListMetricNames(r.Context(), "")
	if err != nil {
		writePromError(w, http.StatusInternalServerError, "execution", err.Error())
		return
	}

	valueSet := make(map[string]struct{})
	for _, series := range expandMetricSeries(infos, selectors) {
		if val, ok := series[labelName]; ok && val != "" {
			valueSet[val] = struct{}{}
		}
	}

	values := slices.Sorted(maps.Keys(valueSet))
	if values == nil {
		values = []string{}
	}
	writePromSuccess(w, values)
}

func (h *handler) handlePromSeries(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", fmt.Sprintf("parse form: %v", err))
		return
	}

	selectors, err := parseMatchSelectors(r.Form["match[]"])
	if err != nil {
		writePromError(w, http.StatusBadRequest, "bad_data", err.Error())
		return
	}

	infos, err := h.backend.ListMetricNames(r.Context(), "")
	if err != nil {
		writePromError(w, http.StatusInternalServerError, "execution", err.Error())
		return
	}

	series := expandMetricSeries(infos, selectors)
	if series == nil {
		series = []map[string]string{}
	}
	writePromSuccess(w, series)
}

func parseMatchSelectors(rawMatches []string) ([]*promSelectorExpr, error) {
	selectors := make([]*promSelectorExpr, 0, len(rawMatches))
	for _, raw := range rawMatches {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		sel, err := parsePromSelector(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid match[] selector %q: %w", raw, err)
		}
		selectors = append(selectors, sel)
	}
	return selectors, nil
}

func expandMetricSeries(infos []model.MetricNameInfo, selectors []*promSelectorExpr) []map[string]string {
	var all []map[string]string
	seen := make(map[string]struct{})

	for _, info := range infos {
		base := map[string]string{
			"__name__": toPromMetricName(info.Name),
		}
		if info.ProjectID != "" {
			base["project"] = info.ProjectID
		}

		combos := []map[string]string{base}
		for _, key := range slices.Sorted(maps.Keys(info.Attributes)) {
			vals := info.Attributes[key]
			if len(vals) == 0 {
				continue
			}
			next := make([]map[string]string, 0, min(len(combos)*len(vals), maxSeriesExpansion))
			for _, combo := range combos {
				for _, val := range vals {
					if len(next) >= maxSeriesExpansion {
						break
					}
					clone := maps.Clone(combo)
					clone[key] = val
					next = append(next, clone)
				}
				if len(next) >= maxSeriesExpansion {
					break
				}
			}
			combos = next
		}

		for _, combo := range combos {
			if !matchesAnyPromSelector(combo, selectors) {
				continue
			}
			canon := canonicalLabelKey(combo)
			if _, dup := seen[canon]; dup {
				continue
			}
			seen[canon] = struct{}{}
			all = append(all, combo)
		}
	}

	slices.SortFunc(all, func(a, b map[string]string) int {
		return strings.Compare(canonicalLabelKey(a), canonicalLabelKey(b))
	})
	return all
}

func matchesAnyPromSelector(labels map[string]string, selectors []*promSelectorExpr) bool {
	if len(selectors) == 0 {
		return true
	}
	for _, sel := range selectors {
		if sel.metric != "" && labels["__name__"] != sel.metric && labels["__name__"] != toPromMetricName(sel.metric) {
			continue
		}
		if matchesAllLabels(labels, sel.matchers) {
			return true
		}
	}
	return false
}
