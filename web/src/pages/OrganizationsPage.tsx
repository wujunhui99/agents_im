import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { Building2, Copy, Info, LogIn, LogOut, Plus, RefreshCw, UserPlus, UsersRound } from 'lucide-react';
import {
  createOrganizationsApi,
  type Organization,
  type OrganizationAgent,
  type OrganizationAgentPolicy,
  type OrganizationMember,
  type OrganizationsApi,
} from '../api/organizations';
import { Avatar } from '../components/ui/Avatar';
import { Button } from '../components/ui/Button';
import { Card } from '../components/ui/Card';
import { Modal } from '../components/ui/Modal';
import { TextField } from '../components/ui/TextField';
import { useI18n } from '../i18n';

export type OrganizationContext = {
  id: string;
  name: string;
};

type OrganizationsPageProps = {
  api?: OrganizationsApi;
  context: OrganizationContext | null;
  onSelectOrganization: (context: OrganizationContext | null) => void;
};

const memberPageSize = 50;

// 组织允许重名：列表与 aria-label 都带上短 id，保证两个同名组织的
// 打开/切换按钮可被人和自动化唯一区分。
function shortOrgId(orgId: string) {
  const trimmed = orgId.trim();
  return trimmed.length > 8 ? trimmed.slice(-8) : trimmed;
}

function memberName(
  member: OrganizationMember,
  t: (key: string, vars?: Record<string, string | number>) => string,
): string {
  return member.display_name?.trim() || member.name?.trim() || t('organizations.member.unnamed');
}

function agentName(
  agent: OrganizationAgent,
  t: (key: string, vars?: Record<string, string | number>) => string,
): string {
  return agent.display_name?.trim() || agent.name?.trim() || t('organizations.agents.unnamed');
}

function memberKindLabel(
  member: OrganizationMember,
  t: (key: string, vars?: Record<string, string | number>) => string,
): string {
  if (member.account_kind === 'agent') {
    return t('organizations.kind.agent');
  }
  if (member.account_kind === 'human') {
    return t('organizations.kind.human');
  }
  return '';
}

