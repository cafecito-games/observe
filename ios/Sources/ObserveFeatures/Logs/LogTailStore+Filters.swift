// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension LogTailStore {
    public func applyQueryText(_ queryText: String) {
        let normalized = queryText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard normalized != filter.queryText else {
            return
        }
        filter.queryText = normalized
        reload()
    }

    public func toggleLevel(_ level: LogLevel) {
        if filter.selectedLevels.contains(level) {
            filter.selectedLevels.remove(level)
        } else {
            filter.selectedLevels.insert(level)
        }
        reload()
    }

    public func setService(_ service: String) {
        let normalized = service.trimmingCharacters(in: .whitespacesAndNewlines)
        guard normalized != filter.service else {
            return
        }
        filter.service = normalized
        reload()
    }

    public func setEnvironment(_ environment: String) {
        let normalized = environment.trimmingCharacters(in: .whitespacesAndNewlines)
        guard normalized != filter.environment else {
            return
        }
        filter.environment = normalized
        reload()
    }

    public func setAttribute(key: String, value: String) {
        let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedKey.isEmpty, filter.attributes[trimmedKey] != value else {
            return
        }
        filter.attributes[trimmedKey] = value
        reload()
    }

    public func toggleAttribute(key: String, value: String) {
        let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedKey.isEmpty else {
            return
        }
        if filter.attributes[trimmedKey] == value {
            filter.attributes.removeValue(forKey: trimmedKey)
        } else {
            filter.attributes[trimmedKey] = value
        }
        reload()
    }

    public func removeAttribute(key: String) {
        guard filter.attributes.removeValue(forKey: key) != nil else {
            return
        }
        reload()
    }

    public func clearTraceFilter() {
        guard filter.traceID != nil else {
            return
        }
        filter.traceID = nil
        reload()
    }

    public func clearIssueFilter() {
        guard filter.issueGroupID != nil else {
            return
        }
        filter.issueGroupID = nil
        reload()
    }

    public func setTimeRange(_ timeRange: TimeRange) {
        guard timeRange != filter.timeRange else {
            return
        }
        filter.timeRange = timeRange
        reload()
    }

    public func clearAllFilters() {
        let resetFilter = LogFilterState(timeRange: filter.timeRange)
        guard resetFilter != filter else {
            return
        }
        filter = resetFilter
        reload()
    }
}
