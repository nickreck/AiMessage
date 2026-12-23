// swift-tools-version: 6.2
// Only so other repositories can depend on AgentKit; the Mac app is built from apps/mac.
import PackageDescription

let package = Package(
    name: "AgentKit",
    platforms: [.macOS(.v26), .iOS(.v26)],
    products: [
        .library(name: "AgentKit", targets: ["AgentKit"]),
    ],
    targets: [
        .target(name: "AgentKit", path: "apps/mac/Sources/AgentKit"),
    ]
)
