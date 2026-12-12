// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "Agentctl",
    platforms: [.macOS(.v26)],
    products: [
        .executable(name: "Agentctl", targets: ["Agentctl"])
    ],
    dependencies: [
        .package(url: "https://github.com/migueldeicaza/SwiftTerm", from: "1.5.0")
    ],
    targets: [
        .target(name: "AgentKit"),
        .testTarget(name: "AgentKitTests", dependencies: ["AgentKit"]),
        .executableTarget(
            name: "Agentctl",
            dependencies: [
                "AgentKit",
                .product(name: "SwiftTerm", package: "SwiftTerm"),
            ]
        ),
    ]
)
