// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package alerts

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/model"
)

const (
	defaultAPNsTokenRefreshInterval = 45 * time.Minute
	defaultAPNsQueueSize            = 256
	defaultAPNsRequestTimeout       = 10 * time.Second
	defaultAPNsFanoutConcurrency    = 8
	defaultAPNsPayloadWindow        = 15 * time.Minute
	maxAPNsPayloadBytes             = 4096
	maxAPNsErrorBodyBytes           = 4096

	apnsPushTypeAlert      = "alert"
	apnsPriorityImmediate  = "10"
	apnsPriorityBackground = "5"

	apnsReasonBadDeviceToken         = "BadDeviceToken"
	apnsReasonDeviceTokenNotForTopic = "DeviceTokenNotForTopic"
	apnsReasonExpiredProviderToken   = "ExpiredProviderToken"
	apnsReasonInvalidProviderToken   = "InvalidProviderToken"
)

var (
	// ErrAPNsNotifierClosed is returned when Notify is invoked after Close has started.
	ErrAPNsNotifierClosed = errors.New("apns notifier is closed")
	// ErrAPNsQueueFull is returned when the asynchronous APNs delivery queue is at capacity.
	ErrAPNsQueueFull = errors.New("apns notification queue is full")
)

// PushTargetStore provides active enrolled push targets and clears stale or mismatched tokens.
type PushTargetStore interface {
	ListActivePushTargets(ctx context.Context) ([]model.PushTarget, error)
	ClearDevicePushTokenIfMatch(ctx context.Context, deviceID, pushToken, environment, platform string) error
}

// APNsOption configures optional dependencies for an APNsNotifier.
type APNsOption func(*APNsNotifier)

// WithAPNsStore attaches the PushTargetStore queried during notification fan-out.
func WithAPNsStore(store PushTargetStore) APNsOption {
	return func(notifier *APNsNotifier) {
		if store != nil {
			notifier.store = store
		}
	}
}

// WithAPNsLogger attaches a structured logger to the APNsNotifier.
func WithAPNsLogger(logger *slog.Logger) APNsOption {
	return func(notifier *APNsNotifier) {
		if logger != nil {
			notifier.logger = logger
		}
	}
}

// WithAPNsHTTPClient overrides the HTTP client used to dispatch APNs HTTP/2 requests.
func WithAPNsHTTPClient(httpClient *http.Client) APNsOption {
	return func(notifier *APNsNotifier) {
		if httpClient != nil {
			notifier.httpClient = httpClient
		}
	}
}

// WithAPNsClock overrides the clock used for JWT issuance and refresh decisions.
func WithAPNsClock(clock func() time.Time) APNsOption {
	return func(notifier *APNsNotifier) {
		if clock != nil {
			notifier.clock = clock
		}
	}
}

// WithAPNsQueueSize overrides the bounded async queue capacity.
func WithAPNsQueueSize(queueSize int) APNsOption {
	return func(notifier *APNsNotifier) {
		if queueSize > 0 {
			notifier.queueSize = queueSize
		}
	}
}

// APNsNotifier delivers alert transition notifications asynchronously over HTTP/2 to APNs.
type APNsNotifier struct {
	keyID              string
	teamID             string
	topics             map[string]string
	signingKey         *ecdsa.PrivateKey
	productionEndpoint string
	sandboxEndpoint    string
	httpClient         *http.Client
	clock              func() time.Time
	tokenRefreshWindow time.Duration
	queueSize          int

	mu       sync.Mutex
	store    PushTargetStore
	logger   *slog.Logger
	started  bool
	closed   bool
	queue    chan Notification
	cancel   context.CancelFunc
	workerWG sync.WaitGroup

	tokenMu       sync.Mutex
	cachedToken   string
	tokenIssuedAt time.Time
}

