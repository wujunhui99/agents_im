# FRONTEND.md

适用场景：修改 React/Vite 前端、前端 API adapter、页面交互、样式、Vite proxy 或前端测试。

本文档记录 `agents_im` Web 前端约定。当前阶段已搭建微信风格主框架，并已把登录后的消息、联系人、加好友、发消息主流程切到真实 REST API。生产代码不再保留 mock/default demo 数据源；mock/fetch stub 仅允许存在于测试 fixture 中。

## 技术栈

- React + TypeScript
- Vite
- Vitest + Testing Library
- lucide-react 图标
- 原生 CSS + 轻量自研 Material 3-inspired UI layer，不引入官方 Material Web 或 MUI 等重型组件库

## 当前阶段范围

前端当前只有三个一级页面（`消息 / 联系人 / 我的`），组织改为工作空间切换，朋友动态从消息页入口进入：

1. **消息**：会话列表、未读数、最近消息预览；登录和恢复会话后默认通过 `GET /conversations/seqs`、`GET /conversations/:conversation_id/messages` 拉真实后端消息，不依赖先发送新消息，并通过 `POST /messages` 发送。会话搜索真实过滤 `title` / `preview`；首屏失败显示错误原因与重试，不渲染「暂无会话」。无会话时支持通过 email 搜索用户并发起单聊。
2. **联系人**：新的朋友、群聊、标签、公众号入口；进入联系人页后自动调用 `GET /friends` 拉真实好友列表，`刷新好友` 仅作为失败后的手动重试；支持 email 搜索用户、添加好友动作，均走真实 `user/friends` REST adapter。群聊入口调用 `GET /groups` 列出本人 active 群聊，并可从已接受好友中选择成员调用 `POST /groups` 创建群聊。`标签 / 公众号` 入口在第一阶段明确标记为 `暂未开放`。
3. **我的**：个人资料卡、账号与安全（邮箱、通行密钥、登录设备）、积分、反馈与退出登录；支持编辑 `display_name`、`gender`、`birth_date`、`region` 等可变资料字段。资料字段编辑约定见下文「我的页资料字段」。

工作空间（组织）不再占用一级 Tab：桌面 rail 和消息列表头部提供工作空间切换器，`/workspaces` 是整页管理路由。生产版本不含朋友动态（Moments），因此消息列表、桌面 rail 与「我的」都不提供动态入口；`/discover` 不再是产品入口。

当前 `web/src/api/{auth,user,contacts,groups,messages}.ts` 均基于统一 `createApiClient` 封装 REST contract，共享 envelope 解析、错误处理和 bearer token 注入。认证页调用真实 `/auth/login/email-code`、`/auth/login/with-email-code`、`/auth/register/email-code` 与 `/auth/register`；我的页通过 typed user API adapter 调用 `PATCH /me` 更新资料。

## Material 3-inspired 轻量设计系统

当前前端保留微信式三 Tab 产品方向：`消息 / 联系人 / 我的`，视觉层为轻量自研的 Google Material Design 3-inspired 系统。该系统只使用原生 CSS variables 和本仓库 React 组件，不依赖 `@material/web`、`@mui/*` 或其他重型 UI 框架。

- 登录后的三个一级 Tab 在单次 SPA 会话内采用 lazy keepalive：首次打开后保持组件挂载，切换 Tab 只隐藏非当前面板，避免 `消息`/`联系人` 已加载状态被清空并重复请求；页面刷新或 App 重新挂载仍可重新从服务端加载。
- 响应式壳：<768px 保持 430px 单列移动壳；768–1023px 为真正的平板双栏（会话列表 + 详情）；≥1024px 为桌面三栏（rail + 会话列表 + 内容区）并隐藏底部 TabBar。聊天正文最大 720px 居中，Me/Contacts/Credit 单列最大 840px。
- `web/src/styles/tokens.css` 定义 design tokens：颜色、surface / tonal roles、shape、spacing、typography、state layer、shadow/elevation。
- `web/src/styles.css` 引入 tokens 并按 app shell、components、pages 组织样式，兼容既有页面 class。
- `web/src/components/ui/` 提供轻量组件：`Button`、`Card`、`TextField`、`SelectField`、`TopAppBar`、`NavigationBar`、`ListItem`、`Avatar`、`Badge`、`MessageBubble`，以及兼容入口 `TopBar`、`TabBar`、`ListCard`、`SearchBox`、`ActionRow`。
- 未实现入口继续显示明确 helper 或 `MVP 占位`，不能用视觉完成态暗示真实业务已实现。
- 前端 API 错误必须继续显式展示；生产代码不得为了 UI 演示切换到 mock/default demo fallback。

