/**
 * Email HTML is untrusted. The primary control is the sandboxed iframe
 * (`sandbox=""`, i.e. no scripts, no same-origin, no popups). This function is
 * defence in depth: strip active elements/attributes and force safe link
 * attributes before the HTML is placed in `srcDoc`.
 */
const BLOCKED_TAGS = [
  'script',
  'iframe',
  'frame',
  'frameset',
  'object',
  'embed',
  'applet',
  'form',
  'input',
  'button',
  'select',
  'textarea',
  'link',
  'meta',
  'base',
  'svg',
  'math',
  'template',
  'noscript',
  'audio',
  'video',
  'source',
  'track',
  'portal',
  'dialog',
].join(',');

const URL_ATTRIBUTES = new Set([
  'href',
  'src',
  'xlink:href',
  'action',
  'formaction',
  'poster',
  'srcset',
  'background',
  'data',
]);

function normalizeUrl(value: string): string {
  // Strip control characters and whitespace that browsers tolerate in URLs.
  let normalized = '';
  for (const character of value) {
    const code = character.codePointAt(0) ?? 0;
    if (code > 0x20 && code !== 0x7f) {
      normalized += character;
    }
  }
  return normalized.toLowerCase();
}

function isDangerousUrl(value: string, attribute: string): boolean {
  const normalized = normalizeUrl(value);
  if (
    normalized.startsWith('javascript:') ||
    normalized.startsWith('vbscript:') ||
    normalized.startsWith('data:text/html') ||
    normalized.startsWith('data:application/xhtml') ||
    normalized.startsWith('data:image/svg')
  ) {
    return true;
  }
  if (attribute === 'href' && normalized.startsWith('data:')) {
    return true;
  }
  return false;
}

export function sanitizeEmailHtml(html: string): string {
  const source = html ?? '';
  if (!source.trim() || typeof DOMParser === 'undefined') {
    return typeof DOMParser === 'undefined' ? escapeHtml(source) : '';
  }
  const parser = new DOMParser();
  const doc = parser.parseFromString(`<!doctype html><html><body>${source}</body></html>`, 'text/html');

  doc.querySelectorAll(BLOCKED_TAGS).forEach((element) => element.remove());
  doc.querySelectorAll('*').forEach((element) => {
    for (const attribute of Array.from(element.attributes)) {
      const name = attribute.name.toLowerCase();
      if (name.startsWith('on') || name === 'srcdoc' || name === 'formaction') {
        element.removeAttribute(attribute.name);
        continue;
      }
      if (URL_ATTRIBUTES.has(name) && isDangerousUrl(attribute.value, name)) {
        element.removeAttribute(attribute.name);
      }
    }
    if (element.tagName.toLowerCase() === 'a') {
      const existing = (element.getAttribute('rel') ?? '').split(/\s+/).filter(Boolean);
      for (const token of ['noopener', 'noreferrer']) {
        if (!existing.includes(token)) {
          existing.push(token);
        }
      }
      element.setAttribute('rel', existing.join(' '));
      element.setAttribute('target', '_blank');
    }
    if (element.tagName.toLowerCase() === 'img') {
      element.setAttribute('referrerpolicy', 'no-referrer');
      element.setAttribute('loading', 'lazy');
    }
  });

  return doc.body.innerHTML;
}

export function escapeHtml(value: string): string {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

const IFRAME_STYLES = [
  'html,body{margin:0;padding:0;background:#ffffff;color:#181d1a;}',
  'body{padding:20px 22px;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",Arial,sans-serif;font-size:14px;line-height:1.65;overflow-wrap:anywhere;word-break:break-word;}',
  'img{max-width:100%;height:auto;}',
  'a{color:#0b6b4f;}',
  'table{max-width:100%;}',
  'pre,code{white-space:pre-wrap;word-break:break-word;}',
  'blockquote{margin:12px 0;padding-left:14px;border-left:3px solid #d8e4dc;color:#414944;}',
].join('');

export function buildSandboxedSrcDoc(html: string): string {
  const clean = sanitizeEmailHtml(html);
  const csp =
    "default-src 'none'; img-src data: https: http:; style-src 'unsafe-inline'; font-src 'none'; media-src 'none'; frame-src 'none'; form-action 'none'";
  return [
    '<!doctype html><html><head><meta charset="utf-8">',
    `<meta http-equiv="Content-Security-Policy" content="${csp}">`,
    '<meta name="referrer" content="no-referrer">',
    `<style>${IFRAME_STYLES}</style>`,
    `</head><body>${clean}</body></html>`,
  ].join('');
}
