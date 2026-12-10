# 朋友动态（Moments）

状态：MVP（仅 UAT）

产品名统一为「朋友动态」，不在用户可见文案里使用其它产品名。`moments` 只作为代码、表名与路由的内部名。

## 业务目标

在 IM 里提供类似「朋友动态」的轻社交能力：用户发布文字/图片，好友在动态流里看到并点赞、评论。MVP 只做单页动态流，不做实时推送、通知、@、转发与话题。

## 范围（MVP）

- 入口：底部「发现」Tab → 「朋友动态」（整页路由 `/discover/moments`），不放在「我的」页。
- 动态流：本人 + 好友的动态，按时间倒序，keyset 分页（加载更多）。
- 顶部展示当前用户头像/昵称（现有 `profiles` 资料；**没有封面图字段**，MVP 不显示封面）。
- 发布：文字（≤2000 字）、最多 9 张图片、可见范围 公开 / 仅朋友 / 仅自己；发布后回到动态流。
- 动态卡片：作者头像/昵称/时间、文字、1/2/3/4/9 图网格、点赞/取消点赞、评论列表 + 发表评论、自己的动态显示删除入口。
- 不做：实时推送、消息通知、点赞人列表、评论删除、图片评论、转发。

## 权限（后端强制）

`moments.visibility`：

| 值 | 含义 | 谁能看 |
| --- | --- | --- |
| `public` (1) | 公开 | 任何已登录账号 |
| `friends` (2，默认) | 仅朋友 | 作者 + accepted 好友 |
| `private` (3) | 仅自己 | 只有作者 |

- 动态流只返回「本人 + accepted 好友」的动态：好友的 `private` 不进入流；非好友的 `public` 也不进入好友流（流是好友关系驱动，而非全站发现）。
- 单条读取 / 点赞 / 评论：不可见统一返回 `NOT_FOUND`，不泄漏动态是否存在。
- 删除：仅作者；非作者返回 `NOT_FOUND`。
- 发布图片必须属于发布者本人、已 `ready`、用途为图片（当前复用 `message_image` 上传用途）。归属校验在 BFF 层调用 media RPC 完成，避免把他人媒体挂到自己的动态上绕过下载授权。
- 图片展示 URL 由 BFF 批量调用 media-rpc `GetDownloadURLs` 签发；动态可见性先由 social-rpc 判定，再签发。

好友关系复用现有 `friendships`（accepted，双向行），两个方向都读，兼容历史不对称数据。

## API（api-gateway BFF，JWT + DeviceAuth）

浏览器 SPA 使用 `/moments` 深链；客户端 API 全部在 `/api/moments` 下，前端刷新时
ingress 把 `/moments` 交给 web、把 `/api/moments` 交给 api-gateway，避免刷新落到
API 返回 401 JSON。

| Method | Path | 说明 |
| --- | --- | --- |
| GET | `/api/moments?cursor=&limit=` | 动态流，默认 20，最大 50；返回 `moments/next_cursor/has_more` |
| POST | `/api/moments` | 发布：`{content, visibility, media_ids[]}` |
| GET | `/api/moments/:moment_id` | 单条动态（含评论） |
| DELETE | `/api/moments/:moment_id` | 软删自己的动态 |
| POST | `/api/moments/:moment_id/likes` | 点赞（幂等） |
| DELETE | `/api/moments/:moment_id/likes` | 取消点赞（幂等） |
| POST | `/api/moments/:moment_id/comments` | 评论 `{content}` |

响应统一 `{code, message, data}`；ID 对外使用 `mom_` / `mcm_` / `hum_` / `med_` 公共 ID，内部 snowflake/bigint 不出服务边界。

## 分层

- `social-rpc` 新增 `moments.v1.Moments`（与 friends/groups/org 同进程、同端口 9092）：
  - 数据 + 可见性判定；跨域事实（用户资料、媒体元数据）不在此调用。
  - pb 与仓库同仓：`service/social/rpc/proto/moments/v1/moments.proto` → `service/social/rpc/momentspb/`（生成命令见同目录 README）。
- `api-gateway` 新增 `moments` 域 BFF：聚合 identity-rpc（作者/评论者昵称头像）与 resource-rpc（图片 presigned URL、发布前归属校验），输出 snake_case DTO。

## 数据模型（`db/migrations/040_moments.sql`）

只新增 4 张表，不改既有表：

- `moments`：`id` 内部主键、`public_id`（`mom_`）、`author_id`、`content`、`visibility`、时间戳、`deleted_at` 软删。
- `moment_media`：`moment_id` + `media_id` + `position`（0..8），唯一 `(moment_id, position)`。
- `moment_likes`：唯一 `(moment_id, account_id)`，点赞幂等；取消点赞物理删除。
- `moment_comments`：`public_id`（`mcm_`）、`moment_id`、`author_id`、`content`（1..500）、软删。
- 点赞/评论计数不落冗余列，读时 `count(*)` + 批量聚合，避免并发写计数漂移。

公共 ID 前缀在 `pkg/publicid` 注册：`mom`、`mcm`。

## 前端

