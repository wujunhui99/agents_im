import { LOCALES, useI18n, type Locale } from '../i18n';

const localeLabelKeys: Record<Locale, string> = {
  'zh-CN': 'me.language.zhCN',
  'en-US': 'me.language.enUS',
};

type LocaleSwitcherProps = {
  className?: string;
};

/**
 * 语言切换入口。放在「我的」页；选择立即生效并写入 localStorage。
 * 用 aria-pressed 表达当前选择，方便测试与读屏。
 */
export function LocaleSwitcher({ className = '' }: LocaleSwitcherProps) {
  const { locale, setLocale, t } = useI18n();

  return (
    <div className={`locale-switcher ${className}`.trim()} role="group" aria-label={t('me.language.aria')}>
      {LOCALES.map((option) => {
        const selected = option === locale;
        return (
          <button
            key={option}
            type="button"
            className={`locale-switcher-button${selected ? ' is-selected' : ''}`}
            aria-pressed={selected}
            data-locale={option}
            onClick={() => setLocale(option)}
          >
            {t(localeLabelKeys[option])}
          </button>
        );
      })}
    </div>
  );
}
