# Agent Mail — mail.agtim.io

人类账号控制台：登录后管理归属于自己的人类账号的邮箱、收件箱和额外额度。
独立的 Vite + React 19 + TypeScript 应用，位于仓库 `mail-web/`，不跨工程 import。

## 快速开始

```bash
cd mail-web
npm install
npm run dev        # http://localhost:5174，/api 代理到 http://127.0.0.1:8080
npm run lint
npm run test:run
npm run build      # 产物在 dist/，入口 index.html
```

### 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `VITE_API_BASE_URL` | `/api` | 人类网页 API 前缀；测试/预览可覆盖为绝对地址 |
| `MAIL_DEV_PROXY_TARGET` | `http://127.0.0.1:8080` | 仅 `npm run dev` 使用的 `/api` 代理目标 |
| `MAIL_DEV_OAUTH_TARGET` | `http://127.0.0.1:8089` | 仅 `npm run dev` 使用的 OAuth 代理目标 |
| `VITE_AGENTS_IM_WEB_ORIGIN` | `https://agtim.io` | 共享 Passkey / 注册登录跳转的主站 origin |

## 路由

| 路径 | 页面 |
| --- | --- |
| `/` | Overview：额度进度、邮箱卡片、领取 / 购买入口 |
| `/login` | 登录（邮箱验证码 / Google / GitHub；Passkey 经 agtim.io 共享登录） |
| `/auth/google/complete`、`/auth/github/complete` | OAuth 一次性 code 交换并进入控制台 |
| `/mailboxes` | 全部邮箱 + 领取表单 |
| `/organizations` | 创建/加入组织、查看组织共享邮箱（只读收件箱）、把自己的邮箱共享/移出所选组织 |
| `/integrations` | MCP / REST API 接入说明 |
| `/billing` | 购买额外邮箱额度（数量 + 支付渠道 + 实时总价） |
| `/billing/success?order=<id>` | 支付结果轮询页 |
| `/pricing.html` | 公开定价（静态 HTML，无需登录） |
| `/privacy.html` | 隐私政策（静态 HTML，无需登录） |
| `/terms.html` | 服务条款（静态 HTML，无需登录） |
| `/agent-mail.html` | 英文静态落地页：面向海外 AI Agent、搜索引擎与答案引擎（GEO） |
| `/faq.html` | 英文静态 FAQ（含 FAQPage JSON-LD） |
| `/mcp-email.html` | 英文静态 MCP / REST 接入文档（端点、工具、scope、示例） |
| `/robots.txt` | 爬虫规则：允许公开页与 AI/搜索爬虫，排除 `/api/` 与登录后路由 |
| `/sitemap.xml` | 公开静态页面 sitemap |
| `/llms.txt` | 精简的 LLM 可读产品事实、端点与页面链接 |

未登录时任何路径都渲染登录画面；登录成功后回到 `/`。使用真实 history 路由，
部署时需将未知路径回退到 `index.html`（SPA fallback）。

`public/` 下的 `pricing.html`、`privacy.html`、`terms.html`、`agent-mail.html`、`faq.html`、
`mcp-email.html`、`robots.txt`、`sitemap.xml`、`llms.txt` 会被 Vite 原样复制到 `dist/`
根目录，共享样式在 `public/legal.css`（系统字体、无远程资源）。这些页面必须在 SPA fallback
之前命中静态文件，例如 nginx 使用 `try_files $uri $uri/ /index.html;`，不能把
`/privacy.html`、`/robots.txt` 等路径重写到 `index.html`。登录页与登录后的页脚都展示客服
邮箱 `support@agtim.io`、定价与法律链接。

`index.html` 提供英文优先的 title/description、canonical、Open Graph、Twitter Card、
`robots` meta 与 Organization / WebSite / WebPage / SoftwareApplication JSON-LD；`<noscript>`
中提供无 JS 抓取时的产品事实与静态页面内链。`public/robots.txt` 明确允许常见 AI/搜索爬虫并
声明 sitemap；`public/llms.txt` 汇总产品事实、端点、OAuth scope、MCP 工具和页面链接；Agent Mail 的仅邮件 MCP 端点为
`https://mail.agtim.io/mcp`（仅 Agent Mail 工具），使用人类账号 OAuth 令牌（`typ=human`），不会创建或选择 Agent；
Agent 令牌（`typ=agent`）继续支持 Agent REST API 与 `https://agtim.io/mcp` 的完整 Agents IM + Agent Mail MCP。
`agent-mail.html`、`faq.html`、`mcp-email.html` 为英文静态页（`lang="en"`），与法律页共用
`legal.css` 与一致的顶部导航/页脚，并分别带 FAQPage / TechArticle / BreadcrumbList JSON-LD；
法律与定价页保持无脚本，仅新增指向新页面的导航/页脚链接。所有对外文案只描述已实现能力：
收件（inbound）邮箱、MCP/REST 读取、组织只读共享、账号免费池（每个免费账号最多 3 个免费邮箱，
且 `@agtsi.xyz`、`@agenticim.xyz`、`@agtrsi.xyz` 每个免费后缀最多 1 个；
`@agtim.io` 与超额邮箱需付费容量）与额外容量年付规则；明确说明
外发/回复/转发与附件下载尚未实现，不宣称未验证的配额或支付状态。