// NewAPNsNotifier validates configuration and constructs an APNsNotifier.
func NewAPNsNotifier(notifierConfig config.NotifierConfig, options ...APNsOption) (*APNsNotifier, error) {
	settings, err := config.ResolveAPNsSettings(notifierConfig, os.Getenv)
	if err != nil {
		return nil, err
	}

	transport := &http.Transport{
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}

	notifier := &APNsNotifier{
		keyID:              settings.KeyID,
		teamID:             settings.TeamID,
		topics:             maps.Clone(settings.Topics),
		signingKey:         settings.SigningKey,
		productionEndpoint: settings.ProductionEndpoint,
		sandboxEndpoint:    settings.SandboxEndpoint,
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   defaultAPNsRequestTimeout,
		},
		clock:              func() time.Time { return time.Now().UTC() },
		tokenRefreshWindow: defaultAPNsTokenRefreshInterval,
		queueSize:          defaultAPNsQueueSize,
	}

	for _, option := range options {
		if option != nil {
			option(notifier)
		}
	}

	return notifier, nil
}

// BindDependencies fills in a missing PushTargetStore or logger after construction.
func (n *APNsNotifier) BindDependencies(store PushTargetStore, logger *slog.Logger) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.store == nil && store != nil {
		n.store = store
	}
	if n.logger == nil && logger != nil {
		n.logger = logger
	}
}

// Notify enqueues an alert notification for non-blocking background APNs delivery.
func (n *APNsNotifier) Notify(ctx context.Context, event Notification) error {
	if n == nil {
		return errors.New("apns notifier is nil")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	cloned := cloneNotification(event)

	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return ErrAPNsNotifierClosed
	}
	if !n.started {
		workerContext, cancel := context.WithCancel(context.Background())
		n.cancel = cancel
		n.queue = make(chan Notification, n.queueSize)
		n.started = true
		n.workerWG.Add(1)
		go n.workerLoop(workerContext)
	}

	select {
	case n.queue <- cloned:
		n.mu.Unlock()
		return nil
	default:
		logger := n.logger
		n.mu.Unlock()
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn("apns notification queue is full; dropping alert notification",
			"rule_id", event.RuleID,
			"destination", event.Destination,
			"transition", event.Transition,
		)
		return ErrAPNsQueueFull
	}
}

// Close stops accepting new notifications and drains queued deliveries until ctx expires.
func (n *APNsNotifier) Close(ctx context.Context) error {
	if n == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return nil
	}
	n.closed = true
	started := n.started
	if started {
		close(n.queue)
	}
	cancel := n.cancel
	n.mu.Unlock()

	if !started {
		return nil
	}

	done := make(chan struct{})
	go func() {
		n.workerWG.Wait()
		close(done)
	}()

	select {
	case <-done:
		if cancel != nil {
			cancel()
		}
		return nil
	case <-ctx.Done():
		if cancel != nil {
			cancel()
		}
		<-done
		return ctx.Err()
	}
}

func (n *APNsNotifier) workerLoop(ctx context.Context) {
	defer n.workerWG.Done()
	for event := range n.queue {
		if ctx.Err() != nil {
			return
		}
		n.deliverNotification(ctx, event)
	}
}

func (n *APNsNotifier) deliverNotification(ctx context.Context, event Notification) {
	n.mu.Lock()
	store := n.store
	logger := n.logger
	n.mu.Unlock()

	if logger == nil {
		logger = slog.Default()
	}
	if store == nil {
		logger.Warn("apns notifier has no push target store; skipping delivery",
			"rule_id", event.RuleID,
			"destination", event.Destination,
		)
		return
	}

	targets, err := store.ListActivePushTargets(ctx)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			logger.Error("apns failed to list active push targets",
				"rule_id", event.RuleID,
				"destination", event.Destination,
				"error", err,
			)
		}
		return
	}
	if len(targets) == 0 {
		return
	}

	payload, priority, err := n.buildPayload(event)
	if err != nil {
		logger.Error("apns failed to build notification payload",
			"rule_id", event.RuleID,
			"destination", event.Destination,
			"error", err,
		)
		return
	}

	jwtToken, err := n.bearerToken()
	if err != nil {
		logger.Error("apns failed to sign provider jwt",
			"rule_id", event.RuleID,
			"destination", event.Destination,
			"error", err,
		)
		return
	}

	if len(targets) == 1 {
		n.deliverToTarget(ctx, store, logger, event, targets[0], payload, priority, jwtToken)
		return
	}

	concurrency := min(len(targets), defaultAPNsFanoutConcurrency)
	semaphore := make(chan struct{}, concurrency)
	var waitGroup sync.WaitGroup

	for _, target := range targets {
		select {
		case semaphore <- struct{}{}:
		case <-ctx.Done():
			waitGroup.Wait()
			return
		}
		waitGroup.Add(1)
		go func(pushTarget model.PushTarget) {
			defer waitGroup.Done()
			defer func() { <-semaphore }()
			n.deliverToTarget(ctx, store, logger, event, pushTarget, payload, priority, jwtToken)
		}(target)
	}
	waitGroup.Wait()
}

