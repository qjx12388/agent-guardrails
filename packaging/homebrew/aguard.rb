# Homebrew formula for qjx12388/agent-guardrails (canonical copy lives in qjx12388/homebrew-tap).
class Aguard < Formula
  desc "Local-first AI coding-agent spend firewall and CoW /undo wrapper"
  homepage "https://qjx12388.github.io/agent-guardrails/"
  version "1.1.1"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/qjx12388/agent-guardrails/releases/download/v#{version}/aguard_#{version}_darwin_arm64.tar.gz"
      sha256 "4ce0b4222e2d937622a9fae1299147debc83fb94ea96ae2c01bc8a4020d96cd4"
    else
      url "https://github.com/qjx12388/agent-guardrails/releases/download/v#{version}/aguard_#{version}_darwin_amd64.tar.gz"
      sha256 "57a308d382bd3c3254c8320ce102dd699c401d4d9c2e93a836c1e0ecd0292de4"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/qjx12388/agent-guardrails/releases/download/v#{version}/aguard_#{version}_linux_arm64.tar.gz"
      sha256 "677cbcdb65970136566564ab057c7009fe28f8116dd6b0ca21c39990e360f0cd"
    else
      url "https://github.com/qjx12388/agent-guardrails/releases/download/v#{version}/aguard_#{version}_linux_amd64.tar.gz"
      sha256 "ad58ce3c84716046d102565d750cf393258a41c03db12b493b118e4b0478afb4"
    end
  end

  def install
    bin.install "aguard"
  end

  def caveats
    <<~EOS
      aguard binds strictly to loopback (127.0.0.1), never installs root CAs,
      and runs 100% offline on startup (zero silent telemetry).

      Quickstart:
        aguard init --with-ignore
        aguard setup claude-code   # or: codex | cursor | gemini | opencode | antigravity
        aguard doctor
    EOS
  end

  test do
    ENV["AGUARD_HOME"] = testpath/"aguard-home"
    assert_match "aguard #{version}", shell_output("#{bin}/aguard version")
    assert_match "aguard", shell_output("#{bin}/aguard doctor")
  end
end
