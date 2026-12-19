import { useCallback, useEffect, useMemo, useState } from 'react';
import { Building2, Check, ChevronDown, Settings2, UserRound } from 'lucide-react';
import type { Organization, OrganizationsApi } from '../api/organizations';
import { useI18n } from '../i18n';
import { Button } from './ui/Button';
import { Modal } from './ui/Modal';

export type WorkspaceContext = {
  id: string;
  name: string;
} | null;

type WorkspaceSwitcherProps = {
  organizationsApi: OrganizationsApi;
  context: WorkspaceContext;
  onSelect: (next: WorkspaceContext) => void;
  onOpenManager: () => void;
  /** Compact trigger used at the top of the mobile conversation list. */
  variant?: 'rail' | 'compact';
};

/**
 * Organisations are a workspace scope, not a primary tab. Switching here
 * changes the query scope passed to contacts/groups; it never changes identity.
 */
export function WorkspaceSwitcher({
  organizationsApi,
  context,
  onSelect,
  onOpenManager,
  variant = 'rail',
}: WorkspaceSwitcherProps) {
  const { t, translateError } = useI18n();
  const [open, setOpen] = useState(false);
  const [organizationState, setOrganizationState] = useState<
    { status: 'idle' } | { status: 'loading' } | { status: 'error'; message: string } | { status: 'ready'; items: Organization[] }
  >({ status: 'idle' });

  const load = useCallback(async () => {
    setOrganizationState({ status: 'loading' });
    try {
      const data = await organizationsApi.listOrganizations();
      setOrganizationState({ status: 'ready', items: data.organizations });
    } catch (error) {
      setOrganizationState({ status: 'error', message: translateError(error, 'workspace.loadFailed') });
    }
  }, [organizationsApi, translateError]);

  useEffect(() => {
    if (open && organizationState.status === 'idle') {
      void load();
    }
  }, [load, open, organizationState.status]);

  const currentLabel = context?.name || t('workspace.personal');
  const trigger = useMemo(
    () => (
      <button
        type="button"
        className={`workspace-trigger workspace-trigger-${variant}`}
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => setOpen(true)}
      >
        <span className="workspace-trigger-icon" aria-hidden="true">
          {context ? <Building2 size={18} /> : <UserRound size={18} />}
        </span>
        <span className="workspace-trigger-copy">
          <span className="workspace-trigger-kicker">{t('workspace.label')}</span>
          <strong>{currentLabel}</strong>
        </span>
        <ChevronDown size={16} aria-hidden="true" />
      </button>
    ),
    [context, currentLabel, open, t, variant],
  );

  function apply(next: WorkspaceContext) {
    onSelect(next);
    setOpen(false);
  }

  return (
    <>
      {trigger}
      <Modal
        open={open}
        title={t('workspace.switchTitle')}
        description={t('workspace.switchDescription')}
        closeLabel={t('common.action.close')}
        onClose={() => setOpen(false)}
      >
        <ul className="workspace-list" aria-label={t('workspace.listAria')}>
          <li>
            <button
              type="button"
              className="workspace-option"
              aria-pressed={context === null}
              onClick={() => apply(null)}
            >
              <span className="workspace-option-icon" aria-hidden="true">
                <UserRound size={18} />
              </span>
              <span className="workspace-option-copy">
                <strong>{t('workspace.personal')}</strong>
                <span>{t('workspace.personalHelper')}</span>
              </span>
              {context === null ? <Check size={18} aria-hidden="true" /> : null}
            </button>
          </li>
          {organizationState.status === 'loading' ? (
            <li className="workspace-note" role="status">
              {t('workspace.loading')}
            </li>
          ) : null}
          {organizationState.status === 'error' ? (
            <li className="workspace-error" role="alert">
              <span>{organizationState.message}</span>
              <Button variant="text" size="small" onClick={() => void load()}>
                {t('common.action.retry')}
              </Button>
            </li>
          ) : null}
          {organizationState.status === 'ready'
            ? organizationState.items.map((organization) => {
                const selected = context?.id === organization.org_id;
                return (
                  <li key={organization.org_id}>
                    <button
                      type="button"
                      className="workspace-option"
                      aria-pressed={selected}
                      onClick={() => apply({ id: organization.org_id, name: organization.name })}
                    >
                      <span className="workspace-option-icon" aria-hidden="true">
                        <Building2 size={18} />
                      </span>
                      <span className="workspace-option-copy">
                        <strong>{organization.name}</strong>
                        <span>
                          {t('workspace.memberCount', { count: organization.member_count })}
                        </span>
                      </span>
                      {selected ? <Check size={18} aria-hidden="true" /> : null}
                    </button>
                  </li>
                );
              })
            : null}
          {organizationState.status === 'ready' && organizationState.items.length === 0 ? (
            <li className="workspace-note">{t('workspace.empty')}</li>
          ) : null}
        </ul>
        <div className="workspace-footer">
          <Button variant="outlined" onClick={onOpenManager}>
            <Settings2 size={16} aria-hidden="true" />
            <span>{t('workspace.manage')}</span>
          </Button>
        </div>
      </Modal>
    </>
  );
}
