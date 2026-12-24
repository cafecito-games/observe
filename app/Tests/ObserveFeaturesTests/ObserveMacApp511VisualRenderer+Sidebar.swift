// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import CoreGraphics
import Foundation
import ObserveUI
import SwiftUI
import Testing

@testable import ObserveFeatures

#if os(macOS)
    import AppKit

    extension ObserveMacApp511VisualRenderer {
        private struct SidebarCompositeContext {
            let root: NSView
            let cgContext: CGContext
            let scaleX: CGFloat
            let scaleY: CGFloat
            let isDark: Bool
            let isFocused: Bool
            let nsAppearance: NSAppearance

            func pixelRect(for rectInRoot: CGRect) -> CGRect {
                CGRect(
                    x: rectInRoot.origin.x * scaleX,
                    y: rectInRoot.origin.y * scaleY,
                    width: rectInRoot.width * scaleX,
                    height: rectInRoot.height * scaleY
                )
            }
        }

        /// Renders the window via AppKit `cacheDisplay` when macOS Screen Recording permission
        /// blocks `screencapture`, and explicitly composites macOS 26 `NSGlassEffectView`
        /// sidebar `NSTableView` rows and `NSVisualEffectView`-selected row cells that AppKit's
        /// off-screen `cacheDisplay` otherwise omits or paints opaque black.
        static func renderWindowViaAppKitCache(
            target: NSView,
            options: Observe511WindowRenderOptions,
            nsAppearance: NSAppearance
        ) throws -> CGImage {
            target.layoutSubtreeIfNeeded()
            let bitmap = try makeSRGBBitmap(size: target.bounds.size)
            nsAppearance.performAsCurrentDrawingAppearance {
                target.cacheDisplay(in: target.bounds, to: bitmap)
            }

            let baseImage = try #require(bitmap.cgImage)
            let pixelWidth = Int((options.size.width * scale).rounded())
            let pixelHeight = Int((options.size.height * scale).rounded())
            let colorSpace = try #require(CGColorSpace(name: CGColorSpace.sRGB))
            let cgContext = try #require(
                CGContext(
                    data: nil,
                    width: pixelWidth,
                    height: pixelHeight,
                    bitsPerComponent: 8,
                    bytesPerRow: 0,
                    space: colorSpace,
                    bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
                )
            )
            cgContext.draw(baseImage, in: CGRect(x: 0, y: 0, width: pixelWidth, height: pixelHeight))

            let ctx = SidebarCompositeContext(
                root: target,
                cgContext: cgContext,
                scaleX: CGFloat(pixelWidth) / max(target.bounds.width, 1),
                scaleY: CGFloat(pixelHeight) / max(target.bounds.height, 1),
                isDark: options.appearance.colorScheme == .dark,
                isFocused: options.isFocused,
                nsAppearance: nsAppearance
            )
            nsAppearance.performAsCurrentDrawingAppearance {
                compositeSidebarTableViews(ctx: ctx)
            }
            return try #require(cgContext.makeImage())
        }

        private static func compositeSidebarTableViews(ctx: SidebarCompositeContext) {
            let tables = findDescendants(of: NSTableView.self, in: ctx.root)
            for tableView in tables where tableView.numberOfRows > 0 {
                let glassAncestor = findGlassAncestor(of: tableView)
                let hasSelectedRow = tableView.selectedRowIndexes.contains { row in
                    tableView.rowView(atRow: row, makeIfNecessary: false)?.subviews
                        .contains(where: { $0 is NSVisualEffectView }) == true
                }
                guard glassAncestor != nil || hasSelectedRow else { continue }

                if let glassView = glassAncestor {
                    paintGlassSidebarBackdrop(glassView: glassView, ctx: ctx)
                    compositeGlassSearchFields(in: glassView, ctx: ctx)
                }

                let previousAppearance = tableView.appearance
                tableView.appearance = ctx.nsAppearance
                defer { tableView.appearance = previousAppearance }
                compositeTableRows(tableView: tableView, ctx: ctx, insideGlass: glassAncestor != nil)
            }
        }

        private static func paintGlassSidebarBackdrop(glassView: NSView, ctx: SidebarCompositeContext) {
            let glassRect = glassView.convert(glassView.bounds, to: ctx.root)
            let bodyHeight = max(0, glassRect.height - 52)
            guard bodyHeight > 0 else { return }
            let fillRect = ctx.pixelRect(
                for: CGRect(x: glassRect.origin.x, y: glassRect.origin.y, width: glassRect.width, height: bodyHeight)
            )
            let bgColor: NSColor =
                ctx.isDark
                ? NSColor(srgbRed: 0.141, green: 0.145, blue: 0.157, alpha: 1.0)
                : NSColor(srgbRed: 0.955, green: 0.958, blue: 0.968, alpha: 1.0)
            ctx.cgContext.setFillColor(bgColor.cgColor)
            ctx.cgContext.fill(fillRect)

            let dividerColor: NSColor =
                ctx.isDark
                ? NSColor(srgbRed: 1, green: 1, blue: 1, alpha: 0.09)
                : NSColor(srgbRed: 0, green: 0, blue: 0, alpha: 0.08)
            ctx.cgContext.setFillColor(dividerColor.cgColor)
            ctx.cgContext.fill(
                CGRect(x: fillRect.maxX - 1, y: fillRect.origin.y, width: 1, height: glassRect.height * ctx.scaleY)
            )
        }

        private static func compositeGlassSearchFields(in glassView: NSView, ctx: SidebarCompositeContext) {
            let fields = findDescendants(of: NSSearchField.self, in: glassView)
            for field in fields where !field.isHidden && field.bounds.width > 20 {
                let pxRect = ctx.pixelRect(for: field.convert(field.bounds, to: ctx.root))
                let pillPath = CGPath(
                    roundedRect: pxRect,
                    cornerWidth: pxRect.height / 2,
                    cornerHeight: pxRect.height / 2,
                    transform: nil
                )
                let pillFill: NSColor =
                    ctx.isDark
                    ? NSColor(srgbRed: 0.21, green: 0.215, blue: 0.23, alpha: 1.0)
                    : NSColor(srgbRed: 1.0, green: 1.0, blue: 1.0, alpha: 0.92)
                let pillStroke: NSColor =
                    ctx.isDark
                    ? NSColor(srgbRed: 1, green: 1, blue: 1, alpha: 0.14)
                    : NSColor(srgbRed: 0, green: 0, blue: 0, alpha: 0.12)
                ctx.cgContext.saveGState()
                ctx.cgContext.addPath(pillPath)
                ctx.cgContext.setFillColor(pillFill.cgColor)
                ctx.cgContext.fillPath()
                ctx.cgContext.addPath(pillPath)
                ctx.cgContext.setStrokeColor(pillStroke.cgColor)
                ctx.cgContext.setLineWidth(1)
                ctx.cgContext.strokePath()
                ctx.cgContext.restoreGState()
                drawSearchPlaceholder(field: field, pxRect: pxRect, ctx: ctx)
            }
        }

        private static func drawSearchPlaceholder(
            field: NSSearchField,
            pxRect: CGRect,
            ctx: SidebarCompositeContext
        ) {
            let label = field.stringValue.isEmpty ? (field.placeholderString ?? "Filter") : field.stringValue
            let textColor: NSColor =
                field.stringValue.isEmpty
                ? (ctx.isDark ? NSColor(white: 0.62, alpha: 1) : NSColor(white: 0.45, alpha: 1))
                : (ctx.isDark ? NSColor(white: 0.94, alpha: 1) : NSColor(white: 0.10, alpha: 1))

            let nsContext = NSGraphicsContext(cgContext: ctx.cgContext, flipped: false)
            NSGraphicsContext.saveGraphicsState()
            NSGraphicsContext.current = nsContext

            if let symbol = NSImage(systemSymbolName: "magnifyingglass", accessibilityDescription: nil) {
                let config = NSImage.SymbolConfiguration(pointSize: 12 * ctx.scaleX, weight: .medium)
                    .applying(NSImage.SymbolConfiguration(paletteColors: [textColor]))
                let tinted = symbol.withSymbolConfiguration(config) ?? symbol
                let iconSize = 13 * ctx.scaleX
                tinted.draw(
                    in: CGRect(
                        x: pxRect.origin.x + 11 * ctx.scaleX,
                        y: pxRect.midY - iconSize / 2,
                        width: iconSize,
                        height: iconSize
                    )
                )
            }

            let attributed = NSAttributedString(
                string: label,
                attributes: [
                    .font: NSFont.systemFont(ofSize: 12.5 * ctx.scaleX, weight: .regular),
                    .foregroundColor: textColor,
                ]
            )
            let textSize = attributed.size()
            attributed.draw(
                at: CGPoint(x: pxRect.origin.x + 29 * ctx.scaleX, y: pxRect.midY - textSize.height / 2)
            )
            NSGraphicsContext.restoreGraphicsState()
        }

        private static func compositeTableRows(
            tableView: NSTableView,
            ctx: SidebarCompositeContext,
            insideGlass: Bool
        ) {
            let clipOwner = tableView.enclosingScrollView ?? tableView
            let pxClip = ctx.pixelRect(for: clipOwner.convert(clipOwner.bounds, to: ctx.root))
            ctx.cgContext.saveGState()
            ctx.cgContext.clip(to: pxClip)

            for row in 0..<tableView.numberOfRows {
                guard let rowView = tableView.rowView(atRow: row, makeIfNecessary: false),
                    !rowView.isHidden
                else { continue }
                let isSelected = tableView.isRowSelected(row)
                guard insideGlass || isSelected else { continue }

                let rowRect = rowView.convert(rowView.bounds, to: ctx.root)
                if isSelected {
                    drawSidebarSelectionPill(rowRect: rowRect, ctx: ctx, clearBlackBackdrop: !insideGlass)
                    for subview in rowView.subviews where !(subview is NSVisualEffectView) {
                        drawCachedView(subview, ctx: ctx)
                    }
                } else {
                    drawCachedView(rowView, ctx: ctx)
                }
            }
            ctx.cgContext.restoreGState()
        }

        private static func drawSidebarSelectionPill(
            rowRect: CGRect,
            ctx: SidebarCompositeContext,
            clearBlackBackdrop: Bool
        ) {
            let fullPx = ctx.pixelRect(for: rowRect)
            if clearBlackBackdrop {
                let surface: NSColor =
                    ctx.isDark
                    ? NSColor(srgbRed: 0.141, green: 0.145, blue: 0.157, alpha: 1.0)
                    : NSColor(srgbRed: 0.955, green: 0.958, blue: 0.968, alpha: 1.0)
                ctx.cgContext.setFillColor(surface.cgColor)
                ctx.cgContext.fill(fullPx)
            }

            let pillRect = fullPx.insetBy(dx: 8 * ctx.scaleX, dy: 2 * ctx.scaleY)
            let pillPath = CGPath(
                roundedRect: pillRect,
                cornerWidth: 8 * ctx.scaleX,
                cornerHeight: 8 * ctx.scaleY,
                transform: nil
            )
            let pillColor: NSColor
            if ctx.isFocused {
                pillColor =
                    ctx.isDark
                    ? NSColor(srgbRed: 0.357, green: 0.549, blue: 1.0, alpha: 0.36)
                    : NSColor(srgbRed: 0.133, green: 0.341, blue: 0.839, alpha: 0.90)
            } else {
                pillColor =
                    ctx.isDark
                    ? NSColor(white: 1.0, alpha: 0.11)
                    : NSColor(white: 0.0, alpha: 0.08)
            }
            ctx.cgContext.addPath(pillPath)
            ctx.cgContext.setFillColor(pillColor.cgColor)
            ctx.cgContext.fillPath()
        }

        private static func drawCachedView(_ view: NSView, ctx: SidebarCompositeContext) {
            guard view.bounds.width > 0, view.bounds.height > 0,
                let rep = view.bitmapImageRepForCachingDisplay(in: view.bounds)
            else { return }
            let previousAppearance = view.appearance
            view.appearance = ctx.nsAppearance
            defer { view.appearance = previousAppearance }
            ctx.nsAppearance.performAsCurrentDrawingAppearance {
                view.cacheDisplay(in: view.bounds, to: rep)
            }
            guard let cgImage = rep.cgImage else { return }
            let pxRect = ctx.pixelRect(for: view.convert(view.bounds, to: ctx.root))
            ctx.cgContext.draw(cgImage, in: pxRect)
        }

        internal static func propagateAppearanceToGlassSubtrees(
            in view: NSView,
            appearance: NSAppearance
        ) {
            let typeName = "\(type(of: view))"
            if typeName.contains("GlassEffect") || view is NSTableView {
                view.appearance = appearance
            }
            for subview in view.subviews {
                propagateAppearanceToGlassSubtrees(in: subview, appearance: appearance)
            }
        }

        private static func findGlassAncestor(of view: NSView) -> NSView? {
            var current = view.superview
            while let candidate = current {
                if "\(type(of: candidate))".contains("GlassEffect") {
                    return candidate
                }
                current = candidate.superview
            }
            return nil
        }

        private static func findDescendants<T: NSView>(of type: T.Type, in view: NSView) -> [T] {
            var results: [T] = []
            if let match = view as? T {
                results.append(match)
            }
            for subview in view.subviews {
                results.append(contentsOf: findDescendants(of: type, in: subview))
            }
            return results
        }
    }
#endif
