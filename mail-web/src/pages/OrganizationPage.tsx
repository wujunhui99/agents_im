import {
  Building2,
  CircleAlert,
  CircleCheck,
  Mail,
  Plus,
  RefreshCw,
  UserPlus,
  X,
} from 'lucide-react';
import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { createPortal } from 'react-dom';
import { isAuthFailureError } from '../api/client';
import type { Mailbox, Organization } from '../api/mail';
import { useAuth } from '../auth/AuthContext';
import { useMailData } from '../auth/MailDataContext';
import { Field, TextInput } from '../components/Field';
import { InboxDrawer } from '../components/InboxDrawer';
import { MailboxCard } from '../components/MailboxCard';
import { PageError } from '../components/PageError';
import { PageHead } from '../components/PageHead';
import { Link } from '../router';
import { describeGenericError } from '../utils/errors';

function roleLabel(role?: string): string {
  switch ((role ?? '').toLowerCase()) {
    case 'owner':
      return '所有者';
    case 'admin':
      return '管理员';
    case 'member':
      return '成员';
    default:
      return role || '成员';
  }
}

export function OrganizationPage() {
  const { api } = useAuth();
  const { agent, mailboxes, refreshSummary } = useMailData();

  const [organizations, setOrganizations] = useState<Organization[]>([]);
  const [orgsLoading, setOrgsLoading] = useState(true);
  const [orgsError, setOrgsError] = useState('');
  const [selectedOrgId, setSelectedOrgId] = useState<string | null>(null);
  const [actionMenuOpen, setActionMenuOpen] = useState(false);
  const [activeDialog, setActiveDialog] = useState<'create' | 'join' | null>(null);
  const actionMenuRef = useRef<HTMLDivElement | null>(null);
  const actionTriggerRef = useRef<HTMLButtonElement | null>(null);
  const firstMenuItemRef = useRef<HTMLButtonElement | null>(null);

  const [newName, setNewName] = useState('');
  const [newDescription, setNewDescription] = useState('');
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState('');
  const [createSuccess, setCreateSuccess] = useState('');

  const [inviteCode, setInviteCode] = useState('');
  const [joining, setJoining] = useState(false);
  const [joinError, setJoinError] = useState('');
  const [joinSuccess, setJoinSuccess] = useState('');

  const [sharedMailboxes, setSharedMailboxes] = useState<Mailbox[]>([]);
  const [sharedLoading, setSharedLoading] = useState(false);
  const [sharedError, setSharedError] = useState('');
  const [inboxMailbox, setInboxMailbox] = useState<Mailbox | null>(null);

  const [shareBusyId, setShareBusyId] = useState<string | null>(null);
  const [shareError, setShareError] = useState('');
  const [shareSuccess, setShareSuccess] = useState('');

  const loadOrganizations = useCallback(
    async (preferredOrgId?: string) => {
      setOrgsLoading(true);
      setOrgsError('');
      try {
        const result = await api.mail.listOrganizations();
        const list = result.organizations ?? [];
        setOrganizations(list);
        setSelectedOrgId((previous) => {
          if (preferredOrgId && list.some((org) => org.org_id === preferredOrgId)) {
            return preferredOrgId;
          }
          if (previous && list.some((org) => org.org_id === previous)) {
            return previous;
          }
          return list[0]?.org_id ?? null;
        });
      } catch (error) {
        if (isAuthFailureError(error)) {
          return;
        }
        setOrgsError(describeGenericError(error, '无法加载组织，请稍后重试。'));
      } finally {
        setOrgsLoading(false);
      }
    },
    [api],
  );

  useEffect(() => {
    void loadOrganizations();
  }, [loadOrganizations]);

  const loadSharedMailboxes = useCallback(
    async (orgId: string) => {
      setSharedLoading(true);
      setSharedError('');
      try {
        const result = await api.mail.listOrganizationMailboxes(orgId);
        setSharedMailboxes(result.mailboxes ?? []);
      } catch (error) {
        if (isAuthFailureError(error)) {
          return;
        }
        setSharedMailboxes([]);
        setSharedError(describeGenericError(error, '无法加载组织的共享邮箱，请稍后重试。'));
      } finally {
        setSharedLoading(false);
      }
    },
    [api],
  );

  useEffect(() => {
    if (!selectedOrgId) {
      setSharedMailboxes([]);
      setSharedError('');
      setSharedLoading(false);
      return;
    }
    setInboxMailbox(null);
    setSharedMailboxes([]);
    void loadSharedMailboxes(selectedOrgId);
  }, [loadSharedMailboxes, selectedOrgId]);

  const selectedOrg = organizations.find((org) => org.org_id === selectedOrgId) ?? null;

  useEffect(() => {
    if (!actionMenuOpen) {
      return;
    }
    firstMenuItemRef.current?.focus();
    const handlePointerDown = (event: Event) => {
      if (actionMenuRef.current && !actionMenuRef.current.contains(event.target as Node)) {
        setActionMenuOpen(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        setActionMenuOpen(false);
        actionTriggerRef.current?.focus();
      }
    };
    document.addEventListener('mousedown', handlePointerDown);
    document.addEventListener('touchstart', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
      document.removeEventListener('touchstart', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [actionMenuOpen]);

  useEffect(() => {
    if (!activeDialog) {
      return;
    }
    const previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    const inputId = activeDialog === 'create' ? 'org-name' : 'org-invite-code';
    document.getElementById(inputId)?.focus();
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        setActiveDialog(null);
      }
    };
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.body.style.overflow = previousOverflow;
      document.removeEventListener('keydown', handleKeyDown);
      if (previousFocus && previousFocus !== document.body && previousFocus.isConnected) {
        previousFocus.focus();
      } else {
        actionTriggerRef.current?.focus();
      }
    };
  }, [activeDialog]);

  const openDialog = (dialog: 'create' | 'join') => {
    setActionMenuOpen(false);
    if (dialog === 'create') {
      setCreateError('');
      setCreateSuccess('');
    } else {
      setJoinError('');
      setJoinSuccess('');
    }
    setActiveDialog(dialog);
  };

  const handleCreate = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (creating) {
      return;
    }
    const name = newName.trim();
    if (!name) {
      setCreateError('请输入组织名称。');
      setCreateSuccess('');
      return;
    }
    setCreating(true);
    setCreateError('');
    setCreateSuccess('');
    try {
      const created = await api.mail.createOrganization({
        name,
        description: newDescription.trim() || undefined,
      });
      setNewName('');
      setNewDescription('');
      setCreateSuccess(`已创建组织「${created.name}」。`);
      setActiveDialog(null);
      await loadOrganizations(created.org_id);
    } catch (error) {
      if (isAuthFailureError(error)) {
        return;
      }
      setCreateError(describeGenericError(error, '创建组织失败，请稍后重试。'));
    } finally {
      setCreating(false);
    }
  };

  const handleJoin = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (joining) {
      return;
    }
    const code = inviteCode.trim();
    if (!code) {
      setJoinError('请输入邀请码。');
      setJoinSuccess('');
      return;
    }
    setJoining(true);
    setJoinError('');
    setJoinSuccess('');
    try {
      const result = await api.mail.joinOrganization(code);
      setInviteCode('');
      setJoinSuccess(
        result.already_member ? '你已经在这个组织中，已切换到该组织。' : '已加入组织。',
      );
      setActiveDialog(null);
      await loadOrganizations(result.member.org_id);
    } catch (error) {
      if (isAuthFailureError(error)) {
        return;
      }
      setJoinError(describeGenericError(error, '加入组织失败，请检查邀请码后重试。'));
    } finally {
      setJoining(false);
    }
  };

  const handleToggleShare = async (mailbox: Mailbox) => {
    if (!agent || !selectedOrgId || shareBusyId) {
      return;
    }
    const targetOrgId = selectedOrgId;
    const removing = mailbox.org_id === targetOrgId;
    setShareBusyId(mailbox.id);
    setShareError('');
    setShareSuccess('');
    try {
      if (removing) {
        const result = await api.mail.removeMailboxOrganization(agent.agent_id, mailbox.id);
        setShareSuccess(`已移除 ${result.mailbox?.address || mailbox.address} 的组织共享。`);
      } else {
        const result = await api.mail.assignMailboxOrganization(agent.agent_id, mailbox.id, targetOrgId);
        setShareSuccess(`已将 ${result.mailbox?.address || mailbox.address} 共享到当前组织。`);
      }
      await refreshSummary();
      await loadSharedMailboxes(targetOrgId);
    } catch (error) {
      if (isAuthFailureError(error)) {
        return;
      }
      setShareError(describeGenericError(error, '更新邮箱共享状态失败，请稍后重试。'));
    } finally {
      setShareBusyId(null);
    }
  };

  return (
    <>
      <PageHead
        eyebrow="ORGANIZATIONS"
        title="组织"
        description="创建或加入组织，把 Agent 邮箱共享给组织成员只读查看。"
        actions={
          <div className="org-action-anchor" ref={actionMenuRef}>
            <button
              ref={actionTriggerRef}
              type="button"
              className="icon-btn org-action-trigger"
              aria-label="创建或加入组织"
              title="创建或加入组织"
              aria-haspopup="menu"
              aria-expanded={actionMenuOpen}
              aria-controls="org-action-menu"
              onClick={() => setActionMenuOpen((open) => !open)}
            >
              <Plus size={18} aria-hidden="true" />
            </button>
            {actionMenuOpen ? (
              <div
                id="org-action-menu"
                className="org-action-menu"
                role="menu"
                aria-label="组织操作"
                onKeyDown={(event) => {
                  if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
                    event.preventDefault();
                    const items =
                      actionMenuRef.current?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]');
                    if (!items || items.length === 0) {
                      return;
                    }
                    const list = Array.from(items);
                    const current = list.findIndex((item) => item === document.activeElement);
                    const next = (current + (event.key === 'ArrowDown' ? 1 : -1) + list.length) % list.length;
                    list[next]?.focus();
                  }
                }}
              >
                <button
                  ref={firstMenuItemRef}
                  type="button"
                  role="menuitem"
                  className="org-action-menu__item"
                  onClick={() => openDialog('create')}
                >
                  <Plus size={15} aria-hidden="true" />
                  创建组织
                </button>
                <button
                  type="button"
                  role="menuitem"
                  className="org-action-menu__item"
                  onClick={() => openDialog('join')}
                >
                  <UserPlus size={15} aria-hidden="true" />
                  加入组织
                </button>
              </div>
            ) : null}
          </div>
        }
      />

      {createSuccess ? (
        <div className="alert alert--success page-alert" role="status">
          <CircleCheck size={16} aria-hidden="true" />
          <span>{createSuccess}</span>
        </div>
      ) : null}
      {joinSuccess ? (
        <div className="alert alert--success page-alert" role="status">
          <CircleCheck size={16} aria-hidden="true" />
          <span>{joinSuccess}</span>
        </div>
      ) : null}

      <section aria-labelledby="my-organizations-title">
          <div className="section-head section-head--tight">
            <div>
              <p className="eyebrow">MY ORGANIZATIONS</p>
              <h2 id="my-organizations-title">
                我的组织 <span className="section-head__count mono">{organizations.length}</span>
              </h2>
            </div>
            <button
              type="button"
              className="btn btn--ghost btn--sm"
              onClick={() => {
                void loadOrganizations();
              }}
              disabled={orgsLoading}
            >
              <RefreshCw size={14} aria-hidden="true" />
              刷新
            </button>
          </div>

          {orgsLoading && organizations.length === 0 ? (
            <div className="org-state" role="status">
              <span className="spinner spinner--lg" aria-hidden="true" />
              <p>正在加载组织…</p>
            </div>
          ) : null}

          {orgsError && organizations.length === 0 && !orgsLoading ? (
            <PageError
              message={orgsError}
              onRetry={() => {
                void loadOrganizations();
              }}
              retrying={orgsLoading}
            />
          ) : null}

          {orgsError && organizations.length > 0 ? (
            <div className="alert alert--error page-alert" role="alert">
              <CircleAlert size={16} aria-hidden="true" />
              <span>刷新组织时遇到问题：{orgsError}</span>
              <button
                type="button"
                className="text-link text-link--inline"
                onClick={() => {
                  void loadOrganizations();
                }}
              >
                重试
              </button>
            </div>
          ) : null}

          {!orgsLoading && !orgsError && organizations.length === 0 ? (
            <div className="empty-panel">
              <span className="empty-panel__icon" aria-hidden="true">
                <Building2 size={22} />
              </span>
              <h3>还没有加入任何组织</h3>
              <p>在上方创建新组织，或用邀请码加入已有组织。组织成员可以只读查看共享的邮箱。</p>
            </div>
          ) : null}

          {organizations.length > 0 ? (
            <div className="org-list" aria-label="我的组织列表">
              {organizations.map((org) => {
                const selected = org.org_id === selectedOrgId;
                return (
                  <button
                    type="button"
                    key={org.org_id}
                    className={`org-card${selected ? ' org-card--active' : ''}`}
                    aria-pressed={selected}
                    onClick={() => setSelectedOrgId(org.org_id)}
                  >
                    <span className="org-card__top">
                      <span className="org-card__icon" aria-hidden="true">
                        <Building2 size={17} />
                      </span>
                      <span className="org-card__name">{org.name}</span>
                    </span>
                    {org.description ? <span className="org-card__desc">{org.description}</span> : null}
                    <span className="org-card__meta">
                      角色 {roleLabel(org.current_user_role)} · 成员 {org.member_count}
                      {org.max_members ? `/${org.max_members}` : ''}
                    </span>
                    {org.invite_code ? (
                      <span className="org-card__invite mono">邀请码 {org.invite_code}</span>
                    ) : null}
                  </button>
                );
              })}
            </div>
          ) : null}
      </section>

      {selectedOrg ? (
        <section className="org-section" aria-labelledby="org-mailboxes-title">
          <div className="section-head">
            <div>
              <p className="eyebrow">SHARED MAILBOXES</p>
              <h2 id="org-mailboxes-title">
                {selectedOrg.name} 的共享邮箱{' '}
                <span className="section-head__count mono">{sharedMailboxes.length}</span>
              </h2>
            </div>
            <button
              type="button"
              className="btn btn--ghost btn--sm"
              onClick={() => {
                void loadSharedMailboxes(selectedOrg.org_id);
              }}
              disabled={sharedLoading}
            >
              <RefreshCw size={14} aria-hidden="true" />
              刷新共享邮箱
            </button>
          </div>
          <p className="org-section__hint">
            组织成员只能只读查看这些邮箱和邮件，不能领取、发送或修改它们。
          </p>

          {sharedLoading ? (
            <div className="org-state" role="status">
              <span className="spinner spinner--lg" aria-hidden="true" />
              <p>正在加载共享邮箱…</p>
            </div>
          ) : null}

          {sharedError && !sharedLoading ? (
            <div className="alert alert--error" role="alert">
              <CircleAlert size={16} aria-hidden="true" />
              <span>{sharedError}</span>
              <button
                type="button"
                className="text-link text-link--inline"
                onClick={() => {
                  void loadSharedMailboxes(selectedOrg.org_id);
                }}
              >
                重试
              </button>
            </div>
          ) : null}

          {!sharedLoading && !sharedError && sharedMailboxes.length === 0 ? (
            <div className="empty-panel">
              <span className="empty-panel__icon" aria-hidden="true">
                <Mail size={22} />
              </span>
              <h3>这个组织还没有共享邮箱</h3>
              <p>邮箱所有者可以在下面的「我的邮箱共享」中选择一个邮箱共享到此组织。</p>
            </div>
          ) : null}

          {!sharedLoading && sharedMailboxes.length > 0 ? (
            <div className="mailbox-list">
              {sharedMailboxes.map((mailbox) => (
                <MailboxCard key={mailbox.id} mailbox={mailbox} variant="row" onOpen={setInboxMailbox} />
              ))}
            </div>
          ) : null}
        </section>
      ) : null}

      <section className="org-section" aria-labelledby="my-mailbox-sharing-title">
        <div className="section-head">
          <div>
            <p className="eyebrow">SHARE YOUR MAILBOXES</p>
            <h2 id="my-mailbox-sharing-title">我的邮箱共享</h2>
          </div>
        </div>
        <p className="org-section__hint">
          只有邮箱所有者可以共享或移除；一个邮箱同一时间只属于一个组织。
        </p>

        {shareError ? (
          <div className="alert alert--error" role="alert">
            <CircleAlert size={16} aria-hidden="true" />
            <span>{shareError}</span>
          </div>
        ) : null}
        {shareSuccess ? (
          <div className="alert alert--success" role="status">
            <CircleCheck size={16} aria-hidden="true" />
            <span>{shareSuccess}</span>
          </div>
        ) : null}

        {!agent ? (
          <div className="empty-panel">
            <span className="empty-panel__icon" aria-hidden="true">
              <Mail size={22} />
            </span>
            <h3>尚未关联 Agent</h3>
            <p>请先在 Agents IM 中完成 Agent 配对，然后就可以把自己的 Agent 邮箱共享到组织。</p>
          </div>
        ) : mailboxes.length === 0 ? (
          <div className="empty-panel">
            <span className="empty-panel__icon" aria-hidden="true">
              <Mail size={22} />
            </span>
            <h3>还没有可共享的邮箱</h3>
            <p>先领取一个 Agent 邮箱，再回来把它共享给组织。</p>
            <Link to="/mailboxes" className="btn btn--primary btn--sm">
              领取邮箱
            </Link>
          </div>
        ) : (
          <ul className="org-share-list">
            {mailboxes.map((mailbox) => {
              const sharedOrg = organizations.find((org) => org.org_id === mailbox.org_id);
              const isCurrent = Boolean(selectedOrgId) && mailbox.org_id === selectedOrgId;
              return (
                <li key={mailbox.id} className="org-share-row" data-testid={`share-${mailbox.address}`}>
                  <div className="org-share-row__main">
                    <span className="org-share-row__address mono">{mailbox.address}</span>
                    <span className="org-share-row__meta">
                      {mailbox.org_id
                        ? sharedOrg
                          ? `已共享给 ${sharedOrg.name}`
                          : '已共享给其他组织'
                        : '仅自己可见'}
                      {mailbox.status === 'read_only' ? ' · 只读' : ''}
                    </span>
                  </div>
                  {selectedOrg ? (
                    <button
                      type="button"
                      className={`btn btn--sm ${isCurrent ? 'btn--ghost' : 'btn--secondary'}`}
                      onClick={() => {
                        void handleToggleShare(mailbox);
                      }}
                      disabled={shareBusyId !== null}
                    >
                      {shareBusyId === mailbox.id
                        ? '正在更新…'
                        : isCurrent
                          ? '移除共享'
                          : mailbox.org_id
                            ? '改共享到此组织'
                            : '共享到此组织'}
                    </button>
                  ) : null}
                </li>
              );
            })}
          </ul>
        )}
      </section>

      {activeDialog
        ? createPortal(
            <div
              className="org-dialog-backdrop"
              data-testid="org-dialog-backdrop"
              onMouseDown={(event) => {
                if (event.target === event.currentTarget) {
                  setActiveDialog(null);
                }
              }}
            >
              <div
                className="org-dialog"
                role="dialog"
                aria-modal="true"
                aria-labelledby={activeDialog === 'create' ? 'create-org-title' : 'join-org-title'}
              >
                {activeDialog === 'create' ? (
                  <>
                    <header className="org-dialog__head">
                      <div>
                        <p className="eyebrow">CREATE</p>
                        <h2 id="create-org-title">创建组织</h2>
                      </div>
                      <button
                        type="button"
                        className="icon-btn"
                        aria-label="关闭对话框"
                        onClick={() => setActiveDialog(null)}
                      >
                        <X size={18} aria-hidden="true" />
                      </button>
                    </header>
                    <form
                      className="org-dialog__form"
                      onSubmit={(event) => void handleCreate(event)}
                      noValidate
                    >
                      <p className="org-form__desc">
                        创建后你将成为组织所有者，可以用邀请码邀请其他成员加入。
                      </p>
                      {createError ? (
                        <div className="alert alert--error" role="alert">
                          <CircleAlert size={16} aria-hidden="true" />
                          <span>{createError}</span>
                        </div>
                      ) : null}
                      <Field id="org-name" label="组织名称">
                        <TextInput
                          id="org-name"
                          value={newName}
                          onChange={(event) => setNewName(event.target.value)}
                          placeholder="例如：研究团队"
                          maxLength={64}
                          disabled={creating}
                        />
                      </Field>
                      <Field id="org-description" label="组织描述（可选）">
                        <TextInput
                          id="org-description"
                          value={newDescription}
                          onChange={(event) => setNewDescription(event.target.value)}
                          placeholder="这个组织的主要用途"
                          maxLength={256}
                          disabled={creating}
                        />
                      </Field>
                      <div className="org-form__actions">
                        <button
                          type="button"
                          className="btn btn--ghost"
                          onClick={() => setActiveDialog(null)}
                        >
                          取消
                        </button>
                        <button type="submit" className="btn btn--primary" disabled={creating}>
                          {creating ? (
                            <>
                              <span className="spinner" aria-hidden="true" />
                              正在创建…
                            </>
                          ) : (
                            <>
                              <Plus size={15} aria-hidden="true" />
                              创建组织
                            </>
                          )}
                        </button>
                      </div>
                    </form>
                  </>
                ) : (
                  <>
                    <header className="org-dialog__head">
                      <div>
                        <p className="eyebrow">JOIN</p>
                        <h2 id="join-org-title">通过邀请码加入</h2>
                      </div>
                      <button
                        type="button"
                        className="icon-btn"
                        aria-label="关闭对话框"
                        onClick={() => setActiveDialog(null)}
                      >
                        <X size={18} aria-hidden="true" />
                      </button>
                    </header>
                    <form
                      className="org-dialog__form"
                      onSubmit={(event) => void handleJoin(event)}
                      noValidate
                    >
                      <p className="org-form__desc">
                        {'向组织成员索取 8 位邀请码（包含字母、数字和符号），加入后即可查看该组织共享的邮箱。旧版 16 位邀请码仍可使用。'}
                      </p>
                      {joinError ? (
                        <div className="alert alert--error" role="alert">
                          <CircleAlert size={16} aria-hidden="true" />
                          <span>{joinError}</span>
                        </div>
                      ) : null}
                      <Field id="org-invite-code" label="邀请码">
                        <TextInput
                          id="org-invite-code"
                          value={inviteCode}
                          onChange={(event) => setInviteCode(event.target.value)}
                          placeholder="8 位邀请码"
                          maxLength={32}
                          disabled={joining}
                          autoComplete="off"
                          autoCapitalize="none"
                          spellCheck={false}
                        />
                      </Field>
                      <div className="org-form__actions">
                        <button
                          type="button"
                          className="btn btn--ghost"
                          onClick={() => setActiveDialog(null)}
                        >
                          取消
                        </button>
                        <button type="submit" className="btn btn--secondary" disabled={joining}>
                          {joining ? (
                            <>
                              <span className="spinner" aria-hidden="true" />
                              正在加入…
                            </>
                          ) : (
                            <>
                              <UserPlus size={15} aria-hidden="true" />
                              加入组织
                            </>
                          )}
                        </button>
                      </div>
                    </form>
                  </>
                )}
              </div>
            </div>,
            document.body,
          )
        : null}

      {inboxMailbox && selectedOrg ? (
        <InboxDrawer
          organizationId={selectedOrg.org_id}
          mailbox={inboxMailbox}
          api={api.mail}
          onClose={() => setInboxMailbox(null)}
        />
      ) : null}
    </>
  );
}
