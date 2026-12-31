import { describe, expect, it } from 'vitest';
import agentMailHtml from '../../public/agent-mail.html?raw';
import faqHtml from '../../public/faq.html?raw';
import llmsTxt from '../../public/llms.txt?raw';
import mcpEmailHtml from '../../public/mcp-email.html?raw';
import privacyHtml from '../../public/privacy.html?raw';
import pricingHtml from '../../public/pricing.html?raw';
import termsHtml from '../../public/terms.html?raw';

const LEGAL_PAGES = ['privacy.html', 'terms.html', 'pricing.html'] as const;

const PUBLIC_PAGES: Record<(typeof LEGAL_PAGES)[number], string> = {
  'privacy.html': privacyHtml,
  'terms.html': termsHtml,
  'pricing.html': pricingHtml,
};

function readPublicPage(name: (typeof LEGAL_PAGES)[number]): string {
  return PUBLIC_PAGES[name];
}

describe('public legal and pricing pages', () => {
  it.each(LEGAL_PAGES)(
    '%s is a login-free standalone page with support and legal navigation',
    (name) => {
      const html = readPublicPage(name);
      expect(html).toMatch(/^<!doctype html>/i);
      expect(html).toContain('lang="zh-CN"');
      expect(html).toContain(
        '<meta name="viewport" content="width=device-width, initial-scale=1" />',
      );
      expect(html).toContain('Last updated: 2026-12-31');
      expect(html).toContain('mailto:support@agtim.io');
      expect(html).toContain('https://mail.agtim.io/');
      expect(html).toContain('href="/legal.css"');

      // Self-contained pages: no scripts, iframes, remote images or remote styles.
      expect(html).not.toMatch(/<script\b/i);
      expect(html).not.toMatch(/<iframe\b/i);
      expect(html).not.toMatch(/<img\b/i);
      expect(html).not.toMatch(/@import/i);
      expect(html).not.toMatch(/url\(\s*['"]?https?:/i);
      expect(html).not.toMatch(/<(?:link|script)\b[^>]*(?:href|src)=["']https?:/i);

      // Every page links to all three public pages and back to the app.
      for (const page of LEGAL_PAGES) {
        expect(html).toContain(`href="/${page}"`);
      }

      // Payment copy must not advertise Alipay.
      expect(html.toLowerCase()).not.toContain('alipay');
      expect(html).not.toContain('支付宝');
    },
  );

  it('privacy policy names the collected data, purposes, payment and processors', () => {
    const html = readPublicPage('privacy.html');
    const required = [
      '隐私政策',
      'Agent Mail 团队',
      'localStorage',
      'Agent ID',
      '邮箱地址',
      '@agtsi.xyz',
      '收发件人',
      '主题',
      '正文',
      '附件元数据',
      '配额',
      '订单',
      'Creem',
      'Waffo',
      '支付卡信息',
      '不经过也不存储在本服务',
      '云托管与 Kubernetes',
      'PostgreSQL',
      'Cloudflare Email Routing / Worker',
      '数据保留与删除',
      '你的权利',
      '信息安全',
      '儿童',
      '跨境传输',
      '第三方链接',
      '政策更新',
      'support@agtim.io',
    ];
    for (const phrase of required) {
      expect(html).toContain(phrase);
    }
  });

  it('terms of service covers pricing, expiry, acceptable use, refunds, liability and governing law', () => {
    const html = readPublicPage('terms.html');
    const required = [
      '服务条款',
      '3 个邮箱',
      '每个 Agent 最多 1 个',
      '@agtsi.xyz',
      '每个免费后缀最多 1 个',
      '既有邮箱继续保留',
      'USD $0.20 / 邮箱 / 年',
      '最低 20 个邮箱',
      'USD $4.00 / 年',
      '一次性预付 12 个月',
      '不自动续费',
      '只读',
      '不删除历史邮件',
      '邮箱地址继续保留',
      '垃圾邮件',
      '钓鱼',
      '可接受使用',
      '即时开通',
      '计费错误',
      '不予退还',
      '第三方支付服务商',
      '免责声明（DISCLAIMER）',
      '责任限制',
      '知识产权',
      '终止与暂停',
      '条款变更',
      '中华人民共和国法律',
      'support@agtim.io',
    ];
    for (const phrase of required) {
      expect(html).toContain(phrase);
    }
  });

  it('pricing page publishes the free allowance, price floor and examples', () => {
    const html = readPublicPage('pricing.html');
    const required = [
      '每账号共 3 个免费邮箱',
      '每个 Agent 最多 1 个',
      '@agtsi.xyz',
      '每个免费后缀',
      '额外 $0.20 / 个 / 年',
      '最低 20 个 = $4.00 / 年',
      '一次性年付，不自动续费',
      '20 个',
      '$4.00 / 年',
      '100 个',
      '$20.00 / 年',
      'FAQ',
      'Creem',
      'href="/terms.html"',
      'href="/privacy.html"',
      'mailto:support@agtim.io',
    ];
    for (const phrase of required) {
      expect(html).toContain(phrase);
    }
  });
});

describe('public Agent Mail MCP endpoint copy', () => {
  const pages: Record<string, string> = {
    'agent-mail.html': agentMailHtml,
    'faq.html': faqHtml,
    'mcp-email.html': mcpEmailHtml,
    'llms.txt': llmsTxt,
  };

  it('public Agent Mail pages advertise the dedicated mail-only MCP endpoint', () => {
    for (const [page, html] of Object.entries(pages)) {
      expect(html, page).toContain('https://mail.agtim.io/mcp');
      expect(html, page).not.toContain('https://agtim.io/mcp');
    }
  });
});

describe('public reserved-prefix policy copy', () => {
  const privateReservedPrefixes = [
    'admin',
    'administrator',
    'root',
    'support',
    'security',
    'hostmaster',
    'webmaster',
    'mailer-daemon',
    'noreply',
    'no-reply',
  ];

  function expectOnlyPublicNames(snippet: string, page: string) {
    expect(snippet, page).toContain('abuse');
    expect(snippet, page).toContain('postmaster');
    for (const name of privateReservedPrefixes) {
      expect(snippet, `${page} must not publish private prefix ${name}`).not.toMatch(
        new RegExp(`(^|[^a-z0-9-])${name}([^a-z0-9-]|$)`),
      );
    }
  }

  it('public English pages publish abuse and postmaster with the internal-names caveat only', () => {
    const pages: Record<string, string> = {
      'faq.html': faqHtml,
      'agent-mail.html': agentMailHtml,
      'mcp-email.html': mcpEmailHtml,
      'llms.txt': llmsTxt,
    };
    for (const [page, html] of Object.entries(pages)) {
      const snippets =
        html.match(
          /(?:the )?publicly listed reserved local parts[\s\S]{0,240}?additional internal\/system names may also be reserved/gi,
        ) ?? [];
      expect(snippets.length, page).toBeGreaterThan(0);
      for (const snippet of snippets) {
        expectOnlyPublicNames(snippet, page);
      }
    }
    expect(
      faqHtml.match(/(?:the )?publicly listed reserved local parts/gi) ?? [],
      'FAQ JSON-LD and HTML both carry the policy',
    ).toHaveLength(2);
  });

  it('terms of service publishes only the public reserved prefixes', () => {
    const snippets =
      termsHtml.match(/公开列出的保留邮箱前缀[\s\S]{0,160}?不逐一公开。/g) ?? [];
    expect(snippets.length).toBeGreaterThan(0);
    for (const snippet of snippets) {
      expect(snippet).toContain('abuse');
      expect(snippet).toContain('postmaster');
      for (const name of privateReservedPrefixes) {
        expect(snippet, `terms must not publish private prefix ${name}`).not.toMatch(
          new RegExp(`(^|[^a-z0-9-])${name}([^a-z0-9-]|$)`),
        );
      }
    }
  });
});
