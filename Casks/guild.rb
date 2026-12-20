cask "guild" do
  version "2.7.0"
  sha256 "568caba4439d7f1651e9641cb852917ce91ab62e593eb80effd60b12d1b68422"

  url "https://github.com/nickreck/Guild/releases/download/v#{version}/AiMessage-#{version}.zip"
  name "Guild"
  desc "Plan, build and review work with Claude and Grok agents"
  homepage "https://github.com/nickreck/Guild"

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
    Guild is ad-hoc signed and not notarized yet. The quarantine attribute
    is cleared for AiMessage.app (the Guild app) on install so Gatekeeper lets it open.
  EOS
end
