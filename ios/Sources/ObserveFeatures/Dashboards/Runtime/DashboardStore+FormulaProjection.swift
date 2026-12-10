// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit

extension DashboardStore {
    internal func assembleFormulaWidgetData(
        result: BatchMetricsResult,
        target: DashboardFormulaTarget?
    ) -> Result<DashboardWidgetData, ObserveError> {
        guard let target else {
            return .failure(
                .mappingFailed(
                    type: "DashboardWidgetData",
                    field: "formulaTarget",
                    reason: "Missing formula target metadata for batch metric widget."
                )
            )
        }
        guard let primaryFormula = result.formula(named: target.primaryFormulaName) else {
            return .failure(
                .mappingFailed(
                    type: "BatchMetricsResult",
                    field: "formulas",
                    reason: "Batch metric response did not include formula '\(target.primaryFormulaName)'."
                )
            )
        }
        var sparklineFormula: BatchFormulaResult?
        if let sparklineName = target.sparklineFormulaName {
            guard let resolvedSparkline = result.formula(named: sparklineName) else {
                return .failure(
                    .mappingFailed(
                        type: "BatchMetricsResult",
                        field: "formulas",
                        reason: "Batch metric response did not include sparkline formula '\(sparklineName)'."
                    )
                )
            }
            sparklineFormula = resolvedSparkline
        }
        return .success(
            .formula(
                DashboardFormulaWidgetData(
                    from: result.from,
                    to: result.to,
                    step: result.step,
                    primary: primaryFormula,
                    sparkline: sparklineFormula
                )
            )
        )
    }
}
