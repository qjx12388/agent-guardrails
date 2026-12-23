import { useState } from 'preact/hooks';
import { t, type Locale } from '../i18n';
import type { ProxyStatus } from '../types';
import { IconCheck, IconCopy } from './Icons';

interface Props {
  locale: Locale;
  proxy: ProxyStatus;
  onToggleProxy: () => Promise<void>;
}

export function ProxyMcpView({ locale, proxy, onToggleProxy }: Props) {
  const [copied, setCopied] = useState(false);
  const port = proxy.port ?? 18080;
  const envBlock = [
    `export OPENAI_BASE_URL="http://127.0.0.1:${port}/openai/v1"`,
    `export ANTHROPIC_BASE_URL="http://127.0.0.1:${port}/anthropic"`,
    `export NO_PROXY="127.0.0.1,localhost,::1"`,
    `export no_proxy="127.0.0.1,localhost,::1"`,
  ].join('\n');

  const copyEnv = () => {
    void navigator.clipboard?.writeText(envBlock);
    setCopied(true);
    setTimeout(() => setCopied(false), 1600);
  };

  return (
    <div>
      <div class="page-header">
        <div>
          <h1 class="page-title">{t(locale, 'proxyTitle')}</h1>
          <p class="page-sub">{t(locale, 'proxySub')}</p>
        </div>
        <button class={`btn ${proxy.running ? 'btn-danger' : 'btn-primary'}`} onClick={() => void onToggleProxy()}>
          {proxy.running ? t(locale, 'stopProxy') : t(locale, 'startProxy')}
        </button>
      </div>

      <div class="grid-asym">
        <section class="panel">
          <div class="panel-head">
            <h2 class="panel-title">{t(locale, 'envSnippetTitle')}</h2>
            <button class="btn btn-sm" onClick={copyEnv}>
              {copied ? <IconCheck size={13} /> : <IconCopy size={13} />}
              {copied ? t(locale, 'copied') : t(locale, 'copy')}
            </button>
          </div>
          <div class="diff-box" style="padding: 12px;">
            {envBlock.split('\n').map((l, i) => (
              <div class="diff-line" key={i}>{l}</div>
            ))}
          </div>
        </section>

        <section class="panel">
          <div class="panel-head">
            <h2 class="panel-title">{t(locale, 'mcpProbeTitle')}</h2>
            <span class={`chip ${proxy.running ? 'ok' : ''}`}>
              {proxy.running ? `127.0.0.1:${port}` : t(locale, 'proxyStopped')}
            </span>
          </div>
          <div class="diff-box" style="padding: 12px;">
            <div class="diff-line hdr"># CLI probe (secrets redacted automatically)</div>
            <div class="diff-line">aguard mcp probe --stdio "npx my-mcp-server"</div>
            <div class="diff-line">aguard mcp probe --url "https://mcp.example.com" --probe-oauth</div>
          </div>
        </section>
      </div>
    </div>
  );
}