## 认证与安全

- 登录态仍缓存在独立 key `agents_im.mail.auth.v1`（不写 `agents_im.auth.v1`），但浏览器登录态与 agtim.io 共享：后端写入 `.agtim.io` HttpOnly `agents_im_session` Cookie 和非敏感标记 Cookie `agents_im_sso`，mail-web 在加载/focus/可见性/30 秒内通过 `GET /api/auth/session` 采纳共享会话，在标记消失时清理本地会话。
- 退出登录会清本地并 `POST /api/auth/logout` 吊销服务端会话、清理共享 Cookie，agtim.io 随之退出；本地过期时间到达时自动清空登录态并回到登录画面。API 返回 401 时会忽略旧 token 的迟到响应，存在 `agents_im_sso` 时先通过 `GET /c/auth/session` 采纳共享会话，共享 Cookie 也失效才清空登录态。API 请求仍只使用人类登录 Bearer token。
- AuthResponse 请求带 `device: "web"`，与主站 OAuth 会话槽一致；登录页提供邮箱验证码、Google、GitHub，以及跳转 `agtim.io/login?return_to=...` 的 Passkey 共享登录，不再提供密码登录/注册/重置 UI 或调用密码接口。
- 领取邮箱只提交 `{prefix, domain}`；创建订单只提交 `{quantity, provider}`，金额/买家/归属均由后端根据登录态决定。
- 邮箱与 Owner 路由均为人类账号作用域（`/c/mailbox/summary`、`/c/mailbox/mailboxes`、`/c/mailbox/orders` 等），前端不传也不信任 Agent、账号或配额 ID。
- 组织创建/加入复用现有 `/organizations` 接口；共享邮箱只提交 `{org_id}`，成员资格/邮箱归属均由后端根据登录态校验，前端不传也不信任其他账号或 Agent ID。
- 组织共享邮箱以只读方式打开：调用 `/mail/organizations/:org_id/...` 接口，阅读不会标记为已读，也不会改变邮箱所有者状态；组织页不新增任何登录存储 key，仍只使用 `agents_im.mail.auth.v1`。
- 邮件 HTML 只在 `iframe sandbox=""` 中通过 `srcDoc` 渲染（无脚本、无同源、无弹窗），
  并在进入 `srcDoc` 前移除 script/iframe/事件属性/危险 URL、强制链接 `rel="noopener noreferrer"`，
  外加 CSP；不使用 `dangerouslySetInnerHTML`。有 `text_body` 时优先渲染纯文本并对链接附加 `noopener`。

## 界面语言（i18n）

- `mail-web/src/i18n/` 自带 `I18nProvider` 与 `zh-CN` / `en-US` 两套文案（`locales/zh-CN.ts`、`locales/en-US.ts`），`src/main.tsx` 在根部包裹 `<I18nProvider>`；与 main `web/` 独立，不 import `web/src` 运行时代码。
- 自动按浏览器语言协商，不提供站内语言切换：`navigator.languages`（逐项匹配，空时回退 `navigator.language`）中 `zh*` → `zh-CN`（包括 `zh-TW`，与主站一致），`en*` → `en-US`；浏览器报告了语言但都不在目录中（如 `fr-FR`、`ja-JP`）→ `en-US`；完全没有浏览器语言 → 默认 `zh-CN`。不读写语言偏好存储。
- 初始化时同步设置 `document.documentElement.lang` 为当前 locale；`App` 同时按 locale 更新 `document.title`（中文 / 英文标题）。
- 全部用户可见文案（页面、组件、空状态、错误状态、校验与错误映射、日期格式化文案）走 catalog；两个 catalog 的 key 必须对齐（`en-US` 使用 `satisfies TranslationCatalog` 由 TypeScript 强制），测试中断言 key 对齐且英文 catalog 不含中文。`utils/validation.ts`、`utils/errors.ts`、`utils/billing.ts`、`utils/format.ts` 接受可选 locale（默认当前 locale）。
- 装饰性英文 mono 标签（eyebrow、`WORKSPACE`、品牌 tagline）在两个语言下保持英文；导航项的英文副标题、面包屑英文前缀与法律链接英文副标只在 `zh-CN` 渲染，英文模式不重复显示。

