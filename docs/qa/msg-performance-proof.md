# agents_im 消息链路性能证明（2026-11-29）

## 1. 结论

同一台 2C4G 单机 k3s、同一套压测脚本（loopback、10 秒/轮、10 并发向单群发送）。

> 重要：本机从未部署 Kafka/Redpanda（旧架构的 Kafka 只在代码库 main 与旧环境）。因此下表的“初版”指 **7 单元、已去 Kafka、未做写链路优化** 的版本；Kafka 架构在本机没有性能数据。

| 版本 | 群聊单群吞吐 | P50 | 相对重构前 |
|---|---|---|---|
| 7 单元初版（已去 Kafka，未优化） | 58.2 msg/s | 167 ms | 1.0x |
| 7 单元 + 同步写 + channel | 216.0 msg/s | 43 ms | 3.7x |
| 批量推送 + SQL 批量 | 389.7 msg/s | 22.6 ms | 6.7x |
| + state 合并/会话缓存/3ms/GOGC | 341.0 msg/s | 24.7 ms | 5.9x |
| + messages L1 缓存 | **380.9 msg/s** | **21.3 ms** | **6.5x** |

> 说明：“7 单元初版”与当前版本的对比是唯一严格同环境的对比；round2/L1 的绝对值低于 batch 峰值，是因为后续版本加入了单聊好友强校验、会话缓存、GOGC 等（压测时 CPU 更早触发 shedding），且单轮 30s 的采样窗口不同。**同一版本重复测量波动约 ±5%**。

## 2. 测试方法

- 环境：腾讯云 Lighthouse 2 vCPU / 4 GB，Ubuntu 24.04，k3s 单节点；
- 服务：gateway / identity / social / messages / resource / admin / web；
- 压测端：同机 loopback（不含公网 TLS/带宽影响）；
- 脚本：`/tmp/msgload.py`（单群）、`/tmp/msgload_multi.py`（10 群）、`/tmp/singlebench.py`（单聊）；
- 账号：admin API 创建测试账号 + 建群；
- 指标：成功 200 的 msg/s、P50/P95/P99、错误码分布、`maxSeq` 与成功数一致性；
- CPU/内存：每 3 秒 `crictl stats` 采样；
- 火焰图：`go tool pprof`，30s CPU profile（`PPROF_ADDR` 开启，仅 loopback）。

## 3. 吞吐与延迟

| 场景 | 并发 | 7 单元初版 | 最终（L1） |
|---|---|---|---|
| 群聊·单群 | 10 | 58.2 msg/s / 167 ms | **380.9 msg/s / 21.3 ms** |
| 群聊·10 群 | 30 | 74.6 msg/s / 398 ms | **351.3 msg/s / 82.5 ms** |
| 单聊·同会话 | 10 | 119.6 msg/s / 83 ms | 210–233 msg/s / 31–45 ms |

一致性：单群 `maxSeq` 与成功数完全一致（如 1889/1889），无空洞；批内 32 条一次事务，回滚整批。

## 4. CPU / 内存分解（L1 版，30s 压测）

| 容器 | CPU 均值 | CPU 峰值 | 内存 |
|---|---|---|---|
| gateway | 26.1% | 35.0% | 44.1 MB |
| messages | 21.9% | 30.7% | 25.0 MB |
| postgres | 17.7% | 25.5% | 145.8 MB |
| redis | 3.6% | 6.3% | 6.7 MB |
| alloy | ~5% | ~10% | ~80 MB |
| 其它（identity/social/admin/web/…） | <5% | — | — |

- 宿主 load average 从 0.04 升到 ~3.5（2 核）；
- 稳定容量约 **380–400 msg/s**，再高触发 go-zero adaptive shedding（429/503），不是数据错误。

## 5. pprof 热点（优化前后）

| 进程 | 优化前热点 | 优化后变化 |
|---|---|---|
| messages | PG 事务 syscall 43%、state lane 22% | state 合并 + L1 后 messages CPU -10% |
| gateway | Redis 会话校验 19%、脱敏正则 4.5% | 会话缓存 + 快速路径后 gateway CPU 稳定在 26% |
| postgres | 峰值 48.5% | 索引清理 + 参数调优后峰值 25.5% |

## 6. 关键改动与证据

| 改动 | 证据 |
|---|---|
| 批量推送（契约 v0.4.0） | 单群 216 → 389.7 |
| SQL 批量 seq 区间 + 多行 insert | maxSeq 连续、32 事件/事务 |
| 二进制 WS + 合并帧（v0.5.0） | 握手 `agents-im.ws.v1`；吞吐不降 |
| state 合并 + 会话缓存 + 3ms + GOGC | PG CPU 24.9→18.6 |
| L1 缓存（1s/10000） | Redis CPU -25%，吞吐 +11.7% |

## 7. 复现步骤

```bash
# 1) 建测试账号并发压测
CONC=10 DUR=30 python3 /tmp/msgload.py

# 2) 采集容器 CPU
sudo crictl stats

# 3) 采集 30s CPU profile
curl -s "http://127.0.0.1:6061/debug/pprof/profile?seconds=30" -o messages.prof
go tool pprof -top -cum messages.prof
```

## 8. 镜像与回滚

| 版本 | tag |
|---|---|
| 重构前 | `messages:baseline-msgopt` |
| 写链路优化 | `messages:optimized-msgopt` |
| 批量 | `messages:batch-msgopt`、`gateway:batch-msgopt` |
| 二进制 WS | `gateway:wsbatch-msgopt`、`web:wsbatch-msgopt` |
| round2 | `gateway:round2-msgopt`、`messages:round2b-msgopt` |
| L1 | `messages:l1-msgopt` |

归档目录：`/opt/agents-im/images/`。

## 9. 局限

- 单机 2 核，无法外推多副本线性扩展；
- loopback 压测不含公网 TLS/带宽/WS 客户端 fanout；
- 单轮 10–30s，受 shedding 影响，绝对值有 ±5% 波动；
- round2/L1 与 batch 不是同一组参数下的严格 A/B（功能集合不同），对比以"7 单元初版 vs 最终"为准；Kafka 架构未在本机运行，不参与对比。
