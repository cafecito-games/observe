// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import ObserveUI
import SwiftUI
import Textual

/// Observe-themed `StructuredText.Style` adapting typography, spacing, borders, block quotes,
/// tables, code blocks, and thematic breaks across Light/Dark appearances, Dynamic Type, and
/// `.viewer` / `.glance` presentation modes.
internal struct ObserveNoteStructuredTextStyle: StructuredText.Style {
    let presentationMode: DashboardPresentationMode

    var inlineStyle: InlineStyle {
        InlineStyle()
            .code(
                .monospaced,
                .fontScale(0.9),
                .foregroundColor(.noteTextPrimary),
                .backgroundColor(.noteSurfaceRecessed)
            )
            .strong(.fontWeight(.semibold), .foregroundColor(.noteTextPrimary))
            .emphasis(.italic)
            .strikethrough(.strikethroughStyle(.single), .foregroundColor(.noteTextTertiary))
            .link(
                .foregroundColor(.noteAccentText),
                .fontWeight(.semibold),
                .underlineStyle(.single)
            )
    }

    var headingStyle: ObserveNoteHeadingStyle {
        ObserveNoteHeadingStyle(presentationMode: presentationMode)
    }

    var paragraphStyle: ObserveNoteParagraphStyle {
        ObserveNoteParagraphStyle()
    }

    var blockQuoteStyle: ObserveNoteBlockQuoteStyle {
        ObserveNoteBlockQuoteStyle()
    }

    var codeBlockStyle: ObserveNoteCodeBlockStyle {
        ObserveNoteCodeBlockStyle()
    }

    var listItemStyle: StructuredText.DefaultListItemStyle {
        .default(markerSpacing: .fontScaled(0.45))
    }

    var unorderedListMarker: StructuredText.HierarchicalSymbolListMarker {
        .hierarchical(.disc, .circle, .square)
    }

    var orderedListMarker: StructuredText.DecimalListMarker {
        .decimal
    }

    var tableStyle: ObserveNoteTableStyle {
        ObserveNoteTableStyle()
    }

    var tableCellStyle: ObserveNoteTableCellStyle {
        ObserveNoteTableCellStyle(presentationMode: presentationMode)
    }

    var thematicBreakStyle: ObserveNoteThematicBreakStyle {
        ObserveNoteThematicBreakStyle()
    }
}

internal struct ObserveNoteHeadingStyle: StructuredText.HeadingStyle {
    let presentationMode: DashboardPresentationMode

    private static let viewerFontScales: [CGFloat] = [1.22, 1.08, 1.0, 0.94, 0.9, 0.88]
    private static let glanceFontScales: [CGFloat] = [1.28, 1.12, 1.04, 0.96, 0.92, 0.9]

    func makeBody(configuration: Configuration) -> some View {
        let clampedLevel = max(1, min(configuration.headingLevel, 6))
        let scales = presentationMode == .glance ? Self.glanceFontScales : Self.viewerFontScales
        let scale = scales[clampedLevel - 1]
        let color = clampedLevel >= 5 ? ObserveColors.textSecondary : ObserveColors.textPrimary

        configuration.label
            .foregroundStyle(color)
            .fontWeight(.semibold)
            .textual.fontScale(scale)
            .textual.lineSpacing(.fontScaled(0.15))
            .textual.blockSpacing(.fontScaled(top: 0.65, bottom: 0.25))
            .accessibilityAddTraits(.isHeader)
    }
}

internal struct ObserveNoteParagraphStyle: StructuredText.ParagraphStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .textual.lineSpacing(.fontScaled(0.2))
            .textual.blockSpacing(.fontScaled(top: 0.4, bottom: 0.4))
    }
}

