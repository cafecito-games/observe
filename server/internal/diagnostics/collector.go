// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cafecito-games/observe/server/internal/model"
	"github.com/cafecito-games/observe/server/internal/protocol"
	"github.com/cafecito-games/observe/server/internal/storage"
)

const (
	// DefaultEventLimit is the default number of recent events inspected for an issue bundle.
	DefaultEventLimit = 20
	// MaxEventLimit caps how many recent events a single bundle request may fetch.
	MaxEventLimit = 100
	// DefaultMaxMarkdownLength stays safely below GitHub's 65,536-character issue body limit.
	DefaultMaxMarkdownLength = 60000
	// MaxGitHubTitleLength is GitHub's maximum issue title length in characters.
	MaxGitHubTitleLength = 256
	// MaxAttachmentExcerptBytes bounds each inline UTF-8 attachment excerpt to 4 KiB.
	MaxAttachmentExcerptBytes = 4096
	// MaxInlineAttachmentFileSize caps attachment size eligible for reading into a text excerpt.
	MaxInlineAttachmentFileSize = 64 << 10
	// MaxQueryNoteChars bounds the optional note query parameter on the GET preview endpoint in Unicode characters.
	MaxQueryNoteChars = 8192

	defaultRecentEventsLimit   = 10
	defaultBreadcrumbLimit     = 25
	defaultTraceLogLimit       = 30
	defaultSurroundingLogLimit = 25
	defaultFeedbackLimit       = 10
	defaultAttachmentLimit     = 20
	defaultInlineExcerptLimit  = 3
	defaultExtraFieldLimit     = 20
	defaultSpansPerTransaction = 50
	surroundingLogLookback     = 5 * time.Minute
	surroundingLogLookahead    = 1 * time.Minute
	hourlyWindowHours          = 24
)

// DataSource defines the storage read operations required to assemble a diagnostic bundle.
type DataSource interface {
	ListProjects(ctx context.Context) ([]model.ProjectSummary, error)
	GetIssue(ctx context.Context, groupID string, eventLimit int) (*model.IssueDetail, error)
	QueryIssueHourlyCounts(ctx context.Context, groupID string, from, to time.Time) ([]model.DiagnosticHourlyBucket, error)
	GetTrace(ctx context.Context, traceID string) (*model.TraceBundle, error)
	QueryLogs(ctx context.Context, query model.LogQuery) (*model.LogPage, error)
	QueryFeedbackByEventIDs(ctx context.Context, projectID string, eventIDs []string, limit int) ([]model.FeedbackRecord, error)
	GetAttachment(ctx context.Context, eventID, filename string) (*model.AttachmentMeta, []byte, error)
	QuerySessions(ctx context.Context, query model.SessionQuery) ([]model.SessionRollup, error)
}

var _ DataSource = (*storage.Store)(nil)

// Options configures diagnostic bundle assembly and Markdown rendering.
type Options struct {
	EventLimit         int
	IncludeLogs        *bool
	IncludeAttachments *bool
	AdditionalNotes    string
	MaxMarkdownLength  int
	Now                func() time.Time
}

// Build collects scrubbed diagnostic context for groupID and renders a budget-enforced
// GitHub-flavored Markdown report suitable for coding agents and engineers.
func Build(ctx context.Context, source DataSource, groupID string, options Options) (*model.IssueDiagnosticBundle, error) {
	if source == nil {
		return nil, errors.New("diagnostic data source is required")
	}
	trimmedGroupID := strings.TrimSpace(groupID)
	if trimmedGroupID == "" {
		return nil, errors.New("group_id is required")
	}

	eventLimit := options.EventLimit
	if eventLimit <= 0 {
		eventLimit = DefaultEventLimit
	}
	if eventLimit > MaxEventLimit {
		eventLimit = MaxEventLimit
	}

	includeLogs := true
	if options.IncludeLogs != nil {
		includeLogs = *options.IncludeLogs
	}
	includeAttachments := true
	if options.IncludeAttachments != nil {
		includeAttachments = *options.IncludeAttachments
	}

	maxMarkdownLength := options.MaxMarkdownLength
	if maxMarkdownLength <= 0 {
		maxMarkdownLength = DefaultMaxMarkdownLength
	}

	nowFunc := options.Now
	if nowFunc == nil {
		nowFunc = time.Now
	}
	generatedAt := nowFunc().UTC()

	detail, err := source.GetIssue(ctx, trimmedGroupID, eventLimit)
	if err != nil {
		return nil, err
	}
	if detail == nil {
		return nil, storage.ErrNotFound
	}

	activeScrubber := &scrubber{}

	scrubbedIssue := scrubIssueGroup(detail.Issue, activeScrubber)
	projectSlug := activeScrubber.scrubString(resolveProjectSlug(ctx, source, detail.Issue.ProjectID))

	anchorTime := detail.Issue.LastSeen.UTC()
	if anchorTime.IsZero() && len(detail.Events) > 0 {
		anchorTime = detail.Events[0].Timestamp.UTC()
	}
	if anchorTime.IsZero() {
		anchorTime = generatedAt
	}
	windowEnd := anchorTime.Truncate(time.Hour).Add(time.Hour)
	windowStart := windowEnd.Add(-hourlyWindowHours * time.Hour)

	hourlyCounts := collectHourlyCounts(ctx, source, trimmedGroupID, windowStart, windowEnd, detail.Events)
	affectedServers, affectedEnvironments, affectedReleases := collectAffectedDimensions(detail.Issue, detail.Events, activeScrubber)

	var primaryEvent *model.DiagnosticEventSummary
	var primaryRawEvent *model.EventRecord
	if len(detail.Events) > 0 {
		primaryRawEvent = &detail.Events[0]
		parsedPrimary := parseEventSummary(*primaryRawEvent, activeScrubber)
		primaryEvent = &parsedPrimary
	}

	recentEvents := buildRecentEventBriefs(detail.Events, activeScrubber)

	traceID := selectTraceID(detail.Events)
	var (
		traceBundle  *model.TraceBundle
		traceSummary *model.DiagnosticTraceSummary
	)
	if traceID != "" {
		if fetched, traceErr := source.GetTrace(ctx, traceID); traceErr == nil && fetched != nil {
			traceBundle = fetched
			hasTraceSignal := len(fetched.Transactions) > 0 || len(fetched.Events) > 0 || (includeLogs && len(fetched.Logs) > 0)
			if hasTraceSignal {
				builtTrace := buildTraceSummary(fetched, includeLogs, activeScrubber)
				traceSummary = &builtTrace
			}
		}
	}

	correlatedLogs := []model.DiagnosticLogEntry{}
	if includeLogs {
		correlatedLogs = collectCorrelatedLogs(ctx, source, detail.Issue, primaryRawEvent, anchorTime, traceBundle, activeScrubber)
	}

	feedbackEntries := collectCorrelatedFeedback(ctx, source, detail.Issue, detail.Events, activeScrubber)

	attachmentEntries := []model.DiagnosticAttachmentEntry{}
	var redactedAttachmentFilenames map[int]bool
	if includeAttachments {
		attachmentEntries, redactedAttachmentFilenames = collectAttachments(ctx, source, detail.Events, activeScrubber)
	}

	releaseHealth := collectReleaseHealth(ctx, source, detail.Issue, windowStart, windowEnd, activeScrubber)

	additionalNotes := activeScrubber.scrubString(strings.TrimSpace(options.AdditionalNotes))

	followUpCommands := buildFollowUpCommands(
		detail.Issue,
		scrubbedIssue,
		projectSlug,
		primaryRawEvent,
		primaryEvent,
		traceID,
		traceBundle != nil,
		anchorTime,
		attachmentEntries,
		redactedAttachmentFilenames,
		activeScrubber,
	)

	summary := model.DiagnosticBundleSummary{
		GeneratedAt:          generatedAt,
		ProjectSlug:          projectSlug,
		Issue:                scrubbedIssue,
		AdditionalNotes:      additionalNotes,
		EventSampleCount:     len(detail.Events),
		HourlyCounts24h:      hourlyCounts,
		AffectedServers:      affectedServers,
		AffectedEnvironments: affectedEnvironments,
		AffectedReleases:     affectedReleases,
		PrimaryEvent:         primaryEvent,
		RecentEvents:         recentEvents,
		Trace:                traceSummary,
		CorrelatedLogs:       correlatedLogs,
		Feedback:             feedbackEntries,
		Attachments:          attachmentEntries,
		ReleaseHealth:        releaseHealth,
		FollowUpCommands:     followUpCommands,
		RedactionsApplied:    activeScrubber.redactions,
	}

	suggestedTitle := buildSuggestedTitle(scrubbedIssue)
	markdown, truncated, sections := renderMarkdown(summary, maxMarkdownLength)

	return &model.IssueDiagnosticBundle{
		SuggestedTitle:    suggestedTitle,
		Markdown:          markdown,
		Truncated:         truncated,
		MarkdownLength:    len(markdown),
		MaxMarkdownLength: maxMarkdownLength,
		Sections:          sections,
		Bundle:            summary,
	}, nil
}

