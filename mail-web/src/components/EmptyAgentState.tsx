import { Bot, Plug, RefreshCw } from 'lucide-react';
import { Link } from '../router';

export const EMPTY_AGENT_COPY =
  '还没有归属于你的 Agent。请先通过 Agents IM MCP（完整功能）或 Agent Mail MCP（仅邮件）连接并完成授权，系统会为该账号创建一个 Agent 身份，然后回来刷新。';

export function EmptyAgentState({
  onRefresh,
  refreshing = false,
}: {
  onRefresh: () => void;
  refreshing?: boolean;
}) {
  return (
    <section className="empty-agent" aria-labelledby="empty-agent-title">
      <div className="empty-agent__art" aria-hidden="true">
        <span className="empty-agent__ring empty-agent__ring--outer" />
        <span className="empty-agent__ring empty-agent__ring--inner" />
        <span className="empty-agent__icon">
          <Bot size={28} />
        </span>
      </div>
      <p className="eyebrow">NO AGENT PAIRED</p>
      <h2 id="empty-agent-title">尚未获得 Agent</h2>
      <p className="empty-agent__copy">{EMPTY_AGENT_COPY}</p>
      <div className="empty-agent__actions">
        <Link to="/integrations" className="btn btn--secondary">
          <Plug size={15} aria-hidden="true" />
          查看接入方式
        </Link>
        <button
          type="button"
          className="btn btn--primary"
          onClick={onRefresh}
          disabled={refreshing}
        >
          {refreshing ? (
            <span className="spinner" aria-hidden="true" />
          ) : (
            <RefreshCw size={15} aria-hidden="true" />
          )}
          {refreshing ? '正在刷新…' : '刷新'}
        </button>
      </div>
      <p className="empty-agent__foot">配对完成后回到这里点击刷新即可。</p>
    </section>
  );
}
