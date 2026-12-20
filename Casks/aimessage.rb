cask "aimessage" do
  version "2.6.1"
  sha256 "f65a8ecbe68d589df26f377b49f76960fb2202b867e43644455d08e76cbe668b"

  url "https://github.com/nickreck/AiMessage/releases/download/v#{version}/AiMessage-#{version}.zip"
  name "Guild"
  desc "A guild of AI craftsmen: plan, build and review work in Claude and Grok"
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
    Guild is ad-hoc signed and not notarized yet. The quarantine attribute
    is cleared for AiMessage.app (the Guild app) on install so Gatekeeper lets it open.
  EOS
end
