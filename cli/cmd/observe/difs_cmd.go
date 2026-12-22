// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/cafecito-games/observe/sdk/go/client"
	"github.com/cafecito-games/observe/symbolic"
	"github.com/cafecito-games/observe/symbolic/dwarfbuild"
	"github.com/cafecito-games/observe/symbolic/elfdwarf"
	"github.com/cafecito-games/observe/symbolic/machodwarf"
	"github.com/cafecito-games/observe/symbolic/pedwarf"
	"github.com/cafecito-games/observe/symbolic/symcache"
)

const (
	defaultDifsListLimit = 100
	defaultUploadJobs    = 1

	difUploadStatusUploaded       = "uploaded"
	difUploadStatusReplaced       = "replaced"
	difUploadStatusAlreadyPresent = "already_present"
	difUploadStatusSkipped        = "skipped"
	difUploadStatusFailed         = "failed"

	difArchiveStatusArchived        = "archived"
	difArchiveStatusAlreadyArchived = "already_archived"
	difArchiveStatusNotConfigured   = "not_configured"
	difArchiveStatusFailed          = "failed"
)

type difsUploadItemResult struct {
	fileError      error
	Path           string            `json:"path"`
	DebugID        string            `json:"debug_id"`
	ObjectName     string            `json:"object_name"`
	ObjectKind     string            `json:"object_kind"`
	Arch           string            `json:"arch"`
	Status         string            `json:"status"`
	SymcacheBytes  int64             `json:"symcache_bytes,omitempty"`
	OriginalSize   int64             `json:"original_size,omitempty"`
	OriginalSHA256 string            `json:"original_sha256,omitempty"`
	UnitsProcessed int               `json:"units_processed,omitempty"`
	UnitsSkipped   int               `json:"units_skipped,omitempty"`
	DroppedRecords int               `json:"dropped_records,omitempty"`
	SymcacheLanded bool              `json:"symcache_landed"`
	Archived       bool              `json:"archived"`
	ArchiveStatus  string            `json:"archive_status,omitempty"`
	ArchiveKey     string            `json:"archive_key,omitempty"`
	Reason         string            `json:"reason,omitempty"`
	Error          string            `json:"error,omitempty"`
	DebugFile      *client.DebugFile `json:"debug_file,omitempty"`
}

type difsUploadSummary struct {
	Project        string                 `json:"project"`
	Release        string                 `json:"release,omitempty"`
	Total          int                    `json:"total"`
	Uploaded       int                    `json:"uploaded"`
	AlreadyPresent int                    `json:"already_present"`
	Skipped        int                    `json:"skipped"`
	Failed         int                    `json:"failed"`
	Results        []difsUploadItemResult `json:"results"`
}

type difsRebuildResult struct {
	DebugID         string           `json:"debug_id"`
	ProjectID       string           `json:"project_id"`
	ObjectName      string           `json:"object_name"`
	ObjectKind      string           `json:"object_kind"`
	Arch            string           `json:"arch"`
	SymcacheBytes   int64            `json:"symcache_bytes"`
	SymcacheVersion int              `json:"symcache_version"`
	UnitsProcessed  int              `json:"units_processed"`
	UnitsSkipped    int              `json:"units_skipped"`
	DroppedRecords  int              `json:"dropped_records"`
	Created         bool             `json:"created"`
	Replaced        bool             `json:"replaced"`
	AlreadyPresent  bool             `json:"already_present"`
	DebugFile       client.DebugFile `json:"debug_file"`
}

func (app *cliApp) newDifsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "difs",
		Short: "Upload, list, and rebuild native debug information files (dSYM / ELF / MinGW PE)",
	}
	cmd.AddCommand(
		app.newDifsUploadCommand(),
		app.newDifsListCommand(),
		app.newDifsRebuildCommand(),
	)
	return cmd
}