- 路由：`/moments`（兼容 `/discover/moments`）是与 `/feedback`、`/me/credit` 相同的整页路由；API 在 `/api/moments` 下，ingress 的 exact `/moments` 落到 web，刷新仍返回 SPA。发现页入口可点，其余 3 个入口保持「即将上线」禁用。
- 复用：`Card`/`Avatar`/`Button`/`SelectField`、`uploadFileToMedia`（媒体上传编排）、设计 tokens；不引入新 UI 框架。
- i18n：`moments.*` 中英文键；中文 UI 只出现「朋友动态」。
- 响应式：1440 与 390 均验证；390 下单列、图片网格不溢出、底部安全区留白。

## 测试

```bash
# 后端单测（moments logic + BFF 聚合）
go test ./service/social/rpc/internal/moments/... ./service/api-gateway/internal/http/moments/... ./pkg/publicid/...

# 后端集成（临时 schema，执行 040 迁移，不写既有表；需要 DATABASE_URL）
go test -tags integration ./service/social/rpc/internal/moments/model -run TestMomentsModelIntegration -count=1

# 路由表契约（含新增 7 条 /moments 路由）
go test ./service/api-gateway/...

# Web
cd web && npm ci && npm run test:run && npm run lint && npm run build
```

## UAT 部署（只动 UAT）

1. 迁移：UAT 库没有 `schema_migrations` 台账，**不要**整包重放；直接单事务执行 040：
   ```bash
   ssh agents-im 'kubectl -n agents-im exec -i postgres-0 -- \
     psql -U agents_im_uat -d agents_im -v ON_ERROR_STOP=1 -1 -f -' \
     < db/migrations/040_moments.sql
   ```
2. 路由 ConfigMap：生产与 UAT 原本共用 `agents-im-routes`，直接改会让未升级的生产二进制在下次重启时因未知路由启动失败。UAT 使用独立 `agents-im-routes-uat`：
   ```bash
   kubectl -n agents-im create configmap agents-im-routes-uat \
     --from-file=routes.yaml=deploy/k8s/routes.yaml --dry-run=client -o yaml | kubectl apply -f -
   ```
   `deploy/k8s/uat.yaml` 的 `api-gateway-uat` 已指向该 ConfigMap。
3. 配置：`agents-im-etc-uat` 的 `api-gateway.yaml` 增加 `Moments` 段（MomentsRPC→social-rpc-uat:9092、UserRPC→identity-rpc-uat:9090、ResourceRPC→resource-rpc-uat:9096）。
4. Ingress：`agents-im-uat` 增加 `/moments` Exact → `web-uat:80`（SPA 深链）与 `/api/moments` Prefix → `api-gateway-uat:8080`。
5. 镜像：构建并推送 `social-rpc`、`api-gateway`、`web`，逐个 `kubectl set image deploy/<svc>-uat` + `rollout status`（单节点，一次一个）。
6. 生产：本分支不合入、不部署生产；生产的 `agents-im-routes` 保持旧表，直到与新版 api-gateway 同一次发布一起升级。

## 回滚

```bash
# 1) 先回滚镜像（避免旧前端/网关打到已删除的表）
kubectl -n agents-im set image deploy/api-gateway-uat api-gateway=<previous-tag>
kubectl -n agents-im set image deploy/social-rpc-uat social-rpc=<previous-tag>
kubectl -n agents-im set image deploy/web-uat web=<previous-tag>
kubectl -n agents-im rollout status deploy/api-gateway-uat --timeout=180s
kubectl -n agents-im rollout status deploy/social-rpc-uat --timeout=180s

# 2) 迁移可回滚（只删 040 新增对象；动态数据会丢失，其它表不受影响）
ssh agents-im 'kubectl -n agents-im exec -i postgres-0 -- psql -U agents_im_uat -d agents_im -v ON_ERROR_STOP=1 -1 -c "
  drop table if exists moment_comments;
  drop table if exists moment_likes;
  drop table if exists moment_media;
  drop table if exists moments;"'

# 3) 路由/配置回滚
kubectl -n agents-im delete configmap agents-im-routes-uat --ignore-not-found
kubectl -n agents-im patch deploy api-gateway-uat --type=json \
  -p='[{"op":"replace","path":"/spec/template/spec/volumes/1/configMap/name","value":"agents-im-routes"}]'
```

## 未完成 / 风险

- 图片用途复用 `message_image`（未新增 `moment_image` purpose）；若后续媒体保留策略按 purpose 清理，需要迁移用途或加引用计数。
- 动态列表每次读取都会重新批量签发图片 URL（1 小时有效），图片多时 media-rpc 压力线性增长；P1 可加客户端缓存或在 BFF 侧做短期缓存。
- 未做实时推送/通知，好友需刷新动态流才能看到新内容。
- 没有封面图资料字段，顶部只展示头像/昵称。
- `public` 动态目前只影响「有链接时能否看到」，不会进入非好友的动态流（产品定义：流由好友关系驱动）。
- UAT 与生产共用 PostgreSQL 实例与 `agents-im-routes` 的历史问题已在 UAT 用独立 ConfigMap 隔离；生产合并前需要同步升级 api-gateway 与路由表。
