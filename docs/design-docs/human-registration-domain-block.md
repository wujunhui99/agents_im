# 人类账号注册邮箱域限制（issue #728）

状态：Implemented（issue #728）
范围：`service/identity/accountpolicy`（共享策略）、`service/identity/rpc/internal/user/logic/create_user_logic.go`（人类账号创建统一出口）、`service/identity/rpc/internal/auth/logic/register_logic.go` 与 `request_registration_email_code_logic.go`、`service/identity/oauth/internal/server/social.go`（Google/GitHub 首次建号分支）。

## 规则

- 禁止**新建人类账号**使用的邮箱域（精确匹配、大小写不敏感，先 trim/归一化；子域不匹配）：
  `agtsi.xyz`、`agenticim.xyz`、`agtim.io`、`agtrsi.xyz`。
- 只作用于账号创建：已存在账号（含这些域上的历史账号）的登录（管理员密码、邮箱验证码、
  Google/GitHub OAuth）仍然允许。
- 仅人类账号创建受约束；Agent 账号创建不受影响，管理后台 `CreateTestAccount`
  （`account_type=test`，非公开注册路径）不在本策略范围。
- 遗留邮箱域 `agtim.xyz` **不在**本次显式列表中，未阻断；是否纳入待产品确认。

## 执行点

| 路径 | 行为 |
| --- | --- |
| 邮箱密码注册 `auth-rpc Register` | 归一化邮箱后立即拒绝，返回 `INVALID_ARGUMENT`（`email domain is not allowed`），不消费验证码、不建号 |
| 注册验证码发送 `auth-rpc RequestRegistrationEmailCode` | 发码前拒绝，避免发送无法完成注册的验证码 |
| `user-rpc CreateUser`（人类账号） | 共享策略兜底，覆盖 Google/GitHub 首次登录建号及 #729 passwordless 等未来入口，返回 `INVALID_ARGUMENT` |
| Google/GitHub 首次 OAuth 建号 | 仅在没有已绑定 identity、没有同邮箱人类账号、准备 `CreateUser` 前检查；拒绝时回调错误码 `email_domain_blocked` |

邮箱验证码登录（`LoginWithEmailCode`）要求已有账号，不会自动建号；未注册的受限域地址仍返回统一的 `UNAUTHENTICATED`。

共享策略 API（`service/identity/accountpolicy`）：

- `IsBlockedHumanRegistrationEmail(email) bool`
- `ValidateHumanRegistrationEmail(email) error`

## 客户端

- 不依赖客户端校验；所有入口均由服务端拒绝。
- Google/GitHub 完成页当前未映射 `email_domain_blocked` 文案，会落到默认 OAuth 错误文案；
  web/OAuth UI 的专门提示由 #730 按需补齐。
