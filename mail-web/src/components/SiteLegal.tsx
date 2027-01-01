import { useI18n, type TranslationKey } from '../i18n';

/**
 * Public support email + legal/pricing links.
 *
 * These pages are static HTML files in `public/` that must stay reachable
 * without logging in, so they are plain anchors (full-page navigation) rather
 * than SPA router links. Keep the hrefs in sync with the files and tests.
 */
export const SUPPORT_EMAIL = 'support@agtim.io';

const SITE_LINKS: ReadonlyArray<{ href: string; labelKey: TranslationKey; en: string }> = [
  { href: '/pricing.html', labelKey: 'legal.pricing', en: 'Pricing' },
  { href: '/privacy.html', labelKey: 'legal.privacy', en: 'Privacy Policy' },
  { href: '/terms.html', labelKey: 'legal.terms', en: 'Terms of Service' },
];

export function SiteLegal({ className = '' }: { className?: string }) {
  const { t, locale } = useI18n();
  return (
    <div className={`site-legal${className ? ` ${className}` : ''}`}>
      <nav className="site-legal__links" aria-label={t('legal.navAria')}>
        {SITE_LINKS.map((link) => {
          const label = t(link.labelKey);
          return (
            <a
              key={link.href}
              href={link.href}
              target="_blank"
              rel="noopener noreferrer"
              aria-label={locale === 'zh-CN' ? `${label} ${link.en}` : label}
            >
              {label}
              {locale === 'zh-CN' ? <span className="site-legal__en">{link.en}</span> : null}
            </a>
          );
        })}
      </nav>
      <p className="site-legal__contact">
        {t('legal.supportLabel')}
        <a href={`mailto:${SUPPORT_EMAIL}`}>{SUPPORT_EMAIL}</a>
      </p>
    </div>
  );
}
