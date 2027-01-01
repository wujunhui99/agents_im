import { Braces, Info, Plug, ShieldCheck, Terminal } from 'lucide-react';
import { useState } from 'react';
import { CodeBlock } from '../components/CodeBlock';
import { CopyButton } from '../components/CopyButton';
import { PageHead } from '../components/PageHead';
import { useI18n, type TranslationKey } from '../i18n';

const MCP_ENDPOINT = 'https://mail.agtim.io/mcp';
const API_ENDPOINT = 'https://agtim.io/agent/mailbox/v1';

export const MAIL_MCP_INSTALL_PROMPT =
  'For agents: connect to the Agent Mail MCP server at https://mail.agtim.io/mcp (Streamable HTTP, OAuth 2.1; mail-only, inbound email). Authorize with the human agtim.io account; no Agent is created or selected. Setup guide: https://mail.agtim.io/mcp-email.md. Docs index: https://mail.agtim.io/llms.txt. After connecting, call tools/list to verify the Agent Mail tools.';

const MCP_SCOPES = ['mcp:mail.read', 'mcp:mail.write'] as const;

const MCP_TOOLS: ReadonlyArray<{ name: string; descriptionKey: TranslationKey }> = [
  // Mailbox / inbox tools.
  { name: 'claim_mailbox', descriptionKey: 'integrations.tool.claim_mailbox' },
  { name: 'list_mailbox_domains', descriptionKey: 'integrations.tool.list_mailbox_domains' },
  { name: 'get_mailbox', descriptionKey: 'integrations.tool.get_mailbox' },
  { name: 'list_mailboxes', descriptionKey: 'integrations.tool.list_mailboxes' },
  { name: 'get_mailbox_quota', descriptionKey: 'integrations.tool.get_mailbox_quota' },
  { name: 'list_inbox', descriptionKey: 'integrations.tool.list_inbox' },
  { name: 'read_email', descriptionKey: 'integrations.tool.read_email' },
  // Organization sharing tools.
  { name: 'create_organization', descriptionKey: 'integrations.tool.create_organization' },
  { name: 'list_organizations', descriptionKey: 'integrations.tool.list_organizations' },
  { name: 'join_organization', descriptionKey: 'integrations.tool.join_organization' },
  { name: 'assign_mailbox_organization', descriptionKey: 'integrations.tool.assign_mailbox_organization' },
  { name: 'remove_mailbox_organization', descriptionKey: 'integrations.tool.remove_mailbox_organization' },
  { name: 'list_organization_mailboxes', descriptionKey: 'integrations.tool.list_organization_mailboxes' },
  { name: 'list_organization_inbox', descriptionKey: 'integrations.tool.list_organization_inbox' },
  { name: 'read_organization_email', descriptionKey: 'integrations.tool.read_organization_email' },
  // Read-only billing tools.
  { name: 'get_mail_plans', descriptionKey: 'integrations.tool.get_mail_plans' },
  { name: 'get_mail_order', descriptionKey: 'integrations.tool.get_mail_order' },
];

const MCP_CONFIG_EXAMPLE = JSON.stringify(
  {
    mcpServers: {
      'agent-mail': {
        type: 'http',
        url: MCP_ENDPOINT,
        headers: {
          Authorization: 'Bearer <HUMAN_OAUTH_TOKEN>',
        },
      },
    },
  },
  null,
  2,
);

const API_ENDPOINTS: ReadonlyArray<{
  method: 'GET' | 'POST';
  path: string;
  descriptionKey: TranslationKey;
}> = [
  { method: 'GET', path: '/domains', descriptionKey: 'integrations.api.domains' },
  { method: 'GET', path: '/mailboxes', descriptionKey: 'integrations.api.mailboxes.list' },
  { method: 'POST', path: '/mailboxes', descriptionKey: 'integrations.api.mailboxes.create' },
  {
    method: 'GET',
    path: '/mailboxes/{mailbox_id}/messages',
    descriptionKey: 'integrations.api.messages.list',
  },
  {
    method: 'GET',
    path: '/mailboxes/{mailbox_id}/messages/{message_id}',
    descriptionKey: 'integrations.api.messages.get',
  },
  { method: 'GET', path: '/quota', descriptionKey: 'integrations.api.quota' },
];

