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
import { useI18n, type TFunction } from '../i18n';
import { InboxDrawer } from '../components/InboxDrawer';
import { MailboxCard } from '../components/MailboxCard';
import { PageError } from '../components/PageError';
import { PageHead } from '../components/PageHead';
import { Link } from '../router';
import { describeGenericError } from '../utils/errors';

function roleLabel(role: string | undefined, t: TFunction): string {
  switch ((role ?? '').toLowerCase()) {
    case 'owner':
      return t('org.role.owner');
    case 'admin':
      return t('org.role.admin');
    case 'member':
      return t('org.role.member');
    default:
      return role || t('org.role.member');
  }
}

export function OrganizationPage() {
  const { api } = useAuth();
  const { agent, mailboxes, refreshSummary } = useMailData();
  const { t, locale } = useI18n();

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
        setOrgsError(describeGenericError(error, t('org.error.load'), locale));
      } finally {
        setOrgsLoading(false);
      }
    },
    [api, locale, t],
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
        setSharedError(describeGenericError(error, t('org.error.loadShared'), locale));
      } finally {
        setSharedLoading(false);
      }
    },
    [api, locale, t],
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
      setCreateError(t('validation.orgName.required'));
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
      setCreateSuccess(t('org.success.created', { name: created.name }));
      setActiveDialog(null);
      await loadOrganizations(created.org_id);
    } catch (error) {
      if (isAuthFailureError(error)) {
        return;
      }
      setCreateError(describeGenericError(error, t('org.error.create'), locale));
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
      setJoinError(t('validation.inviteCode.required'));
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
        result.already_member ? t('org.success.alreadyMember') : t('org.success.joined'),
      );
      setActiveDialog(null);
      await loadOrganizations(result.member.org_id);
    } catch (error) {
      if (isAuthFailureError(error)) {
        return;
      }
      setJoinError(describeGenericError(error, t('org.error.join'), locale));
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
        setShareSuccess(
          t('org.success.sharedRemoved', { address: result.mailbox?.address || mailbox.address }),
        );
      } else {
        const result = await api.mail.assignMailboxOrganization(agent.agent_id, mailbox.id, targetOrgId);
        setShareSuccess(
          t('org.success.sharedAdded', { address: result.mailbox?.address || mailbox.address }),
        );
      }
      await refreshSummary();
      await loadSharedMailboxes(targetOrgId);
    } catch (error) {
      if (isAuthFailureError(error)) {
        return;
      }
      setShareError(describeGenericError(error, t('org.error.share'), locale));
    } finally {
      setShareBusyId(null);
    }
  };

  return (
    <>
      <PageHead
        eyebrow="ORGANIZATIONS"
        title={t('org.title')}
        description={t('org.description')}
        actions={
          <div className="org-action-anchor" ref={actionMenuRef}>
            <button
              ref={actionTriggerRef}
              type="button"
              className="icon-btn org-action-trigger"
              aria-label={t('org.action.createOrJoin')}
              title={t('org.action.createOrJoin')}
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
                aria-label={t('org.menu.aria')}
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
                  {t('org.action.create')}
                </button>
                <button
                  type="button"
                  role="menuitem"
                  className="org-action-menu__item"
                  onClick={() => openDialog('join')}
                >
                  <UserPlus size={15} aria-hidden="true" />
                  {t('org.action.join')}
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
                {t('org.my.title')}{' '}
                <span className="section-head__count mono">{organizations.length}</span>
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
              {t('common.refresh')}
            </button>
          </div>

          {orgsLoading && organizations.length === 0 ? (
            <div className="org-state" role="status">
              <span className="spinner spinner--lg" aria-hidden="true" />
              <p>{t('org.loading')}</p>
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
              <span>{t('org.error.refresh', { message: orgsError })}</span>
              <button
                type="button"
                className="text-link text-link--inline"
                onClick={() => {
                  void loadOrganizations();
                }}
              >
                {t('common.retry')}
              </button>
            </div>
          ) : null}

          {!orgsLoading && !orgsError && organizations.length === 0 ? (
            <div className="empty-panel">
              <span className="empty-panel__icon" aria-hidden="true">
                <Building2 size={22} />
              </span>
              <h3>{t('org.empty.title')}</h3>
              <p>{t('org.empty.copy')}</p>
            </div>
          ) : null}

          {organizations.length > 0 ? (
            <div className="org-list" aria-label={t('org.listAria')}>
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
                      {t('org.card.meta', {
                        role: roleLabel(org.current_user_role, t),
                        members: `${org.member_count}${org.max_members ? `/${org.max_members}` : ''}`,
                      })}
                    </span>
                    {org.invite_code ? (
                      <span className="org-card__invite mono">
                        {t('org.card.invite', { code: org.invite_code })}
                      </span>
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
                {t('org.shared.title', { name: selectedOrg.name })}{' '}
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
              {t('org.shared.refresh')}
            </button>
          </div>
          <p className="org-section__hint">{t('org.shared.hint')}</p>

          {sharedLoading ? (
            <div className="org-state" role="status">
              <span className="spinner spinner--lg" aria-hidden="true" />
              <p>{t('org.shared.loading')}</p>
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
                {t('common.retry')}
              </button>
            </div>
          ) : null}

          {!sharedLoading && !sharedError && sharedMailboxes.length === 0 ? (
            <div className="empty-panel">
              <span className="empty-panel__icon" aria-hidden="true">
                <Mail size={22} />
              </span>
              <h3>{t('org.shared.emptyTitle')}</h3>
              <p>{t('org.shared.emptyCopy')}</p>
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
            <h2 id="my-mailbox-sharing-title">{t('org.share.title')}</h2>
          </div>
        </div>
        <p className="org-section__hint">{t('org.share.hint')}</p>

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
            <h3>{t('org.share.noAgentTitle')}</h3>
            <p>{t('org.share.noAgentCopy')}</p>
          </div>
        ) : mailboxes.length === 0 ? (
          <div className="empty-panel">
            <span className="empty-panel__icon" aria-hidden="true">
              <Mail size={22} />
            </span>
            <h3>{t('org.share.noMailboxesTitle')}</h3>
            <p>{t('org.share.noMailboxesCopy')}</p>
            <Link to="/mailboxes" className="btn btn--primary btn--sm">
              {t('org.share.claim')}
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
                          ? t('org.share.sharedWith', { name: sharedOrg.name })
                          : t('org.share.sharedWithOther')
                        : t('org.share.private')}
                      {mailbox.status === 'read_only' ? t('org.share.readOnlySuffix') : ''}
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
                        ? t('org.share.updating')
                        : isCurrent
                          ? t('org.share.remove')
                          : mailbox.org_id
                            ? t('org.share.moveHere')
                            : t('org.share.shareHere')}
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
                        <h2 id="create-org-title">{t('org.create.title')}</h2>
                      </div>
                      <button
                        type="button"
                        className="icon-btn"
                        aria-label={t('org.dialog.close')}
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
                      <p className="org-form__desc">{t('org.create.desc')}</p>
                      {createError ? (
                        <div className="alert alert--error" role="alert">
                          <CircleAlert size={16} aria-hidden="true" />
                          <span>{createError}</span>
                        </div>
                      ) : null}
                      <Field id="org-name" label={t('org.create.name')}>
                        <TextInput
                          id="org-name"
                          value={newName}
                          onChange={(event) => setNewName(event.target.value)}
                          placeholder={t('org.create.namePlaceholder')}
                          maxLength={64}
                          disabled={creating}
                        />
                      </Field>
                      <Field id="org-description" label={t('org.create.description')}>
                        <TextInput
                          id="org-description"
                          value={newDescription}
                          onChange={(event) => setNewDescription(event.target.value)}
                          placeholder={t('org.create.descriptionPlaceholder')}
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
                          {t('common.cancel')}
                        </button>
                        <button type="submit" className="btn btn--primary" disabled={creating}>
                          {creating ? (
                            <>
                              <span className="spinner" aria-hidden="true" />
                              {t('org.create.creating')}
                            </>
                          ) : (
                            <>
                              <Plus size={15} aria-hidden="true" />
                              {t('org.create.submit')}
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
                        <h2 id="join-org-title">{t('org.join.title')}</h2>
                      </div>
                      <button
                        type="button"
                        className="icon-btn"
                        aria-label={t('org.dialog.close')}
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
                      <p className="org-form__desc">{t('org.join.desc')}</p>
                      {joinError ? (
                        <div className="alert alert--error" role="alert">
                          <CircleAlert size={16} aria-hidden="true" />
                          <span>{joinError}</span>
                        </div>
                      ) : null}
                      <Field id="org-invite-code" label={t('org.join.code')}>
                        <TextInput
                          id="org-invite-code"
                          value={inviteCode}
                          onChange={(event) => setInviteCode(event.target.value)}
                          placeholder={t('org.join.placeholder')}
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
                          {t('common.cancel')}
                        </button>
                        <button type="submit" className="btn btn--secondary" disabled={joining}>
                          {joining ? (
                            <>
                              <span className="spinner" aria-hidden="true" />
                              {t('org.join.joining')}
                            </>
                          ) : (
                            <>
                              <UserPlus size={15} aria-hidden="true" />
                              {t('org.join.submit')}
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