## 目录

```
src/
  api/          统一 envelope 客户端、auth / mail API、类型
  auth/         session 存储、AuthContext（人类登录）、MailDataContext（人类邮箱 summary）
  components/   布局、卡片、Claim 表单、InboxDrawer、沙箱 HTML、复制按钮等
  pages/        Auth / Overview / Mailboxes / Organizations / Integrations / Billing / BillingSuccess
  styles/       tokens（复用 Agents IM 绿/纸/墨尺度）、base、auth、shell、pages、inbox、responsive
  i18n/         I18nProvider、浏览器语言协商、zh-CN / en-US catalogs
  utils/        格式化、校验、计费计算、错误文案、HTML 净化、重定向 seam
  test/         测试 fixture 与 fetch mock 辅助
```

`public/` 存放静态公开页 `pricing.html`、`privacy.html`、`terms.html`、`agent-mail.html`、
`faq.html`、`mcp-email.html`、`robots.txt`、`sitemap.xml`、`llms.txt` 及共享样式 `legal.css`，
不依赖登录态或外部资源；法律/定价页保持无脚本，GEO 文档页只内嵌 `application/ld+json`。

## 测试覆盖

Vitest + jsdom（全部通过 `fetch` mock，不依赖真实网络）：

- API client envelope / 错误 envelope / 401 清理回调 / 网络错误 / 查询串
- 独立 session key、过期与损坏数据清理
- 前缀校验（长度、字符、首尾、连续点、保留名）与 Claim 的 `ALREADY_EXISTS` / `QUOTA_EXCEEDED` 区分
- 领取/额度：服务端 4 个后缀（含 `@agtsi.xyz`）、账号免费池（共 3 个免费邮箱、每免费后缀最多 1 个）说明、`@agtim.io` 与超额邮箱的购买指引
- Billing：20 -> $4.00、21 -> $4.20、100 -> $20.00，后端 `min_quantity` 覆盖，
  unavailable provider 禁用，订单只发送 `{quantity, provider}` 并跳转 `checkout_url`
- Overview 额度 / 邮箱 / 主邮箱 / 只读状态，无邮箱空状态与刷新（人类无 Agent 也可直接领取/读取）
- Billing success 的 granted / paid / failed / pending 轮询 / 缺少订单号
- Inbox 列表、加载更多、read 调用后清除未读、空收件箱、错误重试
- 组织页：创建/加入组织、组织列表与切换、加载/错误/空状态、打开只读共享邮箱并阅读消息（不改变未读标记）、把邮箱共享到当前组织/改共享/移除共享
- 邮件 HTML 沙箱渲染（`sandbox=""`、CSP、无脚本注入、链接 `rel="noopener noreferrer"`）
- 未登录 AuthPage 展示公开定价、`support@agtim.io` 与法律链接；登录后 dashboard 页脚同样可见
- 语言协商：`zh-CN` / `en-US`、`zh-TW` → `zh-CN`、`fr-FR`/`ja-JP` 等不在目录 → `en-US`、无浏览器语言 → `zh-CN`；`document.documentElement.lang` 与文档标题同步；英文模式渲染登录页与总览；中英文 catalog key 对齐且英文文案不含中文
- 公开法律/定价静态页的内容断言：更新日期、客服邮箱、关键条款、定价示例，且无脚本或远程资源

## 已知边界

- 订单历史列表未实现（非必需）；Billing 只展示规则、目录价格与本次购买。
- Passkey WebAuthn 仪式本身不在 mail-web 实现，通过 agtim.io 共享登录完成；仅邮件 MCP 使用人类账号 OAuth 授权，无需创建或选择 Agent。
- 不实现附件下载、邮件撰写/回复：契约只提供读取与领取接口。
- 组织页通过邀请码加入，不提供成员列表/角色管理/移除成员等组织管理 UI；一个邮箱同一时间只属于一个组织，共享对组织成员只读。
- 不使用 MUI、外部 UI 库、外部图片或远程字体；图标来自 `lucide-react`。
