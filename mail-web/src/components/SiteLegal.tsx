/**
 * Public support email + legal/pricing links.
 *
 * These pages are static HTML files in `public/` that must stay reachable
 * without logging in, so they are plain anchors (full-page navigation) rather
 * than SPA router links. Keep the hrefs in sync with the files and tests.
 */
export const SUPPORT_EMAIL = 'support@agtim.io';

const SITE_LINKS = [
  { href: '/pricing.html', label: '定价', en: 'Pricing' },
  { href: '/privacy.html', label: '隐私政策', en: 'Privacy Policy' },
  { href: '/terms.html', label: '服务条款', en: 'Terms of Service' },
] as const;

export function SiteLegal({ className = '' }: { className?: string }) {
  return (
    <div className={`site-legal${className ? ` ${className}` : ''}`}>
      <nav className="site-legal__links" aria-label="定价与法律条款">
        {SITE_LINKS.map((link) => (
          <a
            key={link.href}
            href={link.href}
            target="_blank"
            rel="noopener noreferrer"
            aria-label={`${link.label} ${link.en}`}
          >
            {link.label}
            <span className="site-legal__en">{link.en}</span>
          </a>
        ))}
      </nav>
      <p className="site-legal__contact">
        客服邮箱：
        <a href={`mailto:${SUPPORT_EMAIL}`}>{SUPPORT_EMAIL}</a>
      </p>
    </div>
  );
}
