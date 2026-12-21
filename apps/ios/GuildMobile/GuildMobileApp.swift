import GuildMobileKit
import SwiftUI
import UIKit

/// Hosts GuildMobileKit's RootView; everything else lives in the package.
@main
struct GuildMobileApp: App {
    @State private var app = GuildApp.live(info: Bundle.main.infoDictionary ?? [:], deviceName: UIDevice.current.name)

    var body: some Scene {
        WindowGroup {
            RootView(app: app)
        }
    }
}
