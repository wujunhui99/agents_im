# BuildKit CI 构建（持久 PVC）

本目录下的 `buildkit.yaml` 在 K3s `ci` namespace 里运行一个 BuildKit
daemon，Woodpecker 的 step Pod 用 `buildctl` 连接它构建并推送 Zot。
它替换了原来的 Kaniko step。

## 1. 架构

```
ci namespace
  StatefulSet/buildkitd-0  (moby/buildkit:v0.24.0, 1 replica, privileged)
    PVC/buildkitd-cache 20Gi -> /var/lib/buildkit
    ConfigMap/buildkitd-config -> buildkitd.toml
  Service/buildkitd  ClusterIP:1234
  Woodpecker step Pod: moby/buildkit:v0.24.0 + buildctl
    tcp://buildkitd.ci.svc:1234
    -> zot.ci.svc.cluster.local:5000/agents-im/<svc>:<sha>
```

- BuildKit 的 layer cache、`RUN --mount=type=cache` 的 Go module/build
  cache 都在 `/var/lib/buildkit`，因此 Pod 重建、StatefulSet rollout
  restart 不会丢缓存。
- PVC 是独立对象（不是 `volumeClaimTemplates`），删除/重建 StatefulSet
  不会删除缓存；只有显式删除 PVC 才会清空。
- daemon 单副本、单 OCI worker；Woodpecker agent 的
  `WOODPECKER_MAX_WORKFLOWS=1` 保证同一时间只有一个 workflow，避免
  3.6 GiB 节点上并发构建。

## 2. 部署

### 2.1 前置条件

- K3s `ci` namespace 已存在（本仓库不创建/删除 namespace）。
- Zot 已运行，Service 为 `zot.ci.svc.cluster.local:5000`；host 侧为
  `127.0.0.1:30500`。
- Woodpecker repo secrets：`zot_username`、`zot_password`。
- 节点需要能拉取 `moby/buildkit:v0.24.0`。本节点 Docker Hub 直连不可达，
  已从本机 Docker 镜像导入 containerd：

```bash
docker save moby/buildkit:v0.24.0 | sudo k3s ctr -n k8s.io images import -
# 结果：docker.io/moby/buildkit:v0.24.0
```

若换节点，优先给 K3s 配 Docker Hub mirror（本节点
`/etc/rancher/k3s/registries.yaml` 已有 `mirror.ccs.tencentyun.com`），
或同样导入镜像。

### 2.2 应用

```bash
kubectl -n ci apply -f deploy/k8s/ci/buildkit.yaml
kubectl -n ci rollout status statefulset/buildkitd --timeout=180s

kubectl -n ci exec buildkitd-0 -- \
  buildctl --addr tcp://127.0.0.1:1234 debug workers
kubectl -n ci exec buildkitd-0 -- \
  buildctl --addr tcp://127.0.0.1:1234 du
```

预期输出（本集群实测）：

```
ID                              PLATFORMS
sdizih26br4118z3y40n27bmn       linux/amd64,linux/amd64/v2,linux/amd64/v3,linux/386

Reclaimable:    0B
Total:          0B
```

### 2.3 配置（ConfigMap 内嵌 `buildkitd.toml`）

```toml
[worker.oci]
  enabled = true
  gc = true
  reservedSpace = "2GB"
  maxUsedSpace = "15GB"
  minFreeSpace = "3GB"
  max-parallelism = 1

[registry."docker.io"]
  mirrors = ["mirror.ccs.tencentyun.com"]

[registry."zot.ci.svc.cluster.local:5000"]
  http = true
  insecure = true
```

- Docker Hub 直连不可达，必须走 Tencent mirror；否则 `FROM golang:...`
  会失败。
- Zot 是 HTTP/insecure，`http = true` + `insecure = true`。
- `--oci-worker-net=host` 让构建容器复用 Pod 网络（集群 DNS 和出网都可用），
  避免 BuildKit 在 Pod 内自行配置 CNI。

### 2.4 安全说明：为什么是 privileged