export function OrganizationsPage({ api = createOrganizationsApi(), context, onSelectOrganization }: OrganizationsPageProps) {
  const { t, translateError, formatNumber } = useI18n();
  const organizationsApi = useMemo(() => api, [api]);
  const [organizations, setOrganizations] = useState<Organization[]>([]);
  const [listStatus, setListStatus] = useState(() => t('organizations.list.loading'));
  const [listError, setListError] = useState('');
  const [selected, setSelected] = useState<Organization | null>(null);
  const [members, setMembers] = useState<OrganizationMember[]>([]);
  const [memberTotal, setMemberTotal] = useState(0);
  const [memberStatus, setMemberStatus] = useState('');
  const [busy, setBusy] = useState(false);
  const [actionMessage, setActionMessage] = useState('');
  const [createName, setCreateName] = useState('');
  const [createDescription, setCreateDescription] = useState('');
  const [createMaxMembers, setCreateMaxMembers] = useState('200');
  const [joinInviteCode, setJoinInviteCode] = useState('');
  const [inviteAccountId, setInviteAccountId] = useState('');
  const [inviteRole, setInviteRole] = useState<'admin' | 'member'>('member');
  const [policy, setPolicy] = useState<OrganizationAgentPolicy | null>(null);
  const [policyDraft, setPolicyDraft] = useState({ directory: false, autoConnect: false });
  const [directoryAgents, setDirectoryAgents] = useState<OrganizationAgent[]>([]);
  const [agentStatus, setAgentStatus] = useState('');
  const [directoryStatus, setDirectoryStatus] = useState('');
  const [policySaving, setPolicySaving] = useState(false);
  const [detailAgentId, setDetailAgentId] = useState<string | null>(null);
  const [detailMemberId, setDetailMemberId] = useState<string | null>(null);

  const loadOrganizations = useCallback(async () => {
    setListStatus(t('organizations.list.loading'));
    setListError('');
    try {
      const response = await organizationsApi.listOrganizations();
      const next = response.organizations ?? [];
      setOrganizations(next);
      setListStatus(next.length > 0 ? t('organizations.list.loaded', { count: next.length }) : t('organizations.list.empty'));
      return next;
    } catch (error) {
      setListStatus(t('organizations.list.loadFailed'));
      setListError(translateError(error, 'organizations.list.loadFailed'));
      return [];
    }
  }, [organizationsApi]);

  const loadMembers = useCallback(
    async (orgId: string, offset = 0) => {
      setMemberStatus(t('organizations.member.loading'));
      try {
        const response = await organizationsApi.listMembers(orgId, { limit: memberPageSize, offset });
        setMemberTotal(response.total ?? 0);
        setMembers((current) => (offset === 0 ? response.members ?? [] : [...current, ...(response.members ?? [])]));
        setMemberStatus(t('organizations.member.count', { count: formatNumber(response.total ?? 0) }));
      } catch (error) {
        setMemberStatus(translateError(error, 'organizations.member.loadFailed'));
      }
    },
    [organizationsApi],
  );

  const loadAgentNetwork = useCallback(
    async (orgId: string) => {
      setAgentStatus(t('organizations.agents.policyLoading'));
      setDirectoryStatus('');
      try {
        const policyResponse = await organizationsApi.getOrganizationAgentPolicy(orgId);
        const nextPolicy = policyResponse.policy;
        setPolicy(nextPolicy);
        setPolicyDraft({
          directory: nextPolicy.agent_directory_enabled,
          autoConnect: nextPolicy.agent_auto_connect_enabled,
        });
        setAgentStatus('');
        if (nextPolicy.agent_directory_enabled) {
          setDirectoryStatus(t('organizations.agents.directoryLoading'));
          const agentsResponse = await organizationsApi.listOrganizationAgents(orgId, { limit: 50, offset: 0 });
          const nextAgents = agentsResponse.agents ?? [];
          setDirectoryAgents(nextAgents);
          setDirectoryStatus(
            nextAgents.length > 0
              ? t('organizations.agents.directoryLoaded', { count: agentsResponse.total ?? nextAgents.length })
              : t('organizations.agents.directoryEmpty'),
          );
        } else {
          setDirectoryAgents([]);
          setDirectoryStatus(t('organizations.agents.directoryDisabled'));
        }
      } catch (error) {
        setPolicy(null);
        setDirectoryAgents([]);
        setAgentStatus(translateError(error, 'organizations.agents.loadFailed'));
      }
    },
    [organizationsApi, t, translateError],
  );

  const openOrganization = useCallback(
    async (orgId: string) => {
      setActionMessage('');
      setDetailAgentId(null);
      setDetailMemberId(null);
      try {
        const detail = await organizationsApi.getOrganization(orgId);
        setSelected(detail);
        setMembers([]);
        setPolicy(null);
        setDirectoryAgents([]);
        setAgentStatus('');
        setDirectoryStatus('');
        await loadMembers(detail.org_id, 0);
        await loadAgentNetwork(detail.org_id);
      } catch (error) {
        setActionMessage(translateError(error, 'organizations.detail.loadFailed'));
      }
    },
    [loadAgentNetwork, loadMembers, organizationsApi],
  );

  useEffect(() => {
    let cancelled = false;
    void (async () => {
      const list = await loadOrganizations();
      if (cancelled || !context?.id) {
        return;
      }
      if (list.some((org) => org.org_id === context.id)) {
        void openOrganization(context.id);
      } else {
        // 上下文指向一个已退出/被移除的组织：清掉，回到个人模式。
        onSelectOrganization(null);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [context?.id, loadOrganizations, onSelectOrganization, openOrganization]);

  async function handleCreate(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) {
      return;
    }
    const name = createName.trim();
    if (!name) {
      setActionMessage(t('organizations.create.nameRequired'));
      return;
    }
    setBusy(true);
    setActionMessage('');
    try {
      const maxMembers = Number.parseInt(createMaxMembers, 10);
      const created = await organizationsApi.createOrganization({
        name,
        description: createDescription.trim(),
        ...(Number.isFinite(maxMembers) && maxMembers > 0 ? { max_members: maxMembers } : {}),
      });
      setCreateName('');
      setCreateDescription('');
      setCreateMaxMembers('200');
      await loadOrganizations();
        setSelected(created);
        await loadMembers(created.org_id, 0);
        await loadAgentNetwork(created.org_id);
      onSelectOrganization({ id: created.org_id, name: created.name });
      setActionMessage(t('organizations.create.success', { name: created.name }));
    } catch (error) {
      setActionMessage(translateError(error, 'organizations.create.failed'));
    } finally {
      setBusy(false);
    }
  }

  async function handleJoin(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy) {
      return;
    }
    const inviteCode = joinInviteCode.trim();
    if (!inviteCode) {
      setActionMessage(t('organizations.join.codeRequired'));
      return;
    }
    setBusy(true);
    setActionMessage('');
    try {
      const joined = await organizationsApi.joinOrganization(inviteCode);
      setJoinInviteCode('');
      const list = await loadOrganizations();
      const orgId = joined.member.org_id;
      const target = list.find((org) => org.org_id === orgId);
      if (target) {
        setSelected(target);
        await loadMembers(target.org_id, 0);
        onSelectOrganization({ id: target.org_id, name: target.name });
      }
      setActionMessage(joined.already_member ? t('organizations.join.alreadyMember') : t('organizations.join.success'));
    } catch (error) {
      setActionMessage(translateError(error, 'organizations.join.failed'));
    } finally {
      setBusy(false);
    }
  }

  async function handleAddMember(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!selected || busy) {
      return;
    }
    const accountId = inviteAccountId.trim();
    if (!accountId) {
      setActionMessage(t('organizations.member.addRequired'));
      return;
    }
    setBusy(true);
    setActionMessage('');
    try {
      const result = await organizationsApi.addMember(selected.org_id, { account_id: accountId, role: inviteRole });
      setInviteAccountId('');
      setActionMessage(
        result.already_member
          ? t('organizations.member.alreadyMember')
          : t('organizations.member.added', { name: memberName(result.member, t) }),
      );
      await loadMembers(selected.org_id, 0);
      const refreshed = await organizationsApi.getOrganization(selected.org_id);
      setSelected(refreshed);
      await loadOrganizations();
    } catch (error) {
      setActionMessage(translateError(error, 'organizations.member.addFailed'));
    } finally {
      setBusy(false);
    }
  }

  async function handleRemoveMember(member: OrganizationMember) {
    if (!selected || busy) {
      return;
    }
    setBusy(true);
    setActionMessage('');
    try {
      await organizationsApi.removeMember(selected.org_id, member.account_id);
      setDetailMemberId((current) => (current === member.account_id ? null : current));
      setActionMessage(t('organizations.member.removed', { name: memberName(member, t) }));
      await loadMembers(selected.org_id, 0);
      const refreshed = await organizationsApi.getOrganization(selected.org_id);
      setSelected(refreshed);
      await loadOrganizations();
    } catch (error) {
      setActionMessage(translateError(error, 'organizations.member.removeFailed'));
    } finally {
      setBusy(false);
    }
  }

  async function handleLeave() {
    if (!selected || busy) {
      return;
    }
    setBusy(true);
    setActionMessage('');
    try {
      await organizationsApi.leaveOrganization(selected.org_id);
      if (context?.id === selected.org_id) {
        onSelectOrganization(null);
      }
      setSelected(null);
      setMembers([]);
      setMemberTotal(0);
      setPolicy(null);
      setDirectoryAgents([]);
      setAgentStatus('');
      setDirectoryStatus('');
      await loadOrganizations();
      setActionMessage(t('organizations.detail.left'));
    } catch (error) {
      setActionMessage(translateError(error, 'organizations.detail.leaveFailed'));
    } finally {
      setBusy(false);
    }
  }

  async function copyInviteCode() {
    if (!selected?.invite_code) {
      return;
    }
    try {
      await navigator.clipboard?.writeText(selected.invite_code);
      setActionMessage(t('organizations.invite.copied'));
    } catch {
      setActionMessage(`${t('organizations.invite.code')}${selected.invite_code}`);
    }
  }

  async function handleSavePolicy(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!selected || policySaving) {
      return;
    }
    setPolicySaving(true);
    setActionMessage('');
    try {
      const response = await organizationsApi.updateOrganizationAgentPolicy(selected.org_id, {
        agent_directory_enabled: policyDraft.directory,
        agent_auto_connect_enabled: policyDraft.autoConnect,
      });
      setPolicy(response.policy);
      setPolicyDraft({
        directory: response.policy.agent_directory_enabled,
        autoConnect: response.policy.agent_auto_connect_enabled,
      });
      setActionMessage(t('organizations.agents.policySaved'));
      await loadAgentNetwork(selected.org_id);
    } catch (error) {
      setActionMessage(translateError(error, 'organizations.agents.policyFailed'));
    } finally {
      setPolicySaving(false);
    }
  }

  const canManage = selected?.current_user_role === 'owner' || selected?.current_user_role === 'admin';
  const detailAgent = detailAgentId
    ? directoryAgents.find((agent) => agent.agent_id === detailAgentId) ?? null
    : null;
  const detailMember = detailMemberId
    ? members.find((member) => member.account_id === detailMemberId) ?? null
    : null;

  return (
    <section className="page-stack organizations-page" aria-label={t('organizations.page.aria')}>
      <Card variant="filled" className="org-context-card" ariaLabel={t('organizations.context.aria')}>
        <div className="org-context-row">
          <div>
            <p className="org-kicker">{t('organizations.context.kicker')}</p>
            <strong>{context ? context.name : t('organizations.context.personal')}</strong>
            <p className="org-helper">
              {context ? t('organizations.context.orgHelper') : t('organizations.context.personalHelper')}
            </p>
          </div>
          {context ? (
            <Button variant="outlined" size="small" onClick={() => onSelectOrganization(null)}>
              {t('organizations.context.switchPersonal')}
            </Button>
          ) : null}
        </div>
      </Card>

      <Card ariaLabel={t('organizations.list.aria')} className="org-card">
        <header className="org-section-header">
          <h2>
            <Building2 size={18} aria-hidden /> {t('organizations.list.title')}
          </h2>
          <Button variant="text" size="small" onClick={() => void loadOrganizations()} disabled={busy}>
            <RefreshCw size={15} aria-hidden /> {t('organizations.list.refresh')}
          </Button>
        </header>
        <p className="org-helper" role="status">
          {listStatus}
        </p>
        {listError ? (
          <p className="org-error" role="alert">
            {listError}
          </p>
        ) : null}
        <ul className="org-list">
          {organizations.map((org) => {
            const isActive = context?.id === org.org_id;
            const isSelected = selected?.org_id === org.org_id;
            const orgId = shortOrgId(org.org_id);
            return (
              <li key={org.org_id} className={isSelected ? 'org-list-item org-list-item-selected' : 'org-list-item'}>
                <button
                  type="button"
                  className="org-list-button"
                  aria-label={t('organizations.item.openAria', { name: org.name, id: orgId })}
                  onClick={() => void openOrganization(org.org_id)}
                >
                  <Avatar label={org.name.slice(0, 1)} color="blue" />
                  <span className="org-list-copy">
                    <strong>{org.name}</strong>
                    <span className="org-helper">
                      {t('organizations.item.meta', {
                        members: formatNumber(org.member_count),
                        max: formatNumber(org.max_members),
                        role: org.current_user_role ?? 'member',
                      })}
                      {` · ${t('organizations.item.id', { id: orgId })}`}
                      {isActive ? ` · ${t('organizations.item.current')}` : ''}
                    </span>
                  </span>
                </button>
                <Button
                  variant={isActive ? 'tonal' : 'outlined'}
                  size="small"
                  aria-label={
                    isActive
                      ? t('organizations.item.activeAria', { name: org.name, id: orgId })
                      : t('organizations.item.switchAria', { name: org.name, id: orgId })
                  }
                  onClick={() => onSelectOrganization({ id: org.org_id, name: org.name })}
                >
                  {isActive ? t('organizations.item.active') : t('organizations.item.switch')}
                </Button>
              </li>
            );
          })}
          {organizations.length === 0 && listStatus !== t('organizations.list.loading') ? (
            <li className="org-empty">
              <UsersRound size={20} aria-hidden />
              <p>{t('organizations.list.emptyHint')}</p>
            </li>
          ) : null}
        </ul>
      </Card>

      <div className="org-grid">
        <Card ariaLabel={t('organizations.create.aria')} className="org-card">
          <h2>{t('organizations.create.title')}</h2>
          <form className="org-form" onSubmit={handleCreate}>
            <TextField
              label={t('organizations.create.name')}
              value={createName}
              onChange={(event) => setCreateName(event.currentTarget.value)}
              maxLength={64}
              required
            />
            <TextField
              label={t('organizations.create.description')}
              value={createDescription}
              onChange={(event) => setCreateDescription(event.currentTarget.value)}
              maxLength={256}
            />
            <TextField
              label={t('organizations.create.maxMembers')}
              type="number"
              min={1}
              value={createMaxMembers}
              onChange={(event) => setCreateMaxMembers(event.currentTarget.value)}
            />
            <Button type="submit" disabled={busy}>
              <Plus size={16} aria-hidden /> {t('organizations.create.action')}
            </Button>
          </form>
        </Card>

        <Card ariaLabel={t('organizations.join.aria')} className="org-card">
          <h2>{t('organizations.join.title')}</h2>
          <form className="org-form" onSubmit={handleJoin}>
            <TextField
              label={t('organizations.join.code')}
              value={joinInviteCode}
              onChange={(event) => setJoinInviteCode(event.currentTarget.value)}
              autoComplete="off"
            />
            <Button type="submit" variant="tonal" disabled={busy}>
              <LogIn size={16} aria-hidden /> {t('organizations.join.action')}
            </Button>
          </form>
        </Card>
      </div>

      {actionMessage ? (
        <p className="org-action-message" role="status">
          {actionMessage}
        </p>
      ) : null}

      {selected ? (
        <Card ariaLabel={t('organizations.detail.aria')} className="org-card org-detail">
          <header className="org-section-header">
            <div>
              <p className="org-kicker">{t('organizations.detail.kicker')}</p>
              <h2>{selected.name}</h2>
              <p className="org-helper">
                {selected.description || t('organizations.detail.noDescription')} ·{' '}
                {t('organizations.detail.meta', {
                  members: formatNumber(selected.member_count),
                  max: formatNumber(selected.max_members),
                  role: selected.current_user_role ?? 'member',
                })}
              </p>
            </div>
            <Button variant="outlined" size="small" onClick={() => void handleLeave()} disabled={busy}>
              <LogOut size={15} aria-hidden /> {t('organizations.detail.leave')}
            </Button>
          </header>

          {selected.invite_code ? (
            <div className="org-invite">
              <span>
                {t('organizations.invite.code')}
                <code>{selected.invite_code}</code>
              </span>
              <Button variant="text" size="small" onClick={() => void copyInviteCode()}>
                <Copy size={15} aria-hidden /> {t('organizations.invite.copy')}
              </Button>
            </div>
          ) : null}

          <section className="org-agent-network" aria-label={t('organizations.agents.sectionAria')}>
            <h3>{t('organizations.agents.policyTitle')}</h3>
            <p className="org-helper">{t('organizations.agents.policyHelper')}</p>
            {agentStatus ? (
              <p className="org-helper" role="status">
                {agentStatus}
              </p>
            ) : null}
            {policy ? (
              <form className="org-form org-agent-policy-form" onSubmit={handleSavePolicy}>
                <label className="org-checkbox">
                  <input
                    type="checkbox"
                    checked={policyDraft.directory}
                    disabled={!canManage || policySaving}
                    onChange={(event) =>
                      setPolicyDraft((current) => ({ ...current, directory: event.target.checked }))
                    }
                  />
                  <span>{t('organizations.agents.directoryLabel')}</span>
                </label>
                <label className="org-checkbox">
                  <input
                    type="checkbox"
                    checked={policyDraft.autoConnect}
                    disabled={!canManage || policySaving}
                    onChange={(event) =>
                      setPolicyDraft((current) => ({ ...current, autoConnect: event.target.checked }))
                    }
                  />
                  <span>{t('organizations.agents.autoConnectLabel')}</span>
                </label>
                {canManage ? (
                  <Button type="submit" size="small" loading={policySaving}>
                    {t('organizations.agents.savePolicy')}
                  </Button>
                ) : null}
              </form>
            ) : null}

            <h3>{t('organizations.agents.directoryTitle')}</h3>
            <p className="org-helper" role="status">
              {directoryStatus}
            </p>
            {directoryAgents.length > 0 ? (
              <ul className="org-agent-list" aria-label={t('organizations.agents.directoryAria')}>
                {directoryAgents.map((agent) => {
                  const name = agentName(agent, t);
                  return (
                    <li className="org-agent" key={agent.agent_id}>
                      <Avatar label={name.slice(0, 1)} color="green" />
                      <div className="org-agent-copy">
                        <strong>{name}</strong>
                        {agent.description ? <p>{agent.description}</p> : null}
                        {agent.capabilities?.length ? (
                          <ul
                            className="my-agents-capabilities"
                            aria-label={t('organizations.agents.capabilitiesAria', { name })}
                          >
                            {agent.capabilities.map((capability) => (
                              <li key={capability}>
                                <code>{capability}</code>
                              </li>
                            ))}
                          </ul>
                        ) : null}
                        {agent.model ? (
                          <span className="org-helper">
                            {t('organizations.agents.model', { model: agent.model })}
                          </span>
                        ) : null}
                      </div>
                      <div className="org-agent-actions">
                        <Button
                          variant="text"
                          size="small"
                          aria-label={t('organizations.agents.detailsAria', { name })}
                          onClick={() => setDetailAgentId(agent.agent_id)}
                        >
                          <Info size={14} aria-hidden="true" />
                          {t('common.action.details')}
                        </Button>
                      </div>
                    </li>
                  );
                })}
              </ul>
            ) : null}
          </section>

          {canManage ? (
            <form className="org-form org-invite-form" onSubmit={handleAddMember}>
              <TextField
                label={t('organizations.member.addLabel')}
                value={inviteAccountId}
                onChange={(event) => setInviteAccountId(event.currentTarget.value)}
                autoComplete="off"
              />
              <label className="org-select-label">
                {t('organizations.member.role')}
                <select value={inviteRole} onChange={(event) => setInviteRole(event.currentTarget.value as 'admin' | 'member')}>
                  <option value="member">member</option>
                  <option value="admin">admin</option>
                </select>
              </label>
              <Button type="submit" size="small" disabled={busy}>
                <UserPlus size={15} aria-hidden /> {t('organizations.member.add')}
              </Button>
            </form>
          ) : null}

          <h3>{t('organizations.member.title', { count: formatNumber(memberTotal) })}</h3>
          <p className="org-helper" role="status">
            {memberStatus}
          </p>
          <ul className="org-member-list">
            {members.map((member) => {
              const name = memberName(member, t);
              const kind = memberKindLabel(member, t);
              return (
                <li key={`${member.org_id}:${member.account_id}`} className="org-member">
                  <Avatar label={name.slice(0, 1)} color={member.account_kind === 'agent' ? 'green' : 'blue'} />
                  <span className="org-member-copy">
                    <strong>{name}</strong>
                    <span className="org-helper">
                      {member.role}
                      {kind ? ` · ${kind}` : ''}
                    </span>
                  </span>
                  <div className="org-member-actions">
                    <Button
                      variant="text"
                      size="small"
                      aria-label={t('organizations.member.detailsAria', { name })}
                      onClick={() => setDetailMemberId(member.account_id)}
                    >
                      <Info size={14} aria-hidden="true" />
                      {t('common.action.details')}
                    </Button>
                    {canManage && member.role !== 'owner' ? (
                      <Button variant="text" size="small" onClick={() => void handleRemoveMember(member)} disabled={busy}>
                        {t('organizations.member.remove')}
                      </Button>
                    ) : null}
                  </div>
                </li>
              );
            })}
          </ul>
          {members.length < memberTotal ? (
            <Button variant="outlined" size="small" onClick={() => void loadMembers(selected.org_id, members.length)}>
              {t('organizations.member.loadMore')}
            </Button>
          ) : null}
        </Card>
      ) : null}

      <Modal
        open={Boolean(detailAgent)}
        title={detailAgent ? t('organizations.agents.detailTitle', { name: agentName(detailAgent, t) }) : ''}
        closeLabel={t('common.action.close')}
        onClose={() => setDetailAgentId(null)}
      >
        {detailAgent ? (
          <dl className="entity-detail">
            <div className="entity-detail-row">
              <dt>{t('organizations.agents.detail.id')}</dt>
              <dd>
                <code>{detailAgent.agent_id}</code>
              </dd>
            </div>
            <div className="entity-detail-row">
              <dt>{t('organizations.agents.detail.owner')}</dt>
              <dd>
                <code>{detailAgent.owner_account_id}</code>
              </dd>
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
          </dl>
        ) : null}
      </Modal>

      <Modal
        open={Boolean(detailMember)}
        title={detailMember ? t('organizations.member.detailTitle', { name: memberName(detailMember, t) }) : ''}
        closeLabel={t('common.action.close')}
        onClose={() => setDetailMemberId(null)}
      >
        {detailMember ? (
          <dl className="entity-detail">
            <div className="entity-detail-row">
              <dt>{t('organizations.member.detail.id')}</dt>
              <dd>
                <code>{detailMember.account_id}</code>
              </dd>
            </div>
            <div className="entity-detail-row">
              <dt>{t('organizations.member.role')}</dt>
              <dd>{detailMember.role}</dd>
            </div>
            {memberKindLabel(detailMember, t) ? (
              <div className="entity-detail-row">
                <dt>{t('organizations.member.detail.kind')}</dt>
                <dd>{memberKindLabel(detailMember, t)}</dd>
              </div>
            ) : null}
          </dl>
        ) : null}
      </Modal>
    </section>
  );
}

export default OrganizationsPage;
