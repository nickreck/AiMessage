class Agentctl < Formula
  desc "Terminal harness for Claude Code and Grok Build sessions"
  homepage "https://github.com/nickreck/agentctl"
  version "0.2.0"
  head "https://github.com/nickreck/agentctl.git", branch: "master"

  depends_on "go" => :build
  depends_on "tmux"

  def install
    system "go", "build", *std_go_args(ldflags: "-s -w -X main.version=#{version}"), "./cmd/agentctl"
  end

  def caveats
    <<~EOS
      After you push to master, upgrade the installed copy with:
        brew upgrade --fetch nickreck/agentctl/agentctl

      The agent CLIs are separate Homebrew casks:
        brew install --cask claude-code grok-build

      GitHub, Lazygit, and Neovim are optional:
        brew install gh lazygit neovim
    EOS
  end

  test do
    assert_match "agentctl #{version}", shell_output("#{bin}/agentctl version")
  end
end
