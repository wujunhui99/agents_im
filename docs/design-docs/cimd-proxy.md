# CIMD 文档代理（Cloudflare Worker）设计

状态：Implemented（issue #704）

## 背景

OAuth 授权服务器已支持 Client ID Metadata Document（CIMD，见
`service/identity/oauth/internal/server/cimd.go`）：`client_id` 是一个 HTTPS
URL，授权服务器抓取该 URL 上的 JSON 作为客户端注册元数据。

服务器部署在腾讯云，直连 `chatgpt.com` 被阻断，Codex 的 CIMD 文档取不到。
因此增加一个可选的 Cloudflare Worker 作为取文档的出口：

```text
https://cimd.agtim.xyz/fetch?url=<url.QueryEscape(clientID)>
X-CIMD-Secret: <shared secret>
```

本设计只改变“文档字节如何到达 oauth”，不改变文档的信任模型：代理返回的
JSON 仍按不可信输入处理，所有现有校验保持不变。

## 目标与非目标

目标：

- 通过环境变量开启代理；默认（变量为空）完全保持现有直连行为。
- 代理模式下保留全部校验：`client_id` 一致、`redirect_uris` 白名单、
  `token_endpoint_auth_method=none`、scope 子集、5 分钟缓存。
- 代理失败 fail-closed，错误信息不泄露共享 secret。
- 文档化 Worker 契约、安全边界与回滚步骤。

非目标：

- 不在 Worker 里做 CIMD 语义校验（校验只属于 oauth）。
- 不改变 `OAUTH_CIMD_ENABLED` 对 metadata 广告位的控制。
- 不引入多代理/加权路由；一个进程只使用一个代理端点。

## 配置

| 环境变量 | 示例 | 说明 |
| --- | --- | --- |
| `CIMD_FETCH_PROXY` | `https://cimd.agtim.xyz/fetch` | 代理端点。为空时直连，行为不变。 |
| `CIMD_FETCH_SECRET` | 随机长字符串 | 代理共享 secret，放在 `X-CIMD-Secret` 请求头。设置代理时必填。 |
| `OAUTH_CIMD_ENABLED` | `true` | 既有开关，仅控制 metadata 是否声明 `client_id_metadata_document_supported`，本改动不动它。 |

配置规则（`newCIMDResolverWithProxy`）：

- `CIMD_FETCH_PROXY` 必须是以 `https://` 开头的绝对 URL，不能带 userinfo
  或 fragment；明文 HTTP 被拒绝，避免 secret 在网络上明文传输。
- 代理非空但 `CIMD_FETCH_SECRET` 为空时视为配置错误。
- 配置错误时解析器进入 fail-closed 状态：每次解析都返回
  `client metadata document proxy is misconfigured`，**绝不静默回退直连**，
  以免绕过运维选择的出口策略。
- 配置来自进程环境变量，修改后需要重启 oauth Pod 才生效。

## 取文档流程

### 直连（默认）

保持原实现：

- 只允许 `https`、无 userinfo、无 fragment；
- `Dialer.Control` 在真正建连的地址上做公网单播检查（SSRF guard），重定向
  逐个重新检查；
- 最多 3 次重定向，全部 https；
- 5s deadline、64 KiB 上限、`application/json`、仅 200。

### 代理模式

当 `CIMD_FETCH_PROXY` 非空且配置合法时：

```text
GET {CIMD_FETCH_PROXY}?url=<url.QueryEscape(clientID)>
Accept: application/json
X-CIMD-Secret: {CIMD_FETCH_SECRET}
```

约束：

- 整个请求（含代理转发与上游取文档）共享 5s deadline；
- 不跟随重定向（3xx 按非 2xx 处理），避免把 `X-CIMD-Secret` 转发到其它源；
- 只接受 2xx；非 2xx、连接失败、超时均 fail-closed；
- 代理响应必须是 `application/json`（允许 `; charset=...`），否则拒绝；
- 响应体最多读取 64 KiB，超过拒绝；
- JSON 解析失败拒绝；
- 错误信息只包含状态码/传输错误，不包含请求头或 secret。

代理客户端不复用直连的 SSRF Dialer（否则无法连接 Cloudflare），也显式
`Proxy: nil`，不读取进程级 `HTTP_PROXY`。

### 代理之后的校验（不变）

拿到 JSON 后仍执行 `clientFromCIMD`：

