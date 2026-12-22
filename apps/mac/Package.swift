// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "Guild",
    platforms: [.macOS(.v26), .iOS(.v26)],
    products: [
        .library(name: "AgentKit", targets: ["AgentKit"]),
        .executable(name: "Guild", targets: ["Guild"]),
    ],
    dependencies: [
        .package(url: "https://github.com/migueldeicaza/SwiftTerm", from: "1.5.0")
    ],
    targets: [
        .target(name: "AgentKit"),
        .testTarget(name: "AgentKitTests", dependencies: ["AgentKit"]),
        .executableTarget(
            name: "Guild",
            dependencies: [
                "AgentKit",
                .product(name: "SwiftTerm", package: "SwiftTerm"),
            ]
        ),
    ]
)
