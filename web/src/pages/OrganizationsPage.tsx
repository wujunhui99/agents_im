import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react';
import { Building2, Copy, LogIn, LogOut, Plus, RefreshCw, UserPlus, UsersRound } from 'lucide-react';
import { createOrganizationsApi, type Organization, type OrganizationMember, type OrganizationsApi } from '../api/organizations';
import { Avatar } from '../components/ui/Avatar';
import { Button } from '../components/ui/Button';
import { Card } from '../components/ui/Card';
import { TextField } from '../components/ui/TextField';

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

function memberName(member: OrganizationMember): string {
  return member.display_name?.trim() || member.name?.trim() || member.account_id;
}

function memberKindLabel(member: OrganizationMember): string {
  if (member.account_kind === 'agent') {
    return 'Agent';
  }
  if (member.account_kind === 'human') {
    return '人类';
  }
  return '';
}

export function OrganizationsPage({ api = createOrganizationsApi(), context, onSelectOrganization }: OrganizationsPageProps) {
  const organizationsApi = useMemo(() => api, [api]);
  const [organizations, setOrganizations] = useState<Organization[]>([]);
  const [listStatus, setListStatus] = useState('正在加载组织');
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

  const loadOrganizations = useCallback(async () => {
    setListStatus('正在加载组织');
    setListError('');
    try {
      const response = await organizationsApi.listOrganizations();
      const next = response.organizations ?? [];
      setOrganizations(next);
      setListStatus(next.length > 0 ? `已加载 ${next.length} 个组织` : '还没有加入任何组织');
      return next;
    } catch (error) {
      setListStatus('加载组织失败');
      setListError(error instanceof Error ? error.message : '加载组织失败');
      return [];
    }
  }, [organizationsApi]);

  const loadMembers = useCallback(
    async (orgId: string, offset = 0) => {
      setMemberStatus('正在加载成员');
      try {
        const response = await organizationsApi.listMembers(orgId, { limit: memberPageSize, offset });
        setMemberTotal(response.total ?? 0);
        setMembers((current) => (offset === 0 ? response.members ?? [] : [...current, ...(response.members ?? [])]));
        setMemberStatus(`共 ${response.total ?? 0} 位成员`);
      } catch (error) {
        setMemberStatus(error instanceof Error ? error.message : '加载成员失败');
      }
    },
    [organizationsApi],
  );

  const openOrganization = useCallback(
    async (orgId: string) => {
      setActionMessage('');
      try {
        const detail = await organizationsApi.getOrganization(orgId);
        setSelected(detail);
        setMembers([]);
        await loadMembers(detail.org_id, 0);
      } catch (error) {
        setActionMessage(error instanceof Error ? error.message : '加载组织详情失败');
      }
    },
    [loadMembers, organizationsApi],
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
      setActionMessage('请输入组织名称');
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
      onSelectOrganization({ id: created.org_id, name: created.name });
      setActionMessage(`已创建组织「${created.name}」，并切换到该组织`);
    } catch (error) {
      setActionMessage(error instanceof Error ? error.message : '创建组织失败');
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
      setActionMessage('请输入邀请码');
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
      setActionMessage(joined.already_member ? '你已经是该组织成员' : '已加入组织，并切换到该组织');
    } catch (error) {
      setActionMessage(error instanceof Error ? error.message : '加入组织失败');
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
      setActionMessage('请输入要邀请的 account_id（人类或 Agent 的公共 id）');
      return;
    }
    setBusy(true);
    setActionMessage('');
    try {
      const result = await organizationsApi.addMember(selected.org_id, { account_id: accountId, role: inviteRole });
      setInviteAccountId('');
      setActionMessage(result.already_member ? '该账号已在组织中' : `已添加成员 ${result.member.account_id}`);
      await loadMembers(selected.org_id, 0);
      const refreshed = await organizationsApi.getOrganization(selected.org_id);
      setSelected(refreshed);
      await loadOrganizations();
    } catch (error) {
      setActionMessage(error instanceof Error ? error.message : '添加成员失败');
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
      setActionMessage(`已移除成员 ${memberName(member)}`);
      await loadMembers(selected.org_id, 0);
      const refreshed = await organizationsApi.getOrganization(selected.org_id);
      setSelected(refreshed);
      await loadOrganizations();
    } catch (error) {
      setActionMessage(error instanceof Error ? error.message : '移除成员失败');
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
      await loadOrganizations();
      setActionMessage('已退出组织，当前为个人模式');
    } catch (error) {
      setActionMessage(error instanceof Error ? error.message : '退出组织失败');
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
      setActionMessage('邀请码已复制');
    } catch {
      setActionMessage(`邀请码：${selected.invite_code}`);
    }
  }

  const canManage = selected?.current_user_role === 'owner' || selected?.current_user_role === 'admin';

  return (
    <section className="page-stack organizations-page" aria-label="组织">
      <Card variant="filled" className="org-context-card" ariaLabel="当前工作空间">
        <div className="org-context-row">
          <div>
            <p className="org-kicker">当前工作空间</p>
            <strong>{context ? context.name : '个人模式'}</strong>
            <p className="org-helper">
              {context
                ? '组织模式只改变群聊等列表的查询范围，不改变你的身份；随时可以切回个人模式。'
                : '个人模式：单聊与独立群完整可用。组织是可选的，可以同时加入多个组织。'}
            </p>
          </div>
          {context ? (
            <Button variant="outlined" size="small" onClick={() => onSelectOrganization(null)}>
              切回个人模式
            </Button>
          ) : null}
        </div>
      </Card>

      <Card ariaLabel="我的组织" className="org-card">
        <header className="org-section-header">
          <h2>
            <Building2 size={18} aria-hidden /> 我的组织
          </h2>
          <Button variant="text" size="small" onClick={() => void loadOrganizations()} disabled={busy}>
            <RefreshCw size={15} aria-hidden /> 刷新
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
            return (
              <li key={org.org_id} className={isSelected ? 'org-list-item org-list-item-selected' : 'org-list-item'}>
                <button type="button" className="org-list-button" onClick={() => void openOrganization(org.org_id)}>
                  <Avatar label={org.name.slice(0, 1)} color="blue" />
                  <span className="org-list-copy">
                    <strong>{org.name}</strong>
                    <span className="org-helper">
                      {org.member_count}/{org.max_members} 人 · {org.current_user_role ?? 'member'}
                      {isActive ? ' · 当前组织' : ''}
                    </span>
                  </span>
                </button>
                <Button
                  variant={isActive ? 'tonal' : 'outlined'}
                  size="small"
                  onClick={() => onSelectOrganization({ id: org.org_id, name: org.name })}
                >
                  {isActive ? '使用中' : '切换'}
                </Button>
              </li>
            );
          })}
          {organizations.length === 0 && listStatus !== '正在加载组织' ? (
            <li className="org-empty">
              <UsersRound size={20} aria-hidden />
              <p>还没有组织。可以创建一个，或用邀请码加入。</p>
            </li>
          ) : null}
        </ul>
      </Card>

      <div className="org-grid">
        <Card ariaLabel="创建组织" className="org-card">
          <h2>创建组织</h2>
          <form className="org-form" onSubmit={handleCreate}>
            <TextField
              label="组织名称"
              value={createName}
              onChange={(event) => setCreateName(event.currentTarget.value)}
              maxLength={64}
              required
            />
            <TextField
              label="组织描述（可选）"
              value={createDescription}
              onChange={(event) => setCreateDescription(event.currentTarget.value)}
              maxLength={256}
            />
            <TextField
              label="成员上限（默认 200，owner 计入）"
              type="number"
              min={1}
              value={createMaxMembers}
              onChange={(event) => setCreateMaxMembers(event.currentTarget.value)}
            />
            <Button type="submit" disabled={busy}>
              <Plus size={16} aria-hidden /> 创建组织
            </Button>
          </form>
        </Card>

        <Card ariaLabel="加入组织" className="org-card">
          <h2>用邀请码加入</h2>
          <form className="org-form" onSubmit={handleJoin}>
            <TextField
              label="邀请码"
              value={joinInviteCode}
              onChange={(event) => setJoinInviteCode(event.currentTarget.value)}
              autoComplete="off"
            />
            <Button type="submit" variant="tonal" disabled={busy}>
              <LogIn size={16} aria-hidden /> 加入组织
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
        <Card ariaLabel="组织详情" className="org-card org-detail">
          <header className="org-section-header">
            <div>
              <p className="org-kicker">组织详情</p>
              <h2>{selected.name}</h2>
              <p className="org-helper">
                {selected.description || '暂无描述'} · {selected.member_count}/{selected.max_members} 人 · 我的角色：
                {selected.current_user_role ?? 'member'}
              </p>
            </div>
            <Button variant="outlined" size="small" onClick={() => void handleLeave()} disabled={busy}>
              <LogOut size={15} aria-hidden /> 退出组织
            </Button>
          </header>

          {selected.invite_code ? (
            <div className="org-invite">
              <span>
                邀请码：<code>{selected.invite_code}</code>
              </span>
              <Button variant="text" size="small" onClick={() => void copyInviteCode()}>
                <Copy size={15} aria-hidden /> 复制
              </Button>
            </div>
          ) : null}

          {canManage ? (
            <form className="org-form org-invite-form" onSubmit={handleAddMember}>
              <TextField
                label="邀请成员（account_id：hum_ / agt_ 或数字 id）"
                value={inviteAccountId}
                onChange={(event) => setInviteAccountId(event.currentTarget.value)}
                autoComplete="off"
              />
              <label className="org-select-label">
                角色
                <select value={inviteRole} onChange={(event) => setInviteRole(event.currentTarget.value as 'admin' | 'member')}>
                  <option value="member">member</option>
                  <option value="admin">admin</option>
                </select>
              </label>
              <Button type="submit" size="small" disabled={busy}>
                <UserPlus size={15} aria-hidden /> 添加成员
              </Button>
            </form>
          ) : null}

          <h3>成员（{memberTotal}）</h3>
          <p className="org-helper" role="status">
            {memberStatus}
          </p>
          <ul className="org-member-list">
            {members.map((member) => (
              <li key={`${member.org_id}:${member.account_id}`} className="org-member">
                <Avatar label={memberName(member).slice(0, 1)} color={member.account_kind === 'agent' ? 'green' : 'blue'} />
                <span className="org-member-copy">
                  <strong>{memberName(member)}</strong>
                  <span className="org-helper">
                    {member.role} · {member.account_id}
                    {memberKindLabel(member) ? ` · ${memberKindLabel(member)}` : ''}
                  </span>
                </span>
                {canManage && member.role !== 'owner' ? (
                  <Button variant="text" size="small" onClick={() => void handleRemoveMember(member)} disabled={busy}>
                    移除
                  </Button>
                ) : null}
              </li>
            ))}
          </ul>
          {members.length < memberTotal ? (
            <Button variant="outlined" size="small" onClick={() => void loadMembers(selected.org_id, members.length)}>
              加载更多成员
            </Button>
          ) : null}
        </Card>
      ) : null}
    </section>
  );
}

export default OrganizationsPage;
