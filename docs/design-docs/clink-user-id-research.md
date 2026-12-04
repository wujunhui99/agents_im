# clink 用户 / 客户 ID 调研

> 状态：调研稿（issue #704），只记录事实、推断与建议，不包含任何代码改动。
> 调研日期：2026-12-02
> 调研对象：`/Users/junhui/code/clink`（重点 `clink-wallet`）
> 方法：只读代码、SQL、迁移脚本和设计文档；未启动服务、未连接数据库、未执行迁移。所有“唯一索引是否存在”的结论都区分了「仓库有 DDL」和「只能从代码推断」。

## 0. 基线与环境说明

### 0.1 clink 是“工作区”，不是单一仓库

`/Users/junhui/code/clink` 本身是一个 git 仓库（`clink_harness`，`main@5882613`），但其 `.gitignore` 第一行是 `/*`，因此目录下有 42 个**各自独立的 git clone，不是 submodule**（其余是工作区文件/非 git 目录）。`clink-wallet` 是其中一个独立仓库：

```text
/Users/junhui/code/clink/
├── .git/                  # clink_harness，只跟踪自身文件
├── .gitignore             # /*
├── clink-wallet/          # 独立 git 仓库（本文重点）
├── clink-cwallet/         # 独立仓库，C 端前台编排
├── clink-platform/        # 独立仓库，平台/商户/用户主数据
├── clink-auth/            # 独立仓库，登录/令牌
├── clinkpay/              # 独立仓库，二方契约 + common
└── ...                    # 其余 37 个仓库
```

`clink-wallet` 的当前工作树停在旧分支 `wujh-agent-customer-atomic-0713@a8942c2`（2026-07-20），落后于 `origin/main@0d6c779`（2026-12-01）。为了让结论反映“当前代码”，**本文 clink-wallet 的事实以 `origin/main` 快照为准**（只读导出到 `/tmp/clink-wallet-main`，未修改 clink）；其他仓库用当前工作树（均在 `main`/`uat`）。

### 0.2 引用基线

| 仓库 | 分支 / 工作树 | commit | 说明 |
| --- | --- | --- | --- |
| `clink-wallet` | `origin/main`（工作树分支落后） | `0d6c779` 2026-12-01 | 本文 wallet 行号按该 commit |
| `clink-platform` | `main` | `3a8cad2e` 2026-10-10 | 平台用户、租户、商户 |
| `clink-auth` | `main` | `d3bc6317` 2026-10-09 | 登录、客户门户入口 |
| `clink-cwallet` | `uat` | `150277721` 2026-11-28 | C 端前台、OAuth、Passkey |
| `clinkpay` | `origin/main`（工作树分支落后） | `f6eff1a` 2026-11-30 | Leaf 客户端、二方契约 |
| `clink-payment` | `main` | `10e9c6f8` 2026-09-24 | 支付交易 ID / 幂等参考 |
| `agents-im` | `refactor/claude/issue-704-clink-user-research` | `30a999d8` 2026-12-02 | 对比对象（本文所在 worktree） |

### 0.3 一个必须先说清楚的前提

**clink 没有“一个用户表”。** 它至少有三套并行身份，而且 `clink-wallet` 完全不引用 `sys_user`：

| 身份 | 表 | 对外 ID | 使用方 | 登录方式 |
| --- | --- | --- | --- | --- |
| 平台/商户操作员 | `sys_user` | `usr_...` | 商户后台、平台后台 | email + password + 可选 TOTP |
| 商户维度的客户 | `clink_customer` | `cus_...` | 普通商户 API / 客户门户 | 无密码；门户 magic link |
| 全局 C 端客户 | `clink_agent_customer`（原 `clink_cwallet_customer`） | `ccus_...` | agent / cwallet / 客户门户 | email magic link、Google OAuth、Passkey |

`clink-wallet` 里搜不到 `sys_user`、`user_id` 的任何引用（`src/main` 全量 grep 为空）。对 wallet 来说，“用户”就是 `customer`。

---

## 1. 结论摘要

1. **三套身份、三套 ID 前缀**：`sys_user.user_id = usr_...`、`clink_customer.customer_id = cus_...`、`clink_agent_customer.customer_id = ccus_...`。三者都是“前缀 + `_` + base36(雪花)”（`clinkpay/clink-common/clink-common-leaf/src/main/java/com/clink/common/leaf/constants/LeafPrefixConstant.java:17-19,124`），不是 UUID/ULID。
2. **`ccus_` 看起来不透明，实际可解码**：它由 41 位毫秒时间戳 + 10 位 worker + 12 位序列号组成（epoch 2010-11-04），base36 编码。样本 `ccus_fvqwscwm1qzs` 可还原出 `2026-08-20T11:24:19Z`；`cus_e9x58qmqdliu` 可还原出 `2025-01-14T01:20:55Z`。因此它**不具备防枚举/防时间泄露的“不透明”属性**，只是命名空间前缀。
3. **内部主键与对外 ID 分离**：三张表都有 `id bigint` 代理主键（MyBatis-Plus `@TableId("id")`），对外/业务查询用 `varchar` 的 `user_id`/`customer_id`。没有 `public_id`/映射表，查询直接按业务 ID 列做，`id` 基本只用于排序和 ORM 主键。
4. **email 唯一性存在三套互相矛盾的做法**：`sys_user` 生产库有全局 `unq_email`（代码注释），但代码不做 lowercase；`clink_customer` 在仓库里没有任何 email 唯一 DDL、email 可改、同 email 可多客户（多处 `limit 1`）；`clink_agent_customer` 才做了 `trim + lowercase` 归一化，并按 `(agent_tenant_id, agent_id, active_email_hash)` 建唯一键。
5. **wallet 只是支付工具库，账号治理也很弱**：没有 balance/ledger 表，一个 customer 对应 N 张支付工具/N 个渠道 token，余额与流水在独立 ledger/credit 服务（`acc_`/`acctx_`/`fi_`、`cacct_`/`ctx_`）。账号不可合并、删除是软删；Google OAuth 只按 verified email 映射，不存 provider `sub`，Passkey 是 `credential_id -> customer_id`——邮箱一变/OAuth 侧邮箱被改，身份就可能漂移。

---

## 2. 用户 ID 逐题回答

### 2.1 用户唯一 ID 是什么（类型 / 生成方式 / 主键）

#### 2.1.1 `sys_user`：平台/商户操作员

**实体**（`clink-platform/src/main/java/com/clink/platform/domain/SysUser.java`）：

```java
@TableName("sys_user")
public class SysUser extends TenantEntity {
    @TableId(value = "id")
    private Long id;              // L25-26：内部 bigint 主键
    private String userId;        // L31：业务 ID，usr_...
    private String userName;      // L36：用户账号
    private String email;         // L51
    private String phonenumber;   // L56
    @TableLogic
    private String delFlag;       // L82：0 存在 / 2 删除
}
```

**生成方式**：`SysUserBo.userId` / `SysUserInsertBo.userId` 上是 `@LeafSnowFlakeId(prefix = LeafPrefixConstant.USER)`：

```java
// clink-platform/.../domain/bo/SysUserBo.java:33-34
@LeafSnowFlakeId(prefix = LeafPrefixConstant.USER)
private String userId;
```

`USER = "usr"`（`clinkpay/.../LeafPrefixConstant.java:19`）。自助注册里也会显式生成：

```java
// clink-platform/.../SelfMerchantRegisterServiceImpl.java:117
register.setUserId(generateId(LeafPrefixConstant.USER));
...
// :487-489
private String generateId(String prefix) {
    return prefix + "_" + new BigInteger(leafSnowFlakeIdService.getId(prefix)).toString(Constants.SNOWFLAKE_ID_NUMBER);
}
```

`Constants.SNOWFLAKE_ID_NUMBER = 36`（`clinkpay/.../Constants.java:74`），即 base36 小写。

**主键/唯一索引**：

- 实体声明 `@TableId(value = "id")`，MyBatis-Plus 认为 `id` 是主键。
- 但业务代码**全部按 `user_id` 查**：`selectUserByUserId`、`getUserInfoByEmail` 之后的 `buildLoginUser`、`sys_user_role_merchant` 关联等（`SysUserServiceImpl.java:190-220`、`RemoteUserServiceImpl.java:302-324`）。`id` 在业务代码中几乎没有被读取。
- 生产库存在 `unq_email` 唯一键，见代码注释：

```java
// clink-platform/.../UatProdSyncPublishServiceImpl.java:177
// 无 userId/email 的用户跳过：email 是登录身份且 prod sys_user 有 unq_email 唯一键（空串无法多行），
```

- `user_id` 本身的唯一索引/主键定义**不在仓库 DDL 中**（见 §8 未验证项）。

**内部 `id` 的生成**：`clinkpay/clink-common/clink-common-mybatis/src/main/resources/common-mybatis.yml:26` 设置 `idType: ASSIGN_ID`，即 MyBatis-Plus 全局默认雪花。实体没有显式 `IdType.AUTO`，所以 `id` 正常由应用生成雪花（不是 DB 自增），但基础 DDL 不在仓库，无法 100% 排除列上还有 `AUTO_INCREMENT` 兜底。

> 结论：`sys_user` 是“双 ID”模式——内部 `id bigint`（雪花，基本不用）+ 外部/业务 `user_id varchar(usr_...)`（JWT、查询、关联都用它）。

#### 2.1.2 `clink_customer`：商户维度客户

**实体**（`clink-wallet/src/main/java/com/clink/wallet/domain/Customer.java`）：