func (n *APNsNotifier) deliverToTarget(
	ctx context.Context,
	store PushTargetStore,
	logger *slog.Logger,
	event Notification,
	target model.PushTarget,
	payload []byte,
	priority string,
	jwtToken string,
) {
	endpoint, ok := n.endpointForEnvironment(target.PushEnvironment)
	if !ok {
		logger.Warn("apns skipping push target with unsupported environment",
			"device_id", target.DeviceID,
			"platform", target.PushPlatform,
			"environment", target.PushEnvironment,
			"rule_id", event.RuleID,
			"destination", event.Destination,
		)
		return
	}

	if target.PushToken == "" {
		return
	}

	topic, ok := n.topicForPlatform(target.PushPlatform)
	if !ok {
		logger.Warn("apns skipping push target with unresolvable platform topic",
			"device_id", target.DeviceID,
			"platform", target.PushPlatform,
			"environment", target.PushEnvironment,
			"rule_id", event.RuleID,
			"destination", event.Destination,
		)
		return
	}

	requestTimeout := defaultAPNsRequestTimeout
	if n.httpClient != nil && n.httpClient.Timeout > 0 {
		requestTimeout = n.httpClient.Timeout
	}
	requestContext, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	requestURL := strings.TrimRight(endpoint, "/") + "/3/device/" + url.PathEscape(target.PushToken)
	request, err := http.NewRequestWithContext(requestContext, http.MethodPost, requestURL, bytes.NewReader(payload))
	if err != nil {
		logger.Error("apns failed to create push request",
			"device_id", target.DeviceID,
			"platform", target.PushPlatform,
			"topic", topic,
			"environment", target.PushEnvironment,
			"rule_id", event.RuleID,
			"error", err,
		)
		return
	}

	request.Header.Set("authorization", "bearer "+jwtToken)
	request.Header.Set("apns-topic", topic)
	request.Header.Set("apns-push-type", apnsPushTypeAlert)
	request.Header.Set("apns-priority", priority)
	request.Header.Set("content-type", "application/json")

	response, err := n.httpClient.Do(request)
	if err != nil {
		if errors.Is(err, context.Canceled) && ctx.Err() != nil {
			return
		}
		logger.Error("apns request failed",
			"device_id", target.DeviceID,
			"platform", target.PushPlatform,
			"topic", topic,
			"environment", target.PushEnvironment,
			"rule_id", event.RuleID,
			"destination", event.Destination,
			"error", sanitizeHTTPClientError(err),
		)
		return
	}
	defer func() { _ = response.Body.Close() }()

	bodyBytes, _ := io.ReadAll(io.LimitReader(response.Body, maxAPNsErrorBodyBytes))
	if response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices {
		return
	}

	reason := parseAPNsErrorReason(bodyBytes)
	isTopicMismatch := response.StatusCode == http.StatusBadRequest && reason == apnsReasonDeviceTokenNotForTopic
	isStaleToken := response.StatusCode == http.StatusGone ||
		(response.StatusCode == http.StatusBadRequest && reason == apnsReasonBadDeviceToken)

	if isTopicMismatch || isStaleToken {
		failureKind := "stale_token"
		if isTopicMismatch {
			failureKind = "topic_mismatch"
		}
		if clearErr := store.ClearDevicePushTokenIfMatch(ctx, target.DeviceID, target.PushToken, target.PushEnvironment, target.PushPlatform); clearErr != nil {
			if !errors.Is(clearErr, context.Canceled) {
				message := "apns failed to clear stale device push token"
				if isTopicMismatch {
					message = "apns failed to clear device push token after topic mismatch"
				}
				logger.Error(message,
					"device_id", target.DeviceID,
					"platform", target.PushPlatform,
					"topic", topic,
					"environment", target.PushEnvironment,
					"status", response.StatusCode,
					"reason", reason,
					"failure_kind", failureKind,
					"rule_id", event.RuleID,
					"destination", event.Destination,
					"error", clearErr,
				)
			}
			return
		}
		if isTopicMismatch {
			logger.Warn("apns cleared device push token due to topic mismatch; verify configured apns topic for device platform",
				"device_id", target.DeviceID,
				"platform", target.PushPlatform,
				"topic", topic,
				"environment", target.PushEnvironment,
				"status", response.StatusCode,
				"reason", reason,
				"failure_kind", failureKind,
				"rule_id", event.RuleID,
				"destination", event.Destination,
			)
			return
		}
		logger.Info("apns cleared stale device push token",
			"device_id", target.DeviceID,
			"platform", target.PushPlatform,
			"topic", topic,
			"environment", target.PushEnvironment,
			"status", response.StatusCode,
			"reason", reason,
			"failure_kind", failureKind,
			"rule_id", event.RuleID,
			"destination", event.Destination,
		)
		return
	}

	if response.StatusCode == http.StatusForbidden ||
		reason == apnsReasonExpiredProviderToken ||
		reason == apnsReasonInvalidProviderToken {
		n.invalidateToken(jwtToken)
	}

	logger.Warn("apns rejected push notification",
		"device_id", target.DeviceID,
		"platform", target.PushPlatform,
		"topic", topic,
		"environment", target.PushEnvironment,
		"status", response.StatusCode,
		"reason", reason,
		"rule_id", event.RuleID,
		"destination", event.Destination,
	)
}

