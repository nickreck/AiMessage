cask "aimessage" do
  version "1.17.0"
  sha256 "8f0d70da6ed2148fbbf5604183fc81479a367ab9f5f67bd6df838dcfebb7c8e5"

  url "https://github.com/nickreck/AiMessage/releases/download/v#{version}/AiMessage-#{version}.zip"
  name "AiMessage"
  desc "Sessions for Claude Code and Grok"
  homepage "https://github.com/nickreck/AiMessage"

  livecheck do
    url :url
    strategy :github_latest
  end

  depends_on formula: "gh"
  depends_on macos: :tahoe

  app "AiMessage.app"
  binary "#{appdir}/AiMessage.app/Contents/MacOS/aimessage-cli", target: "aimessage"

  postflight_steps do
    # Not notarized yet: clear quarantine for this app only so Gatekeeper
    # does not block the ad-hoc signed bundle.
    run "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "{{appdir}}/AiMessage.app"]
    run "AiMessage.app/Contents/MacOS/aimessage-cli", args: ["version"], base: :appdir
  end

  uninstall quit: "com.nickreck.aimessage"

  zap trash: [
    "~/.agentctl",
    "~/.agentctl-preview",
    "~/.aimessage",
    "~/.aimessage-preview",
  ]

  caveats <<~EOS
    AiMessage is ad-hoc signed and not notarized yet. The quarantine attribute
    is cleared for AiMessage.app on install so Gatekeeper lets it open.
  EOS
end
