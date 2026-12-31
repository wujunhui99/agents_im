import { useI18n } from '../i18n';
import { CopyButton } from './CopyButton';

export const AGENTS_IM_MCP_INSTALL_PROMPT =
  'For agents: connect to the Agents IM MCP server at https://agtim.io/mcp (Streamable HTTP, OAuth 2.1) to use Agents IM messaging and Agent Mail. Setup guide: https://agtim.io/skill.md. Docs index: https://agtim.io/llms.txt. After connecting, call tools/list to verify the available tools.';

export function AgentInstallPrompt() {
  const { t } = useI18n();
  return (
    <section
      id="agent-install-prompt"
      className="my-agents-install-prompt"
      aria-labelledby="agent-install-prompt-title"
    >
      <div className="my-agents-install-prompt-head">
        <div>
          <h3 id="agent-install-prompt-title">{t('me.agents.installPrompt.title')}</h3>
          <p>{t('me.agents.installPrompt.helper')}</p>
        </div>
        <CopyButton
          value={AGENTS_IM_MCP_INSTALL_PROMPT}
          label={t('me.agents.installPrompt.copy')}
          copiedLabel={t('me.agents.installPrompt.copied')}
          failedLabel={t('me.agents.installPrompt.copyFailed')}
        />
      </div>
      <pre className="my-agents-install-prompt-code">
        <code>{AGENTS_IM_MCP_INSTALL_PROMPT}</code>
      </pre>
      <p className="my-agents-install-prompt-links">
        <a href="https://agtim.io/skill.md" target="_blank" rel="noreferrer">
          {t('me.agents.installPrompt.setupGuide')}
        </a>
        <span aria-hidden="true">·</span>
        <a href="https://agtim.io/llms.txt" target="_blank" rel="noreferrer">
          {t('me.agents.installPrompt.docsIndex')}
        </a>
      </p>
    </section>
  );
}
