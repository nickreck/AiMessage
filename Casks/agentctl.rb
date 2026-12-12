cask "agentctl" do
  version "1.0.0"
  # Placeholder until the first GitHub release zip is published. The
  # release-master skill computes it: shasum -a 256 dist/Agentctl-<version>.zip
  sha256 "0000000000000000000000000000000000000000000000000000000000000000"

  url "https://github.com/nickreck/agentctl/releases/download/v#{version}/Agentctl-#{version}.zip"
  name "Agentctl"
  desc "Sessions for Claude Code and Grok"
  homepage "https://github.com/nickreck/agentctl"

  livecheck do
    url :url
    strategy :github_latest
  end

  depends_on macos: ">= :tahoe"
  depends_on formula: "gh"

  app "Agentctl.app"

  binary "#{appdir}/Agentctl.app/Contents/MacOS/agentctl-cli", target: "agentctl"

  postflight do
    system_command "#{appdir}/Agentctl.app/Contents/MacOS/agentctl-cli", args: ["version"]
  end

  zap trash: "~/.agentctl"
end
