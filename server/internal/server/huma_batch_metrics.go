// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
	"github.com/cafecito-games/observe/server/internal/batchmetrics"
	"github.com/cafecito-games/observe/server/internal/model"
)

type batchMetricQuery struct {
	Name    string                `json:"name" minLength:"1" doc:"Unique operand identifier referenced by formulas."`
	Source  dashboard.QuerySource `json:"source,omitempty" enum:"metrics,logs" doc:"Operand data source (metrics by default, or logs)."`
	Project string                `json:"project,omitempty" doc:"Optional project ID or slug filter."`
	Metric  string                `json:"metric,omitempty" doc:"Metric name (required when source is metrics)."`
	Search  string                `json:"q,omitempty" doc:"Full-text search query (valid only when source is logs)."`
	Levels  []string              `json:"levels,omitempty" doc:"Log severity levels to match (valid only when source is logs)."`
	Where   map[string]string     `json:"where,omitempty" doc:"Exact key-value label or attribute filters."`
	GroupBy []string              `json:"group_by,omitempty" doc:"Metric dimensions to group series by (valid only when source is metrics)."`
	Agg     string                `json:"agg,omitempty" enum:"avg,sum,min,max,last,count,rate,p50,p90,p95,p99" doc:"Metric bucket aggregation (defaults to avg; forbidden when source is logs)."`
}

type batchMetricFormula struct {
	Name       string                  `json:"name" minLength:"1" doc:"Unique formula identifier."`
	Expression string                  `json:"expression" minLength:"1" doc:"Arithmetic expression referencing declared queries or other formulas."`
	Output     model.BatchMetricOutput `json:"output,omitempty" enum:"series,scalar" doc:"Output form: series (default) or scalar."`
	Agg        string                  `json:"agg,omitempty" enum:"avg,sum,min,max,last,count,rate,p50,p90,p95,p99" doc:"Reduction aggregation for scalar output or series top-k ranking (defaults to avg)."`
	AggOrder   dashboard.AggOrder      `json:"agg_order,omitempty" enum:"before,after" doc:"Scalar reduction order: before (default) or after formula evaluation (valid only when output is scalar)."`
	Top        int                     `json:"top,omitempty" minimum:"0" doc:"Limit output to the top N series after evaluation. Zero or omitted returns all series."`
	Compare    dashboard.CompareMode   `json:"compare,omitempty" enum:"previous_window" doc:"Optional comparison mode (previous_window; valid only when output is scalar)."`
}

type batchMetricsRequest struct {
	From           time.Time            `json:"from" format:"date-time" doc:"Inclusive start timestamp (RFC3339)."`
	To             time.Time            `json:"to" format:"date-time" doc:"Inclusive end timestamp (RFC3339)."`
	Step           string               `json:"step,omitempty" minLength:"1" example:"1m" doc:"Optional bucket aggregation step as a positive Go duration string (e.g. 10s, 1m, 5m, 1h). Defaults based on window span; minimum effective step is 10s."`
	Queries        []batchMetricQuery   `json:"queries" minItems:"1" maxItems:"64" doc:"Named metric or bucketed log-count leaf queries."`
	Formulas       []batchMetricFormula `json:"formulas,omitempty" maxItems:"64" doc:"Named arithmetic formulas evaluated over declared queries and other formulas."`
	IncludeQueries bool                 `json:"include_queries,omitempty" doc:"When true, include normalized leaf query results in the response."`
}

type batchQueryMetricsInput struct {
	ContentType string `header:"Content-Type" hidden:"true"`
	RawBody     []byte
}

type batchQueryMetricsOutput struct {
	Body *model.BatchMetricsResult
}

func (s *Server) registerBatchMetricsHumaOperations(api huma.API, queryAuth huma.Middlewares) {
	registry := api.OpenAPI().Components.Schemas
	requestSchema := registry.Schema(reflect.TypeFor[batchMetricsRequest](), true, "")
	if requestSchema != nil {
		requestSchema.PrecomputeMessages()
		if requestSchema.Ref != "" {
			if target := registry.SchemaFromRef(requestSchema.Ref); target != nil {
				target.PrecomputeMessages()
			}
		}
	}

	huma.Register(api, huma.Operation{
		OperationID:        "batchQueryMetrics",
		Method:             http.MethodPost,
		Path:               "/v1/metrics/batch",
		Summary:            "Execute batch metric and formula queries",
		Description:        "Evaluates named metric and bucketed log-count operands together with named arithmetic formulas over a shared time window and step under aggregate work budgets.",
		Tags:               []string{"Metrics"},
		MaxBodyBytes:       maxQueryPatchBodyBytes,
		SkipValidateParams: true,
		SkipValidateBody:   true,
		Middlewares:        queryAuth,
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusRequestEntityTooLarge,
			http.StatusUnsupportedMediaType,
		},
	}, func(ctx context.Context, input *batchQueryMetricsInput) (*batchQueryMetricsOutput, error) {
		return s.humaBatchQueryMetrics(ctx, input, registry, requestSchema)
	})

	if pathItem := api.OpenAPI().Paths["/v1/metrics/batch"]; pathItem != nil && pathItem.Post != nil {
		pathItem.Post.RequestBody = &huma.RequestBody{
			Required: true,
			Content: map[string]*huma.MediaType{
				"application/json": {
					Schema: requestSchema,
				},
			},
		}
	}
}