```java
@TableName("clink_customer")
public class Customer {
    @TableId(value = "id")
    private Long id;                 // L38-41：注释写“自增主键”
    private String customerId;       // L46：cus_...
    private String tenantId;         // L51
    private String merchantId;       // L56
    private String email;            // 加密
    private String emailHash;        // L71
    private String referenceCustomerId; // L76：商户侧客户引用 ID
    private String phoneNumber;      // L81
    private Integer isDeleted;       // L138
}
```

**生成方式**：`CustomerBo.customerId` 上是 `@LeafSnowFlakeId(prefix = LeafPrefixConstant.CUSTOMER)`：

```java
// clinkpay/clink-api/clink-api-wallet/.../bo/CustomerBo.java:34-35
@LeafSnowFlakeId(prefix = LeafPrefixConstant.CUSTOMER)
private String customerId;
```

`CUSTOMER = "cus"`（`LeafPrefixConstant.java:17`）。测试数据也印证了格式：`clink-wallet/src/test/resources/test-data/customer/request/info-request.json:2` 是 `cus_eiy44mvtmfds`。

**主键/唯一索引**：

- 实体 `@TableId("id")`；`id` 注释是“自增主键”，但全局 `idType: ASSIGN_ID` 会让 MP 在 insert 时写入应用雪花。迁移路径甚至显式把 `id` 设为 Leaf 雪花：

```java
// clink-wallet/.../CustomerServiceImpl.java:858-876
if (existing != null) {
    customer.setId(existing.getId());
} else {
    customer.setId(Long.parseLong(leafSnowFlakeIdService.getId("customer_id")));
}
```

- `customer_id` 的唯一索引在仓库里**找不到 CREATE TABLE**；只能确认代码按 `customer_id` 直接查（`queryClinkCustomerById`），并假定唯一。
- 已知的唯一索引是后加的“商户侧引用 ID”唯一键：

```sql
-- clink-wallet 历史 commit 25159e8f 删除的文件 sql/add_reference_customer_id_to_clink_customer.sql
ALTER TABLE `clink_customer`
    ADD COLUMN `reference_customer_id` varchar(255) DEFAULT NULL COMMENT '商户侧客户引用ID' AFTER `email_hash`;

CREATE UNIQUE INDEX `uk_merchant_reference_customer_id_is_deleted`
    ON `clink_customer` (`merchant_id`, `reference_customer_id`, `is_deleted`);
```

> 结论：`clink_customer` 是“内部 `id`（雪花/自增语义混乱）+ 业务 `cus_...`”模式；`customer_id` 的唯一性只能从代码假定，DDL 未入库。`reference_customer_id` 是商户自己的用户 ID，按 `(merchant_id, reference_customer_id, is_deleted)` 唯一。

#### 2.1.3 `clink_agent_customer`：全局 C 端客户（`ccus_`）

**实体**（`clink-wallet/.../domain/entity/AgentCustomer.java`，注释明确“迁移自 clink-cwallet，由 wallet 统一管理”）：

```java
@TableName("clink_agent_customer")
public class AgentCustomer {
    @TableId(value = "id")
    private Long id;               // L35
    private String customerId;     // L37：ccus_...
    private String email;          // KMS 加密
    private String emailHash;      // L44
    private String agentTenantId;  // L58：agent 平台租户/登录域
    private String agentId;        // L63：空串 = 该租户默认 agent
    private Integer status;        // 1 活跃 / 0 冻结
    @TableLogic
    private Integer isDeleted;
}
```

**生成方式**：不走注解（`AgentCWalletServiceImpl` 在 `dubbo` 包，不在 `@LeafSnowFlakeId` 切面 `com.clink..service.*.insert*/create*` 的切点内），而是显式生成：

```java
// clink-wallet/.../AgentCWalletServiceImpl.java:1575-1577
private String generateId(String prefix) {
    return prefix + "_" + new BigInteger(leafSnowFlakeIdService.getId("")).toString(Constants.SNOWFLAKE_ID_NUMBER);
}
```

调用处：`getOrCreateAgentCustomerByVerifiedEmail` 第 251 行、bootstrap 第 184 行、API key id 第 1584 行。

**主键/唯一索引（DDL 明确的那部分）**：

```sql
-- clink-wallet/sql/20261118_agent_customer_tenant_agent_isolation.sql:1-30
-- 账户身份 = (agent_tenant_id, agent_id, email_hash)
ALTER TABLE clink_agent_customer
  ADD COLUMN agent_tenant_id varchar(64) NOT NULL DEFAULT 'platform' COMMENT 'agent 平台租户；存量=platform',
  ADD COLUMN agent_id varchar(64) NOT NULL DEFAULT '' COMMENT '账户主体 agent；空串=该租户默认 agent',
  ALGORITHM=INSTANT;

ALTER TABLE clink_agent_customer
  DROP INDEX uk_agent_customer_active_email_hash,
  ADD UNIQUE KEY uk_agent_tenant_agent_email (agent_tenant_id, agent_id, active_email_hash),
  ALGORITHM=INPLACE, LOCK=NONE;
```

这段脚本同时暴露了几个关键事实：

- `active_email_hash` 是**生成列**（脚本只引用，原始生成列 DDL 未入库），名字暗示 `is_deleted = 0 ? email_hash : NULL`。这样软删后邮箱可以再次注册。
- 脚本注释显示 Test 环境曾存在单列 `uk_agent_customer_active_email_hash (active_email_hash)`，2026-11-18 改成三元组；UAT/生产是否曾有/已执行该索引，需要 `SHOW INDEX` 确认。
- 脚本注明“手工执行，本仓库不接 Flyway”，所以**仓库里有脚本 ≠ 环境里已执行**。

`ccus_` 的完整/历史 DDL 可参考同源表 `clink_cwallet_customer`：

```sql
-- clink-cwallet/sql/clink_cwallet_customer.sql:19-47
`id` bigint NOT NULL AUTO_INCREMENT COMMENT '自增主键',
`customer_id` varchar(64) NOT NULL COMMENT '全局客户ID',
`email` varchar(255) DEFAULT NULL COMMENT '邮箱(加密)',
`email_hash` varchar(255) DEFAULT NULL COMMENT '邮箱hash',
...
PRIMARY KEY (`id`),
UNIQUE KEY `uk_tenant_customer` (`tenant_id`, `customer_id`),
KEY `idx_email_hash` (`email_hash`)
```

> 结论：`ccus_` 是 `varchar(64)` 的业务键；普通索引/唯一索引在 `clink_agent_customer` 上按“租户 + agent + 活跃邮箱”设计，`customer_id` 自身的唯一键未在仓库 DDL 中出现。

### 2.2 用户系统的唯一标识

#### 2.2.1 email

| 系统 | 是否唯一 | 大小写归一化 | 证据 |
| --- | --- | --- | --- |
| `sys_user` | 生产库有名为 `unq_email` 的唯一键（代码注释；是否单列未验证） | **代码不 lowercase**，直接 `eq(email, ?)`；是否大小写敏感取决于列 collation（DDL 未入库） | `UatProdSyncPublishServiceImpl.java:177`、`SysUserServiceImpl.java:291-298`、`RemoteUserServiceImpl.java:181-191` |
| `clink_customer` | **仓库内没有任何 DDL 声明 email 唯一**；代码多处 `limit 1`，按“可重复”处理 | `email_hash` 是对**原始 email** 做 KMS hash，大小写敏感；设计文档明确这是问题 | `CustomerServiceImpl.java:1626-1634`、`:213-241`、`docs/customer-email-hash-case-insensitive-design.md:26` |
| `clink_agent_customer` | **有**：`(agent_tenant_id, agent_id, active_email_hash)` 唯一（2026-11-18 起） | 写入前 `trim + lowercase(Locale.ROOT)`；历史数据可能仍是 raw hash | `AgentCWalletServiceImpl.java:1390-1393`、`sql/20261118...:30`、设计文档 `:48` |
| `clink_cwallet_customer` | **没有** email 唯一，只有 `idx_email_hash` 普通索引 | 取决于 cwallet 的 `CryptoHelper#getEmailHash`（文档称未 lowercase） | `clink-cwallet/sql/clink_cwallet_customer.sql:44-46` |

关键代码：

```java
// clink-wallet/.../AgentCWalletServiceImpl.java:1390-1393
private String normalizeEmail(String email) {
    return Optional.ofNullable(StrUtil.trimToNull(email))
            .map(value -> value.toLowerCase(Locale.ROOT))
            .orElse(null);
}
```

```java
// clink-wallet/.../CustomerServiceImpl.java:1626-1634
private String getEmailHash(String email, String hashKeyName) {
    CalculateHashRequestBo calculateHashRequestBo = new CalculateHashRequestBo();
    calculateHashRequestBo.setConsumerName(serviceName);
    calculateHashRequestBo.setKeyName(hashKeyName);
    calculateHashRequestBo.setUseCase(CalculateHashUseCaseEnum.CUSTOMER_EMAIL.getValue());
    calculateHashRequestBo.setInputValue(email);   // 原始 email，未 trim / 未 lowercase
    return kmsDataKeyPairManager.getHashValue(calculateHashRequestBo);
}
```

`clink_customer` 的重复容忍非常明确：

```java
// clink-wallet/.../CustomerServiceImpl.java:227-232
Customer customer = TenantHelper.ignoreTenant(() -> customerMapper.selectOne(new LambdaQueryWrapper<Customer>()
        .eq(Customer::getEmailHash, emailHash)
        .eq(Customer::getMerchantId, merchantId)
        .eq(Customer::getIsDeleted, IsDeleteTypeEnum.NOT_DELETED.getCode())
        .orderByDesc(Customer::getCreateTime)
        .last("limit 1")));
```

以及 session 解析直接取列表第一个：