func scrubIssueGroup(issue model.IssueGroup, activeScrubber *scrubber) model.IssueGroup {
	issue.Level = activeScrubber.scrubString(issue.Level)
	issue.Title = activeScrubber.scrubString(issue.Title)
	issue.Culprit = activeScrubber.scrubString(issue.Culprit)
	issue.Service = activeScrubber.scrubString(issue.Service)
	issue.LastRelease = activeScrubber.scrubString(issue.LastRelease)
	issue.LastEnv = activeScrubber.scrubString(issue.LastEnv)
	if len(issue.GitHubIssues) > 0 {
		scrubbedLinks := make([]model.IssueGitHubLink, len(issue.GitHubIssues))
		for index, link := range issue.GitHubIssues {
			link.Title = activeScrubber.scrubString(link.Title)
			scrubbedLinks[index] = link
		}
		issue.GitHubIssues = scrubbedLinks
	}
	return issue
}

func resolveProjectSlug(ctx context.Context, source DataSource, projectID string) string {
	projects, err := source.ListProjects(ctx)
	if err != nil {
		return ""
	}
	for _, project := range projects {
		if project.ID == projectID {
			return project.Slug
		}
	}
	return ""
}

func collectHourlyCounts(
	ctx context.Context,
	source DataSource,
	groupID string,
	windowStart time.Time,
	windowEnd time.Time,
	events []model.EventRecord,
) []model.DiagnosticHourlyBucket {
	buckets, err := source.QueryIssueHourlyCounts(ctx, groupID, windowStart, windowEnd)
	if err == nil && len(buckets) > 0 {
		return buckets
	}

	countsByHour := make(map[int64]int64)
	for _, event := range events {
		ts := event.Timestamp.UTC()
		if ts.Before(windowStart) || ts.After(windowEnd) {
			continue
		}
		bucketSec := ts.Truncate(time.Hour).Unix()
		countsByHour[bucketSec]++
	}
	derived := make([]model.DiagnosticHourlyBucket, 0, len(countsByHour))
	for bucketSec, count := range countsByHour {
		derived = append(derived, model.DiagnosticHourlyBucket{
			Hour:  time.Unix(bucketSec, 0).UTC(),
			Count: count,
		})
	}
	slices.SortFunc(derived, func(left, right model.DiagnosticHourlyBucket) int {
		return left.Hour.Compare(right.Hour)
	})
	return derived
}

func collectAffectedDimensions(issue model.IssueGroup, events []model.EventRecord, activeScrubber *scrubber) ([]string, []string, []string) {
	serverSet := make(map[string]struct{})
	envSet := make(map[string]struct{})
	releaseSet := make(map[string]struct{})

	if trimmed := strings.TrimSpace(issue.LastEnv); trimmed != "" {
		envSet[activeScrubber.scrubString(trimmed)] = struct{}{}
	}
	if trimmed := strings.TrimSpace(issue.LastRelease); trimmed != "" {
		releaseSet[activeScrubber.scrubString(trimmed)] = struct{}{}
	}
	for _, event := range events {
		if trimmed := strings.TrimSpace(event.ServerID); trimmed != "" {
			serverSet[activeScrubber.scrubString(trimmed)] = struct{}{}
		}
		if trimmed := strings.TrimSpace(event.Environment); trimmed != "" {
			envSet[activeScrubber.scrubString(trimmed)] = struct{}{}
		}
		if trimmed := strings.TrimSpace(event.Release); trimmed != "" {
			releaseSet[activeScrubber.scrubString(trimmed)] = struct{}{}
		}
	}

	return sortedSetKeys(serverSet), sortedSetKeys(envSet), sortedSetKeys(releaseSet)
}

func sortedSetKeys(set map[string]struct{}) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func buildRecentEventBriefs(events []model.EventRecord, activeScrubber *scrubber) []model.DiagnosticEventBrief {
	limit := min(len(events), defaultRecentEventsLimit)
	briefs := make([]model.DiagnosticEventBrief, 0, limit)
	for index := range limit {
		event := events[index]
		briefs = append(briefs, model.DiagnosticEventBrief{
			EventID:     event.EventID,
			Timestamp:   event.Timestamp.UTC(),
			Level:       activeScrubber.scrubString(event.Level),
			ServerID:    activeScrubber.scrubString(event.ServerID),
			Environment: activeScrubber.scrubString(event.Environment),
			Release:     activeScrubber.scrubString(event.Release),
			TraceID:     event.TraceID,
			Title:       activeScrubber.scrubString(event.Title),
		})
	}
	return briefs
}

