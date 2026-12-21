import GuildMobileKit
import SwiftUI

/// Hosts GuildMobileKit's RootView; everything else lives in the package.
@main
struct GuildMobileApp: App {
    @State private var app = GuildApp.live(info: Bundle.main.infoDictionary ?? [:])

    var body: some Scene {
        WindowGroup {
            RootView(app: app)
        }
    }
}
