// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

#if os(iOS)
    // Reviewed omission on macOS: camera QR scanning and AVFoundation are excluded on macOS.
    import AVFoundation
    import Testing

    @testable import ObserveFeatures

    @Suite("QR Scanner Hardware Selection")
    struct QRScannerTests {
        @Test("Back camera selection prefers multi-camera macro-capable devices before single wide-angle")
        func preferredCameraDeviceOrder() {
            let types = ObserveCameraDeviceSelector.preferredDeviceTypes
            #expect(
                types == [
                    .builtInTripleCamera,
                    .builtInDualWideCamera,
                    .builtInDualCamera,
                    .builtInWideAngleCamera,
                ])
        }
    }
#endif