优先考虑过 rootless，但当前环境不满足：

- 指定的镜像 `moby/buildkit:v0.24.0` 是 rootful 镜像；rootless 需要
  `moby/buildkit:*-rootless` + rootlesskit + unprivileged user namespace。
- 节点 `/proc/sys/kernel/apparmor_restrict_unprivileged_userns = 1`
  （Ubuntu AppArmor 限制非特权 userns）；rootless BuildKit 即使使用
  rootless 镜像，在 K8s 下仍通常需要 `privileged` 或
  `seccompProfile: Unconfined` 才能创建 userns/挂载，安全收益有限。
- 直接用非 root 运行 v0.24.0 镜像会立即失败：

```
buildkitd: rootless mode requires to be executed as the mapped root in a
user namespace; you may use RootlessKit for setting up the namespace
```

因此 daemon 使用 `privileged: true`，但把影响范围限制在 `ci`：

- 没有 `hostPath`、`hostNetwork`、`hostPID`；
- `automountServiceAccountToken: false`，独立 ServiceAccount，无 RBAC；
- CPU 1.5 / 内存 1.5GiB limits；
- 只暴露 ClusterIP `buildkitd:1234`，不对外 NodePort。

构建 step Pod 仍是非 privileged 的普通 Pod。

## 3. Workflow 变更

`.woodpecker/*.yaml` 的 `build-push` step 从 Kaniko 改为：

```yaml
image: moby/buildkit:v0.24.0
environment:
  BUILDKIT_HOST: tcp://buildkitd.ci.svc:1234
  ZOT_REGISTRY: zot.ci.svc.cluster.local:5000
  ZOT_USER: { from_secret: zot_username }
  ZOT_PASSWORD: { from_secret: zot_password }
commands:
  - mkdir -p /tmp/.docker
  - AUTH=$(printf '%s:%s' "$ZOT_USER" "$ZOT_PASSWORD" | base64 -w0)
  - printf '{"auths":{"%s":{"auth":"%s"}}}' "$ZOT_REGISTRY" "$AUTH" > /tmp/.docker/config.json
  - |
    DOCKER_CONFIG=/tmp/.docker buildctl --addr "$BUILDKIT_HOST" build \
      --frontend dockerfile.v0 \
      --local context="$CI_WORKSPACE" \
      --local dockerfile="$CI_WORKSPACE" \
      --opt filename=Dockerfile \
      --opt target=backend \
      --opt build-arg:SERVICE=credit \
      --output "type=image,name=$ZOT_REGISTRY/agents-im/credit:$CI_COMMIT_SHA,push=true,registry.insecure=true,oci-mediatypes=true"
```

关键点：

- `--local context` 直接使用 Woodpecker workspace，不需要 Kaniko 的
  `dir://`。
- `--opt target=backend`：根 `Dockerfile` 的最后一个 stage 是 `web`，
  不加 target 会构建出 nginx web 镜像（原 Kaniko workflow 就缺少
  target，实际构建的是 web stage）。Go 服务必须显式 `backend`。
- `--opt filename=web.Dockerfile` + `--local dockerfile=.../ci` 用于 web。
- payment-bff 是单 stage，无 target。
- `oci-mediatypes=true` 是必须的：当前 Zot v2.1.20 对本仓库的 Docker
  schema2 manifest 返回 `415 Unsupported Media Type` / `manifest invalid`；
  OCI manifest 可以正常接收（Kaniko 原本推的就是 OCI manifest）。
- 认证只从 `zot_username` / `zot_password` secret 生成临时
  `/tmp/.docker/config.json`，不写入仓库。
- checkout / deploy / path filter / shared / migration / ci-config 全部保留。

## 4. 缓存与 GC

- 缓存目录：PVC `buildkitd-cache` -> `/var/lib/buildkit`。
- layer cache 和 cache mount 都会保留；`rollout restart` 后仍热。
- 清理：

