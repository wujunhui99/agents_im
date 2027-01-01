# Git Workflow

适用场景：需要创建分支、worktree、commit、PR 或排查 Git/CI 门禁时读取本文。

本文维护 Git 操作和门禁细节；端到端流程见 [`AGENTS.md`](../AGENTS.md)。本项目不使用 `develop` 集成分支。

## Branch Model

- `main`: 唯一长期主分支和发布分支，改动通过 PR 合入。
- Task branch: `<type>/<agent-id>/issue-<number>-<task-desc>`，例如 `fix/deepseek/issue-123-login-error`。
- 纯文档分支（`docs` 类型、免 Issue）：第三段用纯 `<task-desc>`，不带 `issue-<number>-`，例如 `docs/deepseek/agents-workflow-rebase`。
- `<agent-id>` 不设白名单：任意小写 slug（字母、数字、`-`）均可，例如 `codex`、`deepseek`。
- Branch `type`: `feature`, `fix`, `refactor`, `docs`, `test`, `chore`, `ci`, `perf`, `style`, `hotfix`.

CI gate `scripts/ci/verify-agent-branch-name.sh` enforces the task branch format for PR builds（`docs` 类型放行无 `issue-` 段的纯 slug，其余类型仍强制）。

## Worktree

Use an isolated worktree when running parallel or risky work:

```bash
git fetch origin
# 失败优先：断言 origin/main 已是远端真·tip，再建分支（防复用滞后/漏跑的 fetch）。
[ "$(git rev-parse origin/main)" = "$(git ls-remote origin main | cut -f1)" ] || { echo "origin/main 滞后,重 fetch"; exit 1; }
git worktree add \
  -b fix/codex/issue-123-login-error \
  .agents/worktrees/issue-123-login-error \
  origin/main
```

先 `git fetch origin` 再基于 `origin/main` 建：`origin/main` 是本地远程跟踪 ref，只随 fetch 更新；漏 fetch 会从滞后的 main 起步（与主工作区当前 checkout 的分支无关，因为 worktree 从你传入的 ref 拉分支）。勿用本地 `main`（更易滞后）。上面的 `git ls-remote` 断言把"基线必须新鲜"变成会 fail 的检查而非自觉：fetch 紧贴这一步跑，对不上就重 fetch，别在滞后 ref 上开分支。

The `.agents/worktrees/` directory is ignored; do not add worktrees as gitlinks.

## Commit And PR Rules

Commit 与 PR 规则：

- Commit subject: `<type>(<scope>)[<agent-id>]: <short title>`.
- Required trailers: `Issue`, `Agent`, `Human-Owner`.
- PR target: `main`.
- PR body: exactly one `Closes #<issue>`, `Fixes #<issue>`, or `Resolves #<issue>`（纯文档分支免 Issue，故无此行）。
- Every development PR solves one Issue（纯文档分支例外，免 Issue）。
- push/PR 前 rebase 最新 `main`（`git fetch origin main && git rebase origin/main`）；rebase 前同样跑 `[ "$(git rev-parse origin/main)" = "$(git ls-remote origin main | cut -f1)" ]` 断言确认基线新鲜。PR 期间 `main` 推进就再 fetch+rebase。Drone clone 会把 PR test-merge 进 `main`，落后分支会在 clone 阶段冲突致 CI 失败。

## Local Verification

Choose the relevant subset; do not blindly run expensive checks for read-only reproduction.

```bash
export PATH=/tmp/go/bin:$HOME/go/bin:$PATH
for f in api/*.api; do goctl api validate -api "$f"; done
gofmt -w $(find . -name '*.go' -print)
go test ./...
npm --prefix web run test:run
npm --prefix web run build
bash scripts/verify-static.sh
git diff --check
```

For DB/schema/repository SQL changes, add a new `db/migrations/*.sql` and run:

```bash
AGENTS_IM_CONFIRM_TRUNCATE=1 scripts/verify-postgres-local.sh
```

If Docker or PostgreSQL is unavailable, report the blocker and run the closest static/unit checks.

## Woodpecker Checks

Active CI is Woodpecker at `https://ci.agtim.xyz` (repository id 1). `.drone.yml` and its scripts are legacy and are not the current gate.

- PRs targeting `main` run `.woodpecker/pr-verify.yaml`. Always-on `pr-policy` checks the source branch name, then steps are path-gated:
  - `markdown-link-check` for changed Markdown files (`**/*.md`);
  - `go-tests` for Go changes under `service/`, `pkg/`, `tests/`, `go.mod`, `go.sum`, `Dockerfile`, `ci/**`, and `scripts/ci/pr-go-tests.py` — runs inside buildkitd via `ci/pr-go-tests.Dockerfile` (`buildctl` step with BuildKit cache mounts) and selects the changed Go packages plus repository packages whose tests depend on changed Go source (reverse dependency graph from `go list -deps -json ./...`); falls back to the full suite for `go.mod`, `go.sum`, `Dockerfile`, `ci/**`, an unavailable changed-file list, or a package graph that cannot be loaded;
  - `web-verify`, `console-web-verify`, `mail-web-verify` for their directories — `npm ci`, lint, `test:run`, build;
  - `ci-tests` for `tests/ci/**`, `scripts/ci/**`, `scripts/detect-deploy-changes.py`, `scripts/services.json`, `.woodpecker/**`, `.drone.yml` — runs `python3 -m unittest discover -s tests/ci -t tests/ci -p 'test_*.py'`;
  - `verify-static` for backend/infra paths — runs `scripts/verify-static.sh`.
  Pure docs/skill Markdown changes only run `pr-policy` plus `markdown-link-check`; `.woodpecker/ci-config.yaml` validates all Woodpecker YAML on every PR targeting `main`.
- Go tests run in buildkitd with BuildKit cache mounts (`pr-gomod`/`pr-gobuild`, separate from the image build cache IDs); there are no host dependency-cache bind mounts and no `/opt/ci/cache`. Frontend verify steps run `npm ci` from the registry each time. Missing caches only make verification slower.
- Unit tests run only on PRs. Push-triggered service workflows build, push, and deploy images without rerunning `go test`; `main` requires pull requests and passing `ci/woodpecker/pr/ci-config` plus `ci/woodpecker/pr/pr-verify` checks (direct pushes are blocked, including admins).
- Feature-branch pushes do not build, test, or deploy service images. Service build/deploy workflows run only on `push` to `main` and `uat`, with path `exclude` for `**/*_test.go`, `**/testdata/**`, `**/*.test.ts(x)`, `**/*.test.js(x)`, `**/*.spec.ts(x)`, `**/*.md`, and `**/__tests__/**`.
- Matching service workflows run `build` and `push` on `push` to `main` or `uat`; `deploy-prod` runs only on `main`. Manual `credit`/`web` workflows are restricted to `main`/`uat` and still deploy only on `main`. `migration.yaml` runs only for migration path changes on `main`; push-triggered `ci-config.yaml` validation runs only on `main`/`uat`.

Path filters only inspect file paths, not file contents: a comment-only edit to a non-test production source file still matches the path include and can trigger a build/deploy.

## Failure Handling

- Read the failing Woodpecker step log before patching.
- Fix root cause in the same task branch when it is in scope.
- If deployment/runtime fails for infrastructure unrelated to the PR logic, open or update a separate deploy issue.
- Never convert broken API/config/dependency behavior into mock or fake success.