```java
// clink-wallet/.../CustomerServiceImpl.java:1284-1289
List<Customer> emailCustomers = queryCustomersByEmailForSession(bo.getEmail());
if (emailCustomers.isEmpty()) {
    return null;
}
return emailCustomers.get(0);
```

设计文档已经把问题写透：

> 当前客户邮箱的 `email_hash` 是大小写敏感的：同一个邮箱写成 `Alice@Example.com` 和 `alice@example.com`，会得到两个不同的 hash，进而可能被识别成两个客户。  
> ——`clink-wallet/docs/customer-email-hash-case-insensitive-design.md:26`

> agent 表当前只有普通索引 `idx_email_hash`，没有唯一索引；`TODO.md` 也记录了并发重复创建风险。`clink_customer` 表 DDL 不在本仓库中，需要在目标环境确认索引情况。  
> ——同上 `:48`

#### 2.2.2 username / identifier / handle

- `sys_user.user_name` 存在，但**不是用户可选的 handle**。插入时被强制设为 `user_id`：

```java
// clink-platform/.../SysUserServiceImpl.java:401-414
user.setOtpSecret(credentials.getKey());
user.setOtpUrl(otpAuthTotpURL);
user.setTenantId(tenantId);
user.setUserName(user.getUserId());   // userName = usr_xxx
...
boolean userInsertResult = userMapper.insert(user) > 0;
```

  登录也不是用 username，而是 email：`PasswordAuthStrategy` 只调 `getUserInfoByEmail(emailAccount)`（`:83`）。`getUserInfoByUsername` 仍存在，但没有登录路径使用它。

- `clink_customer` 没有 handle/username，只有：
  - `name`（展示名）
  - `reference_customer_id`（**商户侧的客户 ID**，可理解为外部 identifier）
- `clink_agent_customer` 没有 handle，只有 `name` 展示名。

所以 clink **没有“用户自选唯一 handle”这个产品概念**。`user_name` 只是历史字段/opaque mirror。

#### 2.2.3 手机号

- `sys_user.phonenumber` 有列，但**唯一校验在 2026-04-27 被注释掉**：

```java
// clink-platform/.../SysUserServiceImpl.java:253-260
/**
 * 校验手机号码是否唯一
 * 2026-04-27 暂时去掉校验
 */
public boolean checkPhoneUnique(SysUserBo user) {
    return true;
```

- 自助商户注册直接写死一个假手机号：

```java
// clink-platform/.../SelfMerchantRegisterServiceImpl.java:76,145
private static final String DEFAULT_PHONE = "1234512345";
...
userInsertBo.setPhonenumber(DEFAULT_PHONE);
```

- `clink_customer.phone_number` / `clink_agent_customer.phoneNumber` 只是资料字段，不参与登录、不做唯一。

**结论：手机号在 clink 不是身份标识，不能用来登录或去重。**

#### 2.2.4 第三方登录（OAuth）如何映射

clink 的 C 端 Google 登录（`clink-cwallet`）流程是：

```text
Google OAuth callback
  → GoogleIdentityProvider.exchange(...) 得到 identity
  → 只取 identity.email() 和 identity.name()（不保存 Google sub）
  → normalizeEmail(email)
  → wallet.getOrCreateAgentCustomerByVerifiedEmail(email, ...)
      → normalizeEmail + computeEmailHash
      → 按 (agentTenantId, agentId, emailHash) 查活跃客户
      → 命中则复用 ccus_；未命中则新建 ccus_
  → session.setCustomerId(customer.getCustomerId())
  → 签发浏览器 session（ccus_ 作为 subject）
```

代码证据：

```java
// clink-cwallet/.../application/service/GoogleLoginApplicationService.java:177
session.setEmail(normalizeEmail(identity.email()));
...
// :201-213
AgentCustomerGetOrCreateVo customer = session.getRegistrationClient() == null
        ? customers.getOrCreateByVerifiedEmail(session.getEmail(), session.getName(), "en-US", "oauth-google")
        : customers.getOrCreateByVerifiedEmail(...);
if (customer == null || optional(customer.getCustomerId()) == null) {
    throw GoogleLoginException.unavailable();
}
session.setCustomerId(customer.getCustomerId());
```

Google identity 只有 email/name，**没有 provider subject**：

```java
// clink-cwallet/.../application/port/GoogleIdentityProvider.java:9
record GoogleIdentity(String email, String name) { ... }
```

Passkey 是另一种情况：它把 WebAuthn `credential_id` 直接映射到 `customer_id`（DynamoDB，`PasskeyCredential` 的 partition key 是 credential_id，GSI 是 customer_id）：

```java
// clink-cwallet/.../domain/model/entity/PasskeyCredential.java:21-31
@DynamoDbPartitionKey
@DynamoDbAttribute("credential_id")
private String credentialId;

@DynamoDbSecondaryPartitionKey(indexNames = CUSTOMER_INDEX)
@DynamoDbAttribute("customer_id")
private String customerId;
```

**结论**：clink 的 OAuth 没有“第三方账号绑定表”，也没有 `(provider, subject)` 唯一键；身份等价于“verified email”。这是本文最值得 agents-im 警惕的反面案例。

### 2.3 认证与账号模型

#### 2.3.1 注册

平台侧唯一开放注册入口是“自助商户注册”（`clink-auth` → `clink-platform`）：

```java
// clink-platform/.../SelfMerchantRegisterServiceImpl.java:107-149
long emailCount = TenantHelper.ignoreTenant(() -> userMapper.selectCount(
        Wrappers.lambdaQuery(SysUser.class).eq(SysUser::getEmail, bo.getEmail())));
if (emailCount > 0) {
    throw PlatformException.buildException(PlatformErrorCode.FAIL_ADD_USER_EMAIL_EXIST);
}
...
register.setUserId(generateId(LeafPrefixConstant.USER));
register.setTenantId(generateId(LeafPrefixConstant.TENANT));
register.setMerchantId(generateId(LeafPrefixConstant.MERCHANT));
...
sysUserService.insertUserForAddTenant(userInsertBo);
String encodedPassword = BCrypt.hashpw(bo.getPassword());
```

要点：

- 邮箱查重是**全局**的（`ignoreTenant`），不是租户内。
- 密码用 **BCrypt**（sa-token 的 `BCrypt.hashpw`）。
- 一次注册同时建 `usr_`、`tnt_`、`mcht_` 三套 ID。
- 邮箱没有验证码校验（`SelfMerchantRegisterBo` 只校验格式/长度）；这与 agents-im 的注册验证码不同。

C 端客户没有“注册密码”流程：要么钱包/会话创建时按邮箱建 `cus_`/`ccus_`，要么 Google 登录按 verified email 建 `ccus_`。

#### 2.3.2 登录

平台用户（`clink-auth/.../PasswordAuthStrategy.java`）：

```java
// :83
loginUserAtomicReference.set(remoteUserService.getUserInfoByEmail(emailAccount));
...
// :107
loginService.checkLogin(LoginType.PASSWORD, user.getTenantId(), emailAccount,
        () -> !BCrypt.checkpw(password, user.getPassword()));
...
// :168
LoginHelper.login(loginUser, model);
```

- email + password
- 可选图形验证码 / Altcha
- 可选 TOTP（Google Authenticator），支持“记住设备”
- 登录态是 Sa-Token JWT（`clink-common-satoken` 的 `StpLogicJwtForSimple`），loginId 是 `userType + ":" + userId`：

```java
// clinkpay/clink-api/clink-api-platform/.../model/LoginUser.java:152-161
return userType + ":" + userId;   // 例如 "sys_user:usr_xxx"
```

C 端客户门户（`clink-auth/.../CustomerPortalController.java:46-64`）：

```java
public R<Boolean> portalLogin(@RequestParam("uuid") String uuid, @RequestParam("email") String email) {
    ...
    RemoteCustomerPortalVo customerInfo = remoteWalletService.getCustomerInfoByEmailAndMerchantId(email, merchantId);
    ...
    String oneSessionLink = remoteBillingPortalService.getOneSessionLink(
            customerInfo.getCustomerId(), merchantId, customerInfo.getTenantId());
    // 发邮件
}
```

即 **email magic link**，无密码。`getCustomerInfoByEmailAndMerchantId` 内部就是按 `email_hash` + `limit 1` 找客户（`CustomerServiceImpl.java:213-241`）。

C 端 session 的 JWT loginId 直接是 `customerId`：

```java
// clink-wallet/.../controller/customer/PaymentInstrumentController.java:66
String customerId = String.valueOf(StpCustomerUtil.getLoginId());
```

`StpCustomerUtil` 使用 `StpLogicJwtForSimple`（`:57`），JWT secret 是硬编码默认值（`:36`，是否被 Nacos 覆盖未验证）。

OAuth access token 的 `sub` 也是 `customerId`：

```java
// clink-cwallet/.../infrastructure/oauth/KmsOAuthJwtService.java:577
claims.put("sub", required(subject.customerId(), "customerId"));
```

#### 2.3.3 一个用户能否有多个登录方式

- **平台用户**：不能。只有 email+password（+TOTP 作为第二因素）。没有 phone 登录、没有 OAuth 绑定。`TokenController` 里虽然残留 JustAuth 的 `authBinding` 方法（`clink-auth/.../TokenController.java:120-133`），但它没有 `@RequestMapping`/`@GetMapping`，实际不可达；`clink-platform` 里也没有 `sys_social`/openid 实现，属于框架模板残留。
- **C 端客户**：可以“多种登录方式指向同一个 `ccus_`”：
  - email magic link
  - Google OAuth（按 verified email）
  - Passkey（credential_id → customer_id）
  
  但这**不是**“一个账号绑定多个 provider”的显式模型，而是“谁能证明这个 email/credential，谁就是这个人”。没有 `user_identities` 表，也没有 provider subject。

