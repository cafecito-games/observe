// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cafecito-games/observe/sdk/go/dashboard"
	"github.com/cafecito-games/observe/server/internal/config"
	"github.com/cafecito-games/observe/server/internal/dashboardstore"
	"github.com/cafecito-games/observe/server/internal/model"
)

func doDashboardHTTP(
	t *testing.T,
	handler http.Handler,
	method string,
	target string,
	token string,
	contentType string,
	body []byte,
) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	} else if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func makeDashboardEnvelope(t *testing.T, revision *int64, docJSON string) []byte {
	t.Helper()
	payload := struct {
		Revision *int64          `json:"revision,omitempty"`
		Document json.RawMessage `json:"document"`
	}{
		Revision: revision,
		Document: json.RawMessage(docJSON),
	}
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	return raw
}

type failingWriteMetaDB struct {
	delegate dashboardstore.MetaDB
	failErr  error
}

func (f failingWriteMetaDB) MetaReadDB() *sql.DB {
	return f.delegate.MetaReadDB()
}

func (f failingWriteMetaDB) WithMetaWriteTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	return f.delegate.WithMetaWriteTx(ctx, func(tx *sql.Tx) error {
		if err := fn(tx); err != nil {
			return err
		}
		return f.failErr
	})
}

func TestDashboardCRUDLifecycleDiffAndDryRun(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, store := startTestServer(t, cfg)
	handler := srv.queryHandler()

	// Query-only: Ingest handler must not serve /v1/dashboards.
	ingestRec := doDashboardHTTP(t, srv.ingestHandler(), http.MethodGet, "/v1/dashboards", cfg.Server.QueryToken, "", nil)
	assert.Equal(t, http.StatusNotFound, ingestRec.Code)

	// Empty list returns [] rather than null.
	listRec := doDashboardHTTP(t, handler, http.MethodGet, "/v1/dashboards", cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, listRec.Code, listRec.Body.String())
	assert.JSONEq(t, `{"dashboards":[]}`, listRec.Body.String())

	v1Doc := `{
		"version": 1,
		"dashboard": "checkout-health",
		"title": "Checkout Health",
		"project": "game-server",
		"sections": [
			{
				"id": "overview",
				"title": "Overview",
				"rows": [
					{
						"height": "compact",
						"widgets": [
							{"type": "note", "title": "Intro", "markdown": "Initial"},
							{"type": "alert_status", "title": "Alerts"}
						]
					}
				]
			},
			{
				"id": "legacy",
				"title": "Legacy",
				"rows": [
					{
						"height": "medium",
						"widgets": [
							{"type": "issue_list", "title": "Old Issues"}
						]
					}
				]
			}
		]
	}`

	// Dry-run create previews diff and revision 1 without persisting.
	dryCreateRec := doDashboardHTTP(
		t, handler, http.MethodPut, "/v1/dashboards/checkout-health?dry_run=true",
		cfg.Server.AdminToken, "application/json", makeDashboardEnvelope(t, nil, v1Doc),
	)
	require.Equal(t, http.StatusOK, dryCreateRec.Code, dryCreateRec.Body.String())
	var dryCreateResp dashboardPutResponse
	require.NoError(t, json.Unmarshal(dryCreateRec.Body.Bytes(), &dryCreateResp))
	assert.True(t, dryCreateResp.DryRun)
	assert.Equal(t, int64(1), dryCreateResp.Revision)
	assert.Equal(t, []string{"legacy", "overview"}, dryCreateResp.Diff.SectionsAdded)
	assert.Len(t, dryCreateResp.Diff.WidgetsAdded, 3)

	getMissingRec := doDashboardHTTP(t, handler, http.MethodGet, "/v1/dashboards/checkout-health", cfg.Server.QueryToken, "", nil)
	assert.Equal(t, http.StatusNotFound, getMissingRec.Code)

	// Real create persists revision 1 with updated_by="admin".
	createRec := doDashboardHTTP(
		t, handler, http.MethodPut, "/v1/dashboards/checkout-health",
		cfg.Server.AdminToken, "application/json", makeDashboardEnvelope(t, nil, v1Doc),
	)
	require.Equal(t, http.StatusOK, createRec.Code, createRec.Body.String())
	var createResp dashboardPutResponse
	require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &createResp))
	assert.False(t, createResp.DryRun)
	assert.Equal(t, int64(1), createResp.Revision)
	assert.Equal(t, "admin", createResp.UpdatedBy)

	// GET returns the stored record with revision 1 and document.
	getRec := doDashboardHTTP(t, handler, http.MethodGet, "/v1/dashboards/checkout-health", cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, getRec.Code, getRec.Body.String())
	var gotRecord dashboardRecord
	require.NoError(t, json.Unmarshal(getRec.Body.Bytes(), &gotRecord))
	assert.Equal(t, "checkout-health", gotRecord.Name)
	assert.Equal(t, int64(1), gotRecord.Revision)
	assert.Equal(t, "admin", gotRecord.UpdatedBy)
	assert.Equal(t, "Checkout Health", gotRecord.Document.Title)

	// LIST returns summary (with widget_count=3) and no full document body.
	listRec = doDashboardHTTP(t, handler, http.MethodGet, "/v1/dashboards", cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, listRec.Code)
	assert.NotContains(t, listRec.Body.String(), `"sections"`)
	var listResp dashboardListResponse
	require.NoError(t, json.Unmarshal(listRec.Body.Bytes(), &listResp))
	require.Len(t, listResp.Dashboards, 1)
	assert.Equal(t, "checkout-health", listResp.Dashboards[0].Name)
	assert.Equal(t, "Checkout Health", listResp.Dashboards[0].Title)
	assert.Equal(t, "game-server", listResp.Dashboards[0].Project)
	assert.Equal(t, int64(1), listResp.Dashboards[0].Revision)
	assert.Equal(t, "admin", listResp.Dashboards[0].UpdatedBy)
	assert.Equal(t, 3, listResp.Dashboards[0].WidgetCount)

	// Enroll a device to verify device identity in updated_by and diff computation on update.
	device := enrollDeviceWithGrants(t, store, "Wall iPad", []string{model.DeviceGrantQuery})
	rev1 := int64(1)
	v2Doc := `{
		"version": 1,
		"dashboard": "checkout-health",
		"title": "Checkout Health",
		"project": "game-server",
		"sections": [
			{
				"id": "overview",
				"title": "Overview",
				"rows": [
					{
						"height": "compact",
						"widgets": [
							{"type": "note", "title": "Intro", "markdown": "Updated markdown"}
						]
					},
					{
						"height": "tall",
						"widgets": [
							{"type": "transactions", "title": "Slowest"}
						]
					}
				]
			},
			{
				"id": "payments",
				"title": "Payments",
				"rows": [
					{
						"height": "medium",
						"widgets": [
							{"type": "alert_list", "title": "Firing"}
						]
					}
				]
			}
		]
	}`

	// Dry-run update against revision 1 leaves stored revision 1 unchanged.
	dryUpdateRec := doDashboardHTTP(
		t, handler, http.MethodPut, "/v1/dashboards/checkout-health?dry_run=true",
		device.Token, "application/json", makeDashboardEnvelope(t, &rev1, v2Doc),
	)
	require.Equal(t, http.StatusOK, dryUpdateRec.Code, dryUpdateRec.Body.String())
	var dryUpdateResp dashboardPutResponse
	require.NoError(t, json.Unmarshal(dryUpdateRec.Body.Bytes(), &dryUpdateResp))
	assert.True(t, dryUpdateResp.DryRun)
	assert.Equal(t, int64(2), dryUpdateResp.Revision)
	assert.Equal(t, []string{"payments"}, dryUpdateResp.Diff.SectionsAdded)
	assert.Equal(t, []string{"legacy"}, dryUpdateResp.Diff.SectionsRemoved)
	assert.Equal(t, []dashboardWidgetChange{
		{Section: "overview", Row: 1, Widget: 0, Type: dashboard.WidgetTypeTransactions, Title: "Slowest"},
		{Section: "payments", Row: 0, Widget: 0, Type: dashboard.WidgetTypeAlertList, Title: "Firing"},
	}, dryUpdateResp.Diff.WidgetsAdded)
	assert.Equal(t, []dashboardWidgetChange{
		{Section: "legacy", Row: 0, Widget: 0, Type: dashboard.WidgetTypeIssueList, Title: "Old Issues"},
		{Section: "overview", Row: 0, Widget: 1, Type: dashboard.WidgetTypeAlertStatus, Title: "Alerts"},
	}, dryUpdateResp.Diff.WidgetsRemoved)
	assert.Equal(t, []dashboardWidgetChange{
		{Section: "overview", Row: 0, Widget: 0, Type: dashboard.WidgetTypeNote, Title: "Intro"},
	}, dryUpdateResp.Diff.WidgetsChanged)

	// Verify revision 1 is still intact after dry-run update.
	afterDryRec := doDashboardHTTP(t, handler, http.MethodGet, "/v1/dashboards/checkout-health", cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, afterDryRec.Code)
	var afterDry dashboardRecord
	require.NoError(t, json.Unmarshal(afterDryRec.Body.Bytes(), &afterDry))
	assert.Equal(t, int64(1), afterDry.Revision)
	assert.Equal(t, "admin", afterDry.UpdatedBy)

	// Real update persists revision 2 with device:<id> updated_by and identical diff.
	updateRec := doDashboardHTTP(
		t, handler, http.MethodPut, "/v1/dashboards/checkout-health",
		device.Token, "application/json", makeDashboardEnvelope(t, &rev1, v2Doc),
	)
	require.Equal(t, http.StatusOK, updateRec.Code, updateRec.Body.String())
	var updateResp dashboardPutResponse
	require.NoError(t, json.Unmarshal(updateRec.Body.Bytes(), &updateResp))
	assert.False(t, updateResp.DryRun)
	assert.Equal(t, int64(2), updateResp.Revision)
	assert.Equal(t, "device:"+device.Device.ID, updateResp.UpdatedBy)
	assert.Equal(t, dryUpdateResp.Diff, updateResp.Diff)

	// DELETE requires no revision and removes the board; second DELETE returns 404.
	delRec := doDashboardHTTP(t, handler, http.MethodDelete, "/v1/dashboards/checkout-health", cfg.Server.AdminToken, "", nil)
	require.Equal(t, http.StatusOK, delRec.Code, delRec.Body.String())
	var delResp dashboardDeleteResponse
	require.NoError(t, json.Unmarshal(delRec.Body.Bytes(), &delResp))
	assert.Equal(t, "checkout-health", delResp.Name)
	assert.True(t, delResp.Deleted)

	delAgainRec := doDashboardHTTP(t, handler, http.MethodDelete, "/v1/dashboards/checkout-health", cfg.Server.AdminToken, "", nil)
	assert.Equal(t, http.StatusNotFound, delAgainRec.Code)
}

