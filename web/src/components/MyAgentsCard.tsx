import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { Bot, Info, Pencil, SquarePen } from 'lucide-react';
import { createApiClient } from '../api/client';
import {
  createMyAgentsApi,
  type AgentVisibility,
  type MyAgentsApi,
  type MyAgentsQuota,
  type OwnedAgent,
  type UpdateAgentCardInput,
} from '../api/myAgents';
import { readStoredSession } from '../auth/session';
import { useI18n } from '../i18n';
import { AgentInstallPrompt } from './AgentInstallPrompt';
import { Button } from './ui/Button';
import { Card } from './ui/Card';
import { EmptyState, ErrorState } from './ui/ErrorState';
import { Modal } from './ui/Modal';
import { SelectField } from './ui/SelectField';
import { TextField } from './ui/TextField';

type MyAgentsCardProps = {
  api?: MyAgentsApi;
};

type CardDraft = {
  displayName: string;
  email: string;
  description: string;
  capabilities: string;
  model: string;
  visibility: AgentVisibility;
};

const emptyCardDraft: CardDraft = {
  displayName: '',
  email: '',
  description: '',
  capabilities: '',
  model: '',
  visibility: 'owner_only',
};

function agentLabel(
  agent: OwnedAgent,
  t: (key: string, vars?: Record<string, string | number>) => string,
): string {
  return agent.display_name?.trim() || agent.name?.trim() || t('me.agents.unnamed');
}

function parseCapabilities(value: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of value.split(/[,，\n]/)) {
    const item = raw.trim();
    if (!item || seen.has(item)) {
      continue;
    }
    seen.add(item);
    out.push(item);
  }
  return out;
}

