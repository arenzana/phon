// swift-tools-version:6.2
// The Voz worker for Phon: Desert Ant Ear (spoken language), Voz (speech to
// text) and Who (speaker labels) on the CPU, driven by vozd (server/main.go) over a pipe.
import PackageDescription

let package = Package(
  name: "vozworker",
  platforms: [.macOS(.v15)],
  dependencies: [.package(url: "https://github.com/Desert-Ant-Labs/desert-ant-core.git", exact: "7.0.2")],
  targets: [.executableTarget(name: "vozworker", dependencies: [
    .product(name: "DesertAnt", package: "desert-ant-core"),
    .product(name: "Voz", package: "desert-ant-core"),
    .product(name: "Who", package: "desert-ant-core"),
    .product(name: "Ear", package: "desert-ant-core")])],
  swiftLanguageModes: [.v5]
)
