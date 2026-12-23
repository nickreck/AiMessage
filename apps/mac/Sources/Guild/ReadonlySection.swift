import SwiftUI

/// The "Read-only sessions" part of Settings > Tools: what planners and reviewers may do beyond the defaults.
struct ReadonlySection: View {
    @Binding var commands: String
    @Binding var settings: String
    @Binding var websites: String

    var body: some View {
        Section {
            TextField("Extra commands planners and reviewers may run (comma separated)", text: $commands)
            TextField("Extra settings they may set (comma separated)", text: $settings)
            TextField("Websites they may reach (comma separated)", text: $websites)
        } header: { Text("Read-only sessions") } footer: {
            Text("Planners and reviewers can read and check your work but not change it. Add what they are missing here. Websites are listed by name, such as github.com or *.example.com. Saving refuses anything unsafe.")
        }
    }
}