```bash
# 查看
kubectl -n ci exec buildkitd-0 -- buildctl --addr tcp://127.0.0.1:1234 du

# 手动回收（保留最近 2GB；不会删除 PVC）
kubectl -n ci exec buildkitd-0 -- \
  buildctl --addr tcp://127.0.0.1:1234 prune --keep-storage 2GB
```

- daemon 自动 GC：reserved 2GB / maxUsed 15GB / minFree 3GB。
- PVC 20Gi，节点可用约 34GB，留有余量。
- 不要删除 PVC 来做日常清理；只有需要完全冷缓存基准时才重建 PVC。

### 4.1 shared `pkg` 测试缓存

`shared` workflow 不再在临时 golang 容器里直接 `go test`，而是用
`ci/pkg-test.Dockerfile` 通过同一个 buildkitd 构建：

- `RUN --mount=type=cache,id=gomod,target=/go/pkg/mod` 和
  `id=gobuild,target=/root/.cache/go-build` 与根 `Dockerfile` 的 backend
  构建共用同一组 cache ID。backend 镜像构建预热过的 module/build cache
  会被 shared 测试直接复用，反之亦然。
- 两个 cache 都落在 20Gi 的 `buildkitd-cache` PVC（`/var/lib/buildkit`），
  因此跨 pipeline、StatefulSet 重启都保留，不是一次性镜像层。
- 容量/生命周期：PVC 20Gi、`storageClassName: local-path`、
  `ReadWriteOnce`；buildkitd GC `reservedSpace=2GB`、`maxUsedSpace=15GB`、
  `minFreeSpace=3GB`。只有显式删除 PVC 才会清空缓存。
- 并发：buildkitd 单副本、单 OCI worker、`max-parallelism=1`，Woodpecker
  agent 也只有一个 workflow 在跑。cache mount 由 buildkitd 串行调度，
  不存在多个 job 同时写 `/go/pkg/mod` 的争用。即使将来放开并发，
  Go 的 module cache 和 build cache 本身也是并发安全的（原子 rename +
  内容寻址），最坏情况是重复下载/编译，不会损坏缓存。
- 回滚：把 `.woodpecker/shared.yaml` 的 `shared-go-check` 恢复为
  `image: golang:1.25-alpine` + `go test -p=1 ./pkg/...`，并删除
  `ci/pkg-test.Dockerfile`。缓存 PVC 不需要动；需要立即释放空间时执行
  `buildctl prune --keep-storage 2GB`。
- 实测（2026-12-13）：旧 `shared` 在 pipeline 89 用了 5:41（日志 106 次
  `go: downloading`）；改后 pipeline 94 的 `shared-go-check` 25s
  （0 次下载，测试结果命中 cache）。
- 含 `pkg/**` 变更的真实场景（pipeline 96）：`shared-go-check` 34s，
  0 次下载，未改动的包直接命中 Go build cache。

#### 为什么没有直接用 Woodpecker 的 step `volumes`

Woodpecker v3.21 的 Kubernetes backend 会把 step `volumes` 当作 PVC
挂载，但：

1. 只有 `trusted.volumes=true` 的仓库才能使用 `volumes`；当前仓库
   `trusted.volumes=false`（只有 server admin 能改）。
2. 即使开启，Kubernetes backend 只为 pipeline 创建一个 workspace PVC，
   并在 `DestroyWorkflow` 里删除；step 级 `volumes` 引用的是外部预建
   PVC，需要额外的手工 PVC 生命周期管理，且 K8s backend 不支持
   hostPath。

因此这里复用已经存在的 BuildKit PVC，避免新增 PVC 和修改仓库信任级别。

## 5. 基准（真实实测）

### 5.1 方法

- 仓库：`agents-im`，服务 `credit`，同一个根 `Dockerfile`，`target=backend`。
- 版本对：上一提交 `733a7322`（无 `.woodpecker/`）→ 当前 `faf6fd9a`
  （增加 `.woodpecker/` 等文件；credit Go 源码未变）。