func selectTraceID(events []model.EventRecord) string {
	for _, event := range events {
		if trimmed := strings.TrimSpace(event.TraceID); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func parseEventSummary(event model.EventRecord, activeScrubber *scrubber) model.DiagnosticEventSummary {
	summary := model.DiagnosticEventSummary{
		EventID:     event.EventID,
		Timestamp:   event.Timestamp.UTC(),
		Level:       activeScrubber.scrubString(event.Level),
		Service:     activeScrubber.scrubString(event.Service),
		ServerID:    activeScrubber.scrubString(event.ServerID),
		Environment: activeScrubber.scrubString(event.Environment),
		Release:     activeScrubber.scrubString(event.Release),
		Title:       activeScrubber.scrubString(event.Title),
		Culprit:     activeScrubber.scrubString(event.Culprit),
		TraceID:     event.TraceID,
		Exceptions:  []model.DiagnosticException{},
		Breadcrumbs: []model.DiagnosticBreadcrumb{},
	}

	mergedTags := make(map[string]string, len(event.Tags))
	maps.Copy(mergedTags, event.Tags)

	var payloadMap map[string]any
	if len(event.RawPayload) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(event.RawPayload))
		decoder.UseNumber()
		_ = decoder.Decode(&payloadMap)
	}

	if payloadMap != nil {
		for key, value := range extractPayloadTags(payloadMap["tags"]) {
			if _, exists := mergedTags[key]; !exists {
				mergedTags[key] = value
			}
		}

		summary.Message = activeScrubber.scrubString(extractPayloadMessage(payloadMap))
		summary.Transaction = activeScrubber.scrubString(stringFromAny(payloadMap["transaction"]))
		if summary.Culprit == "" {
			summary.Culprit = activeScrubber.scrubString(stringFromAny(payloadMap["culprit"]))
		}

		if contextsMap, ok := payloadMap["contexts"].(map[string]any); ok {
			if traceMap, ok := contextsMap["trace"].(map[string]any); ok {
				summary.SpanID = stringFromAny(traceMap["span_id"])
			}
			summary.Contexts = extractSafeContexts(contextsMap, activeScrubber)
		}

		summary.Exceptions = extractPayloadExceptions(payloadMap, activeScrubber)
		summary.Breadcrumbs = extractPayloadBreadcrumbs(payloadMap["breadcrumbs"], activeScrubber)
		summary.Request = extractPayloadRequest(payloadMap["request"], activeScrubber)
		summary.Extra = extractPayloadExtra(payloadMap["extra"], activeScrubber)
	}

	if len(event.ResolvedExceptions) > 0 {
		summary.Exceptions = mergeResolvedExceptions(summary.Exceptions, event.ResolvedExceptions, activeScrubber)
	}

	if len(summary.Exceptions) == 0 && (event.ExceptionType != "" || event.ExceptionValue != "") {
		summary.Exceptions = []model.DiagnosticException{{
			Type:   activeScrubber.scrubString(event.ExceptionType),
			Value:  activeScrubber.scrubString(event.ExceptionValue),
			Frames: []model.DiagnosticStackFrame{},
		}}
	}

	if len(mergedTags) > 0 {
		summary.Tags = activeScrubber.scrubStringMap(mergedTags)
	}

	return summary
}

func extractPayloadExceptions(payloadMap map[string]any, activeScrubber *scrubber) []model.DiagnosticException {
	var rawExceptions []any
	switch typed := payloadMap["exception"].(type) {
	case []any:
		rawExceptions = typed
	case map[string]any:
		if values, ok := typed["values"].([]any); ok {
			rawExceptions = values
		}
	}

	exceptions := make([]model.DiagnosticException, 0, len(rawExceptions))
	for _, entry := range rawExceptions {
		exceptionMap, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		var mechanism string
		if mechMap, ok := exceptionMap["mechanism"].(map[string]any); ok {
			mechanism = activeScrubber.scrubString(stringFromAny(mechMap["type"]))
		}
		frames := []model.DiagnosticStackFrame{}
		if stackMap, ok := exceptionMap["stacktrace"].(map[string]any); ok {
			frames = extractPayloadFrames(stackMap["frames"], activeScrubber)
		}
		exceptions = append(exceptions, model.DiagnosticException{
			Type:      activeScrubber.scrubString(stringFromAny(exceptionMap["type"])),
			Value:     activeScrubber.scrubString(stringFromAny(exceptionMap["value"])),
			Mechanism: mechanism,
			Frames:    frames,
		})
	}

	// Support top-level stacktrace when an event carries frames outside exception.values.
	if len(exceptions) == 0 {
		if stackMap, ok := payloadMap["stacktrace"].(map[string]any); ok {
			frames := extractPayloadFrames(stackMap["frames"], activeScrubber)
			if len(frames) > 0 {
				exceptions = append(exceptions, model.DiagnosticException{
					Type:   activeScrubber.scrubString(stringFromAny(payloadMap["type"])),
					Value:  activeScrubber.scrubString(extractPayloadMessage(payloadMap)),
					Frames: frames,
				})
			}
		}
	}

	return exceptions
}

func extractPayloadFrames(raw any, activeScrubber *scrubber) []model.DiagnosticStackFrame {
	rawList, ok := raw.([]any)
	if !ok || len(rawList) == 0 {
		return []model.DiagnosticStackFrame{}
	}

	frames := make([]model.DiagnosticStackFrame, 0, len(rawList))
	for _, entry := range rawList {
		frameMap, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		decoded := protocol.ExtractFrame(frameMap)
		frame := model.DiagnosticStackFrame{
			Filename:     activeScrubber.scrubString(decoded.Filename),
			AbsPath:      activeScrubber.scrubString(decoded.AbsPath),
			Function:     activeScrubber.scrubString(decoded.Function),
			Module:       activeScrubber.scrubString(decoded.Module),
			LineNumber:   decoded.LineNumber,
			ColumnNumber: decoded.ColumnNumber,
			InApp:        decoded.InApp,
			PreContext:   scrubStringSlice(stringSliceFromAny(frameMap["pre_context"]), activeScrubber),
			ContextLine:  activeScrubber.scrubString(stringFromAny(frameMap["context_line"])),
			PostContext:  scrubStringSlice(stringSliceFromAny(frameMap["post_context"]), activeScrubber),
		}
		if frame.AbsPath == frame.Filename {
			frame.AbsPath = ""
		}
		frames = append(frames, frame)
	}

	// Sentry encodes stack frames bottom-to-top; reverse so the innermost crashing frame is first.
	slices.Reverse(frames)
	return frames
}