- `client_id` 必须严格等于原始 `client_id` URL；
- `redirect_uris` 必须非空、每个都是 https 或 loopback http；授权请求的
  `redirect_uri` 必须命中该列表（白名单）；
- `token_endpoint_auth_method` 必须为空或 `none`；
- `scope` 必须是服务端已注册 scope 的子集；空 scope 沿用现有默认；
- `grant_types` / `response_types` 沿用现有校验；
- 成功结果缓存 5 分钟；失败不缓存（下次请求重新尝试）。

## Worker 契约

请求：

```http
GET /fetch?url=https%3A%2F%2Fchatgpt.com%2F.well-known%2Foauth-client HTTP/1.1
Host: cimd.agtim.xyz
Accept: application/json
X-CIMD-Secret: <shared secret>
```

要求：

1. 只接受 `GET /fetch`；其它路径/方法返回 404/405。
2. 校验 `X-CIMD-Secret`，使用常量时间比较；失败返回 401，不返回细节。
3. `url` 参数必须是绝对 `https` URL；建议按域名 allowlist（例如
   `chatgpt.com`）限制目标，拒绝 IP 字面量、私有/链路本地地址和 userinfo。
4. 上游请求 5s 超时；不自动跟随重定向，或对每一跳重新做同样的 URL 校验。
5. 上游 `Content-Type` 必须是 `application/json`，响应体上限 64 KiB。
6. 成功时原样返回 JSON（`Content-Type: application/json`，建议
   `Cache-Control: no-store`）；失败统一返回 4xx/5xx，不把上游错误正文透传。

参考骨架（部署在 Cloudflare，不在本仓库）：

```js
const ALLOWED_HOSTS = new Set(["chatgpt.com"]);
const MAX_BYTES = 64 * 1024;

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (url.pathname !== "/fetch") return new Response("not found", { status: 404 });
    if (request.method !== "GET") return new Response("method not allowed", { status: 405 });

    const provided = request.headers.get("X-CIMD-Secret") || "";
    if (!secretMatches(provided, env.CIMD_FETCH_SECRET)) {
      return new Response("unauthorized", { status: 401 });
    }

    let target;
    try {
      target = new URL(url.searchParams.get("url"));
    } catch {
      return new Response("bad url", { status: 400 });
    }
    if (target.protocol !== "https:" || target.username || target.password ||
        !ALLOWED_HOSTS.has(target.hostname)) {
      return new Response("forbidden", { status: 403 });
    }

    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 5000);
    try {
      const upstream = await fetch(target.toString(), {
        headers: { Accept: "application/json" },
        redirect: "manual",
        signal: controller.signal,
      });
      if (!upstream.ok) return new Response("upstream error", { status: 502 });
      const contentType = upstream.headers.get("Content-Type") || "";
      if (!contentType.toLowerCase().startsWith("application/json")) {
        return new Response("bad content type", { status: 502 });
      }
      const body = await upstream.arrayBuffer();
      if (body.byteLength > MAX_BYTES) {
        return new Response("too large", { status: 502 });
      }
      return new Response(body, {
        status: 200,
        headers: { "Content-Type": "application/json", "Cache-Control": "no-store" },
      });
    } catch {
      return new Response("upstream unavailable", { status: 502 });
    } finally {
      clearTimeout(timer);
    }
  },
};

// 使用 Worker 运行时提供的常量时间比较（例如 crypto.subtle.timingSafeEqual）。
function secretMatches(provided, expected) {
  return provided === expected; // 生产实现必须替换为常量时间比较
}
```

## 安全边界

### SSRF

- **直连**：oauth 自己建连，`Dialer.Control` 按实际连接的 IP 拒绝 loopback、
  私网、链路本地、CGNAT、保留地址等；重定向每一跳重新检查。
- **代理模式**：oauth 不再连接文档 URL，SSRF guard 不再保护目标；目标由
  Worker 抓取。因此 Worker 必须自己做目标校验：只允许 https、按 host
  allowlist、拒绝 IP 字面量与私有地址、不跟随（或逐跳校验）重定向、限制
  响应大小。Worker 运行在 Cloudflare，不在集群网络内，但仍是出口，不能
  假设目标安全。
- 代理端点本身是运维配置的固定主机，其 DNS 解析不属于攻击面；连接使用
  系统 TLS 校验。

### 开放代理