function agentVisibility(agent: OwnedAgent): AgentVisibility {
  return agent.visibility === 'organization' ? 'organization' : 'owner_only';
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
  const [cardEditingId, setCardEditingId] = useState<string | null>(null);
  const [cardDraft, setCardDraft] = useState<CardDraft>(emptyCardDraft);
  const [cardSaving, setCardSaving] = useState(false);
  const [cardError, setCardError] = useState('');
  const [detailAgentId, setDetailAgentId] = useState<string | null>(null);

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
  const detailAgent = detailAgentId
    ? agents.find((agent) => agent.agent_id === detailAgentId) ?? null
    : null;
  const detailVisibility = detailAgent ? agentVisibility(detailAgent) : 'owner_only';

  function startRename(agent: OwnedAgent) {
    setCardEditingId(null);
    setEditingId(agent.agent_id);
    setDraft(agentLabel(agent, t));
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

  function startEditCard(agent: OwnedAgent) {
    setEditingId(null);
    setCardEditingId(agent.agent_id);
    setCardDraft({
      displayName: agentLabel(agent, t),
      email: agent.email ?? '',
      description: agent.description ?? '',
      capabilities: (agent.capabilities ?? []).join(', '),
      model: agent.model ?? '',
      visibility: agentVisibility(agent),
    });
    setCardError('');
  }

  function cancelEditCard() {
    setCardEditingId(null);
    setCardDraft(emptyCardDraft);
    setCardError('');
  }

  async function submitCard(event: FormEvent<HTMLFormElement>, agent: OwnedAgent) {
    event.preventDefault();
    const displayName = cardDraft.displayName.trim();
    if (!displayName) {
      setCardError(t('me.agents.renameEmpty'));
      return;
    }
    if ([...displayName].length > 64) {
      setCardError(t('me.agents.renameTooLong'));
      return;
    }
    const description = cardDraft.description.trim();
    if ([...description].length > 500) {
      setCardError(t('me.agents.descriptionTooLong'));
      return;
    }
    setCardSaving(true);
    setCardError('');
    try {
      const capabilities = parseCapabilities(cardDraft.capabilities);
      const updateInput: UpdateAgentCardInput = {
        display_name: displayName,
        description,
        capabilities,
        model: cardDraft.model.trim(),
        avatar_media_id: agent.avatar_media_id ?? '',
        visibility: cardDraft.visibility,
      };
      if (!agent.email && cardDraft.email.trim()) {
        updateInput.email = cardDraft.email.trim();
      }
      const result = await effectiveApi.updateAgentCard(agent.agent_id, updateInput);
      setAgents((current) =>
        current.map((item) =>
          item.agent_id === agent.agent_id
            ? {
                ...item,
                ...(result?.agent ?? {}),
                display_name: result?.agent?.display_name ?? displayName,
                email: result?.agent?.email ?? agent.email ?? '',
                description: result?.agent?.description ?? description,
                capabilities: result?.agent?.capabilities ?? capabilities,
                model: result?.agent?.model ?? cardDraft.model.trim(),
                visibility: result?.agent?.visibility ?? cardDraft.visibility,
              }
            : item,
        ),
      );
      setCardEditingId(null);
      setCardDraft(emptyCardDraft);
    } catch (caughtError) {
      setCardError(translateError(caughtError, 'me.agents.updateFailed'));
    } finally {
      setCardSaving(false);
    }
  }

  return (
    <Card className="my-agents-card me-card" variant="elevated" ariaLabel={t('me.agents.title')}>
      <header className="me-card-header">
        <span className="me-card-icon" aria-hidden="true">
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
        <p className="me-card-status" role="status">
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
          action={
            <a className="md-button md-button-tonal md-button-small" href="#agent-install-prompt">
              {t('me.agents.installPrompt.emptyCta')}
            </a>
          }
        />
      ) : (
        <ul className="my-agents-list" aria-label={t('me.agents.listAria')}>
          {agents.map((agent) => {
            const label = agentLabel(agent, t);
            const editing = editingId === agent.agent_id;
            const editingCard = cardEditingId === agent.agent_id;
            const visibility = agentVisibility(agent);
            return (
              <li className="my-agents-item" key={agent.agent_id}>
                {editingCard ? (
                  <form
                    className="my-agents-card-form"
                    onSubmit={(event) => submitCard(event, agent)}
                    aria-label={t('me.agents.editCardAria', { name: label })}
                    noValidate
                  >
                    <TextField
                      label={t('me.agents.renameLabel')}
                      value={cardDraft.displayName}
                      maxLength={64}
                      autoFocus
                      onChange={(event) => {
                        setCardError('');
                        setCardDraft((current) => ({ ...current, displayName: event.target.value }));
                      }}
                    />
                    {agent.email ? (
                      <p className="my-agents-helper">
                        {t('me.agents.emailLocked', { email: agent.email })}
                      </p>
                    ) : (
                      <>
                        <TextField
                          label={t('me.agents.fieldEmail')}
                          value={cardDraft.email}
                          type="email"
                          maxLength={254}
                          autoComplete="off"
                          onChange={(event) => {
                            setCardError('');
                            setCardDraft((current) => ({ ...current, email: event.target.value }));
                          }}
                        />
                        <p className="my-agents-helper">{t('me.agents.emailSetOnce')}</p>
                      </>
                    )}
                    <TextField
                      label={t('me.agents.fieldDescription')}
                      value={cardDraft.description}
                      maxLength={500}
                      onChange={(event) => {
                        setCardError('');
                        setCardDraft((current) => ({ ...current, description: event.target.value }));
                      }}
                    />
                    <TextField
                      label={t('me.agents.fieldCapabilities')}
                      value={cardDraft.capabilities}
                      onChange={(event) => {
                        setCardError('');
                        setCardDraft((current) => ({ ...current, capabilities: event.target.value }));
                      }}
                    />
                    <TextField
                      label={t('me.agents.fieldModel')}
                      value={cardDraft.model}
                      maxLength={80}
                      onChange={(event) => {
                        setCardError('');
                        setCardDraft((current) => ({ ...current, model: event.target.value }));
                      }}
                    />
                    <SelectField
                      label={t('me.agents.fieldVisibility')}
                      value={cardDraft.visibility}
                      onChange={(event) => {
                        setCardError('');
                        setCardDraft((current) => ({
                          ...current,
                          visibility: event.target.value === 'organization' ? 'organization' : 'owner_only',
                        }));
                      }}
                    >
                      <option value="owner_only">{t('me.agents.visibility.owner_only')}</option>
                      <option value="organization">{t('me.agents.visibility.organization')}</option>
                    </SelectField>
                    <p className="my-agents-helper">{t('me.agents.visibilityHelper')}</p>
                    {cardError ? (
                      <p className="form-error" role="alert">
                        {cardError}
                      </p>
                    ) : null}
                    <div className="my-agents-rename-actions">
                      <Button variant="outlined" size="small" onClick={cancelEditCard} disabled={cardSaving}>
                        {t('common.action.cancel')}
                      </Button>
                      <Button type="submit" size="small" loading={cardSaving}>
                        {t('common.action.save')}
                      </Button>
                    </div>
                  </form>
                ) : editing ? (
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
                        aria-label={t('me.agents.detailsAria', { name: label })}
                        onClick={() => setDetailAgentId(agent.agent_id)}
                      >
                        <Info size={14} aria-hidden="true" />
                        <span>{t('common.action.details')}</span>
                      </Button>
                      <Button
                        variant="text"
                        size="small"
                        aria-label={t('me.agents.renameAria', { name: label })}
                        onClick={() => startRename(agent)}
                      >
                        <Pencil size={14} aria-hidden="true" />
                        <span>{t('me.agents.rename')}</span>
                      </Button>
                      <Button
                        variant="text"
                        size="small"
                        aria-label={t('me.agents.editCardAria', { name: label })}
                        onClick={() => startEditCard(agent)}
                      >
                        <SquarePen size={14} aria-hidden="true" />
                        <span>{t('me.agents.editCard')}</span>
                      </Button>
                    </div>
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
                    <p className="my-agents-meta">
                      <span>
                        {agent.email
                          ? t('me.agents.emailValue', { email: agent.email })
                          : t('me.agents.emailUnset')}
                      </span>
                      {agent.model ? <span>{t('me.agents.modelValue', { model: agent.model })}</span> : null}
                      <span>{t(`me.agents.visibility.${visibility}`)}</span>
                    </p>
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}

      <Modal
        open={Boolean(detailAgent)}
        title={detailAgent ? t('me.agents.detailTitle', { name: agentLabel(detailAgent, t) }) : ''}
        closeLabel={t('common.action.close')}
        onClose={() => setDetailAgentId(null)}
      >
        {detailAgent ? (
          <dl className="entity-detail">
            <div className="entity-detail-row">
              <dt>{t('me.agents.detail.id')}</dt>
              <dd>
                <code>{detailAgent.agent_id}</code>
              </dd>
            </div>
            <div className="entity-detail-row">
              <dt>{t('me.agents.detail.email')}</dt>
              <dd>{detailAgent.email || t('me.agents.emailUnset')}</dd>
            </div>
            {detailAgent.description ? (
              <div className="entity-detail-row">
                <dt>{t('me.agents.fieldDescription')}</dt>
                <dd>{detailAgent.description}</dd>
              </div>
            ) : null}
            {detailAgent.capabilities?.length ? (
              <div className="entity-detail-row">
                <dt>{t('me.agents.fieldCapabilities')}</dt>
                <dd>{detailAgent.capabilities.join(', ')}</dd>
              </div>
            ) : null}
            {detailAgent.model ? (
              <div className="entity-detail-row">
                <dt>{t('me.agents.fieldModel')}</dt>
                <dd>{detailAgent.model}</dd>
              </div>
            ) : null}
            <div className="entity-detail-row">
              <dt>{t('me.agents.fieldVisibility')}</dt>
              <dd>{t(`me.agents.visibility.${detailVisibility}`)}</dd>
            </div>
          </dl>
        ) : null}
      </Modal>

      <AgentInstallPrompt />
    </Card>
  );
}