#### 2.3.4 账号删除 / 合并

**删除**：

- 平台用户：`deleteByIds` 删角色关联 + `@TableLogic` 软删（`del_flag=2`）：

```java
// clink-platform/.../SysUserServiceImpl.java:617-631
userRoleMapper.delete(new LambdaQueryWrapper<SysUserRole>().in(SysUserRole::getUserId, ids));
int flag = userMapper.deleteByIds(ids);
```

- 客户：软删 customer + 软删 PI；有活跃订阅时拒绝：

```java
// clink-wallet/.../CustomerServiceImpl.java:787-803
Customer updateEntity = new Customer();
updateEntity.setIsDeleted(IsDeleteTypeEnum.DELETED.getCode());
Boolean flag = customerMapper.update(updateEntity,
    Wrappers.lambdaUpdate(Customer.class)
        .eq(Customer::getCustomerId, customerId)
        .set(Customer::getIsDeleted, IsDeleteTypeEnum.DELETED.getCode())) > 0;
if (flag){
    flag = paymentInstrumentService.deleteByCustomerId(customerId,null,null);
}
```

  删除前会 `validateNoActiveSubscriptions`（`:838-853`）。

- agent 客户：`AgentCustomer.isDeleted` 是 `@TableLogic`，删除即软删；`deleteAgentCustomerByCustomerId` 同时软删 PI（`:814-830`）。

**合并**：在 wallet / platform / cwallet 中**没有找到任何 account merge / customer merge 代码**。同一邮箱在 `clink_customer` 下可以存在多条，系统不会自动合并，只会 `limit 1` 或报 `CUSTOMER_IDENTIFIER_NOT_MATCHED`。

一个值得注意的“多标识冲突”设计：session 解析时，如果 email 和 `reference_customer_id` 指向不同客户，直接报错而不是静默选一个：

```java
// clink-wallet/.../CustomerServiceImpl.java:1279-1282
return emailCustomers.stream()
        .filter(customer -> isSameCustomerForSession(customer, referenceCustomer))
        .findFirst()
        .orElseThrow(() -> new WalletServiceException(WalletErrorCode.CUSTOMER_IDENTIFIER_NOT_MATCHED));
```

### 2.4 wallet 与用户的关系

#### 2.4.1 表与关系

`clink-wallet` 拥有的数据（`SERVICE.MD:57-68`）只有：

- `clink_customer`
- `clink_payment_instrument`
- `clink_channel_token`
- `clink_card_bin_properties`
- `clink_agent_customer`
- `clink_agent_customer_key`
- `clink_agent_payment_instrument`

关系图（逻辑外键，DDL 中没有 `FOREIGN KEY`）：

```text
clink_customer (id PK, customer_id cus_ 唯一?, tenant_id, merchant_id)
  ├─ 1:N clink_payment_instrument (id PK, payment_instrument_id pi_, customer_id)
  ├─ 1:N clink_channel_token       (id PK, channel_token_id ct_, customer_id)
  └─ default_pi_id ──────────────► clink_payment_instrument.payment_instrument_id

clink_agent_customer (id PK, customer_id ccus_, agent_tenant_id, agent_id)
  ├─ 1:N clink_agent_payment_instrument (id PK, payment_instrument_id cpi_, customer_id)
  ├─ 1:N clink_agent_customer_key       (id PK, customer_key_id csk_, customer_id)
  └─ 1:N clink_channel_token            (id PK, channel_token_id ct_, customer_id)

sys_user (usr_)  ── 无任何引用/外键 ──►  wallet
```

- `clink_payment_instrument`：`id` 是内部主键，`payment_instrument_id` 是 `pi_...`（普通钱包）或 `cpi_...`（agent 钱包）：

```java
// clink-wallet/.../PaymentInstrumentServiceImpl.java:617-665
newPi.setPaymentInstrumentId(bo.getPaymentInstrumentId());   // 普通：pi_（BO 注解生成）
...
if (isAgent) {
    String rawId = leafService.getId(LeafPrefixConstant.CWALLET_PAYMENT_INSTRUMENT);
    newPi.setPaymentInstrumentId(LeafPrefixConstant.CWALLET_PAYMENT_INSTRUMENT + "_" + new BigInteger(rawId).toString(36));
    ...
}
```

- `clink_channel_token`：`channel_token_id` 设计上是 `ct_` + base36（`ChannelTokenBo:28-29`），但历史导入兜底路径用 UUID：

```java
// clink-wallet/.../ChannelTokenServiceImpl.java:1641
channelToken.setChannelTokenId(LeafPrefixConstant.CHANNEL_TOKEN + "_" + java.util.UUID.randomUUID().toString().replace("-", ""));
```

  这是 wallet 内的一处例外（cwallet 还有 `aps_`、`vicusage_` 等 UUID 前缀 ID），说明“前缀 + base36 雪花”并不是全仓库强约束，`ct_` 的长度/字符集并不可靠。

- 一个 customer 可以有多张 PI、多个 channel token、多个 API key；`default_pi_id` 只是其中一个 PI 的指针。

#### 2.4.2 余额 / 流水（ledger）

**wallet 没有余额，也没有流水表。** `SERVICE.MD:57-68` 的“拥有的数据”列表里没有 balance/ledger；全量搜索 `balance|ledger` 只命中 cwallet 对远端 credit/card-issuing 的调用，没有本地表。

资金/账务在别的服务，**共用同一套前缀 + base36 雪花规范**：

| 领域 | ID 前缀 | 常量 |
| --- | --- | --- |
| 支付交易 | `pt_` | `PAYMENT_TRANSACTION:37` |
| 支付执行 | `pe_` | `PAYMENT_EXECUTION:39` |
| 账务账户 | `acc_` | `ACCOUNT:66` |
| 账务交易 | `acctx_` | `ACCOUNT_TRANSACTION:64` |
| 资金账户流水 | `fi_` | `FUND_ACCOUNT_FLOW_ID:106` |
| credit 账户 | `cacct_` | `CREDIT_ACCOUNT:144` |
| credit 流水 | `ctx_` | `CREDIT_TRANSACTION:148` |

因此“wallet 与用户”的关系不是“余额账户”，而是“支付工具保险箱”：customer 是主体，PI/token 是附属物。

补充：没有 `ccwal_`/`cctx_` 这类前缀。wallet 侧实际是 `cus_`/`ccus_`（customer）、`pi_`/`cpi_`（payment instrument）、`csk_`（customer key）、`ct_`（channel token）；余额/流水/交易在 ledger/payment 侧才是 `acc_`/`acctx_`/`fi_`/`pt_`。

#### 2.4.3 幂等键 / 交易 ID

- wallet 的创建类接口没有业务幂等键，只有框架级 `@RepeatSubmit`（默认 5 秒窗口）：

```java
// clinkpay/.../clink-common-idempotent/.../RepeatSubmit.java:20
int interval() default 5000;
```

- customer 创建靠“先查后建”：
  - `clink_customer`：按 email / reference_customer_id 查，命中就复用；两个标识冲突报 `CUSTOMER_IDENTIFIER_NOT_MATCHED`。
  - `clink_agent_customer`：按 `(agentTenantId, agentId, emailHash)` 查，命中就复用。
  - 并发下“先查后建”会漏；`TODO.md:7-12` 明确记录了这个风险。
- 支付交易 ID：`pt_` + base36 雪花；状态事件的幂等键是 `source:pt_xxx:status`：

```java
// clink-payment/.../consumer/PaymentTransactionConsumer.java:148-150
return SOURCE_SERVICE + ":" + paymentTransactionId + ":" + status;
```

- ledger/credit 不在本仓库，无法确认其幂等键；只能看到契约里的 `acctx_` 等 ID 规范。

### 2.5 ID 在对外 API 中如何暴露

#### 2.5.1 公开 API：只暴露前缀业务 ID

- 客户：`CustomerVo` / `CustomerInfoVo` / `CustomerListVo` 只有 `customerId`，没有 `id`：

```java
// clinkpay/clink-api/clink-api-wallet/.../vo/CustomerVo.java:26-29
private String customerId;
```

- 平台用户：`SysUserVo` / `RemoteUserVo` 只有 `userId`，没有 `id`。
- 支付工具：`PIInfoWebVo` / `PaymentInfoVo` 用 `paymentInstrumentId`。
- 客户门户 JWT 的 subject 是 `customerId`（见 §2.3.2）。

#### 2.5.2 内部 admin 接口：会同时暴露 `id`

并非“内部 ID 完全不出现在响应”。`clink-wallet` 的 admin Dubbo VO 明确带 `Long id`：

```java
// clinkpay/clink-api/clink-api-wallet/.../admin/vo/AdminCustomerInfoVo.java:15
private Long id;
private String customerId;
```

同类还有 `AdminCustomerPaymentInstrumentVo`、`AdminCustomerChannelTokenVo`，以及 `NetworkTransactionIdFillTokenVo`。这些是内部管理接口（`AdminCustomerServiceImpl`），不是商户公开 API。

日志方面没有发现打印 `Customer.getId()` / `SysUser.getId()` 的地方；日志统一打 `customerId`/`userId`。

#### 2.5.3 有没有 public_id / UUID 防枚举

- **没有**独立的 `public_id`/`external_id` 列，也没有 ID 映射表。
- `ccus_`/`cus_`/`usr_` 本身就是数据库里的业务键，查询直接 `WHERE customer_id = ?` / `WHERE user_id = ?`。
- **但它们不是随机 UUID**：base36 雪花可解码。附录 A 用真实样本验证了这一点。
- `clink_customer` 还有一个“商户外部 ID”列 `reference_customer_id`，它才是真正由调用方提供的 external identifier，按 `(merchant_id, reference_customer_id, is_deleted)` 唯一。