## 品牌图片与静态素材

- Agents IM 的 favicon、顶部栏徽标和欢迎插画位于 `web/public/`：`favicon.svg` / `favicon-32.png` / `apple-touch-icon.png` 由 `index.html` 声明，`brand/im-glyph.svg` 用于消息页顶部模式栏与桌面 rail，`brand/im-welcome.svg` 用于会话列表欢迎卡片，登录页复用 `favicon.svg`。
- Agent Mail 顶栏使用 `mail-web/public/brand/mail-emblem.svg`，favicon 也指向该文件。
- 上述图形为仓库内自绘 SVG（祖母绿 `#0b6b4f` + 金色点缀），不依赖运行时外部图片服务；替换/新增素材时保持文件名与公开路径稳定，并同步更新引用与测试。

## 我的页资料字段

`web/src/pages/MePage.tsx` 的资料编辑表单遵循以下约定，相关工具在 `web/src/utils/`：

- **性别**：三态下拉 `male / female / unknown`，界面分别显示 `男 / 女 / 保密`（英文 `Male / Female / Prefer not to say`）。空值和历史 `other` 都归一到 `unknown` 并显示「保密」，不再提供「其他」；保存只发送 `male / female / unknown`。
- **生日**：桌面端使用 `type="text"` + `inputMode="numeric"` + `maxLength=10`，展示与占位统一为 `yyyy/mm/dd`；移动端（`max-width: 767px`）改用原生 `<input type="date">`，由系统日期选择器输入。两条路径都由 `validateBirthDate` 校验真实日历日期并拒绝未来日期（`disallowFuture` / `now` 可配置），保存前统一转成后端契约的 `YYYY-MM-DD`，空值表示清空。
- **国家或地区**：可搜索下拉 `RegionSelect`，选项为 ISO 3166-1 alpha-2 全集（249 个，含 `AQ` 南极洲），展示名由 `Intl.DisplayNames(locale, { type: 'region' })` 本地化，搜索同时匹配代码、中文名和英文名。选择后存 ISO 代码（如 `CN`、`AQ`）；后端 `profiles.region` 仍是 text，历史自由文本（如 `Shanghai`）原样展示并保留，不会被清空，前端只负责代码规范化。清空通过「未设置」选项或清除按钮完成。
 - **头像**：仅当 `profile.avatar_media_id` 非空（用户已在站内设置头像）且图片加载失败时显示「头像加载失败，已显示默认头像」；OAuth 首登自动写入的外部 `avatar_url` 在 `avatar_media_id` 为空时加载失败会静默回退默认头像，不显示失败提示。
- 字段文案全部走 i18n（`me.gender.*`、`me.birthDate.*`、`me.region.*`），不在组件里硬编码中文。

## 我的页卡片

「我的 Agents」「Agent 好友审批」「账号与安全」统一使用 `web/src/styles/profile.css` 的共享 `me-card` / `me-card-header` / `me-card-icon` / `me-card-status` 布局类：一致的卡片内边距（窄屏 12px，其他 16px）、标题字号与 40px 图标容器，各卡片只在专属类里写列表、配额、安装提示等差异样式。Agent 好友审批不显示常驻长说明，无请求时只展示一行简短空状态；其标题图标使用 `UserCheck`，与账号与安全的 `ShieldCheck` 区分。

## 路由与信息架构

- SPA 路由由 `web/src/app/routing.ts` 统一解析，URL 是当前页面的唯一事实源（刷新/深链/浏览器返回一致）：
  - `/chats`：消息列表；`/chats/:conversationId`：单个会话（`encodeURIComponent(id)`，兼容旧 `/messages/...` 链接）。
  - `/contacts`、`/profile`（我的）、`/me/credit`、`/feedback`、`/workspaces`（工作空间管理）。
  - `/me` 作为旧链接仍解析为「我的」；`/moments`、`/discover` 与 `/discover/moments` 回退到消息页，不渲染死路由。