func (app *cliApp) newDifsUploadCommand() *cobra.Command {
	var (
		project string
		release string
		jobs    int
		strict  bool
	)

	cmd := &cobra.Command{
		Use:   "upload <path>...",
		Short: "Build symcaches locally, upload them to Observe, and archive originals",
		Long: "Discovers Mach-O dSYM bundles, bare Mach-O/ELF binaries, MinGW x86_64 PE files (.dll, .exe), " +
			"and directories. For split ELF or PE files, pass both the stripped image and its <image>.debug " +
			"companion or their directory. PE requires an RSDS GUID and DWARF. " +
			"Builds inline-aware symcaches locally without mutating source files, uploads each " +
			"symcache to Observe, and streams the original directly to object storage via a presigned PUT. " +
			"Non-debug ELF and Mach-O binaries discovered inside directories (such as stripped libraries lacking DWARF or " +
			"build-id) are skipped unless --strict is set. Invalid PE targets always fail. " +
			"In CI, point --url at the public Ingest listener and use a project-scoped --upload-token; " +
			"--admin-token and --token remain compatibility fallbacks.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			project = strings.TrimSpace(project)
			if project == "" {
				return usageError("--project is required")
			}
			if jobs < 1 {
				return usageError("--jobs must be at least 1")
			}
			release = strings.TrimSpace(release)

			return app.withDifsUploadBackend(cmd, func(backend cliBackend) error {
				targets, err := symbolic.DiscoverTargets(args, symbolic.DiscoverOptions{})
				if err != nil {
					return runtimeError(err)
				}

				explicitFiles := collectExplicitFilePaths(args)
				results := app.uploadDiscoveredTargets(cmd, backend, targets, project, release, jobs, strict, explicitFiles)
				if len(results) == 0 {
					return runtimeError(&symbolic.NoObjectsFoundError{Paths: args})
				}

				summary := difsUploadSummary{
					Project: project,
					Release: release,
					Total:   len(results),
					Results: results,
				}
				var fileErrors []error
				for _, item := range results {
					switch item.Status {
					case difUploadStatusUploaded, difUploadStatusReplaced:
						summary.Uploaded++
					case difUploadStatusAlreadyPresent:
						summary.AlreadyPresent++
					case difUploadStatusSkipped:
						summary.Skipped++
					case difUploadStatusFailed:
						summary.Failed++
						if item.fileError != nil {
							fileErrors = append(fileErrors, item.fileError)
						}
					}
				}

				if app.jsonOutput {
					if err := app.writeJSON(cmd, summary); err != nil {
						return err
					}
				} else {
					if err := writeDifsUploadTable(cmd.OutOrStdout(), summary); err != nil {
						return runtimeError(err)
					}
				}

				if summary.Failed > 0 {
					return &cliError{
						exitCode: exitCodeFailure,
						message:  fmt.Sprintf("debug file upload failed for %d of %d object(s)", summary.Failed, summary.Total),
						err:      errors.Join(fileErrors...),
					}
				}
				if summary.Uploaded+summary.AlreadyPresent == 0 {
					return runtimeError(fmt.Errorf(
						"no usable debug files uploaded (%d skipped)",
						summary.Skipped,
					))
				}
				return nil
			})
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Project ID or slug (required)")
	cmd.Flags().StringVar(&release, "release", "", "Optional release version associated with uploaded debug files")
	cmd.Flags().IntVar(&jobs, "jobs", defaultUploadJobs, "Number of debug objects to process concurrently")
	cmd.Flags().BoolVar(&strict, "strict", false, "Treat non-debug binaries discovered in directories as upload failures")
	cmd.Flags().StringVar(&app.debugFileUploadToken, "upload-token", "", "Project-scoped debug-file upload Bearer token (env: "+envObserveDIFUploadToken+"; falls back to --admin-token, then --token)")
	return cmd
}

func (app *cliApp) uploadDiscoveredTargets(
	cmd *cobra.Command,
	backend cliBackend,
	targets []symbolic.Target,
	project string,
	release string,
	jobs int,
	strict bool,
	explicitFiles map[string]struct{},
) []difsUploadItemResult {
	perTarget := make([][]difsUploadItemResult, len(targets))
	stderrOut := cmd.ErrOrStderr()
	var stderrMu sync.Mutex
	logProgress := func(format string, args ...any) {
		stderrMu.Lock()
		defer stderrMu.Unlock()
		_, _ = fmt.Fprintf(stderrOut, format+"\n", args...)
	}

	workerCount := min(jobs, len(targets))
	if workerCount <= 1 {
		for index, target := range targets {
			perTarget[index] = app.uploadSingleTarget(cmd.Context(), backend, target, project, release, strict, explicitFiles, logProgress)
		}
	} else {
		indices := make(chan int, len(targets))
		for index := range targets {
			indices <- index
		}
		close(indices)

		var waitGroup sync.WaitGroup
		for range workerCount {
			waitGroup.Go(func() {
				for index := range indices {
					perTarget[index] = app.uploadSingleTarget(cmd.Context(), backend, targets[index], project, release, strict, explicitFiles, logProgress)
				}
			})
		}
		waitGroup.Wait()
	}

	results := make([]difsUploadItemResult, 0, len(targets))
	for _, group := range perTarget {
		results = append(results, group...)
	}
	return results
}

func (app *cliApp) uploadSingleTarget(
	ctx context.Context,
	backend cliBackend,
	target symbolic.Target,
	project string,
	release string,
	strict bool,
	explicitFiles map[string]struct{},
	logProgress func(format string, args ...any),
) []difsUploadItemResult {
	objects, err := symbolic.OpenTarget(target, symbolic.DiscoverOptions{})
	defer closeSymbolicObjects(objects)
	if err == nil && target.Kind == symbolic.TargetKindPEPair {
		err = checkPEDebugLink(target.CompanionPath, target.Path)
	}
	if err != nil {
		if shouldSkipOpenError(target, err, strict, explicitFiles) {
			reason := err.Error()
			logProgress("  skipped: %s (%s)", target.Path, reason)
			return []difsUploadItemResult{{
				Path:       target.Path,
				ObjectName: filepath.Base(target.Path),
				ObjectKind: target.ObjectKind.String(),
				Status:     difUploadStatusSkipped,
				Reason:     reason,
			}}
		}
		errMsg := fmt.Sprintf("open %s: %v", target.Path, err)
		logProgress("  error: %s", errMsg)
		return []difsUploadItemResult{{
			Path:       target.Path,
			ObjectName: filepath.Base(target.Path),
			ObjectKind: target.ObjectKind.String(),
			Status:     difUploadStatusFailed,
			Error:      errMsg,
			fileError:  err,
		}}
	}

	results := make([]difsUploadItemResult, 0, len(objects))
	for _, object := range objects {
		results = append(results, app.uploadSingleObject(ctx, backend, object, project, release, logProgress))
	}
	return results
}

func collectExplicitFilePaths(args []string) map[string]struct{} {
	explicit := make(map[string]struct{}, len(args))
	for _, rawPath := range args {
		clean := filepath.Clean(rawPath)
		info, err := os.Stat(clean)
		if err != nil || info.IsDir() {
			continue
		}
		explicit[clean] = struct{}{}
	}
	return explicit
}

func shouldSkipOpenError(
	target symbolic.Target,
	err error,
	strict bool,
	explicitFiles map[string]struct{},
) bool {
	if strict {
		return false
	}
	if target.Kind != symbolic.TargetKindELF && target.Kind != symbolic.TargetKindMachO {
		return false
	}
	if _, isExplicit := explicitFiles[filepath.Clean(target.Path)]; isExplicit {
		return false
	}
	return isNotDebugFileError(err)
}

func isNotDebugFileError(err error) bool {
	if err == nil {
		return false
	}
	var elfNoDWARF *elfdwarf.NoDWARFError
	if errors.As(err, &elfNoDWARF) {
		return elfNoDWARF.Cause == nil
	}
	var machoNoDWARF *machodwarf.NoDWARFError
	if errors.As(err, &machoNoDWARF) {
		return machoNoDWARF.Cause == nil
	}
	return errors.Is(err, elfdwarf.ErrMissingBuildID) ||
		errors.Is(err, machodwarf.ErrMissingUUID)
}

func buildDIFSymcache(object *symbolic.Object) ([]byte, dwarfbuild.Result, error) {
	data, result, err := dwarfbuild.Build(object.DWARF, object.BuildOptions())
	if err == nil && (result.UnitsProcessed == 0 || len(data) == 0) {
		err = dwarfbuild.ErrNoUsableUnits
	}
	if err != nil && object.ObjectKind == symcache.ObjectKindPE {
		err = &pedwarf.FileError{Path: object.OriginalPath, Cause: err}
	}
	return data, result, err
}

func (app *cliApp) uploadSingleObject(
	ctx context.Context,
	backend cliBackend,
	object *symbolic.Object,
	project string,
	release string,
	logProgress func(format string, args ...any),
) difsUploadItemResult {
	item := difsUploadItemResult{
		Path:       object.OriginalPath,
		DebugID:    object.DebugID,
		ObjectName: object.ObjectName,
		ObjectKind: object.ObjectKind.String(),
		Arch:       difArch(object),
		Status:     difUploadStatusFailed,
	}

	logProgress(
		"Processing %s (%s %s, debug_id=%s)...",
		object.ObjectName,
		item.ObjectKind,
		item.Arch,
		object.DebugID,
	)

	symcacheBytes, buildResult, buildErr := buildDIFSymcache(object)
	item.UnitsProcessed = buildResult.UnitsProcessed
	item.UnitsSkipped = buildResult.UnitsSkipped
	item.DroppedRecords = buildResult.DroppedRecords
	if buildResult.UnitsSkipped > 0 || buildResult.DroppedRecords > 0 {
		logProgress(
			"  warning: %s: skipped %d compile unit(s), dropped %d record(s)",
			object.ObjectName,
			buildResult.UnitsSkipped,
			buildResult.DroppedRecords,
		)
	}
	if buildErr != nil {
		item.fileError = buildErr
		item.Error = fmt.Sprintf("build symcache for %s: %v", object.ObjectName, buildErr)
		logProgress("  error: %s", item.Error)
		return item
	}

	item.SymcacheBytes = int64(len(symcacheBytes))
	logProgress(
		"  built symcache: %s (%d unit(s) processed)",
		formatBytesHuman(item.SymcacheBytes),
		buildResult.UnitsProcessed,
	)

	originalSHA256, originalSize, hashErr := hashAndSizeFile(object.OriginalPath)
	if hashErr != nil {
		item.Error = fmt.Sprintf("read original %s: %v", object.OriginalPath, hashErr)
		logProgress("  error: %s", item.Error)
		return item
	}
	item.OriginalSHA256 = originalSHA256
	item.OriginalSize = originalSize

	uploadResult, uploadErr := backend.UploadDebugFileSymcache(ctx, client.UploadDebugFileSymcacheRequest{
		DebugID:        object.DebugID,
		Project:        project,
		ObjectName:     object.ObjectName,
		OriginalSHA256: originalSHA256,
		OriginalSize:   originalSize,
		CodeID:         object.CodeID,
		ObjectKind:     item.ObjectKind,
		Arch:           item.Arch,
		Release:        release,
		ContentLength:  int64(len(symcacheBytes)),
	}, bytes.NewReader(symcacheBytes))
	if uploadErr != nil {
		item.Error = formatSymcacheUploadError(uploadErr)
		logProgress("  error: %s", item.Error)
		return item
	}

	item.SymcacheLanded = true
	debugFileCopy := uploadResult.DebugFile
	item.DebugFile = &debugFileCopy
	item.ArchiveKey = uploadResult.DebugFile.ArchiveKey

	switch {
	case uploadResult.AlreadyPresent():
		item.Status = difUploadStatusAlreadyPresent
	case uploadResult.Replaced:
		item.Status = difUploadStatusReplaced
	default:
		item.Status = difUploadStatusUploaded
	}

	if uploadResult.AlreadyPresent() && uploadResult.DebugFile.ArchiveKey != "" {
		item.Archived = true
		item.ArchiveStatus = difArchiveStatusAlreadyArchived
		logProgress("  already present on server (debug_id=%s, archived)", object.DebugID)
		return item
	}

	presigned, presignErr := backend.PresignPutDebugFile(ctx, object.DebugID, 0)
	if presignErr != nil {
		var apiErr *client.APIError
		if errors.As(presignErr, &apiErr) && apiErr.StatusCode == http.StatusNotImplemented {
			item.Archived = false
			item.ArchiveStatus = difArchiveStatusNotConfigured
			logProgress(
				"  symcache stored (%s); original not archived (archive not configured on server; symbolication works, rebuild will not)",
				item.Status,
			)
			return item
		}
		item.Status = difUploadStatusFailed
		item.ArchiveStatus = difArchiveStatusFailed
		item.Error = fmt.Sprintf(
			"symcache landed and symbolication already works, but requesting archive upload URL failed: %v",
			sanitizePresignedHTTPError(presignErr),
		)
		logProgress("  error: %s", item.Error)
		return item
	}

	if putErr := app.uploadOriginalToPresignedURL(ctx, presigned, object.OriginalPath, originalSize); putErr != nil {
		item.Status = difUploadStatusFailed
		item.ArchiveStatus = difArchiveStatusFailed
		item.Error = fmt.Sprintf(
			"symcache landed and symbolication already works, but archiving original failed: %v",
			putErr,
		)
		logProgress("  error: %s", item.Error)
		return item
	}

	confirmed, confirmErr := backend.ConfirmDebugFileArchive(ctx, object.DebugID, presigned.ObjectKey)
	if confirmErr != nil {
		item.Status = difUploadStatusFailed
		item.ArchiveStatus = difArchiveStatusFailed
		item.Error = fmt.Sprintf(
			"symcache landed and symbolication already works, but confirming original archive failed: %v",
			confirmErr,
		)
		logProgress("  error: %s", item.Error)
		return item
	}

	if confirmed != nil {
		confirmedCopy := *confirmed
		item.DebugFile = &confirmedCopy
		item.ArchiveKey = confirmed.ArchiveKey
	} else {
		item.ArchiveKey = presigned.ObjectKey
	}
	item.Archived = true
	item.ArchiveStatus = difArchiveStatusArchived
	logProgress("  uploaded symcache and archived original (%s)", formatBytesHuman(originalSize))
	return item
}

func (app *cliApp) newDifsListCommand() *cobra.Command {
	var (
		project    string
		release    string
		objectKind string
		arch       string
		limit      int
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List indexed debug files stored on the Observe server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if limit < 0 {
				return usageError("--limit must be non-negative")
			}

			return app.withAuthenticatedBackend(cmd, func(backend cliBackend) error {
				debugFiles, err := backend.ListDebugFiles(cmd.Context(), client.DebugFileQuery{
					Project:    strings.TrimSpace(project),
					Release:    strings.TrimSpace(release),
					ObjectKind: strings.TrimSpace(objectKind),
					Arch:       strings.TrimSpace(arch),
					Limit:      limit,
				})
				if err != nil {
					return runtimeError(err)
				}
				if debugFiles == nil {
					debugFiles = []client.DebugFile{}
				}

				if app.jsonOutput {
					return app.writeJSON(cmd, debugFiles)
				}

				out := cmd.OutOrStdout()
				if len(debugFiles) == 0 {
					_, writeErr := fmt.Fprintln(out, "No debug files found.")
					return runtimeError(writeErr)
				}

				rows := make([][]string, 0, len(debugFiles))
				for _, debugFile := range debugFiles {
					archivedLabel := "no"
					if strings.TrimSpace(debugFile.ArchiveKey) != "" {
						archivedLabel = "yes"
					}
					rows = append(rows, []string{
						debugFile.DebugID,
						nonEmptyOrDash(debugFile.ProjectID),
						nonEmptyOrDash(debugFile.ObjectName),
						nonEmptyOrDash(debugFile.ObjectKind),
						nonEmptyOrDash(debugFile.Arch),
						nonEmptyOrDash(debugFile.Release),
						formatBytesHuman(debugFile.SymcacheBytes),
						"v" + strconv.Itoa(debugFile.SymcacheVersion),
						archivedLabel,
						formatTimeShort(debugFile.UploadedAt),
					})
				}
				return runtimeError(writeTable(
					out,
					[]string{"DEBUG_ID", "PROJECT", "OBJECT", "KIND", "ARCH", "RELEASE", "SYMCACHE", "VERSION", "ARCHIVED", "UPLOADED"},
					rows,
				))
			})
		},
	}

	cmd.Flags().StringVar(&project, "project", "", "Filter by project ID or slug")
	cmd.Flags().StringVar(&release, "release", "", "Filter by release version")
	cmd.Flags().StringVar(&objectKind, "kind", "", "Filter by binary container format (macho, elf, pe)")
	cmd.Flags().StringVar(&arch, "arch", "", "Filter by CPU architecture (arm64, amd64, arm, x86, x86_64 for PE)")
	cmd.Flags().IntVar(&limit, "limit", defaultDifsListLimit, "Maximum debug files to return")
	return cmd
}