**结论**：clink 的“不透明”只是视觉上的前缀，不是密码学随机。防枚举必须靠鉴权/授权，不能靠 ID 不可猜。

### 2.6 迁移与索引

#### 2.6.1 迁移方式

- `clink-wallet` **不接 Flyway**，SQL 脚本只随代码入库、手工执行：

```sql
-- clink-wallet/sql/20261118_agent_customer_tenant_agent_isolation.sql:3
-- 执行方式：手工执行，本仓库不接 Flyway，脚本只随代码入库，不会自动执行。
-- Test/UAT 由发布流程执行；生产由人工在 Archery 执行。
```

- 仓库里只有 3 个 wallet SQL（`20260729_card_bin_source_code.sql`、`20261118_agent_customer_tenant_agent_isolation.sql`、`20261119_wallet_credential_available_backfill.sql`），**没有基础建表 DDL**。
- `clink-platform` 的 `sql/` 也全是增量脚本（菜单、商户、税率等），没有 `sys_user` 建表。

#### 2.6.2 关键唯一索引 / 外键

| 表 | 索引 | 来源 | 说明 |
| --- | --- | --- | --- |
| `sys_user` | `unq_email`（列组合未验证） | 代码注释（DDL 未入库） | 全局唯一；软删后是否释放未验证 |
| `clink_customer` | `uk_merchant_reference_customer_id_is_deleted`（merchant_id, reference_customer_id, is_deleted） | 历史 SQL `add_reference_customer_id_to_clink_customer.sql` | 商户外部 ID 唯一；**包含 is_deleted 的写法有坑**（同一 reference 第二次软删会冲突） |
| `clink_customer` | `customer_id` 唯一键 | **未找到 DDL** | 代码假定唯一，需环境确认 |
| `clink_agent_customer` | `uk_agent_tenant_agent_email`（agent_tenant_id, agent_id, active_email_hash） | `sql/20261118...:30` | 脚本日期 2026-11-18；是否已在环境生效需 `SHOW INDEX` |
| `clink_agent_customer` | 旧 `uk_agent_customer_active_email_hash`（active_email_hash） | 同脚本注释 | 单列版本，被三元组替换 |
| `clink_cwallet_customer` | `uk_tenant_customer`（tenant_id, customer_id） | `clink-cwallet/sql/clink_cwallet_customer.sql:44` | 说明 `ccus_` 至少按 tenant 唯一 |
| `clink_agent_customer_key` | `uk_customer_key`（customer_key_id） | `clink_cwallet_customer.sql:75` | 同源表结构 |
| `clink_payment_instrument` | `payment_instrument_id` 唯一 | 未找到 DDL | 代码假定唯一 |

**外键**：仓库内能找到的 DDL（wallet/cwallet/platform/payment）都没有 `FOREIGN KEY`。所有 `customer_id`、`payment_instrument_id` 都是逻辑引用，靠应用层保证。

#### 2.6.3 分库分表迹象

- **wallet 没有分片配置**。`ShardingUtils` 只用于 log-fusion 等其他服务；样本 `ccus_...`/`cus_...` 也没有分片后缀。
- 订单/会话是分片的：UAT `uat_clink_order_{0..3}.clink_session_*` / `clink_order_*`（`docs/clink-ai-qa/README.md:125`）。
- log-fusion 的 ID 分片是 512 片、末尾 3 位（`ShardingUtils.getAsciiConcatenationMod512`，`clinkpay/clink-common-core/.../ShardingUtils.java:133-145`）。

---

## 3. 表结构 / DDL 摘录

### 3.1 `clink_cwallet_customer`（仓库里少见的完整 C 端客户 DDL）

```sql
-- clink-cwallet/sql/clink_cwallet_customer.sql:19-47
CREATE TABLE `clink_cwallet_customer` (
  `id` bigint NOT NULL AUTO_INCREMENT COMMENT '自增主键',
  `customer_id` varchar(64) NOT NULL COMMENT '全局客户ID',
  `tenant_id` varchar(64) NOT NULL COMMENT '租户ID',
  `merchant_id` varchar(64) DEFAULT NULL COMMENT '商户ID',
  `name` varchar(50) DEFAULT NULL COMMENT '客户名称',
  `email` varchar(255) DEFAULT NULL COMMENT '邮箱(加密)',
  `email_hash` varchar(255) DEFAULT NULL COMMENT '邮箱hash',
  `phone_number` varchar(20) DEFAULT NULL COMMENT '手机号',
  `locale` varchar(20) DEFAULT NULL COMMENT '语言设置',
  `billing_address` text COMMENT '账单地址',
  `callback_url` varchar(512) DEFAULT NULL COMMENT '回调地址',
  `source` varchar(32) DEFAULT NULL COMMENT '来源标识（feishu/dingtalk/slack等）',
  `register_ip` varchar(50) DEFAULT NULL COMMENT '注册IP',
  `tax_info` text COMMENT '税务信息',
  `last_access_ip` varchar(50) DEFAULT NULL COMMENT '最后访问IP',
  `default_pi_id` varchar(64) DEFAULT NULL COMMENT '默认支付工具ID',
  `status` tinyint NOT NULL DEFAULT 1 COMMENT '状态: 1-活跃 0-冻结',
  `extra` text COMMENT '扩展字段',
  `remark` varchar(200) DEFAULT NULL COMMENT '描述',
  `create_by` varchar(64) DEFAULT NULL COMMENT '创建者',
  `create_time` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `update_by` varchar(64) DEFAULT NULL COMMENT '更新者',
  `update_time` datetime NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  `is_deleted` tinyint(1) NOT NULL DEFAULT 0 COMMENT '是否删除',
  PRIMARY KEY (`id`),
  UNIQUE KEY `uk_tenant_customer` (`tenant_id`, `customer_id`),
  KEY `idx_merchant` (`merchant_id`),
  KEY `idx_email_hash` (`email_hash`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
```

要点：

- `id` 是 `bigint AUTO_INCREMENT`；但这是 cwallet 自己的表，**不能直接推断 wallet 的 `clink_agent_customer.id` 也是自增**。
- `customer_id` 是 `varchar(64)`，唯一范围是 `(tenant_id, customer_id)`，不是全局。
- `email_hash` 只有普通索引，没有唯一键；email 可重复。

### 3.2 `clink_agent_customer` 增量 DDL（wallet 当前）

```sql
-- clink-wallet/sql/20261118_agent_customer_tenant_agent_isolation.sql:16-30
ALTER TABLE clink_agent_customer
  ADD COLUMN agent_tenant_id varchar(64) NOT NULL DEFAULT 'platform'
    COMMENT 'agent 平台租户；存量=platform',
  ALGORITHM=INSTANT;

ALTER TABLE clink_agent_customer
  ADD COLUMN agent_id varchar(64) NOT NULL DEFAULT ''
    COMMENT '账户主体 agent；空串=该租户默认 agent（租户级）',
  ALGORITHM=INSTANT;

ALTER TABLE clink_agent_customer
  DROP INDEX uk_agent_customer_active_email_hash,
  ADD UNIQUE KEY uk_agent_tenant_agent_email (agent_tenant_id, agent_id, active_email_hash),
  ALGORITHM=INPLACE, LOCK=NONE;
```

注意：脚本注释本身说“MySQL 唯一索引允许多个 NULL，NULL 会绕过唯一性”（`:12-13`），所以 `agent_tenant_id`/`agent_id` 都是 `NOT NULL`，`active_email_hash` 则依赖生成列在软删时变 NULL。

### 3.3 `clink_customer` 推断结构（不是仓库 DDL）

仓库没有 `CREATE TABLE clink_customer`。按实体 + mapper + 历史 alter 还原：

```sql
-- 推断，仅用于理解字段；唯一索引/类型以目标环境 SHOW CREATE TABLE 为准
CREATE TABLE clink_customer (
  id                bigint       NOT NULL,          -- 实体注释“自增”，但 MP 全局 ASSIGN_ID 会写雪花
  customer_id       varchar(64)  NOT NULL,          -- cus_...
  tenant_id         varchar(64)  NOT NULL,
  merchant_id       varchar(64)  NOT NULL,
  name              varchar(50),
  email             varchar(255),                   -- KMS 密文
  email_hash        varchar(255),                   -- 原始 email 的 hash，大小写敏感
  reference_customer_id varchar(255),               -- 商户侧客户 ID
  phone_number      varchar(20),
  locale            varchar(20),
  billing_address   text,
  register_ip       varchar(50),
  tax_info          text,
  last_access_ip    varchar(50),
  default_pi_id     varchar(64),
  extra             text,
  create_time       datetime,
  update_time       datetime,
  is_deleted        tinyint(1)   NOT NULL DEFAULT 0,
  PRIMARY KEY (id),
  UNIQUE KEY uk_merchant_reference_customer_id_is_deleted (merchant_id, reference_customer_id, is_deleted)
);
```

### 3.4 `sys_user` 推断结构（不是仓库 DDL）