- 选择 `/chats` 而非常用的 `/messages`：`/messages` 是 Vite/nginx 代理到消息后端的前缀，SPA 深链不能占用它。
- 公网 API Ingress 的 `/c` 路由必须写成 `/c/`（`deploy/k8s/api-host-prod.yaml`、`ingress-mail-agtim-io.yaml`、`ingress-uat.yaml`）：Traefik 把 Prefix 当字符串前缀，裸 `/c` 会同时命中 SPA 路由 `/chats`、`/contacts` 并返回 API 404（issue #823）。
- 根路径 `/` 会 replace 到 `/chats`，保证从整页路由浏览器返回时回到真实 Tab URL。
- 聊天 URL 由 App 控制：打开会话 push `/chats/:id`，返回按钮/浏览器返回关闭聊天；移动端聊天隐藏底部 TabBar，只保留 composer 单底栏与 safe-area。

## 消息页边界

- `web/src/features/messages/MessagesPage.tsx` 默认是真实 API 页面；不再支持 `mode="mock"` 或本地 mock ACK。
- 会话种子来自后端 `getConversationSeqs` 返回的 `states/conversations/seqs`；如果没有会话，页面显示“暂无会话”和“发起聊天”动作，不自动插入假会话。
- “发起聊天”使用 `UserApi.getPublicProfileByEmail -> GET /users/:email` 搜索真实公开资料。选择搜索结果后只创建本地 `draft-single:{user_id}` 空会话，直到用户发送第一条消息才调用 `messageApi.sendMessage -> POST /messages` 并用服务端返回的 `conversationId` 替换本地 draft id。
- 发送消息先追加本地 `sending` UI 状态，但最终状态必须来自 `messageApi.sendMessage -> POST /messages` 的真实返回；失败会显示错误，不静默兜底为成功。
- 从发起聊天搜索结果创建的会话标题优先使用 `display_name / name / email 本地部分`，并显示 profile 的 `account_type` 标签。从消息 API 直接加载的历史会话目前只包含内部 account id；前端不会伪造 `/users/id/{user_id}`，因此在后端提供按 user_id 查询公开资料的前端契约前，历史会话标题显示为 `未知联系人`，不能显示内部 ID。
- 群聊会话使用 `GET /groups/:group_id` 和 `GET /groups/:group_id/members` 水合群名称和成员显示名；非本人群消息展示成员 `display_name / name`，没有可读资料时显示 `群成员`，不展示内部 account id。
- 聊天窗口展示已确认消息时按服务端 `conversationId + seq` 排序，不按 `sendTime`、fetch 数组顺序或 WebSocket 到达顺序排序；重复消息按 `serverMsgId` / `clientMsgId` 去重。
- 本地 optimistic 消息在服务端确认后必须用相同 `clientMsgId` 替换为 canonical server message，并保留 `serverMsgId`、`seq` 等服务端字段；没有 `seq` 的本地 pending 消息排在已确认消息之后。
- 打开有未读的会话并展示到带 `seq` 的消息后，前端调用 `messageApi.markRead -> POST /conversations/:conversation_id/read` 推进 `hasReadSeq`，成功后立即清除已读范围内的本地未读标记；失败必须显示错误状态，不伪造成功。
- 双人单聊 header 展示 `AI 托管` 开关；进入会话时调用 `messageApi.getAIHosting -> GET /conversations/:conversation_id/ai-hosting` 读取持久化状态，开关变更调用 `messageApi.updateAIHosting -> PUT /conversations/:conversation_id/ai-hosting`。对端已开启时必须禁用当前用户开关并展示后端返回的中文原因；加载或更新失败必须显示错误和重试入口。群聊和本地 draft 会话不展示该控制。
- 会话列表合并重新加载结果时保留本地已确认的新消息、最新预览和已读进度，避免旧的 REST reload 把正在查看或刚发送后的会话回退成陈旧未读状态。
- 同一会话内发送请求未完成时，composer 显示 `发送中` 并禁用输入/按钮；失败消息保留 `发送失败` 状态，不伪造成功。
- 发出的已确认消息不再在气泡内显示 `已发送` 文案，而是在右下角显示紧凑对号：`✔` 表示发送成功，`✔✔` 表示已被当前可用的会话已读阈值覆盖。V1 先使用 `Conversation.hasReadSeq` 作为阈值；后端暴露对端 read receipt 后，前端应切换为精确的对端已读状态。
- `web/src/models/messages.ts` 定义前端会话与消息模型，发送状态仅用于本地 UI 呈现。
- `web/src/api/messages.ts` 是消息 REST 薄 adapter，函数签名覆盖 `sendMessage`、`pullMessages`、`getConversationSeqs`、`markRead`、`getAIHosting`、`updateAIHosting`，字段名保持与前后端合约一致，并基于统一 `createApiClient`。
- 消息模型包含 `messageOrigin: human | ai | system` 和 AI metadata；`MessagesPage` 必须用 `AI/Agent` 标签明显标注 `ai` 消息，系统消息使用系统标签。
- `web/src/api/websocketClient.ts` 是 WebSocket client wrapper，提供 `connect`、`send`、`close`，浏览器侧使用 `/ws?token=***` query fallback，并将后端 snake_case ACK 解析为 typed frontend ACK。
- `close()` 是调用方主动关闭，不触发 `onClose`；只有非主动关闭（网络/服务端/鉴权失败）才回调 `onClose`/`onReconnecting` 并重连。切换聊天模式（Human↔Agent）清理 WebSocket 不得显示“WebSocket 已断开，正在重连”（issue #822）。