func (s *Server) batchMetricsService() *batchmetrics.Service {
	if s == nil {
		return nil
	}
	if s.batchMetrics != nil {
		return s.batchMetrics
	}
	if s.store != nil {
		return batchmetrics.NewServiceFromStore(s.store)
	}
	return nil
}

func (s *Server) humaBatchQueryMetrics(
	ctx context.Context,
	input *batchQueryMetricsInput,
	registry huma.Registry,
	requestSchema *huma.Schema,
) (*batchQueryMetricsOutput, error) {
	if err := validateJSONContentType(input.ContentType); err != nil {
		return nil, huma.Error415UnsupportedMediaType(err.Error())
	}

	req, err := decodeAndValidateBatchMetricsRequest(input.RawBody, registry, requestSchema)
	if err != nil {
		return nil, err
	}

	var executeFn func(context.Context, model.BatchMetricsRequest) (*model.BatchMetricsResult, error)
	if s != nil && s.batchQueryMetricsFunc != nil {
		executeFn = s.batchQueryMetricsFunc
	} else if svc := s.batchMetricsService(); svc != nil {
		executeFn = svc.Execute
	}
	if executeFn == nil {
		return nil, huma.Error500InternalServerError("storage backend is unavailable")
	}

	result, err := executeFn(ctx, req)
	if err != nil {
		return nil, mapBatchMetricsError(err)
	}

	if err := validateAndNormalizeBatchMetricsResult(result); err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}

	return &batchQueryMetricsOutput{Body: result}, nil
}

func decodeAndValidateBatchMetricsRequest(
	rawBody []byte,
	registry huma.Registry,
	requestSchema *huma.Schema,
) (model.BatchMetricsRequest, error) {
	trimmed := bytes.TrimSpace(rawBody)
	if len(trimmed) == 0 {
		return model.BatchMetricsRequest{}, huma.Error400BadRequest(
			"request body is required",
			&huma.ErrorDetail{Location: "body", Message: "request body is required"},
		)
	}

	parsed, err := decodeSingleJSONValue(trimmed)
	if err != nil {
		return model.BatchMetricsRequest{}, huma.Error400BadRequest(
			err.Error(),
			&huma.ErrorDetail{Location: "body", Message: err.Error()},
		)
	}

	if requestSchema != nil {
		pb := huma.NewPathBuffer([]byte{}, 0)
		pb.Push("body")
		res := &huma.ValidateResult{}
		huma.Validate(registry, requestSchema, pb, huma.ModeWriteToServer, parsed, res)
		if len(res.Errors) > 0 {
			return model.BatchMetricsRequest{}, huma.Error400BadRequest("validation failed", res.Errors...)
		}
	}

	var wire batchMetricsRequest
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return model.BatchMetricsRequest{}, huma.Error400BadRequest(
			fmt.Sprintf("invalid json payload: %v", err),
			&huma.ErrorDetail{Location: "body", Message: err.Error()},
		)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return model.BatchMetricsRequest{}, huma.Error400BadRequest(
			"invalid json payload: unexpected trailing data",
			&huma.ErrorDetail{Location: "body", Message: "unexpected trailing data"},
		)
	}

	var step time.Duration
	if wire.Step != "" {
		parsedStep, stepErr := time.ParseDuration(wire.Step)
		if stepErr != nil || parsedStep <= 0 {
			detail := fmt.Sprintf("step must be a positive Go duration string: %q", wire.Step)
			return model.BatchMetricsRequest{}, huma.Error400BadRequest(
				detail,
				&huma.ErrorDetail{Location: "body.step", Message: detail, Value: wire.Step},
			)
		}
		step = parsedStep
	}

	queries := make([]model.BatchMetricQuery, len(wire.Queries))
	for index, query := range wire.Queries {
		queries[index] = model.BatchMetricQuery{
			Name:    query.Name,
			Source:  query.Source,
			Project: query.Project,
			Metric:  query.Metric,
			Search:  query.Search,
			Levels:  query.Levels,
			Where:   query.Where,
			GroupBy: query.GroupBy,
			Agg:     query.Agg,
		}
	}

	formulas := make([]model.BatchMetricFormula, len(wire.Formulas))
	for index, formula := range wire.Formulas {
		formulas[index] = model.BatchMetricFormula{
			Name:       formula.Name,
			Expression: formula.Expression,
			Output:     formula.Output,
			Agg:        formula.Agg,
			AggOrder:   formula.AggOrder,
			Top:        formula.Top,
			Compare:    formula.Compare,
		}
	}

	return model.BatchMetricsRequest{
		From:           wire.From.UTC(),
		To:             wire.To.UTC(),
		Step:           step,
		Queries:        queries,
		Formulas:       formulas,
		IncludeQueries: wire.IncludeQueries,
	}, nil
}