```sql
-- 推断，仅用于理解字段；唯一索引/类型以目标环境 SHOW CREATE TABLE 为准
CREATE TABLE sys_user (
  id            bigint       NOT NULL,   -- @TableId("id")，业务几乎不用
  user_id       varchar(64)  NOT NULL,   -- usr_...
  tenant_id     varchar(64)  NOT NULL,
  user_name     varchar(64),             -- 插入时 = user_id
  nick_name     varchar(30),
  user_type     varchar(32),             -- sys_user 等
  email         varchar(50)  NOT NULL,
  phonenumber   varchar(20),
  password      varchar(100),            -- BCrypt
  status        char(1),
  del_flag      char(1)      DEFAULT '0',-- @TableLogic：0/2
  otp_secret    varchar(255),
  otp_url       varchar(255),
  opt_secret_status int,
  login_ip      varchar(128),
  login_date    datetime,
  create_by     varchar(64),
  create_time   datetime,
  update_by     varchar(64),
  update_time   datetime,
  remark        varchar(500),
  ext_info      text,
  PRIMARY KEY (id),
  UNIQUE KEY unq_email (email),          -- 代码注释提到；DDL 未入库
  UNIQUE KEY unq_user_id (user_id)       -- 推断，未验证
);
```

> 这里的 `unq_user_id` 和 `PRIMARY KEY(id)` 都是从实体/用法推断，**不是仓库事实**，必须用环境 DDL 验证。

---

## 4. 用户 ID 生成链路图（文字版）

```text
[注册 / 建客户 / 建支付工具]
        │
        ├─(A) 平台用户：SysUserInsertBo / SelfMerchantRegisterServiceImpl
        │     userId 为空
        │       └─ @LeafSnowFlakeId(prefix="usr")
        │            └─ LeafSnowFlakeIdAspect @Before
        │                 execution(* com.clink..service.*.insert*(..))
        │                 execution(* com.clink..service.*.create*(..))
        │                   └─ LeafSnowFlakeIdService.getId("usr")   [Dubbo]
        │                        └─ SnowflakeIDGenImpl.get()
        │                             41b 时间戳(自 2010-11-04) | 10b worker | 12b 序列
        │                             └─ 十进制字符串
        │                   └─ "usr_" + BigInteger(十进制).toString(36)
        │     → INSERT sys_user(user_id=usr_xxx, ...)
        │       id 由 MyBatis-Plus ASSIGN_ID 生成（bigint 雪花）
        │
        ├─(B) 商户客户：CustomerBo.customerId
        │     @LeafSnowFlakeId(prefix="cus")
        │       └─ 同上切面 → "cus_" + base36(雪花)
        │     → INSERT clink_customer(customer_id=cus_xxx, ...)
        │       id 由 MP ASSIGN_ID 生成（迁移路径显式用 Leaf 雪花）
        │
        └─(C) 全局 C 端客户：AgentCWalletServiceImpl.generateId("ccus")
              └─ 不在切点内，显式调用
                 LeafSnowFlakeIdService.getId("")
                   └─ prefix + "_" + BigInteger(十进制).toString(36)
              → INSERT clink_agent_customer(customer_id=ccus_xxx, ...)
                id 由 MP ASSIGN_ID 生成
```

关键点：

1. **雪花实现**：41 位毫秒时间戳 + 10 位 worker + 12 位序列，epoch `1288834974657`（2010-11-04）：

```java
// clinkpay/.../snowflake/SnowflakeIDGenImpl.java:27-30,43,139
private final long workerIdBits = 10L;
private final long timeStampBits = 41L;
private final long sequenceBits = 12L;
...
this(zkAddress, port, 1288834974657L);
...
long id = ((timestamp - twepoch) << timestampLeftShift) | (workerId << workerIdShift) | sequence;
```

2. **base36**：`BigInteger(十进制).toString(36)`，所以字符集是 `0-9a-z`，长度可变，当前 12 位（详见附录 A）。
3. **切面只对 service 层 `insert*`/`create*` 生效**；`dubbo` 包的 `AgentCWalletServiceImpl` 自己调 `generateId`，这是两套写法并存的原因。
4. **碰撞处理**：没有重试。雪花本身保证不碰撞；DB 唯一键冲突会抛异常（`updateCustomerEmail` 里捕获 `DuplicateKeyException` 转 `EMAIL_ALREADY_EXISTS`，`AgentCWalletServiceImpl.java:419`），但 `getOrCreate` 的 insert 没有捕获冲突重查。
5. **可变更性**：`customer_id`/`user_id` 没有 update 路径，生成后不可变。邮箱对 agent 客户不可变（`CardBindingAppService.updateEmailIfChanged`，`:1341-1344`），对 `clink_customer` 可改（`CustomerServiceImpl.updateByBo`，`:586-592`）。

6. **生成器来源**：自研 `clink-common-leaf`（Meituan Leaf 风格的 Snowflake + segment 分配），通过 Dubbo `LeafSnowFlakeIdService` 暴露；不是 Stripe SDK、不是 UUID 库。Leaf 的服务端 provider 不在本工作区，worker id 的分配方式（ZK/MySQL）未验证。

---

## 5. wallet 与用户关系图（含 ID 体系）

```text
                         ┌────────────────────────────────────────────┐
                         │ sys_user (clink-platform)                  │
                         │  id bigint (PK, 基本不用)                   │
                         │  user_id varchar = usr_... (业务/JWT)       │
                         │  email unique (unq_email)                  │
                         └────────────────────────────────────────────┘
                                       │ 无 FK / 无引用
                                       ▼
        ┌──────────────────────────────────────────────────────────────┐
        │ clink-wallet                                                 │
        │                                                              │
        │  clink_customer (cus_)                                       │
        │    id bigint (PK)                                            │
        │    customer_id varchar(64)                                   │
        │    tenant_id + merchant_id                                   │
        │      ├─ 1:N clink_payment_instrument (pi_)                   │
        │      ├─ 1:N clink_channel_token      (ct_)                   │
        │      └─ default_pi_id ──► clink_payment_instrument           │
        │                                                              │
        │  clink_agent_customer (ccus_)                                │
        │    id bigint (PK)                                            │
        │    customer_id varchar(64)                                   │
        │    agent_tenant_id + agent_id                                │
        │      ├─ 1:N clink_agent_payment_instrument (cpi_)            │
        │      ├─ 1:N clink_agent_customer_key       (csk_)            │
        │      └─ 1:N clink_channel_token            (ct_)             │
        │                                                              │
        │  没有 balance / ledger / transaction 表                       │
        └──────────────────────────────────────────────────────────────┘
                                       │
                    资金/账务在独立服务（不在本仓库）
                                       ▼
        pt_ (payment transaction) / pe_ / ped_
        acc_ (account) / acctx_ (account transaction) / fi_ (fund flow)
        cacct_ / cgrant_ / ctx_ (credit)
```

`clink_customer` 和 `clink_agent_customer` 的切换条件是“当前租户/商户是否 platform”：

```java
// clink-wallet/.../CustomerServiceImpl.java:1074-1081
private boolean shouldQueryAgentCustomerList() {
    String tenantId = resolveCurrentTenantId();
    if (!StrUtil.equals(tenantId, TenantConstants.PLATFORM_TENANT_NUMBER)) {
        return false;
    }
    String merchantId = resolveCurrentMerchantId();
    return StrUtil.equals(merchantId, TenantConstants.PLATFORM_MERCHANT_NUMBER);
}
```

这造成同一个 wallet 服务里两套客户 ID 体系并存：普通商户走 `cus_`，platform/agent 走 `ccus_`。

---

## 6. 与 agents-im 现状对比

### 6.1 agents-im 当前事实

```sql
-- db/migrations/001_init_postgres.sql:6-13
create table if not exists accounts (
  account_id text primary key,
  identifier text not null,
  account_type smallint not null default 1,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  constraint accounts_identifier_uniq unique (identifier)
);
```

```sql
-- db/migrations/014_account_email_migration.sql:1-18
alter table if exists accounts add column if not exists email_normalized text not null default '';
alter table if exists accounts add column if not exists email_verified_at timestamptz;
...
create unique index if not exists accounts_email_normalized_uniq
  on accounts (email_normalized)
  where email_normalized <> '';
```

- `account_id` 是 text 主键，值是**十进制雪花字符串**，位布局 41b 时间戳 + 3b facet + 9b machine + 10b 序列，epoch 2026-01-01（`pkg/idgen/account.go:16-33`）。
- 注册仍要求 `identifier`，先查 identifier 唯一，再查 email 唯一（`register_logic.go:48-58`）。
- email 归一化在 auth 层：`normalizeEmail` = trim + lowercase + `net/mail.ParseAddress`（`auth_rules.go:26-42`）。
- 但 user 域落库只做 `strings.TrimSpace`，没有 lowercase：

```go
// service/identity/rpc/internal/user/logic/create_user_logic.go:73-75
AccountId:       accountID,
Identifier:      identifier,
AccountType:     accountTypeDB,
EmailNormalized: strings.TrimSpace(in.GetEmail()),
```

- JWT `sub` = `user_id`（即 account_id），同时带 `identifier` claim（`pkg/auth/token/token.go:66-70`）。
- 路由已同时兼容 `/users/:identifier` 与 `/accounts/:identifier`，注释写明“account IDs are Snowflake numeric strings”（`service/gateway/api/user.api:5,111-114`）。
- 没有 OAuth/Passkey 表；`auth_credentials` 只有 password hash。

### 6.2 对比表

