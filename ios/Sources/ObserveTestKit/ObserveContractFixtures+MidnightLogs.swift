// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension ObserveContractFixtures {
    /// Cross-midnight single-response `GET /v1/logs` fixture spanning consecutive UTC partitions
    /// (`2026-12-08` and `2026-12-09`) where both partitions assign SQLite row `id == 1`.
    public static func populatedMidnightLogs() throws -> LogPage {
        try ObserveWireDecoder.decodeLogPage(from: rawData(named: "logs_midnight", variant: .populated))
    }

    /// First page (`limit=2`) of the cross-midnight `GET /v1/logs` sequence with tied timestamps
    /// on `2026-12-09T00:00:00Z` and a live server-issued opaque `next_cursor`.
    public static func populatedMidnightLogsPage1() throws -> LogPage {
        try ObserveWireDecoder.decodeLogPage(from: rawData(named: "logs_midnight_page_1", variant: .populated))
    }

    /// Second page (`limit=2`) of the cross-midnight `GET /v1/logs` sequence returning the
    /// `2026-12-08T23:59:59Z` row with partition-local `id == 1`.
    public static func populatedMidnightLogsPage2() throws -> LogPage {
        try ObserveWireDecoder.decodeLogPage(from: rawData(named: "logs_midnight_page_2", variant: .populated))
    }
}