func decodeSingleJSONValue(trimmed []byte) (any, error) {
	var parsed any
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	if err := decoder.Decode(&parsed); err != nil {
		return nil, fmt.Errorf("invalid json payload: %v", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("invalid json payload: unexpected trailing data")
	}
	return parsed, nil
}

func mapBatchMetricsError(err error) error {
	var validationErr *batchmetrics.ValidationError
	if errors.As(err, &validationErr) {
		if validationErr.Field != "" {
			return huma.Error400BadRequest(
				validationErr.Error(),
				&huma.ErrorDetail{
					Location: "body." + validationErr.Field,
					Message:  validationErr.Error(),
				},
			)
		}
		return huma.Error400BadRequest(validationErr.Error())
	}
	if errors.Is(err, batchmetrics.ErrInvalidRequest) || errors.Is(err, model.ErrQueryBudgetExceeded) || errors.Is(err, model.ErrResolutionUnavailable) {
		return huma.Error400BadRequest(err.Error())
	}
	return huma.Error500InternalServerError(err.Error())
}

func validateAndNormalizeBatchMetricsResult(result *model.BatchMetricsResult) error {
	if result == nil {
		return errors.New("batch metrics result is nil")
	}
	if result.Step <= 0 {
		return fmt.Errorf("batch metrics result has non-positive step %s", result.Step)
	}
	if result.Formulas == nil {
		result.Formulas = []model.BatchFormulaResult{}
	}
	for formulaIndex := range result.Formulas {
		formulaResult := &result.Formulas[formulaIndex]
		if formulaResult.Output != model.BatchMetricOutputSeries && formulaResult.Output != model.BatchMetricOutputScalar {
			return fmt.Errorf("batch formula %q has unsupported output %q", formulaResult.Name, formulaResult.Output)
		}
		if (formulaResult.PreviousFrom == nil) != (formulaResult.PreviousTo == nil) {
			return fmt.Errorf("batch formula %q has incomplete previous comparison bounds", formulaResult.Name)
		}
		if formulaResult.Series == nil {
			formulaResult.Series = []model.BatchMetricSeries{}
		}
		if err := validateBatchMetricSeriesSlice(formulaResult.Name, formulaResult.Output, formulaResult.Series); err != nil {
			return err
		}
	}
	for queryIndex := range result.Queries {
		queryResult := &result.Queries[queryIndex]
		if queryResult.Output != model.BatchMetricOutputSeries {
			return fmt.Errorf("batch query %q has unsupported output %q", queryResult.Name, queryResult.Output)
		}
		if queryResult.Series == nil {
			queryResult.Series = []model.BatchMetricSeries{}
		}
		if err := validateBatchMetricSeriesSlice(queryResult.Name, queryResult.Output, queryResult.Series); err != nil {
			return err
		}
	}
	return nil
}

func validateBatchMetricSeriesSlice(name string, output model.BatchMetricOutput, series []model.BatchMetricSeries) error {
	for seriesIndex := range series {
		entry := &series[seriesIndex]
		if entry.Value != nil && !isFiniteFloat(*entry.Value) {
			return fmt.Errorf("batch result %q series %d contains non-finite scalar value", name, seriesIndex)
		}
		if entry.PreviousValue != nil && !isFiniteFloat(*entry.PreviousValue) {
			return fmt.Errorf("batch result %q series %d contains non-finite previous value", name, seriesIndex)
		}
		if output == model.BatchMetricOutputSeries && entry.Points == nil {
			entry.Points = []model.BatchMetricPoint{}
		}
		for pointIndex, point := range entry.Points {
			if point.Value != nil && !isFiniteFloat(*point.Value) {
				return fmt.Errorf("batch result %q series %d point %d contains non-finite value", name, seriesIndex, pointIndex)
			}
		}
	}
	return nil
}