| 维度 | clink | agents-im | 评价 |
| --- | --- | --- | --- |
| 身份主体 | `sys_user` / `clink_customer` / `clink_agent_customer` 三套 | `accounts` 一套 | clink 是历史演进；agents-im 单模型更清晰 |
| 内部主键 | `id bigint` 代理键 + `varchar` 业务 ID | `account_id text` 单一主键 | clink 双 ID；agents-im 单 ID 简单 |
| 对外 ID | `usr_`/`cus_`/`ccus_` + base36 雪花 | 原始十进制雪花字符串 | clink 有命名空间；agents-im 没有 |
| 雪花布局 | 41b ts + 10b worker + 12b seq，epoch 2010-11-04 | 41b ts + 3b facet + 9b machine + 10b seq，epoch 2026-01-01 | 都时间有序；agents-im 泄露 facet（是否 agent） |
| 生成方式 | Leaf Dubbo + AOP / 显式 `generateId` | 本地 `idgen` | 都应用侧生成，无 DB 自增依赖 |
| email 唯一 | 三套策略：全局 `unq_email` / 无唯一 / 按维度唯一 | 全局 partial unique（`<> ''`） | agents-im 方向更对，但落库归一化有缺口 |
| email 归一化 | `sys_user` 无、`clink_customer` 无、agent 有 | auth 层有，user 域只 trim | agents-im 需把归一化下沉到 user 域 |
| handle | `user_name = user_id`（opaque） | `identifier` 用户自选，正在移除 | clink 的经验说明 handle 可以退化成 opaque mirror |
| 多登录方式 | password+MFA / magic link / Google / Passkey | 目前仅 password（注册邮箱验证码） | clink 的“email-only OAuth 映射”是反面案例 |
| 第三方映射 | 无 `(provider, subject)`，只看 verified email | 无 OAuth | 都不要学 clink 的 email-only |
| 删除 | 软删（del_flag / is_deleted） | 无 `deleted_at`，生成模型里有 hard delete | 若加软删，唯一索引要改成 partial |
| 账号合并 | 无 | 无 | 两边都没解决 |
| wallet | 支付工具库，无余额 | 无 wallet | 领域不同，不能直接类比 |
| 幂等 | `@RepeatSubmit` 5s + 先查后建 + DB 唯一 | 需看具体接口 | clink 的先查后建有并发漏洞（TODO.md） |
| 分片 | wallet 无；order/session 4 片 | 未见 | 不构成 ID 设计约束 |

---

## 7. 对 agents-im 的建议

### 7.1 内部主键用什么

**建议：继续用 `accounts.account_id` 作为唯一内部主键，不新增第二套 `id bigint`。**

理由：

1. `account_id` 已经被所有表当 FK 使用（`auth_credentials`、`profiles`、`friendships`、`messages` 等），改成 bigint 或再加一套内部 ID 的收益极小、迁移面极大。
2. `text` 主键的索引开销确实比 `bigint` 大，但当前数据量/写入量远未到必须优化的程度；如果未来要优化，应该作为独立的“PK 类型迁移”项目，而不是和“对外 ID 形式”混在一起做。
3. clink 的“双 ID”并不是优点：`sys_user.id` 基本没人用，`clink_customer.id` 的注释和实际生成方式还不一致（注释写自增，实际 MP 雪花）。不要为了对齐 clink 而引入第二套 ID。

如果未来一定要有内部 bigint：只给**新表**用 `bigint id` + `account_id` 逻辑 FK，不要回改 `accounts`。

### 7.2 是否把对外 `user_id` 从雪花数字改成 `usr_xxx`

**建议：要改，但先明确目标，分两种方案。**

#### 目标判断

- 如果目标只是**命名空间/可读性**（让人一眼看出这是 user，不是 message/group），用 `usr_` 前缀即可。
- 如果目标是**防枚举/防信息泄露**，前缀**不够**：`usr_<雪花>` 仍然可解码出创建时间和 facet（是否 agent），clink 的 `ccus_` 就是活例子。

#### 方案 A（推荐先做）：边缘别名，不改库

- 对外表示：`usr_` + 原 `account_id`（如 `usr_1849...`）。
- 内部存储/外键/JWT 全部保持 `account_id` 原值。
- 入站兼容：`POST/GET` 路径和 body 同时接受 `usr_1849...` 和 `1849...`；统一在 gateway/API 层 `Parse`。
- 出站：HTTP 响应统一输出 `usr_...`；JWT `sub` 暂时保持原值（避免存量 token 失效），需要时再加 `user_id` claim。
- 成本：约 1–3 人日（网关 + API DTO + Web + 测试 + 文档），可回滚。
- 优点：零数据迁移；立刻获得命名空间；为未来换 ID 方案留出边界。
- 缺点：不提升不可枚举性；日志/分析里会同时出现两种形式，需要规范。

#### 方案 B（要真不透明才做）：新增 `public_id`

- `accounts` 增加 `public_id text not null unique`，值 = `usr_` + 128 位 `crypto/rand` 的 base62（约 22 字符），或 ULID（26 字符，如果希望时间有序）。
- 回填存量：按 `account_id` 生成一次性随机值；保留 `account_id` 作为内部 PK/FK。
- 对外只暴露 `public_id`；入站 `public_id` 查映射，内部继续用 `account_id`。
- 成本：约 1–2 周（DDL、回填、双读、鉴权、API/Web、监控、回滚方案）。
- 优点：真正不可枚举；未来换内部 ID 不影响外部。
- 缺点：多一次映射/索引；所有对外接口和客户端都要改；JWT `sub` 是否切换需要单独决策。

#### 方案 C（不推荐）：直接把 PK 改成随机 `usr_...`

需要重写所有 FK、消息、JWT、索引，成本以月计，收益和方案 B 相同。不要做。

#### 旧 ID 是否保留别名

**保留。** 建议：

- 入站长期接受 legacy 纯数字（至少 2 个发布周期 / 180 天），出站只发新格式；
- 用 feature flag 控制“出站是否带前缀”，便于灰度/回滚；
- 打点统计 legacy 入站量，归零后再移除；
- 文档/OpenAPI 同时标注两种格式，示例用新格式；
- 永远不要重新分配旧 ID；不要对旧 ID 做“看起来像新格式”的改写。

#### 迁移成本小结

| 方案 | 数据迁移 | 代码面 | 估计 | 是否解决枚举 |
| --- | --- | --- | --- | --- |
| A 边缘别名 | 无 | 网关/API/Web/测试 | 1–3 天 | 否 |
| B `public_id` | 有（回填） | 全链路 | 1–2 周 | 是 |
| C 改 PK | 大 | 全链路 + 所有 FK | 月级 | 是（但不值得） |

### 7.3 email 唯一化注意点

结合 clink 的教训，agents-im 在“去掉 identifier、email 唯一”时要注意：

1. **归一化必须在 user 域入口统一做**。当前 `create_user_logic.go:74` 只 `TrimSpace`，依赖 auth 层先 lowercase；一旦有 admin/导入/内部调用绕过 auth，就会写入混合大小写。建议在 `CreateUser` 入口调用与 `normalizeEmail` 相同的函数；也可以在 DB 层加 `CHECK (email_normalized = lower(trim(email_normalized)))` 兜底，但历史数据要先清洗，否则约束加不上。
2. **保留 partial unique index**：`accounts_email_normalized_uniq ... where email_normalized <> ''` 已经是对的。空串表示“无邮箱”，不参与唯一。
3. **上线前先查重**。`email_normalized` 已有唯一索引时，新增冲突会直接报错；如果是先加列后加索引，必须先跑：
   ```sql
   select lower(trim(email_normalized)), count(*)
   from accounts
   where email_normalized <> ''
   group by 1 having count(*) > 1;
   ```
   冲突处理策略要事先定：保留最早/最活跃账号、人工合并、还是让用户选择。clink 的设计文档明确“冲突只报告不自动合并”（`docs/customer-email-hash-case-insensitive-design.md` §6.3），这是稳妥做法。
4. **软删与唯一索引**：agents-im 目前没有 `deleted_at`；如果未来加软删，必须把唯一索引改成 `where deleted_at is null`（Postgres partial index），否则删掉的账号会永久占用 email。clink 的 `active_email_hash` 生成列就是 MySQL 下的同类解法，但它没有应用到 `clink_customer`，导致 `clink_customer` 的 email 既不唯一也不能安全复用。
5. **不要只用“先查后插”**。并发注册必须靠 DB 唯一索引兜底，捕获 Postgres `23505` 转 `AlreadyExists`。clink 的 `TODO.md:7-12` 就是先查后建的并发漏洞；虽然后来加了唯一键，但 `getOrCreate` 仍未捕获冲突。
6. **OAuth 不要只按 email 映射**。clink 的 Google 登录只存 email，不存 provider `sub`；如果用户在 Google 侧改了邮箱，下一次登录会被当成新用户/或撞到别人的邮箱。agents-im 如果做 OAuth，至少要有 `(provider, subject)` 唯一表，email 只作为可变的联系字段。
7. **明确 email 是否可变**：
   - 不可变（clink agent 的做法）：实现简单，但用户体验差，且改邮箱要走客服；
   - 可变 + 重新验证（推荐）：改邮箱必须验证新邮箱，并在同一事务里做唯一性检查；改完后使旧 session/token 失效。
   - 不要像 `clink_customer.updateByBo` 那样允许静默改 email 且不做唯一检查（`CustomerServiceImpl.java:586-592`）。
8. **多租户范围要先定**：email 是全局唯一，还是“工作区/租户内唯一”？clink 同时存在两种模型（`cus_` 按 tenant+merchant 维度、`ccus_` 按 agent 维度），导致同一人在不同商户/agent 下是不同 ID。agents-im 如果是“一个账号跨工作区”，就坚持全局唯一；如果要做“每工作区独立账号”，就不要用全局唯一索引。
9. **测试账号/无邮箱账号**：去掉 identifier 后，`AccountTypeTest` 这类“不绑定邮箱、identifier 登录”的账号（`pkg/model/user.go:14-15`）需要合成邮箱（如 `<name>@test.local`）或独立的 test 登录通道；否则 email 唯一 + NOT NULL 会让它们无法创建。clink 没有 `AccountTypeTest` 这种无邮箱账号，平台用户都有 email，所以没有可直接照搬的经验。

### 7.4 去掉 identifier 的额外提醒