func (app *cliApp) newDifsRebuildCommand() *cobra.Command {
	var projectOverride string

	cmd := &cobra.Command{
		Use:   "rebuild <debug-id>",
		Short: "Fetch an archived original debug file, rebuild its symcache, and re-upload it",
		Long: "Requests a presigned GET URL for an archived original debug file, downloads it to a temporary " +
			"file, rebuilds its symcache using the current symbolic format version, and re-uploads the symcache.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			debugID := strings.ToLower(strings.TrimSpace(args[0]))
			if debugID == "" {
				return usageError("debug-id is required")
			}

			return app.withAuthenticatedBackend(cmd, func(backend cliBackend) error {
				return app.runDifsRebuild(cmd, backend, debugID, strings.TrimSpace(projectOverride))
			})
		},
	}

	cmd.Flags().StringVar(&projectOverride, "project", "", "Optional project ID or slug override")
	return cmd
}

func (app *cliApp) runDifsRebuild(
	cmd *cobra.Command,
	backend cliBackend,
	debugID string,
	projectOverride string,
) error {
	ctx := cmd.Context()
	stderrOut := cmd.ErrOrStderr()

	var existing *client.DebugFile
	listed, listErr := backend.ListDebugFiles(ctx, client.DebugFileQuery{
		DebugID: debugID,
		Limit:   1,
	})
	if listErr != nil {
		return runtimeError(listErr)
	}
	for index := range listed {
		if strings.EqualFold(listed[index].DebugID, debugID) {
			match := listed[index]
			existing = &match
			break
		}
	}
	if existing == nil && projectOverride == "" {
		return runtimeError(fmt.Errorf(
			"archived original for debug_id %s is unavailable (debug file not found on server): re-upload from local build artifacts with `observe difs upload`",
			debugID,
		))
	}

	presigned, err := backend.PresignGetDebugFile(ctx, debugID, 0)
	if err != nil {
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusNotImplemented) {
			return runtimeError(fmt.Errorf(
				"archived original for debug_id %s is unavailable (%s): re-upload from local build artifacts with `observe difs upload`",
				debugID,
				apiErr.Message,
			))
		}
		return runtimeError(sanitizePresignedHTTPError(err))
	}

	_, _ = fmt.Fprintf(stderrOut, "Downloading archived original for %s...\n", debugID)
	tempPath, originalSHA256, originalSize, downloadErr := app.downloadOriginalFromPresignedURL(ctx, presigned)
	if downloadErr != nil {
		return runtimeError(downloadErr)
	}
	defer func() {
		_ = os.Remove(tempPath)
	}()

	objects, discoverErr := symbolic.Discover(tempPath, symbolic.DiscoverOptions{})
	if discoverErr != nil {
		return runtimeError(fmt.Errorf("inspect archived original for %s: %w", debugID, discoverErr))
	}
	defer closeSymbolicObjects(objects)

	var targetObject *symbolic.Object
	for _, candidate := range objects {
		if strings.EqualFold(candidate.DebugID, debugID) {
			targetObject = candidate
			break
		}
	}
	if targetObject == nil {
		return runtimeError(fmt.Errorf("archived original does not contain debug_id %s", debugID))
	}

	_, _ = fmt.Fprintf(
		stderrOut,
		"Rebuilding symcache for %s (%s %s)...\n",
		debugID,
		targetObject.ObjectKind.String(),
		difArch(targetObject),
	)
	symcacheBytes, buildResult, buildErr := buildDIFSymcache(targetObject)
	if buildResult.UnitsSkipped > 0 || buildResult.DroppedRecords > 0 {
		_, _ = fmt.Fprintf(
			stderrOut,
			"  warning: %s: skipped %d compile unit(s), dropped %d record(s)\n",
			debugID,
			buildResult.UnitsSkipped,
			buildResult.DroppedRecords,
		)
	}
	if buildErr != nil {
		return runtimeError(fmt.Errorf("rebuild symcache for %s: %w", debugID, buildErr))
	}

	projectID := projectOverride
	objectName := targetObject.ObjectName
	codeID := targetObject.CodeID
	release := ""
	if existing != nil {
		if projectID == "" {
			projectID = strings.TrimSpace(existing.ProjectID)
		}
		if strings.TrimSpace(existing.ObjectName) != "" {
			objectName = existing.ObjectName
		}
		if codeID == "" {
			codeID = existing.CodeID
		}
		release = existing.Release
	}
	if projectID == "" {
		return usageError("could not determine project for debug_id %s: pass --project", debugID)
	}
	if strings.TrimSpace(objectName) == "" {
		objectName = debugID
	}

	uploadResult, uploadErr := backend.UploadDebugFileSymcache(ctx, client.UploadDebugFileSymcacheRequest{
		DebugID:        targetObject.DebugID,
		Project:        projectID,
		ObjectName:     objectName,
		OriginalSHA256: originalSHA256,
		OriginalSize:   originalSize,
		CodeID:         codeID,
		ObjectKind:     targetObject.ObjectKind.String(),
		Arch:           difArch(targetObject),
		Release:        release,
		ContentLength:  int64(len(symcacheBytes)),
	}, bytes.NewReader(symcacheBytes))
	if uploadErr != nil {
		return runtimeError(errors.New(formatSymcacheUploadError(uploadErr)))
	}

	result := difsRebuildResult{
		DebugID:         uploadResult.DebugFile.DebugID,
		ProjectID:       uploadResult.DebugFile.ProjectID,
		ObjectName:      uploadResult.DebugFile.ObjectName,
		ObjectKind:      uploadResult.DebugFile.ObjectKind,
		Arch:            uploadResult.DebugFile.Arch,
		SymcacheBytes:   uploadResult.DebugFile.SymcacheBytes,
		SymcacheVersion: uploadResult.DebugFile.SymcacheVersion,
		UnitsProcessed:  buildResult.UnitsProcessed,
		UnitsSkipped:    buildResult.UnitsSkipped,
		DroppedRecords:  buildResult.DroppedRecords,
		Created:         uploadResult.Created,
		Replaced:        uploadResult.Replaced,
		AlreadyPresent:  uploadResult.AlreadyPresent(),
		DebugFile:       uploadResult.DebugFile,
	}

	if app.jsonOutput {
		return app.writeJSON(cmd, result)
	}

	statusLabel := "rebuilt"
	if result.AlreadyPresent {
		statusLabel = "up_to_date"
	} else if result.Replaced {
		statusLabel = "replaced"
	}
	rows := [][]string{
		{"Debug ID", result.DebugID},
		{"Project", nonEmptyOrDash(result.ProjectID)},
		{"Object", nonEmptyOrDash(result.ObjectName)},
		{"Kind / Arch", fmt.Sprintf("%s / %s", result.ObjectKind, result.Arch)},
		{"Status", statusLabel},
		{"Symcache", fmt.Sprintf("%s (v%d)", formatBytesHuman(result.SymcacheBytes), result.SymcacheVersion)},
		{"Units Processed", strconv.Itoa(result.UnitsProcessed)},
	}
	return runtimeError(writeTable(cmd.OutOrStdout(), []string{"FIELD", "VALUE"}, rows))
}

