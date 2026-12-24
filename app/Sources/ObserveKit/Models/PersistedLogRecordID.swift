// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

/// Composite identity for a server-persisted log row combining its UTC daily partition (`YYYY-MM-DD`)
/// with the partition-local SQLite `logs.id`.
///
/// Each daily SQLite partition assigns its own `logs.id` starting at 1, so numeric row IDs repeat
/// across consecutive UTC days. Pairing the UTC partition day with ``recordID`` produces a stable,
/// timezone-independent identity shared across merging, deduplication, rendering, and expansion state.
public struct PersistedLogRecordID: Sendable, Hashable, Comparable, CustomStringConvertible {
    /// UTC Gregorian calendar day (`YYYY-MM-DD`) identifying the daily SQLite partition.
    public let utcPartitionDay: String

    /// Partition-local SQLite `logs.id` assigned by the server.
    public let recordID: Int64

    /// Canonical string identity (`"YYYY-MM-DD:<recordID>"`) used by `Identifiable` rows and expansion state.
    public var description: String {
        "\(utcPartitionDay):\(recordID)"
    }

    public init(utcPartitionDay: String, recordID: Int64) {
        self.utcPartitionDay = utcPartitionDay
        self.recordID = recordID
    }

    public init(timestamp: Date, recordID: Int64) {
        self.utcPartitionDay = Self.utcPartitionDay(for: timestamp)
        self.recordID = recordID
    }

    public static func < (lhs: PersistedLogRecordID, rhs: PersistedLogRecordID) -> Bool {
        if lhs.utcPartitionDay != rhs.utcPartitionDay {
            return lhs.utcPartitionDay < rhs.utcPartitionDay
        }
        return lhs.recordID < rhs.recordID
    }

    /// Computes the UTC Gregorian partition day (`YYYY-MM-DD`) for `timestamp`, strictly independent
    /// of the device's current time zone, calendar, and locale.
    public static func utcPartitionDay(for timestamp: Date) -> String {
        let components = utcCalendar.dateComponents([.year, .month, .day], from: timestamp)
        let year = components.year ?? 1970
        let month = components.month ?? 1
        let day = components.day ?? 1
        return "\(zeroPadded(year, width: 4))-\(zeroPadded(month, width: 2))-\(zeroPadded(day, width: 2))"
    }

    private static let utcCalendar: Calendar = {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = .gmt
        return calendar
    }()

    private static func zeroPadded(_ value: Int, width: Int) -> String {
        let digits = String(value.magnitude)
        let paddingCount = max(0, width - digits.count)
        let padded = String(repeating: "0", count: paddingCount) + digits
        return value < 0 ? "-\(padded)" : padded
    }
}