internal struct ObserveNoteBlockQuoteStyle: StructuredText.BlockQuoteStyle {
    func makeBody(configuration: Configuration) -> some View {
        HStack(alignment: .top, spacing: ObserveSpacing.sm) {
            RoundedRectangle(cornerRadius: 2, style: .continuous)
                .fill(ObserveColors.accent)
                .frame(width: 3)
                .accessibilityHidden(true)

            configuration.label
                .foregroundStyle(ObserveColors.textSecondary)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.vertical, ObserveSpacing.xs)
        .padding(.horizontal, ObserveSpacing.sm)
        .background(ObserveColors.surfaceRecessed.opacity(0.65))
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        .textual.blockSpacing(.fontScaled(top: 0.45, bottom: 0.45))
    }
}

internal struct ObserveNoteCodeBlockStyle: StructuredText.CodeBlockStyle {
    func makeBody(configuration: Configuration) -> some View {
        Overflow {
            configuration.label
                .textual.lineSpacing(.fontScaled(0.2))
                .textual.fontScale(0.88)
                .fixedSize(horizontal: false, vertical: true)
                .monospaced()
                .padding(ObserveSpacing.sm)
        }
        .background(ObserveColors.surfaceRecessed)
        .overlay(
            RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                .stroke(ObserveColors.borderSubtle, lineWidth: 1)
        )
        .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        .textual.blockSpacing(.fontScaled(top: 0.45, bottom: 0.45))
    }
}

internal struct ObserveNoteTableStyle: StructuredText.TableStyle {
    private static let borderWidth: CGFloat = 1

    func makeBody(configuration: Configuration) -> some View {
        Overflow {
            configuration.label
                .fixedSize(horizontal: false, vertical: true)
                .textual.tableBackground { layout in
                    Canvas { context, _ in
                        if let firstRow = layout.rowIndices.first {
                            context.fill(
                                Path(layout.rowBounds(firstRow).integral),
                                with: .style(DynamicColor.noteSurfaceRecessed)
                            )
                        }
                        for row in layout.rowIndices.dropFirst() where row.isMultiple(of: 2) {
                            context.fill(
                                Path(layout.rowBounds(row).integral),
                                with: .style(DynamicColor.noteTableStripe)
                            )
                        }
                    }
                }
                .textual.tableOverlay { layout in
                    Canvas { context, _ in
                        for divider in layout.dividers() {
                            context.fill(
                                Path(divider),
                                with: .style(DynamicColor.noteBorderSubtle)
                            )
                        }
                    }
                }
                .padding(Self.borderWidth)
                .overlay(
                    RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous)
                        .stroke(ObserveColors.borderSubtle, lineWidth: Self.borderWidth)
                )
                .clipShape(RoundedRectangle(cornerRadius: ObserveRadius.sm, style: .continuous))
        }
        .textual.tableCellSpacing(horizontal: Self.borderWidth, vertical: Self.borderWidth)
        .textual.blockSpacing(.fontScaled(top: 0.45, bottom: 0.45))
    }
}

internal struct ObserveNoteTableCellStyle: StructuredText.TableCellStyle {
    let presentationMode: DashboardPresentationMode

    func makeBody(configuration: Configuration) -> some View {
        let isHeader = configuration.row == 0
        let horizontalPadding = presentationMode == .glance ? ObserveSpacing.md : ObserveSpacing.sm
        let verticalPadding = presentationMode == .glance ? ObserveSpacing.sm : ObserveSpacing.xs

        configuration.label
            .fontWeight(isHeader ? .semibold : .regular)
            .foregroundStyle(isHeader ? ObserveColors.textPrimary : ObserveColors.textSecondary)
            .padding(.vertical, verticalPadding)
            .padding(.horizontal, horizontalPadding)
            .textual.lineSpacing(.fontScaled(0.15))
    }
}

internal struct ObserveNoteThematicBreakStyle: StructuredText.ThematicBreakStyle {
    func makeBody(configuration _: Configuration) -> some View {
        Rectangle()
            .fill(ObserveColors.borderSubtle)
            .frame(height: 1)
            .textual.blockSpacing(.fontScaled(top: 0.6, bottom: 0.6))
            .accessibilityHidden(true)
    }
}