func (app *cliApp) transferHTTPClient() *http.Client {
	if app.httpClient != nil {
		return app.httpClient
	}
	return &http.Client{}
}

func (app *cliApp) uploadOriginalToPresignedURL(
	ctx context.Context,
	presigned *client.PresignedDebugFileURL,
	filePath string,
	expectedSize int64,
) error {
	if presigned == nil || strings.TrimSpace(presigned.URL) == "" {
		return errors.New("server returned empty presigned upload URL")
	}

	file, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("open original %s: %w", filePath, err)
	}
	defer func() {
		_ = file.Close()
	}()

	method := strings.TrimSpace(presigned.Method)
	if method == "" {
		method = http.MethodPut
	}

	req, err := http.NewRequestWithContext(ctx, method, presigned.URL, file)
	if err != nil {
		return fmt.Errorf("create presigned %s request: %w", method, sanitizePresignedHTTPError(err))
	}
	req.ContentLength = expectedSize
	req.Header.Set("Content-Type", "application/octet-stream")

	resp, err := app.transferHTTPClient().Do(req)
	if err != nil {
		return fmt.Errorf("presigned %s transfer failed: %w", method, sanitizePresignedHTTPError(err))
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("object storage returned HTTP %d (%s)", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	return nil
}

func (app *cliApp) downloadOriginalFromPresignedURL(
	ctx context.Context,
	presigned *client.PresignedDebugFileURL,
) (tempPath string, sha256Hex string, sizeBytes int64, err error) {
	if presigned == nil || strings.TrimSpace(presigned.URL) == "" {
		return "", "", 0, errors.New("server returned empty presigned download URL")
	}

	method := strings.TrimSpace(presigned.Method)
	if method == "" {
		method = http.MethodGet
	}

	req, err := http.NewRequestWithContext(ctx, method, presigned.URL, nil)
	if err != nil {
		return "", "", 0, fmt.Errorf("create presigned %s request: %w", method, sanitizePresignedHTTPError(err))
	}

	resp, err := app.transferHTTPClient().Do(req)
	if err != nil {
		return "", "", 0, fmt.Errorf("presigned %s download failed: %w", method, sanitizePresignedHTTPError(err))
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return "", "", 0, fmt.Errorf("object storage returned HTTP %d (%s)", resp.StatusCode, http.StatusText(resp.StatusCode))
	}

	tempFile, err := os.CreateTemp("", "observe-dif-rebuild-*")
	if err != nil {
		return "", "", 0, fmt.Errorf("create temp file for archived original: %w", err)
	}
	tempPath = tempFile.Name()
	cleanupTemp := true
	defer func() {
		_ = tempFile.Close()
		if cleanupTemp {
			_ = os.Remove(tempPath)
		}
	}()

	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tempFile, hasher), resp.Body)
	if copyErr != nil {
		return "", "", 0, fmt.Errorf("download archived original: %w", sanitizePresignedHTTPError(copyErr))
	}
	if closeErr := tempFile.Close(); closeErr != nil {
		return "", "", 0, fmt.Errorf("flush downloaded original: %w", closeErr)
	}

	cleanupTemp = false
	return tempPath, hex.EncodeToString(hasher.Sum(nil)), written, nil
}