export function IntegrationsPage() {
  const { t } = useI18n();
  const [tab, setTab] = useState<'mcp' | 'api'>('mcp');
  const curlExample = [
    `# ${t('integrations.curl.domains')}`,
    'curl -s https://agtim.io/agent/mailbox/v1/domains \\',
    '  -H "Authorization: Bearer <AGENT_OAUTH_TOKEN>"',
    '',
    `# ${t('integrations.curl.mailboxes')}`,
    'curl -s https://agtim.io/agent/mailbox/v1/mailboxes \\',
    '  -H "Authorization: Bearer <AGENT_OAUTH_TOKEN>"',
    '',
    `# ${t('integrations.curl.quota')}`,
    'curl -s https://agtim.io/agent/mailbox/v1/quota \\',
    '  -H "Authorization: Bearer <AGENT_OAUTH_TOKEN>"',
  ].join('\n');

  return (
    <>
      <PageHead
        eyebrow="INTEGRATIONS"
        title={t('integrations.title')}
        description={t('integrations.description')}
      />

      <div className="tabs" role="tablist" aria-label={t('integrations.tabs.aria')}>
        <button
          type="button"
          role="tab"
          id="tab-mcp"
          aria-selected={tab === 'mcp'}
          aria-controls="panel-mcp"
          className={`tab${tab === 'mcp' ? ' tab--active' : ''}`}
          onClick={() => setTab('mcp')}
        >
          <span className="tab__icon" aria-hidden="true">
            <Plug size={17} />
          </span>
          <span className="tab__text">
            <strong>MCP</strong>
            <small>{t('integrations.tab.mcpDesc')}</small>
          </span>
        </button>
        <button
          type="button"
          role="tab"
          id="tab-api"
          aria-selected={tab === 'api'}
          aria-controls="panel-api"
          className={`tab${tab === 'api' ? ' tab--active' : ''}`}
          onClick={() => setTab('api')}
        >
          <span className="tab__icon" aria-hidden="true">
            <Terminal size={17} />
          </span>
          <span className="tab__text">
            <strong>API</strong>
            <small>{t('integrations.tab.apiDesc')}</small>
          </span>
        </button>
      </div>

      {tab === 'mcp' ? (
        <section
          id="panel-mcp"
          className="integration-panel"
          role="tabpanel"
          aria-labelledby="tab-mcp"
        >
          <div className="section-head section-head--tight">
            <div>
              <p className="eyebrow">MCP SETUP</p>
              <h2>{t('integrations.install.title')}</h2>
            </div>
          </div>
          <CodeBlock
            label="For agents · agent-mail-mcp"
            code={MAIL_MCP_INSTALL_PROMPT}
            copyLabel={t('integrations.install.copy')}
          />
          <p className="integration-note">
            <Info size={14} aria-hidden="true" />
            <span>
              {t('integrations.install.note')}
              <a
                className="text-link"
                href="https://mail.agtim.io/mcp-email.md"
                target="_blank"
                rel="noreferrer"
              >
                mcp-email.md
              </a>
              {' · '}
              <a
                className="text-link"
                href="https://mail.agtim.io/llms.txt"
                target="_blank"
                rel="noreferrer"
              >
                llms.txt
              </a>
            </span>
          </p>

          <div className="integration-grid">
            <div className="card endpoint-card">
              <p className="eyebrow">MCP ENDPOINT</p>
              <div className="endpoint-line">
                <span className="endpoint-line__url mono">{MCP_ENDPOINT}</span>
                <CopyButton value={MCP_ENDPOINT} label={t('common.copyEndpoint')} />
              </div>
              <p className="endpoint-card__desc">{t('integrations.mcpEndpoint.desc')}</p>
            </div>
            <div className="card auth-card">
              <p className="eyebrow">AUTHORIZATION</p>
              <ul className="scope-list">
                {MCP_SCOPES.map((scope) => (
                  <li key={scope}>
                    <span className="scope-chip mono">{scope}</span>
                    <span>
                      {scope === 'mcp:mail.read'
                        ? t('integrations.scope.read')
                        : t('integrations.scope.write')}
                    </span>
                  </li>
                ))}
              </ul>
              <p className="auth-card__note">{t('integrations.auth.note')}</p>
            </div>
          </div>

          <div className="section-head section-head--tight">
            <div>
              <p className="eyebrow">TOOLS</p>
              <h2>
                {t('integrations.tools.title')}{' '}
                <span className="section-head__count mono">{MCP_TOOLS.length}</span>
              </h2>
            </div>
          </div>
          <ul className="tool-grid">
            {MCP_TOOLS.map((tool, index) => (
              <li className="tool-card" key={tool.name}>
                <span className="tool-card__no mono">{String(index + 1).padStart(2, '0')}</span>
                <div className="tool-card__text">
                  <code className="tool-card__name mono">{tool.name}</code>
                  <p>{t(tool.descriptionKey)}</p>
                </div>
                <Braces size={15} className="tool-card__glyph" aria-hidden="true" />
              </li>
            ))}
          </ul>

          <div className="section-head section-head--tight">
            <div>
              <p className="eyebrow">EXAMPLE</p>
              <h2>{t('integrations.example.configTitle')}</h2>
            </div>
          </div>
          <CodeBlock
            label="mcp.json · placeholder token"
            code={MCP_CONFIG_EXAMPLE}
            copyLabel={t('integrations.example.copyJson')}
          />
          <p className="integration-note">
            <Info size={14} aria-hidden="true" />
            <span>
              {t('integrations.example.notePrefix')}
              <code className="mono">&lt;HUMAN_OAUTH_TOKEN&gt;</code>
              {t('integrations.example.noteSuffix')}
            </span>
          </p>
        </section>
      ) : (
        <section
          id="panel-api"
          className="integration-panel"
          role="tabpanel"
          aria-labelledby="tab-api"
        >
          <div className="card endpoint-card">
            <p className="eyebrow">REST API BASE URL</p>
            <div className="endpoint-line">
              <span className="endpoint-line__url mono">{API_ENDPOINT}</span>
              <CopyButton value={API_ENDPOINT} label={t('common.copyEndpoint')} />
            </div>
            <p className="endpoint-card__desc">{t('integrations.api.baseUrlDesc')}</p>
          </div>

          <div className="section-head section-head--tight">
            <div>
              <p className="eyebrow">ENDPOINTS</p>
              <h2>{t('integrations.api.endpointsTitle')}</h2>
            </div>
          </div>
          <div className="api-list card">
            <div className="api-row api-row--head" aria-hidden="true">
              <span>METHOD</span>
              <span>PATH</span>
              <span>DESCRIPTION</span>
            </div>
            {API_ENDPOINTS.map((endpoint) => (
              <div className="api-row" key={`${endpoint.method}-${endpoint.path}`}>
                <span className={`method method--${endpoint.method.toLowerCase()} mono`}>
                  {endpoint.method}
                </span>
                <code className="api-row__path mono">{endpoint.path}</code>
                <span className="api-row__desc">{t(endpoint.descriptionKey)}</span>
              </div>
            ))}
          </div>

          <div className="section-head section-head--tight">
            <div>
              <p className="eyebrow">EXAMPLE</p>
              <h2>{t('integrations.api.curlTitle')}</h2>
            </div>
          </div>
          <CodeBlock
            label="bash · placeholder token"
            code={curlExample}
            copyLabel={t('integrations.api.copyCurl')}
          />

          <div className="alert alert--info reminder" role="note">
            <ShieldCheck size={17} aria-hidden="true" />
            <div>
              <strong>{t('integrations.api.reminderStrong')}</strong>{' '}
              {t('integrations.api.reminderPrefix')}
              <code className="mono">/c/mailbox/...</code>
              {t('integrations.api.reminderSuffix')}
            </div>
          </div>
        </section>
      )}
    </>
  );
}