func mergeResolvedExceptions(
	rawExceptions []model.DiagnosticException,
	resolved []model.ExceptionInfo,
	activeScrubber *scrubber,
) []model.DiagnosticException {
	merged := make([]model.DiagnosticException, 0, len(resolved))
	for index, exc := range resolved {
		var mechanism string
		if index < len(rawExceptions) {
			mechanism = rawExceptions[index].Mechanism
		}
		frames := make([]model.DiagnosticStackFrame, 0, len(exc.Frames))
		for _, decoded := range exc.Frames {
			frame := model.DiagnosticStackFrame{
				Filename:     activeScrubber.scrubString(decoded.Filename),
				AbsPath:      activeScrubber.scrubString(decoded.AbsPath),
				Function:     activeScrubber.scrubString(decoded.Function),
				Module:       activeScrubber.scrubString(decoded.Module),
				LineNumber:   decoded.LineNumber,
				ColumnNumber: decoded.ColumnNumber,
				InApp:        decoded.InApp,
			}
			if frame.AbsPath == frame.Filename {
				frame.AbsPath = ""
			}
			frames = append(frames, frame)
		}
		// Resolved frames follow Sentry's bottom-to-top ordering; reverse so innermost is first.
		slices.Reverse(frames)
		merged = append(merged, model.DiagnosticException{
			Type:      activeScrubber.scrubString(exc.Type),
			Value:     activeScrubber.scrubString(exc.Value),
			Mechanism: mechanism,
			Frames:    frames,
		})
	}
	return merged
}

func scrubStringSlice(lines []string, activeScrubber *scrubber) []string {
	if len(lines) == 0 {
		return nil
	}
	cleaned := make([]string, len(lines))
	for index, line := range lines {
		cleaned[index] = activeScrubber.scrubString(line)
	}
	return cleaned
}

func extractPayloadBreadcrumbs(raw any, activeScrubber *scrubber) []model.DiagnosticBreadcrumb {
	var rawList []any
	switch typed := raw.(type) {
	case []any:
		rawList = typed
	case map[string]any:
		if values, ok := typed["values"].([]any); ok {
			rawList = values
		}
	default:
		return []model.DiagnosticBreadcrumb{}
	}

	if len(rawList) == 0 {
		return []model.DiagnosticBreadcrumb{}
	}
	start := 0
	if len(rawList) > defaultBreadcrumbLimit {
		start = len(rawList) - defaultBreadcrumbLimit
	}

	breadcrumbs := make([]model.DiagnosticBreadcrumb, 0, len(rawList)-start)
	for _, entry := range rawList[start:] {
		crumbMap, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		crumb := model.DiagnosticBreadcrumb{
			Timestamp: activeScrubber.scrubString(formatAnyTimestamp(crumbMap["timestamp"])),
			Type:      activeScrubber.scrubString(stringFromAny(crumbMap["type"])),
			Category:  activeScrubber.scrubString(stringFromAny(crumbMap["category"])),
			Level:     activeScrubber.scrubString(stringFromAny(crumbMap["level"])),
			Message:   activeScrubber.scrubString(stringFromAny(crumbMap["message"])),
		}
		if dataMap, ok := crumbMap["data"].(map[string]any); ok && len(dataMap) > 0 {
			crumb.Data = activeScrubber.scrubAnyMap(dataMap, 0)
		}
		breadcrumbs = append(breadcrumbs, crumb)
	}
	return breadcrumbs
}

func extractPayloadRequest(raw any, activeScrubber *scrubber) *model.DiagnosticRequestContext {
	requestMap, ok := raw.(map[string]any)
	if !ok || len(requestMap) == 0 {
		return nil
	}

	requestContext := &model.DiagnosticRequestContext{
		Method:      activeScrubber.scrubString(strings.ToUpper(stringFromAny(requestMap["method"]))),
		URL:         activeScrubber.scrubURL(stringFromAny(requestMap["url"])),
		QueryString: activeScrubber.scrubQueryString(stringFromAny(requestMap["query_string"])),
	}

	headers := extractHeaders(requestMap["headers"])
	if len(headers) > 0 {
		requestContext.Headers = activeScrubber.scrubStringMap(headers)
	}

	if requestContext.Method == "" && requestContext.URL == "" && requestContext.QueryString == "" && len(requestContext.Headers) == 0 {
		return nil
	}
	return requestContext
}

func extractHeaders(raw any) map[string]string {
	switch typed := raw.(type) {
	case map[string]any:
		if len(typed) == 0 {
			return nil
		}
		headers := make(map[string]string, len(typed))
		for key, value := range typed {
			trimmedKey := strings.TrimSpace(key)
			if trimmedKey != "" {
				headers[trimmedKey] = stringFromAny(value)
			}
		}
		return headers
	case []any:
		if len(typed) == 0 {
			return nil
		}
		headers := make(map[string]string, len(typed))
		for _, entry := range typed {
			pair, ok := entry.([]any)
			if !ok || len(pair) < 2 {
				continue
			}
			key := strings.TrimSpace(stringFromAny(pair[0]))
			if key != "" {
				headers[key] = stringFromAny(pair[1])
			}
		}
		return headers
	default:
		return nil
	}
}