func TestDashboardFailClosedContractTable(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "dash-admin-token"
	srv, store := startTestServer(t, cfg)
	handler := srv.queryHandler()

	validDoc := `{
		"version": 1,
		"dashboard": "fail-closed",
		"title": "Fail Closed",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "ok"}]}]
		}]
	}`

	t.Run("document fails validation returns 422 with full error list", func(t *testing.T) {
		invalidDoc := `{
			"version": 1,
			"dashboard": "fail-closed",
			"title": "",
			"glance": {"sections": ["does-not-exist"]},
			"sections": [{
				"id": "overview",
				"title": "",
				"rows": [{
					"height": "gigantic",
					"widgets": [
						{"type": "bogus_widget"},
						{"type": "note"}
					]
				}]
			}]
		}`
		rec := doDashboardHTTP(
			t, handler, http.MethodPut, "/v1/dashboards/fail-closed",
			cfg.Server.AdminToken, "application/json", makeDashboardEnvelope(t, nil, invalidDoc),
		)
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code, rec.Body.String())
		assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))

		var problem dashboardValidationProblem
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &problem))
		assert.GreaterOrEqual(t, len(problem.ValidationErrors), 5, "must return full error list, got: %+v", problem.ValidationErrors)
		assert.Len(t, problem.Errors, len(problem.ValidationErrors))
	})

	t.Run("version above supported maximum returns 400 naming max supported", func(t *testing.T) {
		futureDoc := `{
			"version": 42,
			"dashboard": "fail-closed",
			"title": "Future Board",
			"sections": [{
				"id": "overview",
				"title": "Overview",
				"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "hi"}]}]
			}]
		}`
		rec := doDashboardHTTP(
			t, handler, http.MethodPut, "/v1/dashboards/fail-closed",
			cfg.Server.AdminToken, "application/json", makeDashboardEnvelope(t, nil, futureDoc),
		)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), "highest supported version 1")
	})

	t.Run("path name mismatch against document dashboard field returns 400", func(t *testing.T) {
		rec := doDashboardHTTP(
			t, handler, http.MethodPut, "/v1/dashboards/other-name",
			cfg.Server.AdminToken, "application/json", makeDashboardEnvelope(t, nil, validDoc),
		)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), "does not match")
	})

	t.Run("revision mismatch or absent for existing board returns 409 with metadata", func(t *testing.T) {
		createRec := doDashboardHTTP(
			t, handler, http.MethodPut, "/v1/dashboards/fail-closed",
			cfg.Server.AdminToken, "application/json", makeDashboardEnvelope(t, nil, validDoc),
		)
		require.Equal(t, http.StatusOK, createRec.Code, createRec.Body.String())
		var created dashboardPutResponse
		require.NoError(t, json.Unmarshal(createRec.Body.Bytes(), &created))

		// Absent revision for an existing board -> 409.
		absentRec := doDashboardHTTP(
			t, handler, http.MethodPut, "/v1/dashboards/fail-closed",
			cfg.Server.QueryToken, "application/json", makeDashboardEnvelope(t, nil, validDoc),
		)
		require.Equal(t, http.StatusConflict, absentRec.Code, absentRec.Body.String())
		var absentConflict dashboardConflictProblem
		require.NoError(t, json.Unmarshal(absentRec.Body.Bytes(), &absentConflict))
		assert.Equal(t, int64(1), absentConflict.Revision)
		assert.Equal(t, "admin", absentConflict.UpdatedBy)
		require.NotNil(t, absentConflict.UpdatedAt)
		assert.True(t, created.UpdatedAt.Equal(*absentConflict.UpdatedAt))

		// Wrong revision -> 409.
		staleRev := int64(99)
		mismatchRec := doDashboardHTTP(
			t, handler, http.MethodPut, "/v1/dashboards/fail-closed",
			cfg.Server.QueryToken, "application/json", makeDashboardEnvelope(t, &staleRev, validDoc),
		)
		require.Equal(t, http.StatusConflict, mismatchRec.Code, mismatchRec.Body.String())
		var mismatchConflict dashboardConflictProblem
		require.NoError(t, json.Unmarshal(mismatchRec.Body.Bytes(), &mismatchConflict))
		assert.Equal(t, int64(1), mismatchConflict.Revision)
		assert.Equal(t, "admin", mismatchConflict.UpdatedBy)
		require.NotNil(t, mismatchConflict.UpdatedAt)
	})

	t.Run("GET and DELETE on unknown name return 404", func(t *testing.T) {
		getRec := doDashboardHTTP(t, handler, http.MethodGet, "/v1/dashboards/no-such-board", cfg.Server.QueryToken, "", nil)
		assert.Equal(t, http.StatusNotFound, getRec.Code)

		delRec := doDashboardHTTP(t, handler, http.MethodDelete, "/v1/dashboards/no-such-board", cfg.Server.AdminToken, "", nil)
		assert.Equal(t, http.StatusNotFound, delRec.Code)
	})

	t.Run("invalid name fails pattern with 400 before any storage access", func(t *testing.T) {
		// Construct a server with nil store: if storage were touched, handler would return 500.
		noStoreSrv := &Server{cfg: cfg}
		noStoreHandler := noStoreSrv.queryHandler()

		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			var body []byte
			if method == http.MethodPut {
				body = makeDashboardEnvelope(t, nil, validDoc)
			}
			rec := doDashboardHTTP(t, noStoreHandler, method, "/v1/dashboards/Bad_Name", cfg.Server.AdminToken, "application/json", body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, "method=%s body=%s", method, rec.Body.String())
		}
	})

	t.Run("document above size cap returns 413", func(t *testing.T) {
		oversized := bytes.Repeat([]byte("a"), maxQueryPatchBodyBytes+1)
		rec := doDashboardHTTP(
			t, handler, http.MethodPut, "/v1/dashboards/oversized-board",
			cfg.Server.AdminToken, "application/json", oversized,
		)
		assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
	})

	t.Run("meta.db write failure mid-operation returns 500 and leaves board unchanged", func(t *testing.T) {
		// Create a board at revision 1 on the real store first.
		createRec := doDashboardHTTP(
			t, handler, http.MethodPut, "/v1/dashboards/tx-board",
			cfg.Server.AdminToken, "application/json", makeDashboardEnvelope(t, nil, `{
				"version": 1,
				"dashboard": "tx-board",
				"title": "Before Failure",
				"sections": [{
					"id": "overview",
					"title": "Overview",
					"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "safe"}]}]
				}]
			}`),
		)
		require.Equal(t, http.StatusOK, createRec.Code, createRec.Body.String())

		// Swap in a dashboardstore.Store whose MetaDB fails after the UPDATE statement (forcing rollback).
		failingSrv := &Server{
			cfg:        cfg,
			store:      store,
			dashboards: dashboardstore.NewStore(failingWriteMetaDB{delegate: store, failErr: errors.New("injected commit failure")}),
		}
		rev1 := int64(1)
		failRec := doDashboardHTTP(
			t, failingSrv.queryHandler(), http.MethodPut, "/v1/dashboards/tx-board",
			cfg.Server.AdminToken, "application/json", makeDashboardEnvelope(t, &rev1, `{
				"version": 1,
				"dashboard": "tx-board",
				"title": "After Failure",
				"sections": [{
					"id": "overview",
					"title": "Overview",
					"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "corrupted"}]}]
				}]
			}`),
		)
		assert.Equal(t, http.StatusInternalServerError, failRec.Code, failRec.Body.String())

		// Confirm the original board at revision 1 is completely unchanged.
		verifyRec := doDashboardHTTP(t, handler, http.MethodGet, "/v1/dashboards/tx-board", cfg.Server.QueryToken, "", nil)
		require.Equal(t, http.StatusOK, verifyRec.Code)
		var got dashboardRecord
		require.NoError(t, json.Unmarshal(verifyRec.Body.Bytes(), &got))
		assert.Equal(t, int64(1), got.Revision)
		assert.Equal(t, "Before Failure", got.Document.Title)
		assert.Equal(t, "safe", got.Document.Sections[0].Rows[0].Widgets[0].Markdown)
	})
}

