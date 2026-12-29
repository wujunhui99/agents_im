import { describe, expect, it } from 'vitest';
import { buildSandboxedSrcDoc, sanitizeEmailHtml } from './sanitize';

describe('sanitizeEmailHtml', () => {
  const hostile = [
    '<p onclick="alert(1)" style="color:red">Hello</p>',
    '<script>window.__mailPwned = true;</script>',
    '<img src="https://tracker.example/pixel.png" onerror="window.__mailPwned = true">',
    '<iframe src="https://evil.example"></iframe>',
    '<a href="javascript:alert(1)">bad</a>',
    '<a href="https://example.com/page">good</a>',
    '<form action="/steal"><input name="x"></form>',
    '<svg onload="alert(1)"></svg>',
    '<object data="data:text/html,<script>alert(1)</script>"></object>',
  ].join('');

  it('removes scripts, event handlers, javascript URLs and embedded active content', () => {
    const clean = sanitizeEmailHtml(hostile);
    expect(clean).not.toMatch(/<script/i);
    expect(clean).not.toMatch(/<iframe/i);
    expect(clean).not.toMatch(/<object/i);
    expect(clean).not.toMatch(/<svg/i);
    expect(clean).not.toMatch(/<form/i);
    expect(clean).not.toMatch(/\sonerror=/i);
    expect(clean).not.toMatch(/\sonclick=/i);
    expect(clean).not.toMatch(/javascript:/i);
    expect(clean).toContain('Hello');
    expect(clean).toContain('color:red');
    expect(clean).toContain('https://example.com/page');
    expect(clean).toContain('https://tracker.example/pixel.png');
  });

  it('forces rel="noopener noreferrer" and target="_blank" on links', () => {
    const clean = sanitizeEmailHtml('<a href="https://example.com" rel="nofollow">link</a>');
    expect(clean).toMatch(/rel="nofollow noopener noreferrer"/);
    expect(clean).toMatch(/target="_blank"/);
  });

  it('marks images to load lazily without a referrer', () => {
    const clean = sanitizeEmailHtml('<img src="https://example.com/a.png">');
    expect(clean).toContain('referrerpolicy="no-referrer"');
    expect(clean).toContain('loading="lazy"');
  });

  it('escapes the input when DOMParser is unavailable and handles empty input', () => {
    const globalWithParser = globalThis as { DOMParser?: typeof DOMParser };
    const original = globalWithParser.DOMParser;
    globalWithParser.DOMParser = undefined;
    try {
      expect(sanitizeEmailHtml('<b>Hello</b>')).toBe('&lt;b&gt;Hello&lt;/b&gt;');
    } finally {
      globalWithParser.DOMParser = original;
    }
    expect(sanitizeEmailHtml('')).toBe('');
    expect(sanitizeEmailHtml('   ')).toBe('');
  });
});

describe('buildSandboxedSrcDoc', () => {
  it('wraps sanitized HTML in a CSP-locked document with no executable script', () => {
    const doc = buildSandboxedSrcDoc(
      '<p>Safe</p><script>window.__mailPwned = true;</script><img src=x onerror="alert(1)">',
    );
    expect(doc).toContain('Content-Security-Policy');
    expect(doc).toContain("default-src 'none'");
    expect(doc).toContain('<p>Safe</p>');
    expect(doc).not.toMatch(/<script/i);
    expect(doc).not.toMatch(/onerror/i);
  });
});
