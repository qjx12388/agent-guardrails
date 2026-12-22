# Template Homebrew formula for qjx12388/agent-guardrails.
# Release automation populates version and SHA-256 digests from dist/SHA256SUMS.
class Aguard < Formula
  desc "Local-first AI coding-agent spend firewall and CoW /undo wrapper"
  homepage "https://github.com/qjx12388/agent-guardrails"
  version "0.3.0"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/qjx12388/agent-guardrails/releases/download/v#{version}/aguard_#{version}_darwin_arm64.tar.gz"
      sha256 "REPLACE_WITH_DARWIN_ARM64_SHA256"
    else
      url "https://github.com/qjx12388/agent-guardrails/releases/download/v#{version}/aguard_#{version}_darwin_amd64.tar.gz"
      sha256 "REPLACE_WITH_DARWIN_AMD64_SHA256"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/qjx12388/agent-guardrails/releases/download/v#{version}/aguard_#{version}_linux_arm64.tar.gz"
      sha256 "REPLACE_WITH_LINUX_ARM64_SHA256"
    else
      url "https://github.com/qjx12388/agent-guardrails/releases/download/v#{version}/aguard_#{version}_linux_amd64.tar.gz"
      sha256 "REPLACE_WITH_LINUX_AMD64_SHA256"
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
        aguard setup claude-code   # or: codex | cursor
        aguard doctor
    EOS
  end

  test do
    assert_match "aguard #{version}", shell_output("#{bin}/aguard version")
    assert_match "aguard doctor", shell_output("#{bin}/aguard doctor")
  end
end
