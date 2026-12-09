// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package model

// ResymbolicateEventsResult summarizes a repair symbolication pass over stored events.
type ResymbolicateEventsResult struct {
	EventsScanned        int      `json:"events_scanned" doc:"Total candidate events inspected."`
	EventsResymbolicated int      `json:"events_resymbolicated" doc:"Events whose symbolication status or resolved frames changed."`
	EventsMoved          int      `json:"events_moved" doc:"Events whose fingerprinted issue group_id changed."`
	AbandonedGroups      []string `json:"abandoned_groups" doc:"Sorted issue group IDs whose event count dropped to zero."`
	Unchanged            int      `json:"unchanged" doc:"Candidate events whose symbolication status, resolved frames, and group_id did not change."`
	DryRun               bool     `json:"dry_run" doc:"True when enrichment was previewed without mutating stored events or issue groups."`
}
