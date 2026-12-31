# 生产冒烟固定账户与流程

适用场景：需要在生产环境做端到端冒烟（注册态账户已就绪），验证好友/消息/ACK/seq/落库/push 链路时读取本文。

> 更新（#729 / 管理员密码登录）：普通用户的人类密码登录已移除，`POST /auth/login` 与 `POST /auth/password` 不再存在；`POST /admin/test-accounts` 也不再生成/重置密码。
>
> - 管理员可使用 k8s secret `agents-im-secrets` 的 `ADMIN_BOOTSTRAP_EMAIL` + `ADMIN_BOOTSTRAP_PASSWORD` 通过 `POST /auth/login/admin-password` 获取 JWT；更新该密码 secret 并重启 api-gateway 即轮换。也可用只读的 `ADMIN_BOOTSTRAP_EMAIL` 对应真实邮箱通过 `POST /auth/login/email-code` → `POST /auth/login/with-email-code` 获取 JWT。
> - prod 冒烟的固定 test 账户 `smokeb3a1@test.local` / `smokeb3a2@test.local`（accountId `323499294365372416` / `323499427278671872`）使用合成域名，无法收信，因此无法再用密码或邮箱验证码登录；它们仅保留为历史数据种子。冒烟请改用显式**真实邮箱**创建/维护的测试账号（管理员 `POST /admin/test-accounts {"email":"<real-mailbox>"}`），由邮箱持有者读取验证码后通过邮箱验证码登录；或在受控测试环境中由内部工具签发会话。默认不存在通用 test 密码登录端点；唯一例外是 #796 默认关闭、仅评审窗口启用的 `/auth/login/reviewer`（仅 `REVIEW_LOGIN_EMAIL` 指定的既有 `account_type=test` 账号）；管理员密码入口仍仅限 admin 的 `/auth/login/admin-password`。
>
> 以下标准流程仍适用于上述方式获得 JWT 之后的好友/消息链路验证：

标准流程（每次按此顺序，结束时清理好友关系）：

1. smokeb3a1 → `POST /friends` 加 smokeb3a2，smokeb3a2 → `POST /friends/requests/:user_id/accept` 接受；
2. smokeb3a1 → `POST /messages`（single chat）发消息，按任务验证 ACK/seq/落库/push；
3. smokeb3a1 → `DELETE /friends/:user_id` 删除好友收尾。

入口域名：`/auth/*`、`/admin/test-accounts` 走 `ms.agenticim.xyz`；`/messages`、`/conversations/*`、`/friends/*` 走 `agenticim.xyz`（ms 域名的 `/` 落到 web 静态服务，POST 会被 nginx 405）。集群访问方式见 [`deploy/README.md`](../../deploy/README.md)。
