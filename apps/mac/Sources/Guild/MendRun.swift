import AgentKit
import SwiftUI

enum MendOutcome {
    case started(String)
    case budgetWarning(String)
    case failed(String)
}

extension AppModel {
    /// Starts a Mend run: on a commission's pull request (`project`'s, empty for the main one) when `workID` is given, otherwise on pull request `pr`
    /// of `repo`. The daemon writes the prompt and names the session; an empty model means its worker-model setting.
    /// A budget warning comes back so the caller can confirm it.
    func startMend(workID: String? = nil, project: String = "", repo: String = "", pr: Int = 0, model: String, fix: MendFix, note: String,
                   confirmBudget: Bool = false) async -> MendOutcome {
        let body = PullRequestPage.mendBody(repo: workID == nil ? repo : nil, pr: workID == nil ? pr : nil,
                                            model: model, fix: fix, note: note, confirmBudget: confirmBudget)
        do {
            let row = try await postJSON(workID.map { "/v1/work/\($0)/mend" + PullRequestPage.repoQuery(project) } ?? "/v1/mend", body)
            await reloadSessions()
            if let workID { workController(for: workID).receive() }
            return .started(row.str("id"))
        } catch {
            let e = error as? DaemonError
            if e?.status == 409, let warning = e?.payload.str("budget_warning"), !warning.isEmpty, !confirmBudget {
                return .budgetWarning(warning)
            }
            return .failed(errorText(error))
        }
    }
}
