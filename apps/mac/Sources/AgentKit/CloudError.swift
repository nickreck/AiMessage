import Foundation

/// Why a call to the Guild cloud failed. The service's error codes each have their own case, so
/// the apps can say what to do next.
public enum CloudError: Error, Equatable, LocalizedError {
    /// 401: GitHub refused the token (expired or revoked); signing in again fixes it.
    case signInAgain
    /// 403 code repo: the account lacks the repo access the call needs (read to view, write to
    /// send commands). The message is the service's.
    case noRepoAccess(String)
    /// 403 or 409 code machine: the Mac is someone else's, or does not sync the repo.
    case machineRefused(String)
    /// 503 code github_unreachable: the cloud could not ask GitHub who is calling.
    case githubUnreachable
    /// 403 code owner_only: only the account that owns the commission may do this, as only its owner may skip a piece.
    case ownerOnly(String)
    /// 409 code not_owner: another Mac owns the record.
    case notOwner(String)
    /// 409 code answered: the command already has its result.
    case alreadyAnswered(String)
    /// 404: no such record or command.
    case notFound(String)
    /// 429 code too_many_devices: the person already has the most phones the cloud takes for the repo.
    case tooManyDevices(String)
    /// Any other failing status, with the service's code and message (both may be empty, as
    /// when CloudFront answers instead of the service).
    case refused(status: Int, code: String, message: String)
    /// No answer: the network is down or the address is wrong.
    case unreachable(String)
    /// A success whose body could not be read.
    case badAnswer(String)

    public var errorDescription: String? {
        switch self {
        case .signInAgain: return "Sign in with GitHub again."
        case .noRepoAccess: return "Your GitHub account can't do this in that repo. If it is private, install the Guild app on it in GitHub, then try again."
        case .machineRefused(let message): return message.isEmpty ? "That Mac can't take this." : message
        case .githubUnreachable: return "Guild cloud can't reach GitHub right now."
        case .ownerOnly: return "Only the commission's owner can skip a piece."
        case .notOwner: return "Another Mac runs this item."
        case .alreadyAnswered: return "This was already answered."
        case .notFound: return "It's no longer there."
        case .tooManyDevices: return "You already use Guild on too many phones. Sign out on one you no longer use."
        case let .refused(status, _, message): return message.isEmpty ? "Guild cloud answered with status \(status)." : message
        case .unreachable: return "Can't reach Guild cloud."
        case .badAnswer: return "Guild cloud sent an answer the app can't read."
        }
    }

    /// Whether trying again later may work by itself; the others need the person to act.
    public var isRetryable: Bool {
        switch self {
        case .githubUnreachable, .unreachable: return true
        case let .refused(status, _, _): return status >= 500 || status == 429
        default: return false
        }
    }

    /// The error a failing response carries, from its status and its (capped) body.
    static func from(status: Int, body: Data) -> CloudError {
        let reply = try? JSONDecoder().decode(CloudErrorBody.self, from: body)
        let code = reply?.code ?? "", message = reply?.error ?? ""
        switch (status, code) {
        case (401, _): return .signInAgain
        case (403, "repo"): return .noRepoAccess(message)
        case (403, "machine"), (409, "machine"): return .machineRefused(message)
        case (503, "github_unreachable"): return .githubUnreachable
        case (403, "owner_only"): return .ownerOnly(message)
        case (409, "not_owner"): return .notOwner(message)
        case (409, "answered"): return .alreadyAnswered(message)
        case (404, _): return .notFound(message)
        case (429, "too_many_devices"): return .tooManyDevices(message)
        default: return .refused(status: status, code: code, message: message)
        }
    }
}
