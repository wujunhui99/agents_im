# UAT Google 登录 404 修复记录

状态：已修复（`refactor/claude/issue-704-uat-google`）
范围：`deploy/k8s/ingress-uat.yaml`、`deploy/k8s/uat.yaml`、`web/src/App.tsx`、
`web/src/pages/OAuthCompletePage.tsx`、回归测试与 UAT 文档。

## 1. 症状

真实 Google 授权成功、回调 302 到
`https://uat.agtim.xyz/auth/google/complete?code=...` 后，浏览器显示
`404 page not found`（`text/plain`，不是 web 的 HTML SPA）。
在一行 ingress 修复后仍偶发复现。

## 2. 根因

1. **complete 被路由到 oauth**：`uat.agtim.xyz` 的 `/auth/google` Prefix 规则
   指向 `oauth-uat:8089`。`oauth-uat` 只注册了 `start` / `callback` / `exchange`，
   没有 `complete` 页面，默认 mux 对未知路径返回纯文本 404。因此
   `/auth/google/complete?code=...` 得到 404，而不是 SPA。
   （对照：`/auth/google/unknown` 返回完全相同的 `404 page not found`。）
2. **同一 Ingress 有两个属主**：`deploy/k8s/uat.yaml` 里还有一份同名
   `Ingress/agents-im-uat`，其中 `/auth/google`、`/auth/github` 指向 oauth。
   `kubectl apply -f deploy/k8s/uat.yaml` 会整体替换同名 Ingress，把已经修好的
   `complete → web` 规则改回 `complete → oauth`，所以修完 ingress 后只要再
   apply 一次工作负载，404 就会回归。`uat.yaml` 不在 `kustomize` 资源里，
   CI 的 `kubectl kustomize deploy/k8s` 也发现不了这个冲突。

## 3. 修复

- `deploy/k8s/ingress-uat.yaml`：`/auth/google/complete`、`/auth/github/complete`
  → `web:80`（SPA）；`start`/`callback`/`exchange` 仍 Exact → `oauth-uat:8089`；
  其余 `/auth/*` → `api-gateway-uat:8080`。
- `deploy/k8s/uat.yaml`：删除重复的 `Ingress/agents-im-uat`。
  `ingress-uat.yaml` 成为 UAT 唯一 Ingress 属主。
- `web/src/App.tsx`：完成页路由做尾斜杠归一化，
  `/auth/google/complete/` 不再落回登录页。
- `web/src/pages/OAuthCompletePage.tsx`：code 先 `trim` 再校验；
  空 code → “缺少登录凭证”；格式非法 → “登录凭证无效”（都在本地短路，不发
  exchange 请求）；格式合法但过期/重放 → exchange 401 → “登录凭证已过期”。
  三种失败都渲染 `role="alert"` 和“返回登录页”，不会白屏。
- `scripts/verify/verify-uat-oauth.sh`：新增静态门禁，断言 UAT 路由表、
  `agents-im-uat` 单一属主、`oauth-uat` 的 UAT-only URL、以及
  `AGENTS_IM_ENV=uat` / `REDIS_DB=1` 的会话隔离；已接入
  `scripts/verify-static.sh`。

## 4. UAT 路由与配置

| 路径 | 后端 |
| --- | --- |
| `/auth/google/start`、`/callback`、`/exchange` | `oauth-uat:8089` |
| `/auth/google/complete` | `web:80` |
| `/auth/github/start`、`/callback`、`/exchange` | `oauth-uat:8089` |
| `/auth/github/complete` | `web:80` |
| 其他 `/auth/*` | `api-gateway-uat:8080` |

`oauth-uat` 覆盖共享 configmap 的生产默认值：

```yaml
GOOGLE_REDIRECT_URL: https://uat.agtim.xyz/auth/google/callback
GOOGLE_COMPLETE_URL: https://uat.agtim.xyz/auth/google/complete
GITHUB_REDIRECT_URL: https://uat.agtim.xyz/auth/github/callback
GITHUB_COMPLETE_URL: https://uat.agtim.xyz/auth/github/complete
GOOGLE_FETCH_PROXY: ""
```

Seoul 集群可直连 Google OIDC，`GOOGLE_FETCH_PROXY` 必须为空。旧的
`cimd.agtim.xyz` 代理域名已无公网 DNS；配置后 `/auth/google/start` 会在
discovery 阶段 503（日志 `reason=oidc_discovery`，错误为
`lookup cimd.agtim.xyz ... no such host`）。

登录 code 只写入 UAT 当前 origin 的 localStorage；后端 session 在 Redis DB 1，
账号数据在 `uat` schema，不会写生产 session。

## 5. 验证

静态与单测：

```bash
npm --prefix web run test:run
npm --prefix web run build
npm --prefix web run lint
bash scripts/verify-static.sh
kubectl kustomize deploy/k8s >/dev/null
```

线上冒烟（不消耗 code）：

```bash
curl -sS -o /dev/null -w '%{http_code} %{redirect_url}\n' \
  https://uat.agtim.xyz/auth/google/start          # 302 accounts.google.com
curl -sS -o /dev/null -w '%{http_code}\n' \
  https://uat.agtim.xyz/auth/google/complete       # 200 text/html（web SPA）
curl -sS -o /dev/null -w '%{http_code}\n' -X POST \
  -H 'content-type: application/json' -d '{"code":"bogus"}' \
  https://uat.agtim.xyz/auth/google/exchange       # 401 application/json
```

真实浏览器：`/auth/google/start` → Google 选账号 → callback →
`complete?code=...` → exchange → 回到 `/`，`我的` 页显示 Google 邮箱与 UAT
“测试环境”标识；刷新后 session 仍有效。

## 6. 剩余风险

- UAT 与生产共用同一个 Google OAuth client（`GOOGLE_CLIENT_ID` 来自共享
  configmap），仅靠 redirect/complete URL 区分环境；建议后续给 UAT 单独 client。
- `GOOGLE_FETCH_SECRET` 仍以明文写在 `deploy/k8s/uat.yaml`（沿用现状）；
  建议迁到 `agents-im-secrets-uat` 并轮换。
- `oauth` 对未知 `/auth/google/*` 返回纯文本 404；本次只保证 `complete` 不再
  落到 oauth，未改动 oauth 的 fallback 行为。