func TestDashboardConcurrentHTTPWriteRace(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Server.AdminToken = "race-admin-token"
	srv, store := startTestServer(t, cfg)
	handler := srv.queryHandler()

	deviceA := enrollDeviceWithGrants(t, store, "iPad A", []string{model.DeviceGrantQuery})
	deviceB := enrollDeviceWithGrants(t, store, "iPad B", []string{model.DeviceGrantQuery})

	initPayload := makeDashboardEnvelope(t, nil, `{
		"version": 1,
		"dashboard": "http-race",
		"title": "Initial",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "v1"}]}]
		}]
	}`)
	initRec := doDashboardHTTP(t, handler, http.MethodPut, "/v1/dashboards/http-race", cfg.Server.AdminToken, "application/json", initPayload)
	require.Equal(t, http.StatusOK, initRec.Code, initRec.Body.String())

	rev1 := int64(1)
	payloadA := makeDashboardEnvelope(t, &rev1, `{
		"version": 1,
		"dashboard": "http-race",
		"title": "Winner A",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "from-a"}]}]
		}]
	}`)
	payloadB := makeDashboardEnvelope(t, &rev1, `{
		"version": 1,
		"dashboard": "http-race",
		"title": "Winner B",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "from-b"}]}]
		}]
	}`)

	type raceResult struct {
		actor string
		title string
		rec   *httptest.ResponseRecorder
	}
	startCh := make(chan struct{})
	outCh := make(chan raceResult, 2)
	var wg sync.WaitGroup
	for _, writer := range []struct {
		actor   string
		title   string
		token   string
		payload []byte
	}{
		{actor: "device:" + deviceA.Device.ID, title: "Winner A", token: deviceA.Token, payload: payloadA},
		{actor: "device:" + deviceB.Device.ID, title: "Winner B", token: deviceB.Token, payload: payloadB},
	} {
		wg.Go(func() {
			<-startCh
			rec := doDashboardHTTP(t, handler, http.MethodPut, "/v1/dashboards/http-race", writer.token, "application/json", writer.payload)
			outCh <- raceResult{actor: writer.actor, title: writer.title, rec: rec}
		})
	}
	close(startCh)
	wg.Wait()
	close(outCh)

	var winner, loser raceResult
	for res := range outCh {
		switch res.rec.Code {
		case http.StatusOK:
			winner = res
		case http.StatusConflict:
			loser = res
		default:
			t.Fatalf("unexpected status %d for %s: %s", res.rec.Code, res.actor, res.rec.Body.String())
		}
	}

	require.NotNil(t, winner.rec, "expected one writer to succeed with 200")
	require.NotNil(t, loser.rec, "expected second writer to fail with 409")

	var conflict dashboardConflictProblem
	require.NoError(t, json.Unmarshal(loser.rec.Body.Bytes(), &conflict))
	assert.Equal(t, int64(2), conflict.Revision)
	assert.Equal(t, winner.actor, conflict.UpdatedBy)
	require.NotNil(t, conflict.UpdatedAt)

	getRec := doDashboardHTTP(t, handler, http.MethodGet, "/v1/dashboards/http-race", cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, getRec.Code)
	var stored dashboardRecord
	require.NoError(t, json.Unmarshal(getRec.Body.Bytes(), &stored))
	assert.Equal(t, int64(2), stored.Revision)
	assert.Equal(t, winner.actor, stored.UpdatedBy)
	assert.Equal(t, winner.title, stored.Document.Title)
}