## 目录

```text
web/
  index.html
  package.json
  src/
    api/
      auth.ts            # 登录、注册邮箱验证码、注册 REST typed adapter
      client.ts          # typed REST API client，支持 envelope 解析与 Authorization header
      contacts.ts        # friends REST typed adapter
      groups.ts          # groups REST typed adapter
      messages.ts        # message REST typed adapter
      shared.ts          # 兼容 helper，内部委托统一 REST client
      user.ts            # typed /me API adapter，PATCH payload 只允许可变字段
      websocketClient.ts # WebSocket command/ACK wrapper
    auth/
      AuthContext.tsx    # 轻量认证状态和登录/注册/退出动作
      session.ts         # localStorage session 工具
    components/
      ContactsPage.tsx   # 联系人、email 搜索和加好友真实 API UI
      ui/                # Material 3-inspired Button、Card、TextField、TopAppBar、NavigationBar、ListItem、Avatar、Badge、MessageBubble 等共享 UI
    features/
      messages/          # 消息页和聊天窗口真实 API UI
    models/
      messages.ts        # frontend message/conversation models
    pages/               # MePage、MomentsPage、FeedbackPage、CreditLedgerPage、AdminConsole 等整页路由
    styles/
      tokens.css         # design tokens：颜色、surface、shape、spacing、typography、state layer、elevation
    app/routing.ts       # URL 路由解析：/chats、/chats/:id、/contacts、/profile、/me/credit、/feedback、/workspaces
    App.tsx              # 认证入口、三 Tab shell、桌面 rail 和整页路由
    App.test.tsx         # 认证、三 Tab 导航、桌面/平板壳、联系人/好友、消息页、整页路由和我的页编辑行为测试
    main.tsx
    styles.css
```

## 认证与 API Client

