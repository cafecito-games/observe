// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation

private struct ParsedGoDurationNumber {
    let integerPart: Int64
    let fractionValue: Int64
    let fractionScale: Int64
    let nextIndex: Int
}

extension TimeRange {
    private enum GoDurationParser {
        private static let maxNanoseconds: Int64 = Int64.max
        private static let nanosecondsPerSecond: Double = 1_000_000_000

        private static let unitMultipliers: [String: Int64] = [
            "ns": 1,
            "us": 1_000,
            "µs": 1_000,
            "μs": 1_000,
            "ms": 1_000_000,
            "s": 1_000_000_000,
            "m": 60 * 1_000_000_000,
            "h": 3_600 * 1_000_000_000,
        ]

        static func parsePositiveNanoseconds(_ raw: String) -> Int64? {
            let scalars = Array(raw.unicodeScalars)
            guard !scalars.isEmpty else {
                return nil
            }

            var index = 0
            if scalars[index] == "+" {
                index += 1
            } else if scalars[index] == "-" {
                return nil
            }

            guard index < scalars.count else {
                return nil
            }

            var totalNanoseconds: Int64 = 0
            while index < scalars.count {
                guard let (componentNanoseconds, nextIndex) = parseComponent(scalars: scalars, startIndex: index) else {
                    return nil
                }
                let (updatedTotal, overflow) = totalNanoseconds.addingReportingOverflow(componentNanoseconds)
                guard !overflow else {
                    return nil
                }
                totalNanoseconds = updatedTotal
                index = nextIndex
            }

            guard totalNanoseconds > 0 else {
                return nil
            }
            return totalNanoseconds
        }

        static func parsePositive(_ raw: String) -> TimeInterval? {
            guard let totalNanoseconds = parsePositiveNanoseconds(raw) else {
                return nil
            }
            let seconds = Double(totalNanoseconds) / nanosecondsPerSecond
            guard seconds.isFinite, seconds > 0 else {
                return nil
            }
            return seconds
        }

        private static func parseComponent(
            scalars: [Unicode.Scalar],
            startIndex: Int
        ) -> (nanoseconds: Int64, nextIndex: Int)? {
            guard let number = parseNumber(scalars: scalars, startIndex: startIndex),
                let (unit, afterUnitIndex) = parseUnit(scalars: scalars, startIndex: number.nextIndex),
                let multiplier = unitMultipliers[unit]
            else {
                return nil
            }

            let (wholeNanoseconds, wholeOverflow) = number.integerPart.multipliedReportingOverflow(by: multiplier)
            guard !wholeOverflow else {
                return nil
            }

            let fractionalNanoseconds: Int64
            if number.fractionScale > 1 {
                let scaled = (Double(number.fractionValue) * Double(multiplier)) / Double(number.fractionScale)
                guard scaled.isFinite, scaled <= Double(maxNanoseconds) else {
                    return nil
                }
                fractionalNanoseconds = Int64(scaled)
            } else {
                fractionalNanoseconds = 0
            }

            let (componentNanoseconds, overflow) = wholeNanoseconds.addingReportingOverflow(fractionalNanoseconds)
            guard !overflow else {
                return nil
            }
            return (componentNanoseconds, afterUnitIndex)
        }

        private static func parseNumber(
            scalars: [Unicode.Scalar],
            startIndex: Int
        ) -> ParsedGoDurationNumber? {
            var index = startIndex
            var integerPart: Int64 = 0
            var hasIntegerDigits = false

            while index < scalars.count, let digit = asciiDigitValue(scalars[index]) {
                hasIntegerDigits = true
                let (multiplied, mulOverflow) = integerPart.multipliedReportingOverflow(by: 10)
                guard !mulOverflow else {
                    return nil
                }
                let (added, addOverflow) = multiplied.addingReportingOverflow(digit)
                guard !addOverflow else {
                    return nil
                }
                integerPart = added
                index += 1
            }

            var fractionValue: Int64 = 0
            var fractionScale: Int64 = 1
            var hasFractionDigits = false

            if index < scalars.count, scalars[index] == "." {
                index += 1
                var overflowedFraction = false
                while index < scalars.count, let digit = asciiDigitValue(scalars[index]) {
                    hasFractionDigits = true
                    if !overflowedFraction {
                        let (nextScale, scaleOverflow) = fractionScale.multipliedReportingOverflow(by: 10)
                        let (scaledValue, valueOverflow) = fractionValue.multipliedReportingOverflow(by: 10)
                        let (nextValue, addOverflow) = scaledValue.addingReportingOverflow(digit)
                        if scaleOverflow || valueOverflow || addOverflow {
                            overflowedFraction = true
                        } else {
                            fractionScale = nextScale
                            fractionValue = nextValue
                        }
                    }
                    index += 1
                }
            }

            guard hasIntegerDigits || hasFractionDigits else {
                return nil
            }
            return ParsedGoDurationNumber(
                integerPart: integerPart,
                fractionValue: fractionValue,
                fractionScale: fractionScale,
                nextIndex: index
            )
        }

        private static func parseUnit(
            scalars: [Unicode.Scalar],
            startIndex: Int
        ) -> (unit: String, nextIndex: Int)? {
            var index = startIndex
            while index < scalars.count {
                let scalar = scalars[index]
                if asciiDigitValue(scalar) != nil || scalar == "." {
                    break
                }
                index += 1
            }
            guard index > startIndex else {
                return nil
            }
            let unit = String(String.UnicodeScalarView(scalars[startIndex..<index]))
            return (unit, index)
        }

        private static func asciiDigitValue(_ scalar: Unicode.Scalar) -> Int64? {
            guard scalar.value >= 48 && scalar.value <= 57 else {
                return nil
            }
            return Int64(scalar.value - 48)
        }
    }

    /// Parses a strictly positive, finite Go `time.ParseDuration` string into exact nanoseconds.
    ///
    /// Accepts compound forms such as `"1h30m"`, `"500ms"`, `"1.5m"`, and `"10s"`.
    /// Rejects zero, negative values, whitespace, unknown units (such as `"d"`), and overflow.
    public static func parsePositiveGoDurationNanoseconds(_ raw: String) -> Int64? {
        GoDurationParser.parsePositiveNanoseconds(raw)
    }

    /// Parses a strictly positive, finite Go `time.ParseDuration` string into seconds.
    ///
    /// Accepts compound forms such as `"1h30m"`, `"500ms"`, `"1.5m"`, and `"10s"`.
    /// Rejects zero, negative values, whitespace, unknown units (such as `"d"`), and overflow.
    public static func parsePositiveGoDuration(_ raw: String) -> TimeInterval? {
        GoDurationParser.parsePositive(raw)
    }
}