extension StructuredText.HighlighterTheme {
    internal static let observe = StructuredText.HighlighterTheme(
        foregroundColor: .noteTextPrimary,
        backgroundColor: .noteSurfaceRecessed,
        tokenProperties: [
            .comment: AnyTextProperty(.foregroundColor(.noteTextTertiary)),
            .blockComment: AnyTextProperty(.foregroundColor(.noteTextTertiary)),
            .docComment: AnyTextProperty(.foregroundColor(.noteTextTertiary)),
            .keyword: AnyTextProperty(.foregroundColor(.noteAccentText), .fontWeight(.medium)),
            .builtin: AnyTextProperty(.foregroundColor(.noteAccentText)),
            .string: AnyTextProperty(.foregroundColor(.noteSeverityHealthy)),
            .char: AnyTextProperty(.foregroundColor(.noteSeverityHealthy)),
            .number: AnyTextProperty(.foregroundColor(.noteSeverityWarning)),
            .boolean: AnyTextProperty(.foregroundColor(.noteSeverityWarning)),
            .constant: AnyTextProperty(.foregroundColor(.noteSeverityWarning)),
            .function: AnyTextProperty(.foregroundColor(.noteCodeFunction)),
            .className: AnyTextProperty(.foregroundColor(.noteCodeFunction)),
            .property: AnyTextProperty(.foregroundColor(.noteTextPrimary)),
            .operator: AnyTextProperty(.foregroundColor(.noteTextSecondary)),
            .punctuation: AnyTextProperty(.foregroundColor(.noteTextTertiary)),
        ]
    )
}

extension DynamicColor {
    fileprivate static let noteTextPrimary = DynamicColor(
        light: ObserveColorPalette.light.textPrimary.swiftUIColor,
        dark: ObserveColorPalette.dark.textPrimary.swiftUIColor
    )
    fileprivate static let noteTextSecondary = DynamicColor(
        light: ObserveColorPalette.light.textSecondary.swiftUIColor,
        dark: ObserveColorPalette.dark.textSecondary.swiftUIColor
    )
    fileprivate static let noteTextTertiary = DynamicColor(
        light: ObserveColorPalette.light.textTertiary.swiftUIColor,
        dark: ObserveColorPalette.dark.textTertiary.swiftUIColor
    )
    fileprivate static let noteAccentText = DynamicColor(
        light: ObserveColorPalette.light.accentText.swiftUIColor,
        dark: ObserveColorPalette.dark.accentText.swiftUIColor
    )
    fileprivate static let noteSurfaceRecessed = DynamicColor(
        light: ObserveColorPalette.light.surfaceRecessed.swiftUIColor,
        dark: ObserveColorPalette.dark.surfaceRecessed.swiftUIColor
    )
    fileprivate static let noteTableStripe = DynamicColor(
        light: ObserveColorPalette.light.surfaceRecessed.swiftUIColor.opacity(0.45),
        dark: ObserveColorPalette.dark.surfaceRecessed.swiftUIColor.opacity(0.45)
    )
    fileprivate static let noteBorderSubtle = DynamicColor(
        light: ObserveColorPalette.light.borderSubtle.swiftUIColor,
        dark: ObserveColorPalette.dark.borderSubtle.swiftUIColor
    )
    fileprivate static let noteSeverityHealthy = DynamicColor(
        light: ObserveColorPalette.light.severityHealthy.swiftUIColor,
        dark: ObserveColorPalette.dark.severityHealthy.swiftUIColor
    )
    fileprivate static let noteSeverityWarning = DynamicColor(
        light: ObserveColorPalette.light.severityWarning.swiftUIColor,
        dark: ObserveColorPalette.dark.severityWarning.swiftUIColor
    )
    fileprivate static let noteCodeFunction = DynamicColor(
        light: ObserveColorPalette.light.chartSeriesColor(at: 4).swiftUIColor,
        dark: ObserveColorPalette.dark.chartSeriesColor(at: 4).swiftUIColor
    )
}