- “冷”定义：
  - BuildKit：全新 20Gi PVC（`buildctl du` = 0B）；
  - 服务器 docker buildx：全新 builder volume；
  - 服务器 docker daemon：`docker build --no-cache`，且 Go cache mount 为空；
  - go build：全新 `GOMODCACHE` / `GOCACHE`。
- BuildKit 与 Kaniko 的时间包含镜像导出 + **push 到 Zot**；docker buildx /
  docker daemon 用 `--load` 本地导入，不 push；`go build` 只含编译，不含
  打包/推送。表里单独标注，不能把 push 时间差当成引擎差异。
- daemon 冷构建时 `golang:1.25-alpine` 已被 Go 基线预拉；BuildKit 冷构建
  包含基础镜像拉取（约 10–20s）。这是 daemon cold 略快的原因之一。
- `/usr/bin/time -v` 取 `Elapsed (wall clock)`；BuildKit step 内另有
  epoch 秒计时，二者一致。
- 节点：2 vCPU，3.6GiB RAM，34GB 可用磁盘。

### 5.2 结果

| 引擎 | 上一版本冷构建 (time1) | 当前版本 (time2) | 当前再构建 (time3) | 当前+1 行源码 |
|---|---:|---:|---:|---:|
| Kaniko v1.23.2（仓库 Dockerfile） | **失败 274.50s**（heredoc 不支持） | — | — | — |
| Kaniko v1.23.2（兼容版 Dockerfile） | 403.48s | — | — | — |
| **BuildKit + PVC** | **296.75s** | **12.08s** | **5.84s** | **12.84s** |
| 服务器 docker buildx（clean builder, 1.5C/1.5G） | 242.17s | 8.50s | 2.68s | 7.34s |
| 服务器 docker build（daemon, 无 cgroup limit） | 237.28s | 8.78s | 1.52s | 8.40s |
| 服务器 go build（1.5C/1.5G，仅编译） | 113.20s | 4.94s | 2.25s | 2.61s |

time2/time1：

- BuildKit：`12.08 / 296.75 = 1/24.6`（4.1%）
- docker buildx：`8.50 / 242.17 = 1/28.5`（3.5%）
- go build：`4.94 / 113.20 = 1/22.9`（4.4%）
- docker daemon：`8.78 / 237.28 = 1/27.0`（3.7%）

均优于 1/10。

Kaniko 没有持久 layer/cache-mount，重复构建不会变热；兼容版只测了一次
冷构建（403.48s），其 time2 预计仍接近该值。BuildKit / docker / go build
的 time2、time3 都是同一个缓存上的真实重复构建。

### 5.3 原始输出

BuildKit cold（`/usr/bin/time` + step 内计时）：

```
Elapsed (wall clock) time (h:mm:ss or m:ss): 4:56.75
BUILD_START_EPOCH=1796634166 BUILD_END_EPOCH=1796634462 BUILD_ELAPSED_S=296 rc=0
```

BuildKit current warm：

```
Elapsed (wall clock) time (h:mm:ss or m:ss): 0:12.08
BUILD_START_EPOCH=1796634489 BUILD_END_EPOCH=1796634501 BUILD_ELAPSED_S=12 rc=0
```

BuildKit current again：

```
Elapsed (wall clock) time (h:mm:ss or m:ss): 0:05.84
BUILD_START_EPOCH=1796634501 BUILD_END_EPOCH=1796634507 BUILD_ELAPSED_S=6 rc=0
```

BuildKit +1 line：

```
Elapsed (wall clock) time (h:mm:ss or m:ss): 0:12.84
BUILD_START_EPOCH=1796634507 BUILD_END_EPOCH=1796634520 BUILD_ELAPSED_S=13 rc=0
```

docker buildx cold：

```
Elapsed (wall clock) time (h:mm:ss or m:ss): 4:02.12
```

docker buildx current / current again / +1 line：

```
0:08.50
0:02.68
0:07.34
```

go build cold：

```
Elapsed (wall clock) time (h:mm:ss or m:ss): 1:53.15
```

