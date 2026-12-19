import { ArrowLeft, Plus, Search } from 'lucide-react';
import { useI18n } from '../../i18n';
import { Button } from './Button';
import { TopAppBar } from './TopAppBar';

type TopBarProps = {
  title?: string;
  onAdd?: () => void;
  onBack?: () => void;
};

export function TopBar({ title, onAdd, onBack }: TopBarProps) {
  const { t } = useI18n();
  return (
    <TopAppBar
      title={title}
      navigation={
        onBack ? (
          <Button variant="icon" aria-label={t('common.action.back')} onClick={onBack}>
            <ArrowLeft size={21} aria-hidden="true" />
          </Button>
        ) : undefined
      }
      actions={
        onBack ? undefined : (
          <>
            <Button variant="icon" aria-label={t('common.action.search')}>
              <Search size={20} aria-hidden="true" />
            </Button>
            <Button variant="icon" aria-label={t('common.action.add')} disabled={!onAdd} onClick={onAdd}>
              <Plus size={21} aria-hidden="true" />
            </Button>
          </>
        )
      }
    />
  );
}