func TestDashboardAuthAndAnonymousMode(t *testing.T) {
	t.Run("auth matrix with query, admin, and device tokens", func(t *testing.T) {
		cfg := newTestConfig(t)
		cfg.Server.AdminToken = "auth-admin-token"
		srv, store := startTestServer(t, cfg)
		handler := srv.queryHandler()

		queryDevice := enrollDeviceWithGrants(t, store, "Reader iPad", []string{model.DeviceGrantQuery})
		pushOnlyDevice := enrollDeviceWithGrants(t, store, "Push Only", []string{model.DeviceGrantAlertPush})

		// Unauthenticated fails with 401 + Bearer challenge.
		unauthRec := doDashboardHTTP(t, handler, http.MethodGet, "/v1/dashboards", "", "", nil)
		assert.Equal(t, http.StatusUnauthorized, unauthRec.Code)
		assert.Equal(t, "Bearer", unauthRec.Header().Get("WWW-Authenticate"))

		// Device without query grant fails with 403.
		forbidRec := doDashboardHTTP(t, handler, http.MethodGet, "/v1/dashboards", pushOnlyDevice.Token, "", nil)
		assert.Equal(t, http.StatusForbidden, forbidRec.Code)

		// Query token creates board with updated_by="query".
		doc := `{
			"version": 1,
			"dashboard": "auth-board",
			"title": "Auth Board",
			"sections": [{
				"id": "overview",
				"title": "Overview",
				"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "ok"}]}]
			}]
		}`
		putRec := doDashboardHTTP(t, handler, http.MethodPut, "/v1/dashboards/auth-board", cfg.Server.QueryToken, "application/json", makeDashboardEnvelope(t, nil, doc))
		require.Equal(t, http.StatusOK, putRec.Code, putRec.Body.String())
		var putResp dashboardPutResponse
		require.NoError(t, json.Unmarshal(putRec.Body.Bytes(), &putResp))
		assert.Equal(t, "query", putResp.UpdatedBy)

		// Device with query grant can read the board.
		getRec := doDashboardHTTP(t, handler, http.MethodGet, "/v1/dashboards/auth-board", queryDevice.Token, "", nil)
		assert.Equal(t, http.StatusOK, getRec.Code)
	})

	t.Run("query_auth none records anonymous actor", func(t *testing.T) {
		cfg := newTestConfig(t)
		cfg.Server.QueryToken = ""
		cfg.Server.QueryAuth = config.QueryAuthNone
		srv, _ := startTestServer(t, cfg)
		handler := srv.queryHandler()

		doc := `{
			"version": 1,
			"dashboard": "anon-board",
			"title": "Anon Board",
			"sections": [{
				"id": "overview",
				"title": "Overview",
				"rows": [{"height": "compact", "widgets": [{"type": "note", "markdown": "ok"}]}]
			}]
		}`
		putRec := doDashboardHTTP(t, handler, http.MethodPut, "/v1/dashboards/anon-board", "", "application/json", makeDashboardEnvelope(t, nil, doc))
		require.Equal(t, http.StatusOK, putRec.Code, putRec.Body.String())
		var putResp dashboardPutResponse
		require.NoError(t, json.Unmarshal(putRec.Body.Bytes(), &putResp))
		assert.Equal(t, "anonymous", putResp.UpdatedBy)
	})
}

