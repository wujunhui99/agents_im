import type { ReactNode } from 'react';
import { useI18n } from '../../i18n';

type TopAppBarProps = {
  title?: string;
  navigation?: ReactNode;
  actions?: ReactNode;
};

export function TopAppBar({ title, navigation, actions }: TopAppBarProps) {
  const { t } = useI18n();
  return (
    <header className="md-top-app-bar top-bar">
      {navigation ? <div className="md-top-app-bar-navigation">{navigation}</div> : null}
      {title ? <h1>{title}</h1> : null}
      {actions ? <div className="md-top-app-bar-actions top-actions" aria-label={t('common.action.pageActions')}>{actions}</div> : null}
    </header>
  );
}
