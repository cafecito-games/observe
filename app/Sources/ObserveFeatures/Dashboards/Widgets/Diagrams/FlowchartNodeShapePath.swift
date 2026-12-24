// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import SwiftUI

/// Pure `Path` factory mapping canonical Mermaid flowchart node shape names to vector outlines.
internal enum FlowchartNodeShapePath {
    static func path(for shape: String, in rect: CGRect) -> Path {
        if let basic = basicShapePath(for: shape, in: rect) {
            return basic
        }
        if let polygon = polygonShapePath(for: shape, in: rect) {
            return polygon
        }
        return RoundedRectangle(cornerRadius: 6, style: .continuous).path(in: rect)
    }

    private static func basicShapePath(for shape: String, in rect: CGRect) -> Path? {
        switch shape {
        case "rounded":
            return RoundedRectangle(cornerRadius: 10, style: .continuous).path(in: rect)
        case "stadium":
            return Capsule(style: .continuous).path(in: rect)
        case "circle", "dbl-circ", "sm-circ", "f-circ", "fr-circ", "cross-circ":
            return Path(ellipseIn: rect)
        case "cyl", "h-cyl", "lin-cyl", "datastore":
            return cylinderPath(in: rect)
        default:
            return nil
        }
    }

    private static func polygonShapePath(for shape: String, in rect: CGRect) -> Path? {
        switch shape {
        case "diam":
            return diamondPath(in: rect)
        case "hex":
            return hexagonPath(in: rect)
        case "lean-r":
            return parallelogramPath(in: rect, leanRight: true)
        case "lean-l":
            return parallelogramPath(in: rect, leanRight: false)
        case "trap-b":
            return trapezoidPath(in: rect, widerBottom: true)
        case "trap-t":
            return trapezoidPath(in: rect, widerBottom: false)
        case "odd":
            return flagPath(in: rect)
        default:
            return nil
        }
    }

    private static func diamondPath(in rect: CGRect) -> Path {
        Path { path in
            path.move(to: CGPoint(x: rect.midX, y: rect.minY))
            path.addLine(to: CGPoint(x: rect.maxX, y: rect.midY))
            path.addLine(to: CGPoint(x: rect.midX, y: rect.maxY))
            path.addLine(to: CGPoint(x: rect.minX, y: rect.midY))
            path.closeSubpath()
        }
    }

    private static func hexagonPath(in rect: CGRect) -> Path {
        let indent = min(18, rect.width * 0.18)
        return Path { path in
            path.move(to: CGPoint(x: rect.minX + indent, y: rect.minY))
            path.addLine(to: CGPoint(x: rect.maxX - indent, y: rect.minY))
            path.addLine(to: CGPoint(x: rect.maxX, y: rect.midY))
            path.addLine(to: CGPoint(x: rect.maxX - indent, y: rect.maxY))
            path.addLine(to: CGPoint(x: rect.minX + indent, y: rect.maxY))
            path.addLine(to: CGPoint(x: rect.minX, y: rect.midY))
            path.closeSubpath()
        }
    }

    private static func cylinderPath(in rect: CGRect) -> Path {
        let capHeight = min(14, rect.height * 0.24)
        let halfCap = capHeight / 2
        return Path { path in
            path.move(to: CGPoint(x: rect.minX, y: rect.minY + halfCap))
            path.addQuadCurve(
                to: CGPoint(x: rect.maxX, y: rect.minY + halfCap),
                control: CGPoint(x: rect.midX, y: rect.minY - halfCap * 0.6)
            )
            path.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY - halfCap))
            path.addQuadCurve(
                to: CGPoint(x: rect.minX, y: rect.maxY - halfCap),
                control: CGPoint(x: rect.midX, y: rect.maxY + halfCap * 0.6)
            )
            path.closeSubpath()
        }
    }

    private static func parallelogramPath(in rect: CGRect, leanRight: Bool) -> Path {
        let skew = min(16, rect.width * 0.16)
        return Path { path in
            if leanRight {
                path.move(to: CGPoint(x: rect.minX + skew, y: rect.minY))
                path.addLine(to: CGPoint(x: rect.maxX, y: rect.minY))
                path.addLine(to: CGPoint(x: rect.maxX - skew, y: rect.maxY))
                path.addLine(to: CGPoint(x: rect.minX, y: rect.maxY))
            } else {
                path.move(to: CGPoint(x: rect.minX, y: rect.minY))
                path.addLine(to: CGPoint(x: rect.maxX - skew, y: rect.minY))
                path.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY))
                path.addLine(to: CGPoint(x: rect.minX + skew, y: rect.maxY))
            }
            path.closeSubpath()
        }
    }

    private static func trapezoidPath(in rect: CGRect, widerBottom: Bool) -> Path {
        let inset = min(16, rect.width * 0.16)
        return Path { path in
            if widerBottom {
                path.move(to: CGPoint(x: rect.minX + inset, y: rect.minY))
                path.addLine(to: CGPoint(x: rect.maxX - inset, y: rect.minY))
                path.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY))
                path.addLine(to: CGPoint(x: rect.minX, y: rect.maxY))
            } else {
                path.move(to: CGPoint(x: rect.minX, y: rect.minY))
                path.addLine(to: CGPoint(x: rect.maxX, y: rect.minY))
                path.addLine(to: CGPoint(x: rect.maxX - inset, y: rect.maxY))
                path.addLine(to: CGPoint(x: rect.minX + inset, y: rect.maxY))
            }
            path.closeSubpath()
        }
    }

    private static func flagPath(in rect: CGRect) -> Path {
        let notch = min(16, rect.width * 0.16)
        return Path { path in
            path.move(to: CGPoint(x: rect.minX, y: rect.minY))
            path.addLine(to: CGPoint(x: rect.maxX, y: rect.minY))
            path.addLine(to: CGPoint(x: rect.maxX, y: rect.maxY))
            path.addLine(to: CGPoint(x: rect.minX, y: rect.maxY))
            path.addLine(to: CGPoint(x: rect.minX + notch, y: rect.midY))
            path.closeSubpath()
        }
    }
}