go build current / current again / +1 line：

```
0:04.92
0:02.25
0:02.61
```

docker daemon cold：

```
Elapsed (wall clock) time (h:mm:ss or m:ss): 3:57.28
```

docker daemon current / current again / +1 line：

```
0:08.78
0:01.52
0:08.40
```

Kaniko（仓库 Dockerfile，失败）：

```
INFO[0236] Running: [/bin/sh -c <<'EOF']
error building image: error building stage: failed to get files used from context:
failed to get fileinfo for /kaniko/0/out/service: lstat /kaniko/0/out/service: no such file or directory
Elapsed (wall clock) time (h:mm:ss or m:ss): 4:34.50
```

原因：Kaniko v1.23.2 不支持 Dockerfile heredoc 语法，`RUN ... <<'EOF'`
被当成 `/bin/sh -c <<'EOF'` 执行，没有生成 `/out/service`，随后
`COPY --from=backend-builder` 失败。原 Kaniko CI 对当前 Dockerfile
实际不可用；这不是缓存慢，而是构建失败。

为了让 Kaniko 有一条可比的冷构建数据，另做了一次“兼容版 Dockerfile”
（只把 heredoc 的 go build 换成单行 `RUN`，其余不变）：

```
INFO[0208] RUN CGO_ENABLED=0 GOOS=linux go build -tags no_k8s -trimpath -ldflags='-s -w' -o /out/service ./service/credit
INFO[0393] ENTRYPOINT ["/app/service"]
INFO[0401] Pushed 127.0.0.1:30500/agents-im/credit@sha256:1f51e27c...
Elapsed (wall clock) time (h:mm:ss or m:ss): 6:43.48
```

即使能构建，Kaniko 冷构建 403.48s，比 BuildKit 的 296.75s 慢 36%：
Kaniko 每个 step 都对全文件系统做 snapshot（日志里多次
`Taking snapshot of full filesystem`），并且不使用 BuildKit 的
persistent layer/cache-mount。原 Kaniko workflow 也没有 `--target`，
默认构建的是 `web` stage，这一点在 BuildKit workflow 里已修正。

### 5.4 缓存增长与持久化

```
# 冷构建后
Reclaimable:    1.45GB
Total:          1.45GB
/var/lib/buildkit  1.4G

# 热构建后
Reclaimable:    1.17GB
Total:          1.63GB
/var/lib/buildkit  1.5G

# rollout restart 后
PVC: pvc-afb438ab-9dec-4bce-80dc-5e352bcb4acf (同一个)
Reclaimable:    1.63GB
Total:          1.63GB
/var/lib/buildkit  1.5G
```

`kubectl -n ci rollout restart statefulset/buildkitd` 后：

```
Elapsed (wall clock) time (h:mm:ss or m:ss): 0:04.36
BUILD_START_EPOCH=1796634540 BUILD_END_EPOCH=1796634544 BUILD_ELAPSED_S=4 rc=0
```

即 Pod 重建后缓存仍热，无需重新拉取/编译。

### 5.5 资源

- buildkitd idle RSS：约 28–38 MB（`VmRSS`），cgroup current 约 28 MB。
- 构建峰值 cgroup `memory.peak`：**535,310,336 bytes ≈ 510 MiB**。
- limits：1.5 CPU / 1.5 GiB；峰值未触及 limit。
- Pod `RESTARTS 0`，无 OOM。
- 构建期间节点 available 约 1.1–1.2 GiB；swap 使用约 600 MB。
- 构建期间未影响 `agents-im` 业务 Pod。

## 6. 排障

### 6.1 Zot 返回 415 / manifest invalid

现象：

```
failed to push zot.ci.svc.cluster.local:5000/agents-im/credit:...: unknown: manifest invalid
```

Zot v2.1.20 日志：

```
PUT /v2/agents-im/credit/manifests/... 415
Content-Type: application/vnd.docker.distribution.manifest.v2+json
```