func (n *APNsNotifier) topicForPlatform(platform string) (string, bool) {
	if len(n.topics) == 0 {
		return "", false
	}
	if platform == "" {
		// Pre-upgrade device rows predate the push_platform column and resolve
		// only to the configured iOS default topic (never to another platform).
		topic, ok := n.topics[config.PushPlatformIOS]
		return topic, ok && topic != ""
	}
	if !config.IsValidPushPlatform(platform) {
		return "", false
	}
	topic, ok := n.topics[platform]
	return topic, ok && topic != ""
}

func (n *APNsNotifier) endpointForEnvironment(environment string) (string, bool) {
	switch environment {
	case model.PushEnvironmentSandbox:
		return n.sandboxEndpoint, true
	case model.PushEnvironmentProduction:
		return n.productionEndpoint, true
	default:
		return "", false
	}
}

func (n *APNsNotifier) bearerToken() (string, error) {
	n.tokenMu.Lock()
	defer n.tokenMu.Unlock()

	now := n.clock().UTC()
	if n.cachedToken != "" &&
		!n.tokenIssuedAt.IsZero() &&
		!now.Before(n.tokenIssuedAt) &&
		now.Sub(n.tokenIssuedAt) < n.tokenRefreshWindow {
		return n.cachedToken, nil
	}

	headerBytes, err := json.Marshal(apnsJWTHeader{
		Algorithm: "ES256",
		KeyID:     n.keyID,
	})
	if err != nil {
		return "", fmt.Errorf("marshal apns jwt header: %w", err)
	}

	claimsBytes, err := json.Marshal(apnsJWTClaims{
		Issuer:   n.teamID,
		IssuedAt: now.Unix(),
	})
	if err != nil {
		return "", fmt.Errorf("marshal apns jwt claims: %w", err)
	}

	signingInput := base64.RawURLEncoding.EncodeToString(headerBytes) +
		"." +
		base64.RawURLEncoding.EncodeToString(claimsBytes)

	digest := sha256.Sum256([]byte(signingInput))
	rValue, sValue, err := ecdsa.Sign(rand.Reader, n.signingKey, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign apns jwt: %w", err)
	}

	signature := make([]byte, 64)
	rValue.FillBytes(signature[:32])
	sValue.FillBytes(signature[32:])

	token := signingInput + "." + base64.RawURLEncoding.EncodeToString(signature)
	n.cachedToken = token
	n.tokenIssuedAt = now
	return token, nil
}