func TestDashboardHistogramModePublishAndValidation(t *testing.T) {
	if os.Getenv("GOWORK") == "off" {
		t.Skip("requires workspace sdk/go/dashboard")
	}

	cfg := newTestConfig(t)
	srv, _ := startTestServer(t, cfg)
	handler := srv.queryHandler()

	cdfDoc := `{
		"version": 1,
		"dashboard": "latency-cdf",
		"title": "Latency CDF",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{
				"height": "medium",
				"widgets": [{
					"type": "histogram",
					"title": "Latency CDF",
					"metric": "http.request.duration_ms",
					"histogram_mode": "cdf",
					"unit": "ms"
				}]
			}]
		}]
	}`

	putRec := doDashboardHTTP(t, handler, http.MethodPut, "/v1/dashboards/latency-cdf", cfg.Server.QueryToken, "application/json", makeDashboardEnvelope(t, nil, cdfDoc))
	require.Equal(t, http.StatusOK, putRec.Code, putRec.Body.String())

	getRec := doDashboardHTTP(t, handler, http.MethodGet, "/v1/dashboards/latency-cdf", cfg.Server.QueryToken, "", nil)
	require.Equal(t, http.StatusOK, getRec.Code, getRec.Body.String())
	assert.Contains(t, getRec.Body.String(), `"histogram_mode":"cdf"`)

	invalidDoc := `{
		"version": 1,
		"dashboard": "bad-hist",
		"title": "Bad Hist",
		"sections": [{
			"id": "overview",
			"title": "Overview",
			"rows": [{
				"height": "medium",
				"widgets": [{
					"type": "stat",
					"metric": "http.requests",
					"histogram_mode": "cdf"
				}]
			}]
		}]
	}`
	badRec := doDashboardHTTP(t, handler, http.MethodPut, "/v1/dashboards/bad-hist", cfg.Server.QueryToken, "application/json", makeDashboardEnvelope(t, nil, invalidDoc))
	assert.Equal(t, http.StatusUnprocessableEntity, badRec.Code, badRec.Body.String())
	assert.Contains(t, badRec.Body.String(), "histogram_mode")
}
