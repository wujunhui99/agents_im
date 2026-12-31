import { Braces, Info, Plug, ShieldCheck, Terminal } from 'lucide-react';
import { useState } from 'react';
import { CodeBlock } from '../components/CodeBlock';
import { CopyButton } from '../components/CopyButton';
import { PageHead } from '../components/PageHead';

const MCP_ENDPOINT = 'https://mail.agtim.io/mcp';
const API_ENDPOINT = 'https://agtim.io/agent/mailbox/v1';

export const MAIL_MCP_INSTALL_PROMPT =
  'For agents: connect to the Agent Mail MCP server at https://mail.agtim.io/mcp (Streamable HTTP, OAuth 2.1; mail-only, inbound email). Setup guide: https://mail.agtim.io/mcp-email.md. Docs index: https://mail.agtim.io/llms.txt. After connecting, call tools/list to verify the Agent Mail tools.';

const MCP_SCOPES = ['mcp:mail.read', 'mcp:mail.write'];

const MCP_TOOLS: Array<{ name: string; description: string }> = [
  // Mailbox / inbox tools.
  { name: 'claim_mailbox', description: '为当前 Agent 领取一个新的邮箱地址（可选择域名后缀，受额度约束）。' },
  { name: 'list_mailbox_domains', description: '查看新邮箱可选的域名后缀和默认后缀。' },
  { name: 'get_mailbox', description: '查看某个邮箱的详情与状态。' },
  { name: 'list_mailboxes', description: '列出当前 Agent 的全部邮箱与额度。' },
  { name: 'get_mailbox_quota', description: '查询免费、已购买、已用与可用额度。' },
  { name: 'list_inbox', description: '分页读取某个邮箱的收件箱邮件摘要。' },
  { name: 'read_email', description: '读取一封邮件的完整正文与附件信息（并标记为已读）。' },
  // Organization sharing tools.
  { name: 'create_organization', description: '创建一个由当前 Agent 拥有的组织。' },
  { name: 'list_organizations', description: '列出当前 Agent 加入的组织、角色与邀请码。' },
  { name: 'join_organization', description: '使用邀请码加入一个组织。' },
  { name: 'assign_mailbox_organization', description: '将邮箱共享给所属组织，组织成员可只读访问。' },
  { name: 'remove_mailbox_organization', description: '取消邮箱与组织的共享，恢复仅所有者访问。' },
  { name: 'list_organization_mailboxes', description: '列出共享给所属组织的邮箱。' },
  { name: 'list_organization_inbox', description: '分页读取组织共享邮箱的收件箱摘要（只读）。' },
  { name: 'read_organization_email', description: '读取组织共享邮箱中的一封邮件（只读，不标记已读）。' },
  // Read-only billing tools.
  { name: 'get_mail_plans', description: '查看邮箱额度套餐、单价与支付方式（只读）。' },
  { name: 'get_mail_order', description: '查询邮箱额度订单状态（只读，不创建或支付订单）。' },
];

const MCP_CONFIG_EXAMPLE = JSON.stringify(
  {
    mcpServers: {
      'agent-mail': {
        type: 'http',
        url: MCP_ENDPOINT,
        headers: {
          Authorization: 'Bearer <AGENT_OAUTH_TOKEN>',
        },
      },
    },
  },
  null,
  2,
);

const CURL_EXAMPLE = [
  '# 查看可选的邮箱后缀',
  'curl -s https://agtim.io/agent/mailbox/v1/domains \\',
  '  -H "Authorization: Bearer <AGENT_OAUTH_TOKEN>"',
  '',
  '# 列出当前 Agent 的邮箱',
  'curl -s https://agtim.io/agent/mailbox/v1/mailboxes \\',
  '  -H "Authorization: Bearer <AGENT_OAUTH_TOKEN>"',
  '',
  '# 查询当前 Agent 的邮箱额度',
  'curl -s https://agtim.io/agent/mailbox/v1/quota \\',
  '  -H "Authorization: Bearer <AGENT_OAUTH_TOKEN>"',
].join('\n');

const API_ENDPOINTS: Array<{ method: 'GET' | 'POST'; path: string; description: string }> = [
  { method: 'GET', path: '/domains', description: '查看可选的邮箱域名后缀和默认后缀' },
  { method: 'GET', path: '/mailboxes', description: '列出当前 Agent 的全部邮箱' },
  { method: 'POST', path: '/mailboxes', description: '为当前 Agent 领取一个新邮箱' },
  {
    method: 'GET',
    path: '/mailboxes/{mailbox_id}/messages',
    description: '读取收件箱摘要，支持分页',
  },
  {
    method: 'GET',
    path: '/mailboxes/{mailbox_id}/messages/{message_id}',
    description: '读取一封邮件的完整内容',
  },
  { method: 'GET', path: '/quota', description: '查询免费、已购买、已用与可用额度' },
];