- 任何拿到 `CIMD_FETCH_SECRET` 的人都能让 Worker 抓取任意 allowlist 内的
  https URL。secret 只放在请求头，不放 URL（避免进入 Cloudflare 访问日志
  的 query）；Worker 侧也不得记录 secret 或完整请求头。
- 建议 Worker 侧增加速率限制和来源告警；secret 泄露时立即轮换
  `CIMD_FETCH_SECRET` 并重启 oauth。
- oauth 拒绝明文 HTTP 代理端点，secret 只在 TLS 内传输。
- oauth 不跟随代理返回的重定向，避免把 secret 带到第二个源。

### 信任与缓存

- 代理返回的 body 与直连响应同等不可信，全部 CIMD 校验照旧执行。
- 缓存 key 是原始 `client_id`，TTL 5 分钟；篡改只能发生在 oauth 内存或
  上游/Worker，缓存本身不扩大信任面。失败不写入缓存。
- 代理超时由 oauth 的 5s deadline 兜底；Worker 自己也应有 5s 上游超时，
  避免连接长期占用。

## 测试

`service/identity/oauth/internal/server/cimd_test.go`：

- `TestCIMDFetchThroughProxy`：httptest TLS 代理，验证请求方法/路径、
  `url` 参数、`X-CIMD-Secret`、解析结果与 5 分钟缓存命中；
- `TestCIMDFetchThroughProxyValidatesDocument`：代理模式下 `client_id`
  不一致、confidential auth method、未注册 scope 均被拒绝；
- `TestCIMDProxyAuthorizeUsesDocument`：代理文档可用于授权页，且
  `redirect_uris` 白名单仍然生效；
- `TestCIMDFetchThroughProxyRejectsBadResponses`：非 2xx、非 JSON、超大、
  非法 JSON、重定向全部 fail-closed，且错误不包含 secret；
- `TestCIMDFetchThroughProxyTimesOut`：慢代理触发 5s（测试中缩短）超时；
- `TestCIMDProxyConfiguration` / `TestCIMDProxyMisconfigurationFailsClosed` /
  `TestCIMDProxyEnvWiring`：配置校验、fail-closed、env 读取；
- 既有直连测试（`TestCIMDClientEndToEnd` 等）保持不变并通过；
- `TestWellKnownMetadataOmitsCIMDWhenDisabled`：metadata 广告位仍只由
  `OAUTH_CIMD_ENABLED=true` 控制。

验收命令：

```bash
go build ./...
go test ./service/identity/oauth/... -count=1
go test ./... -count=1
bash scripts/verify-static.sh
```

## 上线与回滚

上线（由运维执行，本仓库不含部署动作）：

1. 部署 Worker，配置 `CIMD_FETCH_SECRET` 与目标 host allowlist。
2. 给 oauth 注入 `CIMD_FETCH_PROXY` / `CIMD_FETCH_SECRET`
   （与 `OAUTH_CIMD_ENABLED` 相同的 env 注入方式），重启 Pod。
3. 观察 oauth 日志中的 `oauth: resolve client ...`：代理失败会在这里出现；
   然后用一个 CIMD 客户端走一次 authorize/token。

回滚：

- **最快**：移除 `CIMD_FETCH_PROXY`（和 `CIMD_FETCH_SECRET`），重启 oauth。
  解析器回到直连路径，行为与改动前完全一致；无数据迁移，内存缓存直接丢弃。
- **Worker 故障/被滥用**：先轮换 `CIMD_FETCH_SECRET` 并同步 oauth 配置；
  或临时把 `OAUTH_CIMD_ENABLED` 置为非 `true`，metadata 不再声明 CIMD，
  客户端会回退到 DCR（现有逻辑）。
- 回滚后如需再次启用，按上线步骤重新注入 env 并重启。

## 已知限制

- 共享 secret 是 bearer 语义，没有 mTLS 或按客户端凭证；轮换需要同时更新
  Worker 与 oauth。
- 代理模式把目标取文档能力交给 Worker，oauth 自身的 SSRF guard 不再覆盖
  目标；安全强度取决于 Worker 的 allowlist 与网络策略。
- 5s deadline 覆盖“oauth -> Worker -> 上游”整条链路，上游较慢时可能先被
  oauth 取消。
- 缓存是进程内的；多副本时每个副本独立缓存，回滚/重启会清空。
- Worker 参考骨架里的常量时间比较需要按实际运行时 API 实现，不能直接使用
  普通字符串比较上线。