// sanitizePresignedHTTPError strips any presigned URL (and its SigV4 query
// signature) from *url.Error so credentials can never leak to stderr or JSON.
func sanitizePresignedHTTPError(err error) error {
	if err == nil {
		return nil
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if urlErr.Err != nil {
			return fmt.Errorf("%s [redacted presigned URL]: %w", urlErr.Op, sanitizePresignedHTTPError(urlErr.Err))
		}
		return fmt.Errorf("%s [redacted presigned URL] failed", urlErr.Op)
	}
	return err
}

const symcacheConflictCodeUnsupportedVersion = "unsupported_symcache_version"

func apiErrorCode(apiErr *client.APIError) string {
	if apiErr == nil || strings.TrimSpace(apiErr.Body) == "" {
		return ""
	}
	var payload struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(apiErr.Body), &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.Code)
}

func formatSymcacheUploadError(err error) string {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) {
		return err.Error()
	}
	reason := strings.TrimSpace(apiErr.Message)
	if reason == "" {
		reason = http.StatusText(apiErr.StatusCode)
	}
	switch apiErr.StatusCode {
	case http.StatusBadRequest:
		return fmt.Sprintf("server rejected symcache (400): %s", reason)
	case http.StatusConflict:
		if apiErrorCode(apiErr) == symcacheConflictCodeUnsupportedVersion {
			return fmt.Sprintf("server version conflict (409): %s — upgrade the observe CLI to a compatible version", reason)
		}
		return fmt.Sprintf("server conflict (409): %s", reason)
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Sprintf("authentication rejected (%d): %s", apiErr.StatusCode, reason)
	default:
		return apiErr.Error()
	}
}