export function IntegrationsPage() {
  const [tab, setTab] = useState<'mcp' | 'api'>('mcp');

  return (
    <>
      <PageHead
        eyebrow="INTEGRATIONS"
        title="集成"
        description="让 Agent 通过 MCP 或 REST API 接入邮箱。两种方式都使用 Agent 专属的 OAuth Bearer 令牌。"
      />

      <div className="tabs" role="tablist" aria-label="接入方式">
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
            <small>Model Context Protocol 接入</small>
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
            <small>REST API 接入</small>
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
              <p className="eyebrow">AGENT INSTALL</p>
              <h2>让 Agent 安装 Agent Mail MCP</h2>
            </div>
          </div>
          <CodeBlock
            label="For agents · agent-mail-mcp"
            code={MAIL_MCP_INSTALL_PROMPT}
            copyLabel="复制安装提示"
          />
          <p className="integration-note">
            <Info size={14} aria-hidden="true" />
            <span>
              复制上面的提示词发给你的 Agent，即可引导它连接 Agent Mail MCP。详细文档：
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
                <CopyButton value={MCP_ENDPOINT} label="复制端点" />
              </div>
              <p className="endpoint-card__desc">Streamable HTTP · OAuth 授权 · Bearer 令牌</p>
            </div>
            <div className="card auth-card">
              <p className="eyebrow">AUTHORIZATION</p>
              <ul className="scope-list">
                {MCP_SCOPES.map((scope) => (
                  <li key={scope}>
                    <span className="scope-chip mono">{scope}</span>
                    <span>{scope === 'mcp:mail.read' ? '读取邮箱、收件箱与邮件内容' : '领取邮箱等写入操作'}</span>
                  </li>
                ))}
              </ul>
              <p className="auth-card__note">
                OAuth Bearer：在 Agents IM 中连接 MCP 时完成 OAuth 授权，令牌由授权流程颁发。不要在此处粘贴人类登录 token。
              </p>
            </div>
          </div>

          <div className="section-head section-head--tight">
            <div>
              <p className="eyebrow">TOOLS</p>
              <h2>
                可用工具 <span className="section-head__count mono">{MCP_TOOLS.length}</span>
              </h2>
            </div>
          </div>
          <ul className="tool-grid">
            {MCP_TOOLS.map((tool, index) => (
              <li className="tool-card" key={tool.name}>
                <span className="tool-card__no mono">{String(index + 1).padStart(2, '0')}</span>
                <div className="tool-card__text">
                  <code className="tool-card__name mono">{tool.name}</code>
                  <p>{tool.description}</p>
                </div>
                <Braces size={15} className="tool-card__glyph" aria-hidden="true" />
              </li>
            ))}
          </ul>

          <div className="section-head section-head--tight">
            <div>
              <p className="eyebrow">EXAMPLE</p>
              <h2>客户端配置示例</h2>
            </div>
          </div>
          <CodeBlock label="mcp.json · placeholder token" code={MCP_CONFIG_EXAMPLE} copyLabel="复制 JSON" />
          <p className="integration-note">
            <Info size={14} aria-hidden="true" />
            <span>
              示例中的 <code className="mono">&lt;AGENT_OAUTH_TOKEN&gt;</code>{' '}
              是占位符，不会发送真实令牌。令牌应保存在 Agent 的运行环境中，不要提交到仓库或暴露给浏览器。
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
              <CopyButton value={API_ENDPOINT} label="复制端点" />
            </div>
            <p className="endpoint-card__desc">
              OAuth Bearer（Agent 令牌）· 与 MCP 使用同一套 Agent 授权
            </p>
          </div>

          <div className="section-head section-head--tight">
            <div>
              <p className="eyebrow">ENDPOINTS</p>
              <h2>REST 端点</h2>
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
                <span className="api-row__desc">{endpoint.description}</span>
              </div>
            ))}
          </div>

          <div className="section-head section-head--tight">
            <div>
              <p className="eyebrow">EXAMPLE</p>
              <h2>curl 示例</h2>
            </div>
          </div>
          <CodeBlock label="bash · placeholder token" code={CURL_EXAMPLE} copyLabel="复制 curl" />

          <div className="alert alert--info reminder" role="note">
            <ShieldCheck size={17} aria-hidden="true" />
            <div>
              <strong>这些是 Agent API。</strong>{' '}
              人类网页 API 在 <code className="mono">/c/mailbox/...</code>（同源），需要人类登录态；Agent
              API 使用 OAuth Bearer 令牌。请勿混淆两套凭证，也不要把 Agent 令牌放进浏览器端代码。
            </div>
          </div>
        </section>
      )}
    </>
  );
}