- `identifier` 目前在 JWT claim 里（`token.go:66-70`），移除后要同步改 token payload、gateway 中间件、Web 端 `session.ts`/`AuthContext`。
- 路由 `/users/:identifier` 和 `/accounts/:identifier` 的语义要统一：identifier 移除后，这个 path param 实际是 account_id 还是 email？建议明确成“account_id”，并保留 `/accounts/:id`。
- 现有 `accounts_identifier_uniq` 约束、`ExistsByIdentifier` RPC、注册查重逻辑都要清理；否则会出现“字段删了但代码还在查”的半迁移状态。
- 如果保留 `user_name` 之类的展示字段，不要让它承担登录/唯一职责（clink 的 `user_name = user_id` 就是反例：看起来像 username，实际是 opaque ID）。

---

## 8. 未验证项

以下内容无法从仓库代码/SQL 确认，需要环境 DDL 或数据查询：

1. **`clink_customer` / `clink_agent_customer` / `sys_user` 的 `CREATE TABLE` 不在仓库**。列类型、collation、`AUTO_INCREMENT`、主键、`customer_id`/`user_id` 唯一索引均未验证。
2. **`clink_agent_customer` 的 `active_email_hash` 生成列定义**不在仓库；只能从唯一索引名和脚本推断 `is_deleted = 0 ? email_hash : NULL`。
3. **2026-11-18 的唯一键脚本是否已在 Test/UAT/Prod 执行**未验证；`TODO.md`（2026-07）说“defer/removed”，与 2026-11 的 DDL 存在时间线冲突。需要 `SHOW INDEX FROM clink_agent_customer`。
4. **`clink_customer.customer_id` 的唯一范围**（全局 / tenant / tenant+merchant）未验证；cwallet 同源表是 `(tenant_id, customer_id)`，wallet 可能不同。
5. **`sys_user.user_id` 是否真的是唯一键/主键**未验证；实体 `@TableId("id")` 与业务全部按 `user_id` 查存在不一致。
6. **`sys_user.email` 的大小写敏感性**取决于列 collation；代码不 lowercase，DDL 未入库，无法确认 `Alice@x.com` 与 `alice@x.com` 是否冲突。
7. **软删后的 `sys_user` 是否仍占用 `unq_email`**未验证；如果是单列唯一索引，删掉的用户会让邮箱无法复用。
8. **`@LeafSnowFlakeId` 切面是否真的匹配 `service.impl` 类**：切点是 `com.clink..service.*.insert*`，理论上只匹配 `service` 包下一层的类；`CustomerServiceImpl` 在 `service.impl`。但测试数据证明 `cus_` 确实生成了，说明实际生效路径（可能是接口代理）与字面切点不完全一致。需要运行期日志/断点确认。
9. **Leaf 服务端实现/worker id 分配**（ZK 还是 MySQL）不在本工作区；`SnowflakeIDGenImpl` 只是 common 里的实现，实际 Dubbo provider 未检查。
10. **生产数据是否存在同 email 多客户/重复账号**未查询（约束：不连数据库）。设计文档建议先跑冲突检测，但没有实际数据。
11. **`ccus_` 在 `clink_agent_customer` 上是否全局唯一**未验证；代码按 `customer_id` 单列查，cwallet 表按 `(tenant_id, customer_id)` 唯一，两者可能不一致。
12. **客户删除后的 token/PI 是否全部失效**只看到软删，未追踪 channel/risk 的缓存与下游清理。
13. **硬编码 JWT secret**（`StpCustomerUtil.java:36`、`StpAgentCustomerUtil.java:31`）是否被 Nacos 覆盖未验证；这属于安全配置问题，不是 ID 设计，但会影响 token 可信度。

---

## 附录 A：`ccus_` 格式与可解码性验证

### A.1 格式

```text
<prefix> "_" base36( snowflake_decimal )
```

- `prefix`：`usr` / `cus` / `ccus` / `pi` / `cpi` / `ct` / `csk` / ...
- `base36`：`0-9a-z`，无 padding，长度可变。
- 雪花：41b 时间戳（epoch 2010-11-04T09:42:54+08:00 = `1288834974657`）+ 10b worker + 12b 序列。
- 当前长度：前缀后 12 位（如 `fvqwscwm1qzs`）；随着时间推移会到 13 位；DB 列 `varchar(64)` 足够。
- **不是** base62/base58/UUID/ULID，也**不是**随机。

### A.2 样本解码

用 `int(s, 36)` 还原，再按 `(v >> 22) + 1288834974657` 取毫秒时间戳：

| 样本 | 来源 | 解码时间（UTC） |
| --- | --- | --- |
| `cus_e9x58qmqdliu` | `clink-wallet/src/test/resources/test-data/customer/request/edit-request.json:2` | 2025-01-14T01:20:55Z |
| `cus_eiy44mvtmfds` | 同目录 `info-request.json:2` | 2025-04-15T03:06:24Z |
| `ccus_fvqwscwm1qzs` | `active_task/unionpay-agent-pay-1027/deploy.md:113` | 2026-08-20T11:24:19Z |
| `ccus_fy82x3h12e9v` | `active_task/instruction-match-noscope-1126/test/test.md:124` | 2026-09-14T11:10:10Z |
| `cpi_g1dz18eegsfa` | `active_task/agent-portal-instruction-credential-1109/e2e/trae/README.md:470` | 2026-10-16T09:12:47Z |
| `mcht_ff6gor4a7ls5` | `active_task/instruction-match-noscope-1126/test/test.md:124` | 2026-03-06T07:40:17Z |

解码脚本：

```python
import datetime
for s in ["fvqwscwm1qzs", "fy82x3h12e9v", "e9x58qmqdliu"]:
    v = int(s, 36)
    ts = (v >> 22) + 1288834974657
    print(s, datetime.datetime.fromtimestamp(ts / 1000, datetime.UTC).isoformat())
```

这说明：

- `ccus_` 的“不透明”只对不熟悉 base36 的人成立；
- 它能泄露**创建时间**和**worker id / 序列号**（低 22 位）；
- 如果业务上“ID 不可猜”是安全要求，必须换成随机 `public_id`，而不是换前缀。

## 附录 B：ID 前缀速查

| 前缀 | 含义 | 常量 |
| --- | --- | --- |
| `usr` | 平台/商户用户 | `LeafPrefixConstant.USER:19` |
| `cus` | 商户维度客户 | `CUSTOMER:17` |
| `ccus` | 全局 C 端客户（cwallet/agent） | `CWALLET_CUSTOMER:124` |
| `csk` | 客户 API key | `CWALLET_CUSTOMER_KEY:126` |
| `pi` | 普通支付工具 | `PAYMENT_INSTRUMENT:25` |
| `cpi` | agent 支付工具 | `CWALLET_PAYMENT_INSTRUMENT:128` |
| `ct` | 渠道 token | `CHANNEL_TOKEN:33` |
| `mcht` | 商户 | `MERCHANT:21` |
| `tnt` | 租户 | `TENANT:23` |
| `pt` | 支付交易 | `PAYMENT_TRANSACTION:37` |
| `pe` / `ped` | 支付执行 / 明细 | `PAYMENT_EXECUTION:39` |
| `acc` / `acctx` / `fi` | 账务账户 / 交易 / 资金流水 | `ACCOUNT:66`、`ACCOUNT_TRANSACTION:64`、`FUND_ACCOUNT_FLOW_ID:106` |
| `cacct` / `ctx` | credit 账户 / 流水 | `CREDIT_ACCOUNT:144`、`CREDIT_TRANSACTION:148` |

---

## 附录 C：待验证 SQL 清单（只读，需在目标环境执行）

以下查询用于关闭 §8 的未验证项；都应是只读的 `SHOW`/`SELECT`，不要在生产直接跑 `ALTER`。

```sql
-- 1. 三张表的真实 DDL / 索引 / collation
SHOW CREATE TABLE clink_customer;
SHOW CREATE TABLE clink_agent_customer;
SHOW CREATE TABLE sys_user;
SHOW INDEX FROM clink_customer;
SHOW INDEX FROM clink_agent_customer;
SHOW INDEX FROM sys_user;

-- 2. active_email_hash 生成列定义（关键：软删后是否为 NULL）
SHOW CREATE TABLE clink_agent_customer\G

-- 3. ccus_/cus_ 唯一性与重复情况
SELECT customer_id, COUNT(*) FROM clink_agent_customer GROUP BY customer_id HAVING COUNT(*) > 1;
SELECT customer_id, COUNT(*) FROM clink_customer GROUP BY customer_id HAVING COUNT(*) > 1;

-- 4. 同 email 多客户（clink_customer 的已知风险）
SELECT email_hash, COUNT(*) FROM clink_customer
WHERE is_deleted = 0 AND email_hash IS NOT NULL AND email_hash <> ''
GROUP BY email_hash HAVING COUNT(*) > 1;

-- 5. sys_user email 大小写重复（判断 collation 是否 ci）
SELECT LOWER(email), COUNT(*) FROM sys_user GROUP BY LOWER(email) HAVING COUNT(*) > 1;
```

agents-im 侧（如果要把 email 唯一化上线）：

```sql
-- 上线前查重；有结果必须先定合并策略
SELECT lower(trim(email_normalized)), COUNT(*)
FROM accounts
WHERE email_normalized <> ''
GROUP BY 1 HAVING COUNT(*) > 1;
```

---

## 附录 D：一句话给 reviewer

> clink 的 `ccus_` 不是 Stripe 式的随机 public ID，而是“前缀 + base36 雪花”；它解决了命名空间，但没有解决不透明。agents-im 如果要学，学它的**前缀分层**和**email 归一化 + 唯一索引**，不要学它的**双 ID 并存**、**先查后建**和**OAuth 只认 email**。
