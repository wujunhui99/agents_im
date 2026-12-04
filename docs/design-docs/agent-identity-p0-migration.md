# Agent 身份 P0 迁移说明与回滚

> 关联：`docs/design-docs/agent-identity-and-mcp.md`、issue #704
> 迁移文件：`db/migrations/032_agent_identity.sql`
> 应用侧：identity-rpc / api-gateway / web

## 1. 迁移做了什么

| 变更 | 说明 |
|---|---|
| 删除 `accounts_email_normalized_uniq` | 旧的全局邮箱唯一索引，阻止同一邮箱的人类/Agent 并存 |
| 新建 `accounts_account_type_email_uniq` | `unique((case when account_type = 2 then 'agent' else 'human' end), email_normalized) where email_normalized <> ''` |
| 新增 `agent_profiles` | `account_id` PK/FK，`description`、`capabilities jsonb`、`model`、`metadata jsonb` |
| 新增 `agent_credentials` | `client_id` PK、`account_id` FK、`secret_hash`（bcrypt）、`secret_algo`、`scopes`、`revoked_at`；一个 Agent 最多一条未撤销凭证 |

### 为什么索引是表达式而不是原始 account_type

`accounts.account_type` 的既有语义是**角色**，不是 logical kind：

| 值 | 语义 | logical kind |
|---|---|---|
| 0 | admin | human |
| 1 | user | human |
| 2 | agent | agent |
| 3 | test | human |

如果直接在 `(account_type, email_normalized)` 上建唯一索引，同一邮箱仍可同时存在
admin、user、test 三个人类账号，违背「1 个人类 + 1 个 Agent」。迁移用
`case when account_type = 2 then 'agent' else 'human' end` 把人类角色归并后建唯一索引；
**不新增列、不回写存量行、不改变任何 account_type**。Go 侧对应
`pkg/model.AccountKindForDB`，两边必须保持一致。

## 2. 上线前检查

1. 确认迁移 030 已应用（全局唯一索引存在）。
2. 迁移内置查重：如果同一 logical kind 内已经出现重复邮箱（只有手工绕过旧索引才可能），
   `032` 会在事务内 `RAISE EXCEPTION` 并整体回滚。先修复重复行再重跑。
3. `032` 的 DDL 都是 `if exists / if not exists`：可重复执行；
   `psql -1` 保证单文件事务，失败不会留下半成品。
4. 索引构建会短暂阻塞 `accounts` 写入（普通 `CREATE UNIQUE INDEX`，非 CONCURRENTLY）。
   当前 accounts 量级为万级以下；若未来上百万行，改为 `CREATE INDEX CONCURRENTLY`
   的独立迁移步骤（需脱离事务）。

## 3. 回滚

应用回退到不支持 `account_kind`/Agent 的版本前，必须先清理同邮箱 Agent，否则全局唯一
索引无法建立。推荐顺序：

```sql
-- 1. 删除所有 Agent 账号及其级联数据（agent_profiles / agent_credentials 会级联）。
--    先列出候选，确认后再执行：
select account_id, public_id, email_normalized
from accounts
where account_type = 2;

delete from agent_credentials;
delete from agent_profiles;
delete from auth_credentials where account_id in (select account_id from accounts where account_type = 2);
delete from profiles where account_id in (select account_id from accounts where account_type = 2);
delete from accounts where account_type = 2;

-- 2. 恢复旧的全局邮箱唯一索引。
drop index if exists accounts_account_type_email_uniq;
create unique index if not exists accounts_email_normalized_uniq
  on accounts (email_normalized)
  where email_normalized <> '';

-- 3. 删除 P0 新增表（可选；表为空时无数据损失）。
drop table if exists agent_credentials;
drop table if exists agent_profiles;
```

回滚 App 后：

- 人类 `/auth/*`、JWT（无 `typ` 按 human）、旧 `GetUserByEmail`/`ExistsByEmail` 行为不变；
- Agent 账号不能再登录（登录路径回到单类型查询），MCP client 凭证不可用；
- 已签发的 Agent token（`typ=agent`）在过期前仍可被解析，但业务侧没有 Agent 能力入口。

## 4. 数据兼容

- `account_type` 的 0/1/2/3 语义未改，存量行原值保留；迁移不执行
  `update accounts set account_type = ...`。
- 同一邮箱的人类与 Agent 是两个独立 `account_id`，各自有 `profiles`；
  Agent 另有 `agent_profiles`。
- `agent_credentials.client_id` 复用 Agent 的 `agt_` public_id，与后续 OAuth token
  的 `client_id` 对齐；`secret` 明文只在注册/轮换响应中出现一次，DB 只存 bcrypt 哈希。
- `auth_email_verification_tokens` 未加列：用 `purpose` 区分人类注册(1)、
  Agent 注册(2)、Agent 重置密码(3)，同一邮箱的人类/Agent 验证码互不影响。
