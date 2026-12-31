import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { Bot, Pencil } from 'lucide-react';
import { createApiClient } from '../api/client';
import { createMyAgentsApi, type MyAgentsApi, type MyAgentsQuota, type OwnedAgent } from '../api/myAgents';
import { readStoredSession } from '../auth/session';
import { useI18n } from '../i18n';
import { Button } from './ui/Button';
import { Card } from './ui/Card';
import { EmptyState, ErrorState } from './ui/ErrorState';
import { TextField } from './ui/TextField';

type MyAgentsCardProps = {
  api?: MyAgentsApi;
};

function agentLabel(agent: OwnedAgent): string {
  return agent.display_name?.trim() || agent.name?.trim() || agent.agent_id;
}

export function MyAgentsCard({ api }: MyAgentsCardProps) {
  const { t, translateError } = useI18n();
  const fallbackApi = useMemo(
    () => createMyAgentsApi(createApiClient({ getToken: () => readStoredSession()?.token })),
    [],
  );
  const effectiveApi = api ?? fallbackApi;
  const hasToken = Boolean(api) || Boolean(readStoredSession()?.token);
  const [agents, setAgents] = useState<OwnedAgent[]>([]);
  const [quota, setQuota] = useState<MyAgentsQuota>({ used: 0, limit: 3, remaining: 3 });
  const [loading, setLoading] = useState(hasToken);
  const [error, setError] = useState('');
  const [reloadKey, setReloadKey] = useState(0);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [draft, setDraft] = useState('');
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState('');

  useEffect(() => {
    if (!hasToken) {
      setLoading(false);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError('');
    effectiveApi
      .listMyAgents()
      .then((result) => {
        if (cancelled) {
          return;
        }
        setAgents(Array.isArray(result?.agents) ? result.agents : []);
        setQuota(result?.quota ?? { used: 0, limit: 3, remaining: 3 });
      })
      .catch((caughtError) => {
        if (cancelled) {
          return;
        }
        setError(translateError(caughtError, 'me.agents.loadFailed'));
      })
      .finally(() => {
        if (!cancelled) {
          setLoading(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [effectiveApi, hasToken, reloadKey, translateError]);

  const used = quota.used;
  const limit = quota.limit > 0 ? quota.limit : 3;
  const percent = Math.min(100, Math.max(0, Math.round((used / limit) * 100)));

  function startRename(agent: OwnedAgent) {
    setEditingId(agent.agent_id);
    setDraft(agentLabel(agent));
    setSaveError('');
  }

  function cancelRename() {
    setEditingId(null);
    setDraft('');
    setSaveError('');
  }

  async function submitRename(event: FormEvent<HTMLFormElement>, agentId: string) {
    event.preventDefault();
    const displayName = draft.trim();
    if (!displayName) {
      setSaveError(t('me.agents.renameEmpty'));
      return;
    }
    if ([...displayName].length > 64) {
      setSaveError(t('me.agents.renameTooLong'));
      return;
    }
    setSaving(true);
    setSaveError('');
    try {
      const result = await effectiveApi.renameAgent(agentId, displayName);
      if (result?.agent) {
        setAgents((current) =>
          current.map((item) => (item.agent_id === agentId ? { ...item, ...result.agent } : item)),
        );
      } else {
        setAgents((current) =>
          current.map((item) => (item.agent_id === agentId ? { ...item, display_name: displayName } : item)),
        );
      }
      setEditingId(null);
      setDraft('');
    } catch (caughtError) {
      setSaveError(translateError(caughtError, 'me.agents.renameFailed'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <Card className="my-agents-card" variant="elevated" ariaLabel={t('me.agents.title')}>
      <header className="my-agents-header">
        <span className="my-agents-icon" aria-hidden="true">
          <Bot size={20} />
        </span>
        <div>
          <h2>{t('me.agents.title')}</h2>
          <p>{t('me.agents.helper')}</p>
        </div>
      </header>

      <div className="my-agents-quota">
        <span className="my-agents-quota-label">{t('me.agents.quota', { used, limit })}</span>
        <div
          className="my-agents-quota-track"
          role="progressbar"
          aria-label={t('me.agents.quotaAria')}
          aria-valuemin={0}
          aria-valuemax={limit}
          aria-valuenow={used}
        >
          <span className="my-agents-quota-fill" style={{ width: `${percent}%` }} />
        </div>
      </div>

      {loading ? (
        <p className="my-agents-status" role="status">
          {t('me.agents.loading')}
        </p>
      ) : error ? (
        <ErrorState
          title={t('me.agents.loadFailed')}
          description={error}
          retryLabel={t('me.agents.retry')}
          onRetry={() => setReloadKey((current) => current + 1)}
        />
      ) : agents.length === 0 ? (
        <EmptyState
          title={t('me.agents.empty')}
          description={t('me.agents.emptyHelper')}
          icon={<Bot size={26} />}
        />
      ) : (
        <ul className="my-agents-list" aria-label={t('me.agents.listAria')}>
          {agents.map((agent) => {
            const label = agentLabel(agent);
            const editing = editingId === agent.agent_id;
            return (
              <li className="my-agents-item" key={agent.agent_id}>
                {editing ? (
                  <form
                    className="my-agents-rename-form"
                    onSubmit={(event) => submitRename(event, agent.agent_id)}
                    noValidate
                  >
                    <TextField
                      label={t('me.agents.renameLabel')}
                      value={draft}
                      maxLength={64}
                      autoFocus
                      onChange={(event) => {
                        setSaveError('');
                        setDraft(event.target.value);
                      }}
                      error={saveError || undefined}
                    />
                    <div className="my-agents-rename-actions">
                      <Button variant="outlined" size="small" onClick={cancelRename} disabled={saving}>
                        {t('common.action.cancel')}
                      </Button>
                      <Button type="submit" size="small" loading={saving}>
                        {t('common.action.save')}
                      </Button>
                    </div>
                  </form>
                ) : (
                  <div className="my-agents-item-main">
                    <div className="my-agents-item-heading">
                      <strong>{label}</strong>
                      <Button
                        variant="text"
                        size="small"
                        aria-label={t('me.agents.renameAria', { name: label })}
                        onClick={() => startRename(agent)}
                      >
                        <Pencil size={14} aria-hidden="true" />
                        <span>{t('me.agents.rename')}</span>
                      </Button>
                    </div>
                    <code className="my-agents-id">{agent.agent_id}</code>
                    {agent.description ? <p className="my-agents-description">{agent.description}</p> : null}
                    {agent.capabilities?.length ? (
                      <ul
                        className="my-agents-capabilities"
                        aria-label={t('me.agents.capabilitiesAria', { name: label })}
                      >
                        {agent.capabilities.map((capability) => (
                          <li key={capability}>
                            <code>{capability}</code>
                          </li>
                        ))}
                      </ul>
                    ) : null}
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}
