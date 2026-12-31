import { useMemo } from 'react';
import { buildSandboxedSrcDoc } from '../utils/sanitize';

/**
 * Renders untrusted email HTML without `dangerouslySetInnerHTML`.
 * `sandbox=""` disables scripts, forms, popups, top navigation and
 * same-origin access; `srcDoc` only ever receives sanitized markup.
 */
export function SandboxedHtml({ html, title }: { html: string; title: string }) {
  const srcDoc = useMemo(() => buildSandboxedSrcDoc(html), [html]);
  return (
    <iframe
      className="admin-mail-html-frame"
      title={title}
      sandbox=""
      srcDoc={srcDoc}
      referrerPolicy="no-referrer"
      loading="lazy"
    />
  );
}
