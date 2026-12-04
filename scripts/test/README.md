# scripts/test

分层测试统一入口。完整设计（分层、SKIP 语义、测试数据隔离、flake 策略、CI 矩阵、缺口）见
[`docs/design-docs/test-architecture.md`](../../docs/design-docs/test-architecture.md)。

```bash
bash scripts/test/run.sh --layer l0          # unit
bash scripts/test/run.sh --layer l1          # contract
bash scripts/test/run.sh --layer l2          # integration (needs DATABASE_URL)
bash scripts/test/run.sh --layer l3          # protocol (needs BASE_URL/MCP_BASE_URL/WS_URL + tokens)
bash scripts/test/run.sh --layer l0,l1 --ci  # keep going on failure
bash scripts/test/run.sh --list
```

- 层脚本退出码：`0` PASS、`1` FAIL、`77` SKIP；SKIP 永远带 `SKIP:` 原因，且不计为 PASS。
- 报告：`reports/<UTC timestamp>/summary.md`、`summary.json`、`logs/<layer>.log`（`reports/` 已 gitignore）。
- golden 更新：`UPDATE_GOLDEN=1 go test ./service/mcp-gateway/internal/gateway -run '^TestToolsListGolden$'` 与
  `UPDATE_GOLDEN=1 bash scripts/test/contract/error_codes.sh`，diff 必须与代码改动一起 review。
- 依赖：Go 1.25+、Node 20+（web 测试与 WS smoke）、Python 3（协议 JSON 断言）、ripgrep（L1 markers）。
