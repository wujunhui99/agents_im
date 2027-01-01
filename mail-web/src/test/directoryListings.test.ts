import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import pageHtml from '../../public/agent-mail.html?raw';

const glamaUrl = 'https://glama.ai/mcp/connectors/io.agtim/agent-mail';
const pageCss = readFileSync(resolve(process.cwd(), 'public/legal.css'), 'utf8');

function section(id: string, html: string) {
  const match = html.match(new RegExp(`<section\\b[^>]*id="${id}"[\\s\\S]*?<\\/section>`));
  expect(match, `#${id} section`).not.toBeNull();
  return match?.[0] ?? '';
}

describe('Agent Mail product page directory listings', () => {
  const listings = section('directory-listings', pageHtml);
  const link = listings.match(/<a\b[^>]*class="directory-listing"[^>]*>[\s\S]*?<\/a>/)?.[0] ?? '';

  it('renders a visibly Glama-branded backlink to the matching connector', () => {
    expect(link).toContain(`href="${glamaUrl}"`);
    expect(link).toContain('data-directory="glama"');
    expect(link).toContain(`src="${glamaUrl}/badges/score.svg"`);
    expect(link).toContain('width="110"');
    expect(link).toContain('height="20"');
    expect(link).toMatch(/class="directory-listing__name">\s*Glama\s*</);
    expect(link).toMatch(/alt="[^"]*Glama[^"]*"/);
  });

  it('uses the shared list layout so another directory is one appended item', () => {
    expect(listings).toContain('<ul class="directory-listings">');
    expect(listings).toMatch(/<ul class="directory-listings">[\s\S]*<li>[\s\S]*<\/li>[\s\S]*<\/ul>/);
    expect(pageCss).toContain('.directory-listings');
    expect(pageCss).toContain('.directory-listing__badge');
    expect(pageCss).toContain('.directory-listing__body');
  });

  it('keeps only the dedicated listing entry for Glama', () => {
    expect(pageHtml).not.toContain('>Agent Mail on Glama</a>');
  });
});