func hashAndSizeFile(filePath string) (string, int64, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", 0, err
	}
	defer func() {
		_ = file.Close()
	}()

	hasher := sha256.New()
	sizeBytes, err := io.Copy(hasher, file)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hasher.Sum(nil)), sizeBytes, nil
}

func closeSymbolicObjects(objects []*symbolic.Object) {
	for _, object := range objects {
		_ = object.Close()
	}
}

func writeDifsUploadTable(out io.Writer, summary difsUploadSummary) error {
	rows := make([][]string, 0, len(summary.Results))
	for _, item := range summary.Results {
		symcacheLabel := "-"
		if item.SymcacheBytes > 0 {
			symcacheLabel = formatBytesHuman(item.SymcacheBytes)
		}
		archiveLabel := nonEmptyOrDash(item.ArchiveStatus)
		detail := item.Error
		if detail == "" {
			detail = item.Reason
		}
		rows = append(rows, []string{
			nonEmptyOrDash(item.ObjectName),
			nonEmptyOrDash(item.DebugID),
			nonEmptyOrDash(item.Arch),
			item.Status,
			symcacheLabel,
			archiveLabel,
			nonEmptyOrDash(detail),
		})
	}
	return writeTable(
		out,
		[]string{"OBJECT", "DEBUG_ID", "ARCH", "STATUS", "SYMCACHE", "ARCHIVE", "DETAILS"},
		rows,
	)
}