func (n *APNsNotifier) invalidateToken(failedToken string) {
	n.tokenMu.Lock()
	defer n.tokenMu.Unlock()
	if n.cachedToken == failedToken {
		n.cachedToken = ""
		n.tokenIssuedAt = time.Time{}
	}
}

func (n *APNsNotifier) buildPayload(event Notification) ([]byte, string, error) {
	now := n.clock().UTC()
	transition := strings.ToLower(strings.TrimSpace(event.Transition))
	if transition == "" {
		transition = TransitionFiring
	}
	severity := strings.ToLower(strings.TrimSpace(event.Severity))
	if severity == "" {
		severity = "info"
	}

	priority := apnsPriorityImmediate
	if transition == TransitionResolved {
		priority = apnsPriorityBackground
	}

	timestamp := event.Timestamp.UTC()
	if event.Timestamp.IsZero() {
		timestamp = now
	}
	firedAt := event.FiredAt.UTC()
	if event.FiredAt.IsZero() {
		firedAt = timestamp
	}
	windowTo := event.WindowTo.UTC()
	if event.WindowTo.IsZero() {
		windowTo = timestamp
	}
	windowFrom := event.WindowFrom.UTC()
	if event.WindowFrom.IsZero() {
		windowFrom = windowTo.Add(-defaultAPNsPayloadWindow)
	}
	if windowFrom.After(windowTo) {
		windowFrom = windowTo
	}

	payload := apnsPayload{
		APS: apnsAPS{
			Alert: apnsAlert{
				Title: apnsAlertTitle(transition, severity, event.RuleID),
				Body:  apnsAlertBody(event, transition),
			},
			Sound: "default",
		},
		Observe: apnsObserve{
			RuleID:     event.RuleID,
			RuleName:   apnsRuleName(event.RuleID),
			State:      transition,
			Severity:   severity,
			Project:    event.Project,
			GroupKey:   event.GroupKey,
			Value:      sanitizeFloatPointer(event.ObservedValue),
			Threshold:  sanitizeFloatPointer(event.Threshold),
			Operator:   event.Operator,
			FiredAt:    firedAt.Format(time.RFC3339),
			WindowFrom: windowFrom.Format(time.RFC3339),
			WindowTo:   windowTo.Format(time.RFC3339),
		},
	}

	encoded, err := marshalBoundedAPNsPayload(&payload)
	if err != nil {
		return nil, "", err
	}
	return encoded, priority, nil
}

type apnsJWTHeader struct {
	Algorithm string `json:"alg"`
	KeyID     string `json:"kid"`
}

type apnsJWTClaims struct {
	Issuer   string `json:"iss"`
	IssuedAt int64  `json:"iat"`
}

type apnsPayload struct {
	APS     apnsAPS     `json:"aps"`
	Observe apnsObserve `json:"observe"`
}

type apnsAPS struct {
	Alert apnsAlert `json:"alert"`
	Sound string    `json:"sound"`
}

type apnsAlert struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

type apnsObserve struct {
	RuleID     string   `json:"rule_id"`
	RuleName   string   `json:"rule_name"`
	State      string   `json:"state"`
	Severity   string   `json:"severity,omitempty"`
	Project    string   `json:"project,omitempty"`
	GroupKey   string   `json:"group_key,omitempty"`
	Value      *float64 `json:"value,omitempty"`
	Threshold  *float64 `json:"threshold,omitempty"`
	Operator   string   `json:"operator,omitempty"`
	FiredAt    string   `json:"fired_at"`
	WindowFrom string   `json:"window_from"`
	WindowTo   string   `json:"window_to"`
}