func extractSafeContexts(contextsMap map[string]any, activeScrubber *scrubber) map[string]map[string]any {
	if len(contextsMap) == 0 {
		return nil
	}
	names := make([]string, 0, len(contextsMap))
	for contextName := range contextsMap {
		names = append(names, contextName)
	}
	slices.Sort(names)

	result := make(map[string]map[string]any)
	for _, contextName := range names {
		rawContext := contextsMap[contextName]
		lowerName := strings.ToLower(strings.TrimSpace(contextName))
		if lowerName == "" || lowerName == "trace" {
			continue
		}
		nestedMap, ok := rawContext.(map[string]any)
		if !ok || len(nestedMap) == 0 {
			continue
		}
		scrubbedName := activeScrubber.scrubString(contextName)
		scrubbed := activeScrubber.scrubAnyMap(nestedMap, 0)
		if len(scrubbed) > 0 {
			result[scrubbedName] = scrubbed
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func extractPayloadExtra(raw any, activeScrubber *scrubber) map[string]any {
	extraMap, ok := raw.(map[string]any)
	if !ok || len(extraMap) == 0 {
		return nil
	}

	keys := make([]string, 0, len(extraMap))
	for key := range extraMap {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	if len(keys) > defaultExtraFieldLimit {
		keys = keys[:defaultExtraFieldLimit]
	}

	selected := make(map[string]any, len(keys))
	for _, key := range keys {
		selected[key] = extraMap[key]
	}
	return activeScrubber.scrubAnyMap(selected, 0)
}

func extractPayloadTags(raw any) map[string]string {
	switch typed := raw.(type) {
	case map[string]any:
		tags := make(map[string]string, len(typed))
		for key, value := range typed {
			if str := stringFromAny(value); str != "" {
				tags[key] = str
			}
		}
		return tags
	case []any:
		tags := make(map[string]string, len(typed))
		for _, entry := range typed {
			pair, ok := entry.([]any)
			if !ok || len(pair) < 2 {
				continue
			}
			key := stringFromAny(pair[0])
			val := stringFromAny(pair[1])
			if key != "" && val != "" {
				tags[key] = val
			}
		}
		return tags
	default:
		return nil
	}
}

func extractPayloadMessage(payloadMap map[string]any) string {
	if message := messageFromAny(payloadMap["message"]); message != "" {
		return message
	}
	return messageFromAny(payloadMap["logentry"])
}

func messageFromAny(raw any) string {
	switch typed := raw.(type) {
	case string:
		return strings.TrimSpace(typed)
	case map[string]any:
		if formatted := stringFromAny(typed["formatted"]); formatted != "" {
			return formatted
		}
		return stringFromAny(typed["message"])
	default:
		return ""
	}
}

type rawTransactionSpan struct {
	SpanID         string
	ParentSpanID   string
	Op             string
	Description    string
	Status         string
	StartTimestamp float64
	EndTimestamp   float64
	Attributes     map[string]any
}

func buildTraceSummary(bundle *model.TraceBundle, includeLogs bool, activeScrubber *scrubber) model.DiagnosticTraceSummary {
	traceLogCount := 0
	if includeLogs {
		traceLogCount = len(bundle.Logs)
	}
	summary := model.DiagnosticTraceSummary{
		TraceID:           bundle.TraceID,
		Transactions:      make([]model.DiagnosticTransactionSummary, 0, len(bundle.Transactions)),
		ErrorSpans:        []model.DiagnosticSpanSummary{},
		RelatedEventCount: len(bundle.Events),
		TraceLogCount:     traceLogCount,
	}

	for _, transaction := range bundle.Transactions {
		txSummary, txErrorSpans := summarizeTransaction(transaction, activeScrubber)
		summary.Transactions = append(summary.Transactions, txSummary)
		summary.ErrorSpans = append(summary.ErrorSpans, txErrorSpans...)
	}

	if len(summary.Transactions) > 0 {
		rootIndex := 0
		for index, transaction := range bundle.Transactions {
			if !transactionHasParentSpan(transaction.RawPayload) {
				rootIndex = index
				break
			}
		}
		rootCopy := summary.Transactions[rootIndex]
		summary.RootTransaction = &rootCopy
	}

	return summary
}

func transactionHasParentSpan(rawPayload json.RawMessage) bool {
	if len(rawPayload) == 0 {
		return false
	}
	var probe struct {
		Contexts struct {
			Trace struct {
				ParentSpanID string `json:"parent_span_id"`
			} `json:"trace"`
		} `json:"contexts"`
	}
	if err := json.Unmarshal(rawPayload, &probe); err != nil {
		return false
	}
	return strings.TrimSpace(probe.Contexts.Trace.ParentSpanID) != ""
}

func summarizeTransaction(
	transaction model.TransactionRecord,
	activeScrubber *scrubber,
) (model.DiagnosticTransactionSummary, []model.DiagnosticSpanSummary) {
	txSummary := model.DiagnosticTransactionSummary{
		EventID:    transaction.EventID,
		SpanID:     transaction.SpanID,
		Name:       activeScrubber.scrubString(transaction.Name),
		Op:         activeScrubber.scrubString(transaction.Op),
		Status:     activeScrubber.scrubString(transaction.Status),
		DurationMs: roundMs(transaction.DurationMs),
		Service:    activeScrubber.scrubString(transaction.Service),
		ServerID:   activeScrubber.scrubString(transaction.ServerID),
		SpanCount:  transaction.SpanCount,
		Spans:      []model.DiagnosticSpanSummary{},
	}

	if len(transaction.RawPayload) == 0 {
		return txSummary, nil
	}

	var payloadMap map[string]any
	decoder := json.NewDecoder(bytes.NewReader(transaction.RawPayload))
	decoder.UseNumber()
	if err := decoder.Decode(&payloadMap); err != nil || payloadMap == nil {
		return txSummary, nil
	}

	txStart := floatTimestampFromAny(payloadMap["start_timestamp"])
	rawSpans, ok := payloadMap["spans"].([]any)
	if !ok || len(rawSpans) == 0 {
		return txSummary, nil
	}

	parsedSpans := make([]rawTransactionSpan, 0, len(rawSpans))
	for _, entry := range rawSpans {
		spanMap, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		description := stringFromAny(spanMap["description"])
		if description == "" {
			description = stringFromAny(spanMap["name"])
		}
		var rawAttrs map[string]any
		if dataMap, ok := spanMap["data"].(map[string]any); ok && len(dataMap) > 0 {
			rawAttrs = dataMap
		} else if attrMap, ok := spanMap["attributes"].(map[string]any); ok && len(attrMap) > 0 {
			rawAttrs = attrMap
		}
		parsedSpans = append(parsedSpans, rawTransactionSpan{
			SpanID:         stringFromAny(spanMap["span_id"]),
			ParentSpanID:   stringFromAny(spanMap["parent_span_id"]),
			Op:             activeScrubber.scrubString(stringFromAny(spanMap["op"])),
			Description:    activeScrubber.scrubString(description),
			Status:         activeScrubber.scrubString(stringFromAny(spanMap["status"])),
			StartTimestamp: floatTimestampFromAny(spanMap["start_timestamp"]),
			EndTimestamp:   floatTimestampFromAny(spanMap["timestamp"]),
			Attributes:     activeScrubber.scrubAnyMap(rawAttrs, 0),
		})
	}

	if txStart == 0 {
		for _, span := range parsedSpans {
			if span.StartTimestamp > 0 && (txStart == 0 || span.StartTimestamp < txStart) {
				txStart = span.StartTimestamp
			}
		}
	}

	orderedSpans := buildSpanWaterfall(transaction.SpanID, txStart, parsedSpans)
	var errorSpans []model.DiagnosticSpanSummary
	for _, span := range orderedSpans {
		if span.IsError {
			errorSpans = append(errorSpans, span)
		}
	}

	if len(orderedSpans) > defaultSpansPerTransaction {
		orderedSpans = selectTopSpans(orderedSpans, defaultSpansPerTransaction)
	}
	txSummary.Spans = orderedSpans
	if txSummary.SpanCount == 0 {
		txSummary.SpanCount = len(parsedSpans)
	}
	return txSummary, errorSpans
}

func buildSpanWaterfall(rootSpanID string, txStart float64, spans []rawTransactionSpan) []model.DiagnosticSpanSummary {
	byID := make(map[string]int, len(spans))
	for index, span := range spans {
		if span.SpanID != "" {
			byID[span.SpanID] = index
		}
	}

	childrenByParent := make(map[string][]int)
	var topLevel []int
	for index, span := range spans {
		if span.ParentSpanID != "" && span.ParentSpanID != rootSpanID {
			if _, exists := byID[span.ParentSpanID]; exists && span.ParentSpanID != span.SpanID {
				childrenByParent[span.ParentSpanID] = append(childrenByParent[span.ParentSpanID], index)
				continue
			}
		}
		topLevel = append(topLevel, index)
	}

	sortSpanIndices := func(indices []int) {
		slices.SortFunc(indices, func(leftIdx, rightIdx int) int {
			left := spans[leftIdx]
			right := spans[rightIdx]
			if left.StartTimestamp != right.StartTimestamp {
				if left.StartTimestamp < right.StartTimestamp {
					return -1
				}
				return 1
			}
			return strings.Compare(left.SpanID, right.SpanID)
		})
	}

	sortSpanIndices(topLevel)
	for parentID := range childrenByParent {
		sortSpanIndices(childrenByParent[parentID])
	}

	visited := make([]bool, len(spans))
	ordered := make([]model.DiagnosticSpanSummary, 0, len(spans))

	var walk func(indices []int, depth int)
	walk = func(indices []int, depth int) {
		for _, index := range indices {
			if visited[index] {
				continue
			}
			visited[index] = true
			span := spans[index]
			durationMs := 0.0
			if span.StartTimestamp > 0 && span.EndTimestamp >= span.StartTimestamp {
				durationMs = (span.EndTimestamp - span.StartTimestamp) * 1000
			}
			offsetMs := 0.0
			if txStart > 0 && span.StartTimestamp >= txStart {
				offsetMs = (span.StartTimestamp - txStart) * 1000
			}
			ordered = append(ordered, model.DiagnosticSpanSummary{
				SpanID:       span.SpanID,
				ParentSpanID: span.ParentSpanID,
				Op:           span.Op,
				Description:  span.Description,
				Status:       span.Status,
				DurationMs:   roundMs(durationMs),
				OffsetMs:     roundMs(offsetMs),
				Depth:        depth,
				IsError:      isErrorSpanStatus(span.Status),
				Attributes:   span.Attributes,
			})
			if children := childrenByParent[span.SpanID]; len(children) > 0 && depth < 12 {
				walk(children, depth+1)
			}
		}
	}

	walk(topLevel, 1)
	// Include any spans that formed a cycle and were not reachable from topLevel.
	for index := range spans {
		if !visited[index] {
			walk([]int{index}, 1)
		}
	}
	return ordered
}

func selectTopSpans(spans []model.DiagnosticSpanSummary, limit int) []model.DiagnosticSpanSummary {
	if len(spans) <= limit {
		return spans
	}
	selected := make([]bool, len(spans))
	count := 0
	for index, span := range spans {
		if span.IsError && count < limit {
			selected[index] = true
			count++
		}
	}
	for index := range spans {
		if !selected[index] && count < limit {
			selected[index] = true
			count++
		}
	}
	result := make([]model.DiagnosticSpanSummary, 0, limit)
	for index, span := range spans {
		if selected[index] {
			result = append(result, span)
		}
	}
	return result
}

func isErrorSpanStatus(status string) bool {
	normalized := strings.ToLower(strings.TrimSpace(status))
	if normalized == "" || normalized == "ok" {
		return false
	}
	return true
}

func collectCorrelatedLogs(
	ctx context.Context,
	source DataSource,
	issue model.IssueGroup,
	primaryEvent *model.EventRecord,
	anchorTime time.Time,
	traceBundle *model.TraceBundle,
	activeScrubber *scrubber,
) []model.DiagnosticLogEntry {
	entries := make([]model.DiagnosticLogEntry, 0, defaultTraceLogLimit+defaultSurroundingLogLimit)
	seenKeys := make(map[string]struct{})

	if traceBundle != nil && len(traceBundle.Logs) > 0 {
		traceLogs := traceBundle.Logs
		if len(traceLogs) > defaultTraceLogLimit {
			traceLogs = traceLogs[len(traceLogs)-defaultTraceLogLimit:]
		}
		for _, logRecord := range traceLogs {
			key := logDedupKey(logRecord)
			seenKeys[key] = struct{}{}
			entries = append(entries, toDiagnosticLogEntry(logRecord, "trace", activeScrubber))
		}
	}

	service := strings.TrimSpace(issue.Service)
	var serverID string
	if primaryEvent != nil {
		if service == "" {
			service = strings.TrimSpace(primaryEvent.Service)
		}
		serverID = strings.TrimSpace(primaryEvent.ServerID)
	}

	if service != "" || serverID != "" {
		logPage, err := source.QueryLogs(ctx, model.LogQuery{
			Project:  issue.ProjectID,
			From:     anchorTime.Add(-surroundingLogLookback),
			To:       anchorTime.Add(surroundingLogLookahead),
			Levels:   []string{"warn", "error", "fatal"},
			Service:  service,
			ServerID: serverID,
			Limit:    defaultSurroundingLogLimit,
		})
		if err == nil && logPage != nil {
			for _, logRecord := range logPage.Logs {
				key := logDedupKey(logRecord)
				if _, exists := seenKeys[key]; exists {
					continue
				}
				seenKeys[key] = struct{}{}
				entries = append(entries, toDiagnosticLogEntry(logRecord, "surrounding", activeScrubber))
			}
		}
	}

	slices.SortFunc(entries, func(left, right model.DiagnosticLogEntry) int {
		if cmp := left.Timestamp.Compare(right.Timestamp); cmp != 0 {
			return cmp
		}
		if left.Source != right.Source {
			return strings.Compare(left.Source, right.Source)
		}
		return strings.Compare(left.Body, right.Body)
	})
	return entries
}

func logDedupKey(record model.LogRecord) string {
	if record.ID > 0 {
		return fmt.Sprintf("id:%d:%d", record.Timestamp.UTC().UnixNano(), record.ID)
	}
	return fmt.Sprintf("ts:%d:%s:%s:%s", record.Timestamp.UTC().UnixNano(), record.Level, record.SpanID, record.Body)
}

func toDiagnosticLogEntry(record model.LogRecord, source string, activeScrubber *scrubber) model.DiagnosticLogEntry {
	return model.DiagnosticLogEntry{
		Timestamp:  record.Timestamp.UTC(),
		Level:      activeScrubber.scrubString(record.Level),
		Service:    activeScrubber.scrubString(record.Service),
		ServerID:   activeScrubber.scrubString(record.ServerID),
		TraceID:    record.TraceID,
		SpanID:     record.SpanID,
		Source:     source,
		Body:       activeScrubber.scrubString(record.Body),
		Attributes: activeScrubber.scrubAnyMap(record.Attributes, 0),
	}
}

func collectCorrelatedFeedback(
	ctx context.Context,
	source DataSource,
	issue model.IssueGroup,
	events []model.EventRecord,
	activeScrubber *scrubber,
) []model.DiagnosticFeedbackEntry {
	eventIDs := make([]string, 0, len(events)+1)
	for _, event := range events {
		if event.EventID != "" {
			eventIDs = append(eventIDs, event.EventID)
		}
	}
	if issue.LastEventID != "" {
		eventIDs = append(eventIDs, issue.LastEventID)
	}
	if len(eventIDs) == 0 {
		return []model.DiagnosticFeedbackEntry{}
	}

	records, err := source.QueryFeedbackByEventIDs(ctx, issue.ProjectID, eventIDs, defaultFeedbackLimit)
	if err != nil || len(records) == 0 {
		return []model.DiagnosticFeedbackEntry{}
	}

	entries := make([]model.DiagnosticFeedbackEntry, 0, len(records))
	for _, record := range records {
		entries = append(entries, model.DiagnosticFeedbackEntry{
			ID:                record.ID,
			AssociatedEventID: record.AssociatedEventID,
			Timestamp:         record.Timestamp.UTC(),
			Name:              activeScrubber.scrubString(record.Name),
			Message:           activeScrubber.scrubString(record.Message),
			Release:           activeScrubber.scrubString(record.Release),
			Environment:       activeScrubber.scrubString(record.Environment),
		})
	}
	return entries
}

func collectAttachments(
	ctx context.Context,
	source DataSource,
	events []model.EventRecord,
	activeScrubber *scrubber,
) ([]model.DiagnosticAttachmentEntry, map[int]bool) {
	entries := make([]model.DiagnosticAttachmentEntry, 0)
	redactedIndices := make(map[int]bool)
	seen := make(map[string]struct{})
	inlineExcerptsRead := 0

	for _, event := range events {
		for _, attachment := range event.Attachments {
			if len(entries) >= defaultAttachmentLimit {
				return entries, redactedIndices
			}
			key := attachment.EventID + "\x00" + attachment.Filename
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}

			scrubbedFilename := activeScrubber.scrubString(attachment.Filename)
			entry := model.DiagnosticAttachmentEntry{
				EventID:        attachment.EventID,
				Filename:       scrubbedFilename,
				ContentType:    activeScrubber.scrubString(attachment.ContentType),
				AttachmentType: activeScrubber.scrubString(attachment.AttachmentType),
				SizeBytes:      attachment.SizeBytes,
				SHA256:         attachment.SHA256,
			}

			if inlineExcerptsRead < defaultInlineExcerptLimit && isEligibleTextAttachment(attachment) {
				if _, rawData, err := source.GetAttachment(ctx, attachment.EventID, attachment.Filename); err == nil && len(rawData) > 0 {
					if isValidUTF8Text(rawData) {
						scrubbed := activeScrubber.scrubString(string(rawData))
						excerpt, truncated := truncateUTF8Bytes([]byte(scrubbed), MaxAttachmentExcerptBytes)
						entry.TextExcerpt = excerpt
						entry.ExcerptTruncated = truncated
						inlineExcerptsRead++
					}
				}
			}

			if scrubbedFilename != attachment.Filename {
				redactedIndices[len(entries)] = true
			}
			entries = append(entries, entry)
		}
	}
	return entries, redactedIndices
}

func isEligibleTextAttachment(attachment model.AttachmentMeta) bool {
	if attachment.SizeBytes <= 0 || attachment.SizeBytes > MaxInlineAttachmentFileSize {
		return false
	}
	contentType := strings.ToLower(strings.TrimSpace(attachment.ContentType))
	if semicolon := strings.IndexByte(contentType, ';'); semicolon >= 0 {
		contentType = strings.TrimSpace(contentType[:semicolon])
	}
	if strings.HasPrefix(contentType, "text/") {
		return true
	}
	switch contentType {
	case "application/json", "application/xml", "application/yaml", "application/x-yaml",
		"application/toml", "application/javascript", "application/x-ndjson":
		return true
	}

	switch strings.ToLower(filepath.Ext(attachment.Filename)) {
	case ".txt", ".log", ".json", ".yaml", ".yml", ".xml", ".csv", ".md",
		".ini", ".cfg", ".conf", ".toml", ".stacktrace", ".crash", ".ndjson":
		return true
	}
	return false
}

func isValidUTF8Text(data []byte) bool {
	if bytes.IndexByte(data, 0) >= 0 {
		return false
	}
	return utf8.Valid(data)
}

func truncateUTF8Bytes(data []byte, maxBytes int) (string, bool) {
	if len(data) <= maxBytes {
		return string(data), false
	}
	limit := maxBytes
	for limit > 0 && !utf8.RuneStart(data[limit]) {
		limit--
	}
	return string(data[:limit]), true
}

func collectReleaseHealth(
	ctx context.Context,
	source DataSource,
	issue model.IssueGroup,
	windowStart time.Time,
	windowEnd time.Time,
	activeScrubber *scrubber,
) *model.DiagnosticReleaseHealth {
	release := strings.TrimSpace(issue.LastRelease)
	if release == "" {
		return nil
	}

	environment := strings.TrimSpace(issue.LastEnv)
	rollups, err := source.QuerySessions(ctx, model.SessionQuery{
		Project:     issue.ProjectID,
		From:        windowStart,
		To:          windowEnd,
		Release:     release,
		Environment: environment,
	})
	if err != nil {
		return nil
	}
	if len(rollups) == 0 && environment != "" {
		environment = ""
		rollups, err = source.QuerySessions(ctx, model.SessionQuery{
			Project: issue.ProjectID,
			From:    windowStart,
			To:      windowEnd,
			Release: release,
		})
		if err != nil {
			return nil
		}
	}
	if len(rollups) == 0 {
		return nil
	}

	health := &model.DiagnosticReleaseHealth{
		Release:     activeScrubber.scrubString(release),
		Environment: activeScrubber.scrubString(environment),
		WindowHours: hourlyWindowHours,
	}
	for _, rollup := range rollups {
		health.TotalSessions += rollup.Total
		health.OKSessions += rollup.OK
		health.ErroredSessions += rollup.Errored
		health.CrashedSessions += rollup.Crashed
		health.AbnormalSessions += rollup.Abnormal
	}
	if health.TotalSessions > 0 {
		health.CrashFreeRate = float64(health.TotalSessions-health.CrashedSessions) / float64(health.TotalSessions)
	} else {
		health.CrashFreeRate = 1.0
	}
	return health
}

func buildFollowUpCommands(
	rawIssue model.IssueGroup,
	scrubbedIssue model.IssueGroup,
	projectSlug string,
	primaryRawEvent *model.EventRecord,
	primaryScrubbedEvent *model.DiagnosticEventSummary,
	traceID string,
	hasTrace bool,
	anchorTime time.Time,
	attachments []model.DiagnosticAttachmentEntry,
	redactedAttachmentFilenames map[int]bool,
	activeScrubber *scrubber,
) []string {
	commands := []string{
		formatPositionalCommand("observe issues get", scrubbedIssue.GroupID),
	}

	if primaryRawEvent != nil && primaryRawEvent.EventID != "" {
		commands = append(commands, formatPositionalCommand("observe events get", primaryRawEvent.EventID))
	}

	if traceID != "" && hasTrace {
		commands = append(commands,
			formatPositionalCommand("observe traces get", traceID),
			"observe logs query "+formatFlagArg("--trace", traceID),
		)
	}

	projectArg := projectSlug
	if projectArg == "" {
		projectArg = activeScrubber.scrubString(rawIssue.ProjectID)
	}

	logParts := []string{"observe logs query"}
	if projectArg != "" && !strings.Contains(projectArg, redactedPlaceholder) {
		logParts = append(logParts, formatFlagArg("--project", projectArg))
	}

	rawService := strings.TrimSpace(rawIssue.Service)
	scrubbedService := strings.TrimSpace(scrubbedIssue.Service)
	var rawServerID, scrubbedServerID string
	if primaryRawEvent != nil {
		if rawService == "" {
			rawService = strings.TrimSpace(primaryRawEvent.Service)
			if primaryScrubbedEvent != nil {
				scrubbedService = strings.TrimSpace(primaryScrubbedEvent.Service)
			}
		}
		rawServerID = strings.TrimSpace(primaryRawEvent.ServerID)
		if primaryScrubbedEvent != nil {
			scrubbedServerID = strings.TrimSpace(primaryScrubbedEvent.ServerID)
		}
	}
	if rawService != "" && scrubbedService == rawService {
		logParts = append(logParts, formatFlagArg("--service", scrubbedService))
	}
	if rawServerID != "" && scrubbedServerID == rawServerID {
		logParts = append(logParts, formatFlagArg("--server", scrubbedServerID))
	}
	logParts = append(
		logParts,
		"--level", "warn,error",
		"--from", shellQuote(anchorTime.Add(-surroundingLogLookback).UTC().Format(time.RFC3339)),
		"--to", shellQuote(anchorTime.Add(surroundingLogLookahead).UTC().Format(time.RFC3339)),
	)
	commands = append(commands, strings.Join(logParts, " "))

	for index, attachment := range attachments {
		if redactedAttachmentFilenames[index] {
			continue
		}
		commands = append(commands, fmt.Sprintf(
			"observe events attachment -- %s %s",
			shellQuote(attachment.EventID),
			shellQuote(attachment.Filename),
		))
		break
	}

	rawRelease := strings.TrimSpace(rawIssue.LastRelease)
	scrubbedRelease := strings.TrimSpace(scrubbedIssue.LastRelease)
	if rawRelease != "" && scrubbedRelease == rawRelease {
		sessionParts := []string{"observe sessions list"}
		if projectArg != "" && !strings.Contains(projectArg, redactedPlaceholder) {
			sessionParts = append(sessionParts, formatFlagArg("--project", projectArg))
		}
		sessionParts = append(sessionParts, formatFlagArg("--release", scrubbedRelease))
		commands = append(commands, strings.Join(sessionParts, " "))
	}

	return commands
}

func formatPositionalCommand(prefix, arg string) string {
	if strings.HasPrefix(arg, "-") {
		return prefix + " -- " + shellQuote(arg)
	}
	return prefix + " " + shellQuote(arg)
}

func formatFlagArg(flagName, value string) string {
	if strings.HasPrefix(value, "-") {
		return flagName + "=" + shellQuote(value)
	}
	return flagName + " " + shellQuote(value)
}

func shellQuote(value string) string {
	if value == "" {
		return "''"
	}
	safe := true
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.' || r == '/' || r == ':' || r == '+' || r == '=' || r == '@' {
			continue
		}
		safe = false
		break
	}
	if safe {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func stringFromAny(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	default:
		return ""
	}
}

func floatTimestampFromAny(value any) float64 {
	switch typed := value.(type) {
	case json.Number:
		if parsed, err := typed.Float64(); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
			if parsed > 1e12 {
				return parsed / 1000
			}
			return parsed
		}
	case float64:
		if !math.IsNaN(typed) && !math.IsInf(typed, 0) {
			if typed > 1e12 {
				return typed / 1000
			}
			return typed
		}
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return 0
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
			if parsed, err := time.Parse(layout, trimmed); err == nil {
				return float64(parsed.UTC().UnixNano()) / 1e9
			}
		}
		if parsed, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
			if parsed > 1e12 {
				return parsed / 1000
			}
			return parsed
		}
	}
	return 0
}

func formatAnyTimestamp(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		if parsed, err := typed.Float64(); err == nil && parsed > 0 {
			if parsed > 1e12 {
				parsed /= 1000
			}
			sec, frac := math.Modf(parsed)
			return time.Unix(int64(sec), int64(math.Round(frac*1e9))).UTC().Format(time.RFC3339)
		}
	case float64:
		if typed > 0 && !math.IsNaN(typed) && !math.IsInf(typed, 0) {
			if typed > 1e12 {
				typed /= 1000
			}
			sec, frac := math.Modf(typed)
			return time.Unix(int64(sec), int64(math.Round(frac*1e9))).UTC().Format(time.RFC3339)
		}
	}
	return ""
}

func stringSliceFromAny(value any) []string {
	rawList, ok := value.([]any)
	if !ok || len(rawList) == 0 {
		return nil
	}
	lines := make([]string, 0, len(rawList))
	for _, entry := range rawList {
		if str, ok := entry.(string); ok {
			lines = append(lines, str)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return lines
}

func roundMs(milliseconds float64) float64 {
	if math.IsNaN(milliseconds) || math.IsInf(milliseconds, 0) {
		return 0
	}
	return math.Round(milliseconds*100) / 100
}
