import { ActionRow } from '../components/ui/ActionRow';
import { ListCard } from '../components/ui/ListCard';
import { useI18n } from '../i18n';

type DiscoverEntry = {
  id: string;
  labelKey: string;
  helperKey: string;
  accent: 'green' | 'blue' | 'purple' | 'orange' | 'gray';
};

// 发现页 4 个入口均未上线：整行禁用、无 chevron，只保留「即将上线」说明，
// 避免用户/Automation 看到一个暗示可点却没有任何可交互元素的死胡同页面。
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

export function DiscoverPage() {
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
            return (
              <ActionRow
                key={item.id}
                label={label}
                helper={t(item.helperKey)}
                accent={item.accent}
                badge={t('common.badge.placeholder')}
                disabled
                disabledAriaLabel={t('discover.entry.aria.unavailable', { label })}
              />
            );
          })}
        </ListCard>
      ))}
    </div>
  );
}

export default DiscoverPage;