type apnsErrorResponse struct {
	Reason string `json:"reason"`
}

func parseAPNsErrorReason(body []byte) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return ""
	}
	var parsed apnsErrorResponse
	if err := json.Unmarshal(trimmed, &parsed); err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Reason)
}

func apnsAlertTitle(transition, severity, ruleID string) string {
	if strings.TrimSpace(ruleID) == "" {
		switch transition {
		case TransitionResolved:
			return "[RESOLVED] Alert"
		case TransitionTest:
			return "[TEST] Alert"
		default:
			return fmt.Sprintf("[%s] FIRING", strings.ToUpper(severity))
		}
	}
	return embedTitle(transition, severity, ruleID)
}

func apnsAlertBody(event Notification, transition string) string {
	summary := strings.TrimSpace(event.Summary)
	if summary != "" {
		if event.Project != "" && !strings.Contains(summary, event.Project) {
			return event.Project + ": " + summary
		}
		return summary
	}

	var parts []string
	if event.Project != "" {
		parts = append(parts, event.Project)
	}
	if event.GroupKey != "" {
		parts = append(parts, event.GroupKey)
	}
	if valueSummary := formatValueVsThreshold(event.ObservedValue, event.Operator, event.Threshold); valueSummary != "" {
		parts = append(parts, valueSummary)
	}
	if len(parts) > 0 {
		return strings.Join(parts, " · ")
	}

	switch transition {
	case TransitionResolved:
		return "Alert rule returned to normal"
	case TransitionTest:
		return "Test alert notification"
	default:
		return "Alert rule is firing"
	}
}

func apnsRuleName(ruleID string) string {
	if _, name, hasSlash := strings.Cut(ruleID, "/"); hasSlash && name != "" {
		return name
	}
	return ruleID
}

func marshalBoundedAPNsPayload(payload *apnsPayload) ([]byte, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal apns payload: %w", err)
	}
	if len(encoded) <= maxAPNsPayloadBytes {
		return encoded, nil
	}

	excess := len(encoded) - maxAPNsPayloadBytes
	if len(payload.APS.Alert.Body) > 0 {
		targetBytes := max(len(payload.APS.Alert.Body)-excess-32, 0)
		payload.APS.Alert.Body = truncateUTF8WithEllipsis(payload.APS.Alert.Body, targetBytes)
		encoded, err = json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("marshal apns payload: %w", err)
		}
		if len(encoded) <= maxAPNsPayloadBytes {
			return encoded, nil
		}
	}

	if len(payload.APS.Alert.Title) > 0 {
		excess = len(encoded) - maxAPNsPayloadBytes
		targetBytes := max(len(payload.APS.Alert.Title)-excess-32, 0)
		payload.APS.Alert.Title = truncateUTF8WithEllipsis(payload.APS.Alert.Title, targetBytes)
		encoded, err = json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("marshal apns payload: %w", err)
		}
	}
	return encoded, nil
}

func truncateUTF8WithEllipsis(value string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(value) <= maxBytes {
		return value
	}
	const ellipsis = "..."
	if maxBytes <= len(ellipsis) {
		return ""
	}
	limit := maxBytes - len(ellipsis)
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return strings.TrimSpace(value[:limit]) + ellipsis
}

func sanitizeFloatPointer(value *float64) *float64 {
	if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) {
		return nil
	}
	return new(*value)
}

func cloneNotification(event Notification) Notification {
	cloned := event
	cloned.ObservedValue = cloneFloatPtr(event.ObservedValue)
	cloned.Threshold = cloneFloatPtr(event.Threshold)
	return cloned
}

func sanitizeHTTPClientError(err error) string {
	if urlError, ok := errors.AsType[*url.Error](err); ok && urlError.Err != nil {
		return urlError.Op + ": " + urlError.Err.Error()
	}
	return err.Error()
}
