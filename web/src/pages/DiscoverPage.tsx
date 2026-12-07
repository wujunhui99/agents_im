import { ActionRow } from '../components/ui/ActionRow';
import { ListCard } from '../components/ui/ListCard';
import { useI18n } from '../i18n';

type DiscoverEntry = {
  id: string;
  labelKey: string;
  helperKey: string;
  accent: 'green' | 'blue' | 'purple' | 'orange' | 'gray';
};

const discoverGroups: DiscoverEntry[][] = [
  [{ id: 'moments', labelKey: 'discover.moments.label', helperKey: 'discover.moments.helper', accent: 'green' }],
  [
    { id: 'scan', labelKey: 'discover.scan.label', helperKey: 'discover.scan.helper', accent: 'blue' },
    {
      id: 'mini-programs',
      labelKey: 'discover.miniPrograms.label',
      helperKey: 'discover.miniPrograms.helper',
      accent: 'purple',
    },
  ],
  [{ id: 'channels', labelKey: 'discover.channels.label', helperKey: 'discover.channels.helper', accent: 'orange' }],
];

type DiscoverPageProps = {
  /** 打开「朋友动态」整页路由；未传时该入口保持不可用（例如独立渲染的测试）。 */
  onOpenMoments?: () => void;
};

export function DiscoverPage({ onOpenMoments }: DiscoverPageProps = {}) {
  const { t } = useI18n();

  return (
    <div className="page-stack discover-page">
      <header className="discover-header">
        <h1>{t('discover.title')}</h1>
        <p>{t('discover.subtitle')}</p>
      </header>
      {discoverGroups.map((group) => (
        <ListCard key={group.map((item) => item.id).join('-')}>
          {group.map((item) => {
            const label = t(item.labelKey);
            const interactive = item.id === 'moments' && Boolean(onOpenMoments);
            return (
              <ActionRow
                key={item.id}
                label={label}
                helper={t(item.helperKey)}
                accent={item.accent}
                badge={interactive ? undefined : t('common.badge.placeholder')}
                disabled={!interactive}
                disabledAriaLabel={t('discover.entry.aria.unavailable', { label })}
                onClick={interactive ? onOpenMoments : undefined}
              />
            );
          })}
        </ListCard>
      ))}
    </div>
  );
}

export default DiscoverPage;