原因：Zot 只接受 OCI manifest，BuildKit 默认导出 Docker schema2。
解决：`--output` 加 `oci-mediatypes=true`。

### 6.2 拉取 Docker Hub 镜像失败

节点直连 `registry-1.docker.io` 超时。确保：

- BuildKit 配置 `[registry."docker.io"] mirrors = ["mirror.ccs.tencentyun.com"]`；
- K3s containerd 的 `registries.yaml` 也配置了同一 mirror（step Pod 拉
  `moby/buildkit` 用）；
- 或把镜像 `docker save | k3s ctr images import` 到节点。

### 6.3 go mod download / apk 卡住

本节点 `proxy.golang.org`、`dl-cdn.alpinelinux.org` 均不可达。根
`Dockerfile` 已改为构建期使用：

```
GOPROXY=https://goproxy.cn,direct
GOSUMDB=sum.golang.google.cn
mirrors.aliyun.com（Alpine）
```

这是构建可用的前提，不改变运行时镜像内容。

### 6.4 `buildctl` 连不上

```bash
kubectl -n ci get svc buildkitd endpoints
kubectl -n ci exec buildkitd-0 -- \
  buildctl --addr tcp://127.0.0.1:1234 debug workers
kubectl -n ci logs buildkitd-0 --tail=50
```

Service 端口 1234，daemon 监听 `0.0.0.0:1234`。

### 6.5 空间

```bash
kubectl -n ci exec buildkitd-0 -- df -h /var/lib/buildkit
kubectl -n ci exec buildkitd-0 -- du -sh /var/lib/buildkit
```

达到 maxUsedSpace/minFreeSpace 时 BuildKit 会自动 GC；也可手动 prune。

## 7. 回滚

### 7.1 回滚 workflow（恢复 Kaniko）

```bash
git revert <buildkit-commit>
# 或
git checkout <previous-commit> -- .woodpecker/
```

Woodpecker 下一次 push 即恢复 Kaniko step。注意：当前 Dockerfile 的
heredoc 在 Kaniko v1.23.2 下不可用，回滚 workflow 不等于构建恢复可用；
需要同时回滚 Dockerfile 或改用兼容写法。

### 7.2 停掉 BuildKit（保留缓存）

```bash
kubectl -n ci scale statefulset/buildkitd --replicas=0
```

Pod 删除不会删除 PVC；随时可以 `--replicas=1` 恢复。

### 7.3 彻底删除（会丢缓存）

```bash
kubectl -n ci delete statefulset/buildkitd
kubectl -n ci delete service/buildkitd
kubectl -n ci delete configmap/buildkitd-config
kubectl -n ci delete serviceaccount/buildkitd
# 确认不再需要缓存后再执行：
kubectl -n ci delete pvc buildkitd-cache
```

Zot 中已经推送的镜像不删除。

## 8. 已知限制

- daemon 是 privileged；rootless 未采用（原因见 2.4）。
- 单个 BuildKit daemon 是单点；daemon 重启期间 CI 构建会失败重试。
- Zot 需要 OCI manifest；所有 BuildKit workflow 已加 `oci-mediatypes=true`。
- 本次基准没有触发真实 Woodpecker push（避免未加分支保护的 `deploy-uat`
  step 把基准 commit 部署到 UAT）；用与 step 完全相同的镜像、网络、
  secret 和 `buildctl` 命令在 `ci` namespace 的临时 Pod 中验证。workflow
  YAML 已通过 PyYAML 校验。历史 pipeline 显示 feature branch
  （`fix/uat-profile-birthday-region`）同样会排队 `deploy-uat`，因此不能
  直接推这个分支。
- 分支已在本地提交，但当前执行环境的 GitHub 凭据是 `clink-junhui`，
  对 `wujunhui99/agents_im` push 返回 403；未推送。需要由有权限的账号
  push，或先给 deploy step 加分支保护后再推送。
- 根 Dockerfile 是多 stage，最后 stage 是 `web`；所有 Go 服务必须显式
  `--opt target=backend`，否则会构建 web 镜像。
