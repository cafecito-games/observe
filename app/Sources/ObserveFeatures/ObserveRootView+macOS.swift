// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

import Foundation
import ObserveKit
import SwiftUI

#if os(macOS)
    extension ObserveRootView {
        internal func syncRouteFromShellStore() {
            guard let windowRouteBinding, let shellStore else {
                return
            }
            let nextRoute = ObserveWindowRoute(
                serverID: shellStore.activeServer?.id,
                destination: ObserveWindowDestination(
                    sidebarSelection: shellStore.router.sidebarSelection
                )
            )
            if windowRouteBinding.wrappedValue != nextRoute {
                windowRouteBinding.wrappedValue = nextRoute
            }
        }

        internal func makeEnrollmentCommandTarget(
            shellStore: ObserveAppShellStore,
            notice: ObserveEnrollmentNotice?
        ) -> ObserveWindowCommandTarget {
            let isRevoked: Bool
            if case .tokenRevoked = notice {
                isRevoked = true
            } else {
                isRevoked = false
            }
            return ObserveWindowCommandTarget.enrollment(
                activeRange: shellStore.selectedTimeRange,
                enrolledProfiles: shellStore.enrolledProfiles,
                isServerRevoked: isRevoked,
                switchServer: { serverID in
                    Task { await shellStore.switchServer(to: serverID) }
                }
            )
        }
    }
#endif