- REST client 入口为 `web/src/api/client.ts`，默认同源请求；本地开发由 Vite proxy 将 `/auth`、`/me`、`/users`、`/friends`、`/messages`、`/conversations`、`/groups`、`/media`、`/agent`（HTML 导航绕过到 SPA `/index.html`，保留 `/agent`、`/agent/register` 页面）、`/api`（strip prefix，含 mail/admin 共享浏览器 API）、`/admin/*`、`/ws` 路由到对应后端微服务端口。proxy 事实源是 `web/vite.config.ts`。
- 后端响应必须使用统一 envelope：`{ "code": "OK", "message": "ok", "data": {} }`。`code !== "OK"` 或 HTTP 非 2xx 时抛出 typed `ApiError`。
- 受保护接口由 client 注入 `Authorization: Bearer *** token。
- MVP 认证状态使用 React Context 和 localStorage。保存内容限于 access token 与当前用户展示信息；遇到损坏 session 会清理并回到登录页。
- 未登录时显示登录/注册页。main web 的普通用户登录只提供邮箱验证码、Google、GitHub 与 Passkey；普通用户的邮箱+密码登录、修改密码与忘记密码/重置密码流程已移除（#729）。独立管理控制台的管理员密码登录见下文 Management System 约定。注册页要求邮箱格式校验、60s 验证码冷却、6 位数字验证码、Terms/Privacy 勾选后再提交 `/auth/register`（请求不含 password）。登录或注册成功后进入 `消息 / 联系人 / 我的` 三 Tab。`我的` 页展示当前用户昵称、email、账号类型和地区，不展示内部 user/account ID，并提供退出登录（带确认）。
- 邮箱验证码登录：`POST /auth/login/email-code` 发送登录验证码 → `POST /auth/login/with-email-code` 换取 token。接口不可用时显示明确错误，不伪造成功。Passkey 登录失败/取消时保留邮箱验证码表单作为 fallback。
- 登录页 Passkey 入口与登录后提示统一使用 Agents IM 绿色 token 体系；提示只在真实登录后出现一次（sessionStorage 一次性标记，刷新/恢复 session 不弹），并复用共享 `Modal` 的 focus trap、Esc 与焦点恢复。
- OAuth 登录返回（#765）：`/login?return_to=<站内 /oauth/authorize...>` 在已有会话（localStorage 或共享 SSO cookie）时直接跳回授权地址而不是渲染主页；Google/GitHub 登录前把通过 `safeReturnTo` 校验的目标暂存在当前标签页 sessionStorage，完成页换取会话后优先跳回；邮箱验证码与 Passkey 在会话建立后经同一登录门控跳回。不安全或缺失的 `return_to` 不跳转，禁止开放重定向。
- 评审账号登录（#796）：专用页面 `/review-login`（不挂在普通登录入口），邮箱 + 密码提交到 `POST /auth/login/reviewer`（`web/src/api/auth.ts` → `AuthContext.loginReviewer`），只持久化 `account_type=test` 的普通浏览器会话（与邮箱验证码登录相同的 `AUTH_STORAGE_KEY`），成功后经 `loginReturnTo` 校验安全 `return_to` 否则回 `/`；错误只显示通用文案（限流单独提示）。默认关闭，仅 env 配置的单个 test 账号可用。

## 本地命令

从仓库根目录执行：

```bash
npm install --prefix web
npm run frontend:dev
npm run frontend:test
npm run frontend:build
npm run frontend:lint
```

单机 E2E 前应使用根目录 Makefile 启动真实服务：

```bash
make start
make status
```

## 设计约定

- 主导航固定底部，使用四个 tab：`消息 / 联系人 / 发现 / 我的`。
- 移动端优先；桌面宽屏从 `900px` 起展开为全视口 Web shell，不再保持窄手机画幅，内容区域在宽屏下使用最大阅读宽度约束。
- 视觉上采用 Material 3-inspired surface 层级、tonal container、state feedback、elevation 和圆角节奏，同时保留微信式四 Tab 信息架构。
- 列表、卡片、按钮、输入框、导航、消息气泡等基础 UI 必须优先复用 `web/src/components/ui/` 的轻量组件和 `web/src/styles/tokens.css` tokens。
- 联系人页入口固定为：`新的朋友 / 群聊 / 标签 / 公众号`。
- 好友列表在联系人页挂载时自动来自 `GET /friends`；email 搜索来自 `GET /users/:email`；加好友来自 `POST /friends`。
- 不在前端生产代码中写入 mock 用户、mock 会话、真实 token、密码或后端 secret。
- 前端用户资料更新必须走 `web/src/api/user.ts`，只向 `PATCH /me` 发送可变字段，不发送 `user_id` 或 `email`。
- 默认禁止新增 `@material/web`、`@mui/*` 等重依赖；如未来必须引入，需要先在执行计划和本文档中记录原因、替代方案与验证结果。

## Agent Mail（mail-web）界面语言

- `mail-web` 使用自己的 `mail-web/src/i18n/`（`I18nProvider` + `zh-CN` / `en-US` catalog），入口 `mail-web/src/main.tsx` 在根部包裹 `<I18nProvider>`；不复用 main `web/` 的 i18n 运行时代码，也不引入手工语言切换。
- 自动按浏览器语言协商：`navigator.languages`（逐项匹配，空时回退 `navigator.language`）中 `zh*` → `zh-CN`，`en*` → `en-US`；浏览器给出的语言都不在目录（如 `fr-FR`、`ja-JP`）时回退 `en-US`；没有可用浏览器语言时默认 `zh-CN`。初始化与切换时同步 `document.documentElement.lang`，并按 locale 更新 `document.title`。
- 全部用户可见文案（页面/组件/空与错误状态、校验与错误映射、日期格式化）走 catalog；`zh-CN` 与 `en-US` key 必须对齐，`en-US` 用 `satisfies TranslationCatalog` 在编译期校验。装饰性英文 mono 标签（eyebrow、`WORKSPACE`、品牌 tagline）两种语言都保持英文；导航英文副标题、面包屑英文前缀、法律链接英文副标只在 `zh-CN` 显示，避免英文模式重复。
- 测试：`mail-web/src/i18n/i18n.test.tsx` 覆盖语言协商、`document.lang`、英文登录/总览渲染、catalog key 对齐与英文无中文；页面/组件测试通过 `I18nProvider initialLocale="zh-CN"` 或 `setLocale('zh-CN')` 固定中文断言。

## Management System 约定

- 管理后台是独立应用 `console-web/`（Vite + React，自有 `package.json`/lockfile/入口/API client/auth/i18n/styles/tests），入口是 `https://console.agtim.io/`（issue #749）；旧 `ms.agenticim.xyz`、`ms.agtim.xyz`、`admin.agtim.xyz`、`admin.agenticim.xyz` 已退役，旧 `https://agtim.io/admin`（含 `/admin/*`）由 nginx 301 到 `https://console.agtim.io/`。不再使用 `Admin Console` 作为面向用户的主品牌。
- `console-web` 不复用 main `web/` SPA，也不 import `web/src`；它与 main web、mail-web 一起打进共享 `web` 镜像，由 nginx 按 Host 在 `/usr/share/nginx/console` 提供，`/api` 走同源 `strip-api` ingress。
- 控制台登录默认使用管理员邮箱+密码（`POST /api/auth/login/admin-password`），并保留邮箱验证码作为备用（`POST /api/auth/login/email-code`、`POST /api/auth/login/with-email-code`）；没有 Google/GitHub、Passkey 或注册入口。密码登录仅接受 `account_type=admin`，普通用户/test/Agent 一律拒绝；密码由服务端 secret `ADMIN_BOOTSTRAP_PASSWORD` 设置，更新 secret 并重启 api-gateway 即轮换。控制台使用自己的登录页和 token 存储 key `agents_im.console.auth.v1`，不自动采纳 main web 的 `.agtim.io` 共享 SSO cookie/session；登录后校验 `account_type === "admin"`，非管理员明确拒绝且不保存 token；提供退出登录（清控制台会话并吊销 token）。
- main `web` 不再包含管理后台/`adminMode`/`isAdminRoute` 或管理员路由；普通用户的 Google/GitHub/邮箱验证码/Passkey 登录保持不变。
- 管理后台导航包含 Agent Mail 视图：通过同源 `/api` 调用 `GET /mail/agents` 与 `GET /mail/agents/{agent_id}/summary`，展示当前管理员配对 Agent 的邮箱地址、域名、状态、主邮箱/免费标记、创建时间与配额（base/purchased/used/available）。点击邮箱行在 console 内读取邮件：`GET /mail/agents/{agent_id}/mailboxes/{mailbox_id}/messages`（分页/加载更多）与 `GET /mail/agents/{agent_id}/mailboxes/{mailbox_id}/messages/{message_id}`（详情并标记已读），所有请求携带 console 会话 token；不要在 console 链接 `https://mail.agtim.io`（其登录态与 console 不同，可能显示另一个账号）。邮件 HTML 只能经 `sandbox=""` iframe + 清洗后的 srcDoc + CSP 渲染；mail BFF 失败在列表/详情内显示错误与重试，不影响其他管理页。
- Dashboard 的「用户总数」与「每日新增用户」只统计 human 账号（`account_type <> 2`，Agent 归属于 human，不单独计入）；每日新增按 Asia/Shanghai 自然日聚合最近 30 天并补零，控制台以柱状图展示并支持 7/14/30 天切换。
- MS 只保留当前有数据源的功能：`Dashboard / Conversation / Users / Agent Mail / Feedback / Config`。
  Observability 跳转（Grafana/Loki/Tempo/Prometheus/Langfuse）已随
  `deploy/k8s/observability-logs.yaml` 的 Loki-only 收缩删除，不要重新加入死链接；
  详见 `docs/design-docs/admin-alignment.md`。
- 身份展示使用 email（管理员 `admin@test.local`）与 public id（`hum_`/`grp_`/`msg_`/`med_`）；
  用户搜索支持 email 与 `hum_...`，并可按账号类型（`accountType=user/agent/admin/test`）筛选，空值表示全部；用户搜索的 type 筛选在服务端 SQL 中先过滤再截断 limit，不是对当前 20 条结果做前端过滤。会话 id 使用 `group:grp_...` / `single:hum_...:hum_...`。
- Management System 的数据列表必须有表头或字段 label，不能只展示一组无字段名的值。
- Management System 的 SPA 页面路由可以使用 `/admin/*`（console origin，也兼容 `/mail`、`/feedback`、`/config`）；新增/易冲突的数据接口应使用明确 JSON API 前缀，当前反馈管理数据经 `/api/admin/feedback`，避免 `/admin/*` 页面路由被误当成 API。`/admin/conversations` 是 API 前缀，不是 SPA 页面。

## REST Adapter 约定

- `web/src/api/agents.ts`：主站 Agent 模式通过 `GET /me/paired-agent`（路径名为兼容保留）获取当前人类**拥有的** Agent（按 `agent_owners` 解析，邮箱不参与匹配；响应 `data.agent`，没有 Agent 时为 `null`），聊天与会话读取使用 `/agent/*`；不得在主站直接复用 mail-web 的 `/mail/*` URI。`paired-agent` 返回 `null` 只表示用户尚未创建 Agent：聊天页显示创建 Agent 的空态与重试入口，不得显示“Agent 模式不可用”或暗示该模式被产品禁用。管理后台 Agent Mail 视图保留 `createMailApi`，但传入 `baseUrl: '/api'` 的 client，即 `/api/mail/agents`、`/api/mail/agents/:id/summary`、`/api/mail/agents/:id/mailboxes/:mailbox_id/messages` 与 `.../messages/:message_id`（与 mail-web 共用 `agents-im-browser-api` 的 strip-api 入口，使用 console 自己的 token）。My Agents 卡片展示/编辑 Agent 的 `name`、`description`、`email` 等卡片字段；邮箱可选且保存一次后不可修改或清空。
- `web/src/api/contacts.ts`：`listFriends` -> `GET /friends`，`addFriend` -> `POST /friends`，`deleteFriend` -> `DELETE /friends/:user_id`。
- `web/src/api/groups.ts`：`listGroups` -> `GET /groups`，`getGroup` -> `GET /groups/:group_id`，`createGroup` -> `POST /groups`（支持 `member_user_ids`），`joinGroup` -> `POST /groups/:group_id/members`，`leaveGroup` -> `DELETE /groups/:group_id/members/me`，`listMembers` -> `GET /groups/:group_id/members`。
- `web/src/api/messages.ts`：`sendMessage` -> `POST /messages`，`pullMessages` -> `GET /conversations/:conversation_id/messages`，`getConversationSeqs` -> `GET /conversations/seqs`，`markRead` -> `POST /conversations/:conversation_id/read`，`getAIHosting` -> `GET /conversations/:conversation_id/ai-hosting`，`updateAIHosting` -> `PUT /conversations/:conversation_id/ai-hosting`。
- `web/src/api/feedback.ts`：用户反馈提交使用 `POST /api/feedback`，不要提交到 `/feedback`，因为 `/feedback` 是 SPA 页面路由。
- `console-web/src/api/admin.ts`：dashboard 使用 `GET /admin/dashboard`（响应含 `dailyNewHumanUsers` 每日新增 human 用户数组），会话使用 `GET /admin/conversations/:conversation_id/messages`，用户/好友/测试账号使用 `/admin/users*` 与 `POST /admin/test-accounts`（仅创建/返回账号，不再生成或返回密码；用户搜索可选 `accountType=user|agent|admin|test`）；反馈管理使用 `GET/PATCH /api/admin/feedback`。不要用 `/admin/feedback` 作为 JSON fetch 目标（它是 SPA 页面路由）。
- Adapter 接受可注入 `fetcher` 和 bearer token；示例 token 只能使用 `***` 或测试 fixture 值。
