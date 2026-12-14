cask "agentctl" do
  version "1.7.0"
  sha256 "afba31b5b9edc1b88a3c3167e4f43288351a00412d707f46b61c6bf4f780d423"

  url "https://github.com/nickreck/agentctl/releases/download/v#{version}/Agentctl-#{version}.zip"
  name "Agentctl"
  desc "Sessions for Claude Code and Grok"
  homepage "https://github.com/nickreck/agentctl"

  livecheck do
    url :url
    strategy :github_latest
  end

  depends_on formula: "gh"
  depends_on macos: :tahoe

  app "Agentctl.app"
  binary "#{appdir}/Agentctl.app/Contents/MacOS/agentctl-cli", target: "agentctl"

  postflight_steps do
    # Not notarized yet: clear quarantine for this app only so Gatekeeper
    # does not block the ad-hoc signed bundle.
    run "/usr/bin/xattr", args: ["-dr", "com.apple.quarantine", "{{appdir}}/Agentctl.app"]
    run "Agentctl.app/Contents/MacOS/agentctl-cli", args: ["version"], base: :appdir
  end

  zap trash: "~/.agentctl"

  caveats <<~EOS
    Agentctl is ad-hoc signed and not notarized yet. The quarantine attribute
    is cleared for Agentctl.app on install so Gatekeeper lets it open.
  EOS
end
