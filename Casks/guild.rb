cask "guild" do
  version "3.18.0"
  sha256 "530a3e2d3d032d2f93f9ae0474573e1a7d24e329f252e30611cec44f40be58fc"

  url "https://github.com/nickreck/Guild/releases/download/v#{version}/Guild-#{version}.zip"
  name "Guild"
  desc "Plan, build and review work with Claude and Grok agents"
  homepage "https://github.com/nickreck/Guild"

  livecheck do
    url :url
    strategy :github_latest
  end

  depends_on formula: "gh"
  depends_on macos: :tahoe

  app "Guild.app"
  binary "#{appdir}/Guild.app/Contents/MacOS/guild-cli", target: "guild"

  postflight_steps do
    # Not notarized yet: clear quarantine for this app only so Gatekeeper
    # does not block the ad-hoc signed bundle.
    run "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "{{appdir}}/Guild.app"]
    run "Guild.app/Contents/MacOS/guild-cli", args: ["version"], base: :appdir
  end

  uninstall quit: "com.nickreck.guild"

  zap trash: [
    "~/.agentctl",
    "~/.agentctl-preview",
    "~/.aimessage",
    "~/.aimessage-preview",
    "~/.guild",
    "~/.guild-preview",
  ]

  caveats <<~EOS
    Guild is ad-hoc signed and not notarized yet. The quarantine attribute
    is cleared for Guild.app on install so Gatekeeper lets it open.
  EOS
end
