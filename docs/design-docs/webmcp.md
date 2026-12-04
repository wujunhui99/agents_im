# WebMCP 前端接入（Phase 2）

- 状态：已实现（实验性，默认关闭）
- 范围：`web/`（React + Vite），后端零改动
- 相关代码：`web/src/webmcp/`、`web/src/types/webmcp.d.ts`、`web/src/App.tsx`
- 基线提交：`d0e2ffa3`（`merge(credit): prepaid credit service`）
- 参考：Chrome for Developers，[Imperative API](https://developer.chrome.com/docs/ai/webmcp/imperative-api)、[WebMCP 工具生命周期](https://developer.chrome.com/docs/modern-web-guidance/guides/webmcp/agentic-javascript-tools)

## 1. 目标与非目标

**目标**

1. 页面在**显式开启**时把少量安全、可测的操作注册为 WebMCP 工具，供浏览器 Agent 调用。
2. 复用现有 API client、会话状态和消息业务逻辑，不引入 WebMCP 专用后端接口。
3. 生产构建默认不注册任何工具；普通用户无法被动暴露测试工具。
4. 工具注册失败（浏览器无 API、无权限、单工具失败）只告警，不影响页面。
5. 卸载/退出登录时清理注册，不留下悬挂工具。

**非目标**

- 不做删除、支付、管理、配置修改类工具。
- 不做文件/图片上传、群管理、好友请求、注册/登录等有副作用的扩展。
- 不替代 Playwright/CDP 黑盒 UI 测试；WebMCP 只是多一条 Agent 调用通道。
- 不支持未开启 flag 的稳定版 Chrome、Safari、Firefox。
- 不在生产环境开启，也不把 `?webmcp=test` 当成面向用户的功能。

## 2. 状态（截至 2026-12）

| 项目 | 现状 |
| --- | --- |
| 规范状态 | 实验性 Web 标准提案，非 Baseline；API 仍可能变动 |
| 浏览器 | Chrome 146+ 实验支持：`chrome://flags/#enable-webmcp-testing` 或启动参数 `--enable-blink-features=WebMCP` |
| 入口 | `document.modelContext`（早期资料中的 `navigator.modelContext` 已不是当前入口） |
| 注册 | `await document.modelContext.registerTool(tool, { signal })` |
| 生命周期 | **没有 `unregisterTool`**；注册时传入 `AbortSignal`，`controller.abort()` 即注销。Chrome 153+ 注销不会取消已经在执行的调用 |
| 调试 | DevTools 的 WebMCP 面板可查看/手动执行工具；页面内可用 `getTools()` / `executeTool()` |
| 类型 | Chrome 未提供官方 TypeScript 类型；本仓库用 `web/src/types/webmcp.d.ts` 维护最小声明 |
| 版本差异 | Chrome 154+ 的 `executeTool(tool, inputObject)` 直接接收对象；更早版本要求 JSON 字符串。L4 测试优先直接调用 `tool.execute(input)` 以避开该差异 |

> 结论：这是用于验证 Agent→页面工具链的实验能力，**不是生产功能**。

## 3. 开启方式（严格三选一）

只有命中以下任一条件才注册工具：

```bash
# 1) 构建期环境变量（仅本地/测试构建使用，禁止用于生产构建）
VITE_WEBMCP_ENABLED=true npm --prefix web run dev
```

```ts
// 2) URL 查询参数
// http://localhost:5173/?webmcp=test
```

```js
// 3) 当前浏览器 localStorage
localStorage.setItem('agents-im.webmcp', 'on');
// 关闭：
localStorage.removeItem('agents-im.webmcp');
```

匹配规则是**字面量**，不做大小写/布尔宽松转换：

- `VITE_WEBMCP_ENABLED === 'true'`
- `URLSearchParams(location.search).get('webmcp') === 'test'`
- `localStorage['agents-im.webmcp'] === 'on'`

三者同时命中时按 env → query → storage 的顺序报告原因（诊断用），实际只要命中一个就注册。

**生产默认关闭**：`web/src/App.tsx` 在 `AuthenticatedApp` 挂载后调用 `installWebMcp()`；如果没有上述显式开关，`installWebMcp()` 直接返回 no-op，不触碰 `document.modelContext`。默认构建产物中不含 `VITE_WEBMCP_ENABLED` 字面量（Vite 在构建期替换为 `undefined`），因此无法通过 URL/存储之外的构建配置误开。

关闭方式：去掉 URL 参数、清掉 localStorage 的 `agents-im.webmcp`、重新用不带 env 的方式构建。切换后刷新页面即可。

## 4. 代码结构

```
web/src/webmcp/
├── detect.ts      # feature detect + enable gate（env / query / storage）
├── register.ts    # registerTool + AbortSignal/兼容 unregisterTool 清理
├── tools.ts       # 5 个工具定义、JSON Schema、输入校验、消息请求构造
└── index.ts       # installWebMcp：组合 detect + tools + register
web/src/types/webmcp.d.ts   # 最小 WebMCP 类型与 Document 扩展
```

### 4.1 依赖注入，不持有全局单例

`tools.ts` 只依赖注入的 `WebMcpToolContext`：

```ts
type WebMcpToolContext = {
  getState(): { tab; user_id; conversation_id };
  switchTab(tab): void;
  openConversation(conversationId): void;
  sendMessage({ conversationId, content, signal }): Promise<...>;
  searchContacts(query): Promise<WebMcpContact[]>;
};
```

`App.tsx` 在 `AuthenticatedApp` 内用当前 `messageApi`、`contactsApi`、当前用户与 tab 构造该 context，并注册：

```tsx
useEffect(() => {
  const installation = installWebMcp({ context: { ... } });
  return () => installation.dispose();
}, [contactsApi, messageApi, switchTab]);
```

- `webMcpStateRef` 保存最新的 tab / user public id / conversation id；工具执行时读 ref，因此切换 tab、打开会话、路由变化都**不需要重新注册**。
- `installWebMcp` 在 `AuthenticatedApp` 生命周期内注册；退出登录或整页卸载时 `dispose()` 注销。
- `MessagesPage` 新增可选回调：`onConversationChange` 上报当前会话，`pendingConversationId` 接收外部打开请求；不改变原有页面行为，现有调用方无需传参。
- 不允许工具直接操作 DOM、直接 `fetch` 或读全局变量；消息发送走现有 `messageApi.sendMessage` 与 `buildSendMessageRequest`。

### 4.2 失败处理

- 浏览器没有 `document.modelContext` 或缺少 `registerTool`：`console.warn` 一次，页面继续工作。
- 单个工具同步抛错或注册 Promise reject：warn 该工具名，其它工具继续注册。
- `dispose()` 幂等；用 `AbortController` 注销；若旧版 polyfill 提供 `unregisterTool` 则额外调用。
- 注册 Promise 在 cleanup 之后才 resolve 时，会立即补一次注销，避免 React Strict Mode 双执行泄漏。

## 5. 工具清单

只注册以下 5 个工具，名称不允许空格：

| 工具名 | 读写 | 输入 | 行为 | annotations |
| --- | --- | --- | --- | --- |
| `app.get_state` | 只读 | `{}` | 返回当前 tab、登录用户 public id、当前会话 id | `{ readOnlyHint: true }` |
| `app.switch_tab` | 导航（只读数据） | `{ tab }` | 切换主 tab：`messages` / `contacts` / `organizations` / `discover` / `me` | `{ readOnlyHint: true }` |
| `app.open_conversation` | 导航（只读数据） | `{ conversation_id }` | 切到消息并打开已有会话 | `{ readOnlyHint: true }` |
| `app.send_message` | **有副作用** | `{ conversation_id, content }` | 通过现有 message API 发送一条纯文本消息 | `{ consequentialHint: true, readOnlyHint: false }` |
| `app.search_contacts` | 只读 | `{ query }` | 在已接受好友中按昵称/姓名/email/public id 搜索，最多 20 条 | `{ readOnlyHint: true }` |

### 5.1 输入 Schema

```json
// app.get_state
{ "type": "object", "properties": {}, "additionalProperties": false }

// app.switch_tab
{
  "type": "object",
  "properties": {
    "tab": {
      "type": "string",
      "enum": ["messages", "contacts", "organizations", "discover", "me"]
    }
  },
  "required": ["tab"],
  "additionalProperties": false
}

// app.open_conversation
{
  "type": "object",
  "properties": {
    "conversation_id": {
      "type": "string",
      "minLength": 1,
      "description": "single:<a>:<b> / draft-single:<user> / group:<group-id>"
    }
  },
  "required": ["conversation_id"],
  "additionalProperties": false
}

// app.send_message
{
  "type": "object",
  "properties": {
    "conversation_id": { "type": "string", "minLength": 1 },
    "content": { "type": "string", "minLength": 1, "maxLength": 4000 }
  },
  "required": ["conversation_id", "content"],
  "additionalProperties": false
}

// app.search_contacts
{
  "type": "object",
  "properties": {
    "query": { "type": "string", "minLength": 1, "maxLength": 200 }
  },
  "required": ["query"],
  "additionalProperties": false
}
```

### 5.2 返回结果

工具返回可 JSON 序列化的对象（Chrome 会把它作为执行结果暴露给 Agent/DevTools）：

```json
// app.get_state
{ "tab": "messages", "user_id": "hum_xxx", "conversation_id": "single:hum_a:hum_b" }

// app.switch_tab
{ "tab": "contacts" }

// app.open_conversation
{ "conversation_id": "group:grp_xxx", "opened": true }

// app.send_message
{ "conversation_id": "single:hum_a:hum_b", "message_id": "msg_xxx", "seq": 42, "deduplicated": false }

// app.search_contacts
{ "query": "bob", "count": 1, "matches": [
  { "user_id": "hum_b", "display_name": "Bob", "email": "bob@example.test", "account_type": "user" }
] }
```

### 5.3 输入校验与限制

- `conversation_id` 只接受 `single:`、`draft-single:`、`group:` 前缀；拒绝任意 URL/自由字符串，避免把工具变成任意请求代理。
- `single` 会话通过现有 `inferPeerId` 从会话 id 推导对端；`group` 会话取 `group:` 后段。无法推导时抛错。
- 消息内容必须非空（发送时保留原始空白，不做 trim）；`app.send_message` 只支持纯文本，不处理附件。
- `app.search_contacts` 只查已接受好友，不查全局用户目录，不发送好友请求；排序沿用 `listFriends` 返回顺序，截断到 20 条。
- 所有工具名不含空格；描述中写明测试开关限制和副作用，Agent 不能只靠文档才知道限制。

## 6. 安全边界

1. **默认关闭，显式开启**：只有 env/query/localStorage 三选一命中才注册；生产构建不带 env 时没有注册路径。
2. **只读优先**：5 个工具中 4 个 `readOnlyHint: true`；唯一有副作用的是发消息，标 `consequentialHint: true`，供 Agent/浏览器提示用户确认。
3. **不注册危险操作**：没有删除、支付、转账、管理员、配置、好友请求、群成员管理等工具。
4. **复用既有权限**：消息发送仍走现有 bearer token 与后端成员校验；工具不能绕过登录、好友关系、群成员关系或服务端限流。
5. **无新增数据出口**：不引入新端点、不上报页面内容；`get_state` 只返回当前会话的 id 与登录用户 public id（不返回 token）。
6. **生命周期收敛**：只在 `AuthenticatedApp` 注册；退出登录/卸载即 abort 注册；页面刷新后按 gate 重新决定是否注册。
7. **输入面收敛**：`additionalProperties: false` + 显式类型/长度校验 + 会话 id 前缀白名单。
8. **测试开关不要进生产**：`?webmcp=test` 会留在浏览器历史/访问日志；localStorage 开关会留在设备上。共享演示环境与生产环境必须保持关闭，验证完成后清理。
9. **Agent 风险**：开启后，任何能驱动该浏览器的 Agent 都可以以当前登录用户身份发消息。这是本功能的核心风险，必须只在可控测试账号/测试环境开启。

## 7. L4 测试：Playwright/CDP 调用工具

### 7.1 直接调用 `execute`（推荐，跨 Chrome 版本稳定）

```ts
import { chromium } from 'playwright';

const browser = await chromium.launch({
  channel: 'chrome', // 需要本机 Chrome 146+
  headless: false,   // WebMCP 实验 flag 在 headless 下依版本可能不可用
  args: ['--enable-blink-features=WebMCP'],
});
const page = await browser.newPage();
await page.goto('http://localhost:5173/?webmcp=test');

// 先完成正常登录，拿到真实 session；不要复用生产账号。
const tools = await page.evaluate(() =>
  document.modelContext?.getTools?.().map((tool) => tool.name) ?? [],
);
// 期望：['app.get_state', 'app.switch_tab', 'app.open_conversation',
//        'app.send_message', 'app.search_contacts']

const state = await page.evaluate(async () => {
  const tool = document.modelContext?.getTools?.().find((t) => t.name === 'app.get_state');
  if (!tool) throw new Error('app.get_state is not registered');
  return tool.execute({});
});
// { tab: 'messages', user_id: 'hum_...', conversation_id: null }
```

### 7.2 CDP `Runtime.evaluate`（在已有 Chrome/CDP 会话中执行）

```ts
const session = await page.context().newCDPSession(page);
const { result } = await session.send('Runtime.evaluate', {
  expression: `(async () => {
    const tool = document.modelContext.getTools().find((t) => t.name === 'app.search_contacts');
    return await tool.execute({ query: 'bob' });
  })()`,
  awaitPromise: true,
  returnByValue: true,
});
console.log(result.value); // { query: 'bob', count, matches }
```

> `document.modelContext.executeTool(tool, input)` 也可用；Chrome 154+ 接受对象，更早版本要求 JSON 字符串。直接调用 `tool.execute` 可同时兼容两者，且能拿到原始结构化结果。

### 7.3 DevTools 手动验证

Chrome DevTools → **WebMCP** 面板可列出已注册工具、校验 schema、手动填入参数并 Run tool；适合排查“注册了但执行失败”。应用侧也可在 Console 执行：

```js
document.modelContext.getTools()
```

### 7.4 L4 断言建议

一个完整的 L4 脚本至少覆盖：

1. **未开启**：普通 URL 下 `document.modelContext` 不存在或 `getTools()` 为空；`registerTool` 从未被调用（可在 `addInitScript` 里包一层计数）。
2. **`?webmcp=test` 开启**：恰好 5 个工具，名字、`inputSchema.required`、`send_message.annotations` 与本文一致；没有删除/支付/管理类工具。
3. **状态读取**：登录后 `app.get_state` 返回真实 `user_id`；切换 tab 后再次调用返回新 tab。
4. **导航**：`app.switch_tab({tab:'contacts'})` 后 DOM 的 tab 选中态变化（工具本身不渲染，必须用 DOM 断言补充）；`app.open_conversation` 后聊天窗口出现。
5. **只读边界**：`app.search_contacts` 只触发 `GET /friends`；不应出现 add/delete 请求。
6. **发送边界**：只对测试会话调用 `app.send_message`；用 `page.waitForResponse('**/messages')` 断言恰好一次 POST、body 含 `chatType/content`，再用后续 pull/WS 或重新加载验证落库。不要用 UI 即时出现作为唯一断言（见 §8）。
7. **清理**：调用 `logout`/卸载后 `getTools()` 为空；刷新且去掉 gate 后仍为空。

建议把脚本放在独立的 `web/e2e/webmcp.spec.ts`（本次 Phase 2 只交付文档与单元/集成测试，未提交 L4 脚本），在 CI 中使用固定的 Chrome 版本与 `--enable-blink-features=WebMCP`，测试账号使用一次性种子数据。

## 8. 已知局限

1. **无 UI 渲染验证**：WebMCP 只证明工具函数执行成功，不证明 React 视图更新。`app.send_message` 直接调用 message API，不等同于在 `MessagesPage` 里点发送；当前会话的消息列表要等 WebSocket 推送或重新拉取才出现。L4 必须同时断言网络请求/后续同步，不能只看 UI。
2. **`open_conversation` 只负责选中**：传入当前会话列表中不存在的 id 时，页面会停留在会话列表；工具仍返回 `opened: true`。这是有意的“导航意图”语义，不是“会话存在性”校验。
3. **`get_state` 的时序**：tab/会话 id 通过 ref 同步更新；React 渲染完成前调用可能拿到“刚发出但尚未渲染”的值。对 Agent 来说这通常更符合意图，但不能当作 DOM 已更新的证据。
4. **注销语义**：Chrome 当前没有 `unregisterTool`，`AbortController.abort()` 只注销注册；已经在执行的调用在 Chrome 153+ 也不会被取消。工具内部对 `execute` 的 `signal` 已透传，但现有 API client 未接 AbortSignal。
5. **浏览器/环境限制**：需要 Chrome 146+ 且开启实验 flag；稳定版、Safari、Firefox 无 API；headless 支持随版本变化；无官方 TS 类型，`web/src/types/webmcp.d.ts` 是手写最小声明。
6. **不做持久化/降级**：localStorage 开关只影响当前浏览器；页面不会提示用户“WebMCP 已开启”，避免把测试能力包装成用户功能。

## 9. 验证与回滚

```bash
npm --prefix web run test:run
npm --prefix web run build
npm --prefix web run lint
bash scripts/verify-static.sh
```

- 单元测试：`web/src/webmcp/*.test.ts` 覆盖默认关闭、三种开启、schema/annotations、execute、注销、无 API 告警。
- 集成测试：`web/src/App.webmcp.test.tsx` 覆盖 App 挂载注册、真实 context 注入、消息 API 调用、好友搜索、卸载清理。
- 回滚：删除/回退 `web/src/webmcp/`、`web/src/App.tsx` 中的注册 effect、`MessagesPage` 的两个可选回调与 `types/webmcp.d.ts` 即可；业务代码与后端无耦合。若要临时止血，清掉 localStorage 开关并去掉 URL 参数即可让已部署页面停止注册，无需重新发布（前提是构建时未设置 `VITE_WEBMCP_ENABLED=true`）。

## 10. 后续

1. 补 `web/e2e/webmcp.spec.ts`，在受控 Chrome + 测试账号上跑本文 §7.4 的 L4 断言。
2. 等 WebMCP 进入稳定通道/提供官方类型后，替换手写 `types/webmcp.d.ts`，再评估是否保留 env 开关。
3. 如需扩展工具，先过安全评审：只读、无删除/支付/管理、输入白名单、可审计；有副作用的工具必须标 `consequentialHint` 并经过用户确认路径。
4. 如需让 `send_message` 在 UI 即时可见，可把工具执行接入 `MessagesPage` 的 reducer/WS 回填，而不是在 App 层直接跳过页面状态；这属于后续增强，不是当前 Phase 2 范围。
