# 自托管 CI/CD：Zot + Woodpecker（K3s `ci` namespace）

本目录是 agents-im 的 CI/CD 基础设施清单：自建 OCI registry（Zot）+ Woodpecker CI
（Kubernetes backend）。全部资源位于**独立命名空间 `ci`**，不修改 `agents-im`
命名空间里的任何 Deployment / Service / Ingress。

```
Cloudflare (TLS)  ->  cloudflared  ->  Traefik :80  ->  woodpecker-server:8000
                                                          ^
                                        woodpecker-agent :9000 (gRPC)
                                                          |
                                        Kubernetes backend: 每个 step 一个 Pod
                                                          |
                                        Kaniko -> zot:5000 (HTTP) -> PVC 10Gi
```

| 组件 | 镜像 | 资源 requests | 资源 limits | 持久化 |
| --- | --- | --- | --- | --- |
| Zot | `ghcr.io/project-zot/zot-linux-amd64:v2.1.20` | 50m / 128Mi | 200m / 512Mi | PVC 10Gi `/var/lib/zot` |
| Woodpecker server | `woodpeckerci/woodpecker-server:v3` | 100m / 256Mi | 500m / 512Mi | PVC 1Gi `/var/lib/woodpecker` |
| Woodpecker agent | `woodpeckerci/woodpecker-agent:v3` | 100m / 256Mi | 500m / 512Mi | 无 |
| 构建 step（Kaniko） | `gcr.m.daocloud.io/kaniko-project/executor:v1.23.2-debug` | 500m / 512Mi | 1500m / 1536Mi | 每个 pipeline 临时 PVC 1G |

- 入口：<https://ci.agtim.xyz>（Cloudflare → Tunnel → Traefik → Woodpecker）。
- Zot NodePort：`30500`；集群内地址：`zot.ci.svc.cluster.local:5000`。
- 本机部署版本：Woodpecker `3.21.0`，Zot `v2.1.20`。

## 0. 当前状态

- Zot、Woodpecker server/agent 均已在 `ci` 运行（0 restart），HTTPS 入口 200；
- Zot 已验证：login、push、`_catalog`、tags、UI 200、按 digest 重新拉取；
- Kaniko → Zot 已用 `kaniko-smoke-job.yaml` 验证（同一镜像/资源/认证）；
- **尚未完成**：GitHub OAuth 仍是占位值，Woodpecker 无法登录，因此 `.woodpecker.yml`
  还没有由 Woodpecker 真正调度过。补齐 `client-id/secret` 后即可在 UI 启用仓库；
- K3s `registries.yaml` **未修改**（理由见第 9 节），没有重启 k3s。

## 1. 前置条件

- 能 SSH 到 `agents-im`，并且有 sudo（`sudo -n true` 可用）。
- K3s 单节点，`local-path` StorageClass，Traefik IngressClass。
- 本机镜像构建网络无法稳定访问 `registry-1.docker.io` / `ghcr.io`：
  - Docker Hub 走 `mirror.ccs.tencentyun.com`；
  - GHCR / GCR 走 DaoCloud mirror（见第 12 节）。

服务器上 `kubectl` 统一用 `sudo k3s kubectl`。

## 2. 部署 Zot

### 2.1 创建命名空间与凭据

密码只保存在 K8s Secret 和服务器 root-only 文件里，**不写入 Git**。

```bash
ssh agents-im

sudo k3s kubectl create namespace ci
sudo mkdir -p /root/ci-secrets && sudo chmod 700 /root/ci-secrets

# 生成 40 位十六进制密码 + bcrypt htpasswd（Zot 只接受 bcrypt）
ZOT_PASSWORD=$(openssl rand -hex 20)
HASH=$(python3 - "$ZOT_PASSWORD" <<'PY'
import bcrypt, sys
print(bcrypt.hashpw(sys.argv[1].encode(), bcrypt.gensalt(rounds=10)).decode())
PY
)
printf 'ZOT_USER=ciadmin\nZOT_PASSWORD=%s\n' "$ZOT_PASSWORD" | sudo tee /root/ci-secrets/zot.env >/dev/null
printf 'ciadmin:%s\n' "$HASH" | sudo tee /root/ci-secrets/htpasswd >/dev/null
sudo chmod 600 /root/ci-secrets/zot.env /root/ci-secrets/htpasswd

sudo k3s kubectl -n ci create secret generic zot-htpasswd \
  --from-file=htpasswd=/root/ci-secrets/htpasswd
sudo k3s kubectl -n ci create secret generic zot-credentials \
  --from-literal=username=ciadmin --from-literal=password="$ZOT_PASSWORD"
```

`zot-htpasswd` 给 Zot 进程校验；`zot-credentials` 是给人和流水线读取的明文凭据。

### 2.2 应用清单

```bash
# 本机仓库根目录
ssh agents-im 'sudo k3s kubectl apply -f -' < deploy/k8s/ci/zot.yaml
ssh agents-im 'sudo k3s kubectl -n ci rollout status deploy/zot --timeout=180s'
```

Zot 配置要点（`zot.yaml` 内 ConfigMap）：

- `storage.rootDirectory=/var/lib/zot`，`gc=true`；
- HTTP `5000`，htpasswd Basic Auth；
- `extensions.search=true` + `extensions.ui=true`（**v2.1.x 里 UI 依赖 search**，否则启动报
  `failed to enable ui, search extension must be enabled`）；
- `Service type=NodePort`，`nodePort: 30500`。

### 2.3 宿主前置：inotify

Zot 启动时初始化 inotify 热加载配置。节点默认 `fs.inotify.max_user_instances=128`
时可能报 `couldn't initialize inotify: too many open files`。本环境已调整并持久化：

```bash
sudo sysctl -w fs.inotify.max_user_instances=1024 fs.inotify.max_user_watches=524288
printf 'fs.inotify.max_user_instances=1024\nfs.inotify.max_user_watches=524288\n' \
  | sudo tee /etc/sysctl.d/99-ci-zot.conf
```

### 2.4 验证 Zot

```bash
ssh agents-im 'sudo bash -s' <<'EOF'
set -a; . /root/ci-secrets/zot.env; set +a
echo "$ZOT_PASSWORD" | docker login 127.0.0.1:30500 -u "$ZOT_USER" --password-stdin
docker tag docker.m.daocloud.io/library/busybox:stable-musl 127.0.0.1:30500/agents-im/ci-smoke:zot-verify
docker push 127.0.0.1:30500/agents-im/ci-smoke:zot-verify
curl -s -u "$ZOT_USER:$ZOT_PASSWORD" http://127.0.0.1:30500/v2/_catalog
curl -s -u "$ZOT_USER:$ZOT_PASSWORD" http://127.0.0.1:30500/v2/agents-im/ci-smoke/tags/list
curl -s -o /dev/null -w '%{http_code}\n' -u "$ZOT_USER:$ZOT_PASSWORD" http://127.0.0.1:30500/
EOF
```

预期：`_catalog` 返回 `{"repositories":["agents-im/ci-smoke"]}`，UI 返回 `200`。
本环境已执行并通过；按 digest 重新拉取后 rootfs layer 与原镜像一致。

## 3. 部署 Woodpecker

### 3.1 创建 Secret

```bash
ssh agents-im 'sudo bash -s' <<'EOF'
set -euo pipefail
K="sudo k3s kubectl -n ci"
$K create secret generic woodpecker-secrets \
  --from-literal=agent-secret="$(openssl rand -hex 32)" \
  --from-literal=grpc-secret="$(openssl rand -hex 32)" \
  --from-literal=github-client="REPLACE_ME_GITHUB_CLIENT_ID" \
  --from-literal=github-secret="REPLACE_ME_GITHUB_CLIENT_SECRET"
EOF
```

### 3.2 应用清单

```bash
ssh agents-im 'sudo k3s kubectl apply -f -' < deploy/k8s/ci/woodpecker.yaml
ssh agents-im 'sudo k3s kubectl -n ci rollout status deploy/woodpecker-server --timeout=180s'
ssh agents-im 'sudo k3s kubectl -n ci rollout status deploy/woodpecker-agent --timeout=180s'
```

清单包含：

- `ServiceAccount woodpecker-agent` + 命名空间级 `Role/RoleBinding`：
  `pods`（get/list/watch/create/update/patch/delete）、`pods/log`、`pods/exec`、
  `persistentvolumeclaims`（get/list/watch/create/delete）；
- `LimitRange ci-defaults`：给未声明 resources 的 step 容器兜底
  `defaultRequest 100m/128Mi`、`default 500m/512Mi`、`max 2/1536Mi`；
- server：SQLite `/var/lib/woodpecker/woodpecker.sqlite`、`WOODPECKER_HOST=https://ci.agtim.xyz`、
  `WOODPECKER_OPEN=true`、`WOODPECKER_ADMIN=wujunhui99`、gRPC `:9000`、HTTP `:8000`；
- agent：`WOODPECKER_BACKEND=kubernetes`、`WOODPECKER_MAX_WORKFLOWS=1`、
  `WOODPECKER_BACKEND_K8S_NAMESPACE=ci`、`local-path`、`STORAGE_RWX=false`、`VOLUME_SIZE=1G`，
  无 Docker socket、无 hostPath。

> `WOODPECKER_BACKEND_K8S_POD_LABELS` 必须是 JSON（`'{"app":"woodpecker-build"}'`），
> 写成 `app=woodpecker-build` 会让 agent 启动失败。

### 3.3 验证

```bash
ssh agents-im 'sudo k3s kubectl -n ci get pods'
ssh agents-im 'sudo k3s kubectl -n ci logs deploy/woodpecker-server --tail=20'
ssh agents-im 'sudo k3s kubectl -n ci logs deploy/woodpecker-agent --tail=20'
```

agent 日志应出现：

```json
{"backend":"kubernetes","platform":"linux/amd64","parallel workflows":1,"message":"starting Woodpecker agent"}
```

## 4. 入口：Traefik Ingress + Cloudflare Tunnel

```bash
ssh agents-im 'sudo k3s kubectl apply -f -' < deploy/k8s/ci/ingress.yaml
```

Traefik 路由 `ci.agtim.xyz` → `woodpecker-server:8000`（WebSocket 由 Traefik 自动升级）。

Cloudflare 侧（本环境已完成）：

1. 备份并追加 `/etc/cloudflared/config.yml`：

   ```yaml
     - hostname: ci.agtim.xyz
       service: http://127.0.0.1:80
   ```

   ```bash
   sudo cp -a /etc/cloudflared/config.yml /etc/cloudflared/config.yml.bak-ci-$(date +%Y%m%d%H%M%S)
   sudo cloudflared tunnel --config /etc/cloudflared/config.yml ingress validate
   sudo systemctl restart cloudflared
   ```

2. 在 `agtim.xyz` zone 添加 CNAME（proxied）：

   ```
   ci.agtim.xyz  CNAME  ded09f28-2c8d-4a12-98c8-866ee1d63866.cfargotunnel.com
   ```

   也可以用 `cloudflared tunnel route dns agents-im ci.agtim.xyz`。若没有 DNS 权限，
   先验证 `curl -H 'Host: ci.agtim.xyz' http://127.0.0.1/` 返回 200，再把上面的
   CNAME 交给有权限的人添加。

3. 验证既有站点未被影响：`agtim.xyz`、`uat.agtim.xyz`、`admin.agtim.xyz` 均返回 200。

## 5. GitHub OAuth（当前为占位，登录不可用）

Woodpecker 通过 GitHub OAuth 登录并拉取仓库。当前 Secret 里是
`REPLACE_ME_GITHUB_CLIENT_ID/SECRET`，`/authorize` 会 303 到 GitHub 并带占位 client_id，
**所以现在无法登录、无法在 UI 里启用仓库、无法端到端跑流水线**。

补齐步骤：

1. GitHub → Settings → Developer settings → OAuth Apps → New OAuth App：
   - Homepage URL：`https://ci.agtim.xyz`
   - Authorization callback URL：`https://ci.agtim.xyz/authorize`
2. 更新 Secret 并重启 server（保留原有 agent/grpc secret）：

   ```bash
   ssh agents-im 'sudo bash -s' <<'EOF'
   set -euo pipefail
   K="sudo k3s kubectl -n ci"
   AGENT=$($K get secret woodpecker-secrets -o jsonpath='{.data.agent-secret}' | base64 -d)
   GRPC=$($K get secret woodpecker-secrets -o jsonpath='{.data.grpc-secret}' | base64 -d)
   $K create secret generic woodpecker-secrets \
     --from-literal=agent-secret="$AGENT" \
     --from-literal=grpc-secret="$GRPC" \
     --from-literal=github-client="<client-id>" \
     --from-literal=github-secret="<client-secret>" \
     --dry-run=client -o yaml | $K apply -f -
   EOF
   ssh agents-im 'sudo k3s kubectl -n ci rollout restart deploy/woodpecker-server'
   ```

3. 用 GitHub 账号登录，`WOODPECKER_ADMIN=wujunhui99` 的账号自动成为 admin；
   在仓库设置里添加 `zot_username` / `zot_password` 两个 secret（见第 6 节）。

## 6. 流水线凭据

`.woodpecker.yml` 从 Woodpecker secret 读取 Zot 凭据，不硬编码：

```bash
# 任选其一
woodpecker-cli repo secret add wujunhui99/agents_im zot_username --value ciadmin
woodpecker-cli repo secret add wujunhui99/agents_im zot_password --value '<password>'
# 或在 UI：Repository -> Settings -> Secrets
```

密码获取：

```bash
ssh agents-im 'sudo k3s kubectl -n ci get secret zot-credentials -o jsonpath="{.data.password}" | base64 -d; echo'
```

## 7. 示例流水线 `.woodpecker.yml`

- `echo` 步骤跑在 busybox，验证 Kubernetes backend 能调度 Pod；
- `kaniko-build-push` 用 Kaniko 构建 `deploy/k8s/ci/smoke.Dockerfile`，推到
  `zot.ci.svc.cluster.local:5000/agents-im/ci-smoke:<commit>`；
- Kaniko 用 `--insecure --skip-tls-verify` 访问 HTTP Zot；
- base image 用 `docker.m.daocloud.io/library/busybox`（节点直连 Docker Hub 不可用）。

**关于 `127.0.0.1:30500`**：Kubernetes backend 的 step Pod 有独立 network namespace，
Pod 内的 `127.0.0.1` 指向 Pod 自己，不是宿主机。因此：

- 宿主 / `docker` 侧：`127.0.0.1:30500`（NodePort）；
- 集群内 step：`zot.ci.svc.cluster.local:5000`。

两者指向同一个 Zot 实例和同一份存储，用 NodePort 拉取也能看到相同的 tag/digest。

## 8. 构建资源隔离

构建容器是 Kubernetes backend 创建的**独立 Pod**，不受 agent 的 500m/512Mi 限制。

- agent `WOODPECKER_MAX_WORKFLOWS=1`：同一时间最多一个 workflow；
- Kaniko step `resources.requests 500m/512Mi`、`limits 1500m/1536Mi`；
- 其余 step（clone 等）由 `LimitRange` 兜底：`100m/128Mi` request、`500m/512Mi` limit，
  单容器上限 `2 CPU / 1536Mi`；
- 临时 workspace PVC 1G，pipeline 结束即删除。

实测（本环境，trivial busybox 镜像，`crictl stats` 0.5s 采样）：

| 指标 | 值 |
| --- | --- |
| 构建墙钟时间 | ~10s |
| 峰值 working set | 13.9 MiB |
| CPU | 0.29 core-second |

这是最小镜像的数据；真实 Node/Go 构建会更高，但 1536Mi limit + 单并发可以避免
构建占满 3.6GB 单节点。**不要把 agent/server 的 512Mi limit 当成构建限额**。
如果后续放宽构建资源，先看 `free -m` 与 `crictl stats`，并保持单并发。

节点基线：总内存 3.6GB，CI 部署前 requests ~51%，CI 三个 pod 合计 +250m/640Mi。
CI 部署后 `zot 50.8MiB / server 19.5MiB / agent 6.9MiB`（RSS），可用内存 ~896MiB。

## 9. K3s `registries.yaml`：本次未修改（评估结论）

现状 `/etc/rancher/k3s/registries.yaml` 只有 Docker Hub mirror。**本次没有改它**，原因：

1. Kaniko 在 Pod 内直接以 HTTP push 到 Zot，不经过 containerd；
2. 目前没有 Deployment 从 Zot 拉镜像（CD 尚未接入）；
3. 单节点重启 K3s 会重启全部业务 Pod，风险高于收益。

后续如果 CD 要从 Zot 拉镜像，按下面做（失败可回滚）：

```bash
sudo cp -a /etc/rancher/k3s/registries.yaml /etc/rancher/k3s/registries.yaml.bak-$(date +%Y%m%d%H%M%S)
sudo tee -a /etc/rancher/k3s/registries.yaml >/dev/null <<'EOF'
  "127.0.0.1:30500":
    endpoint:
      - "http://127.0.0.1:30500"
EOF
# 注意 YAML 缩进：追加到 mirrors: 下面，而不是顶层
sudo systemctl restart k3s
sudo k3s kubectl -n agents-im get deploy
# 任一 Deployment 不 Ready 就恢复：
# sudo cp /etc/rancher/k3s/registries.yaml.bak-<ts> /etc/rancher/k3s/registries.yaml
# sudo systemctl restart k3s
```

补充：

- containerd 在宿主机 network namespace，`127.0.0.1:30500` 对 **image pull** 有效；
- 私有仓库认证优先用 `imagePullSecrets`（`zot-docker-config` 已创建，key 为
  `.dockerconfigjson`，同时包含 `127.0.0.1:30500` 与 `zot.ci.svc.cluster.local:5000`）；
- K3s 的 containerd `config_path` 指向
  `/var/lib/rancher/k3s/agent/etc/containerd/certs.d`，也可用
  `certs.d/127.0.0.1:30500/hosts.toml` 做局部配置（本环境未验证，改动前先备份）。

## 10. 验证 Kaniko → Zot（不依赖 Woodpecker 登录）

`kaniko-smoke-job.yaml` 用与 `.woodpecker.yml` 相同的镜像、资源和 registry 认证，
在 `ci` namespace 里跑一次构建：

```bash
# 生成 docker config（宿主机，root）
ssh agents-im 'sudo bash -s' <<'EOF'
set -a; . /root/ci-secrets/zot.env; set +a
AUTH=$(printf '%s:%s' "$ZOT_USER" "$ZOT_PASSWORD" | base64 -w0)
printf '{"auths":{"zot.ci.svc.cluster.local:5000":{"auth":"%s"},"127.0.0.1:30500":{"auth":"%s"}}}\n' "$AUTH" "$AUTH" \
  > /root/ci-secrets/dockerconfig.json
chmod 600 /root/ci-secrets/dockerconfig.json
sudo k3s kubectl -n ci create secret generic zot-docker-config \
  --type=kubernetes.io/dockerconfigjson \
  --from-file=.dockerconfigjson=/root/ci-secrets/dockerconfig.json
EOF

ssh agents-im 'sudo k3s kubectl apply -f -' < deploy/k8s/ci/kaniko-smoke-job.yaml
ssh agents-im 'sudo k3s kubectl -n ci logs job/kaniko-smoke -c kaniko'
```

> 注意：Secret 挂载时用 `items` 把 `.dockerconfigjson` 映射成 `config.json`，
> 否则 Kaniko 读不到 `/kaniko/.docker/config.json`，会报 401。
>
> 该 Job 只验证 Kaniko → Zot 的构建链路。Woodpecker 侧的 `echo`/Kaniko 流水线
> 要等第 5 节的 GitHub OAuth 配好后，在 UI 启用仓库才会真正跑起来；目前
> `/authorize` 带的是占位 client_id。

本环境结果：Kaniko 在 ~10s 内完成 build + push，日志末尾
`Pushed zot.ci.svc.cluster.local:5000/agents-im/ci-smoke@sha256:...`；
宿主 `docker run 127.0.0.1:30500/agents-im/ci-smoke:kaniko-smoke` 输出
`agents-im kaniko smoke`。

## 11. 回滚

```bash
# 删除整个 CI 平台（含 Zot 镜像数据、Woodpecker SQLite）
sudo k3s kubectl delete namespace ci

# Cloudflare Tunnel 配置（如添加过 ci.agtim.xyz）
sudo cp /etc/cloudflared/config.yml.bak-ci-<timestamp> /etc/cloudflared/config.yml
sudo cloudflared tunnel --config /etc/cloudflared/config.yml ingress validate
sudo systemctl restart cloudflared
# 删除 Cloudflare DNS 记录 ci.agtim.xyz（CNAME -> cfargotunnel.com）

# inotify 调整（非必须）
sudo rm -f /etc/sysctl.d/99-ci-zot.conf && sudo sysctl --system

# registries.yaml 未修改；若后续改过则恢复备份并 systemctl restart k3s
```

删除 namespace 不会影响 `agents-im` 的任何 Deployment/Ingress/镜像。

## 12. 排障

### ghcr.io 拉取极慢 / short read

本节点到 `ghcr.io` 的 blob 下载约 10–30KB/s，kubelet 直接拉 74MB 镜像会超时。
处理方式：多连接分块下载（Range）+ 校验 sha256 + 组装 OCI layout +
`sudo k3s ctr images import --base-name ghcr.io/project-zot/zot-linux-amd64 \
--index-name ghcr.io/project-zot/zot-linux-amd64:v2.1.20 /tmp/zot-oci.tar`。
本次导入的 manifest digest 为 `sha256:95a837a0afacf5b7edc0c92493f04beee6891989b8d2fd50a00cf65a1e6d4fd5`，
所有 18 个 blob 均通过 sha256 校验。镜像已在 containerd 中，后续 `IfNotPresent` 不再拉取。

### Docker Hub / GCR 不可达

- Docker Hub：节点 Docker 与 K3s 都配置了 `mirror.ccs.tencentyun.com`；
- Kaniko：`gcr.m.daocloud.io/kaniko-project/executor:v1.23.2-debug`；
- Dockerfile base：`docker.m.daocloud.io/library/busybox:stable-musl`。

### Zot UI 登录

浏览器打开 `https://ci.agtim.xyz` 是 Woodpecker；Zot UI 在服务器的
`http://127.0.0.1:30500/`，用 `zot-credentials` 的 Basic Auth 登录（浏览器会弹框）。
从本机访问可临时转发：`ssh -L 30500:127.0.0.1:30500 agents-im`，再打开
`http://127.0.0.1:30500/`（NodePort 是否对公网开放取决于云防火墙）。

### Woodpecker 登录失败

当前是占位 OAuth，见第 5 节；`/authorize` 303 到 GitHub 时 client_id 是
`REPLACE_ME_GITHUB_CLIENT_ID` 即说明未配置。

## 13. 文件

| 文件 | 用途 |
| --- | --- |
| `zot.yaml` | Namespace + Zot ConfigMap/PVC/Deployment/NodePort Service |
| `woodpecker.yaml` | SA/RBAC/LimitRange/PVC/server/agent/Service |
| `ingress.yaml` | Traefik `ci.agtim.xyz` → server:8000 |
| `kaniko-smoke-job.yaml` | 手动 Kaniko 构建验证 Job |
| `smoke.Dockerfile` | 示例流水线构建的测试镜像 |
| `../../../.woodpecker.yml` | 仓库根目录的 Woodpecker 流水线示例 |

## 14. CD：从 Zot 拉镜像并部署

### 14.1 K3s containerd 配置（已完成）

节点用 `127.0.0.1:30500`（Zot NodePort）拉镜像。`/etc/rancher/k3s/registries.yaml`
已追加：

```yaml
mirrors:
  "127.0.0.1:30500":
    endpoint:
      - "http://127.0.0.1:30500"
configs:
  "127.0.0.1:30500":
    auth:
      username: ciadmin
      password: <from ci/zot-credentials>
    tls:
      insecure_skip_verify: true
```

修改前已备份为 `/etc/rancher/k3s/registries.yaml.bak-ci-*`，并重启 K3s。
验证：

```bash
sudo k3s crictl pull 127.0.0.1:30500/agents-im/ci-smoke:kaniko-smoke
sudo k3s kubectl -n ci get pods
```

镜像名必须带端口，例如：

```text
127.0.0.1:30500/agents-im/web:<sha>
```

Pod 内不要用 `127.0.0.1:30500`（那是 Pod 自己）；构建/推送用
`zot.ci.svc.cluster.local:5000`。

### 14.2 受限 deploy 身份

`deployer.yaml` 创建：

```text
ServiceAccount ci/woodpecker-deployer
Role agents-im/woodpecker-deployer
RoleBinding agents-im/woodpecker-deployer
Role ci/woodpecker-deployer（仅 ci smoke 目标）
Secret ci/woodpecker-deployer-token
```

权限只到：

```text
deployments: get/list/watch/patch/update
replicasets/pods: get/list/watch
```

不能读 Secret、不能改 Service/Ingress、不能操作集群级资源。

生成 kubeconfig 并保存为 CI 内 Secret（不提交 Git）：

```bash
ssh agents-im 'sudo bash -s' <<'SH'
set -euo pipefail
K="sudo k3s kubectl -n ci"
for i in $(seq 1 20); do
  TOKEN=$($K get secret woodpecker-deployer-token -o jsonpath='{.data.token}' | base64 -d || true)
  [ -n "$TOKEN" ] && break
  sleep 1
done
CA=$(sudo k3s kubectl config view --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}')
cat > /tmp/deployer-kubeconfig <<CFG
apiVersion: v1
kind: Config
clusters:
  - name: k3s
    cluster:
      server: https://kubernetes.default.svc
      certificate-authority-data: $CA
users:
  - name: woodpecker-deployer
    user:
      token: $TOKEN
contexts:
  - name: woodpecker-deployer
    context:
      cluster: k3s
      user: woodpecker-deployer
current-context: woodpecker-deployer
CFG
$K create secret generic woodpecker-deployer-kubeconfig \
  --from-file=kubeconfig=/tmp/deployer-kubeconfig \
  --dry-run=client -o yaml | $K apply -f -
rm -f /tmp/deployer-kubeconfig
SH
```

把内容加入 Woodpecker secret（需要 OAuth 登录/CLI 后）：

```text
kubeconfig = base64(kubeconfig 文件)
```

### 14.3 流水线

`.woodpecker.yml` 的 `deploy-ci-smoke`：

```text
Kaniko build/push ci-smoke:<commit>
→ kubectl set image deploy/ci-smoke-app
→ kubectl rollout status
```

`ci-smoke-app` 是安全演练目标，不会改 `agents-im`。验证通过后，把
`ci-smoke-app` 替换为 `web-uat` / `credit-uat` 即可做 UAT CD；生产必须单独审批。

### 14.4 验证记录

```text
K3s 重启后：agents-im 所有 Deployment 1/1
crictl pull 127.0.0.1:30500/agents-im/ci-smoke:kaniko-smoke → up to date
ci-smoke-app Pod Running
受限 SA 执行 kubectl set image + rollout status → 成功
非授权操作 secrets → Forbidden
```

回滚：

```bash
# K3s registry 配置
sudo cp /etc/rancher/k3s/registries.yaml.bak-ci-<ts> /etc/rancher/k3s/registries.yaml
sudo systemctl restart k3s

# 删除 smoke 目标
sudo k3s kubectl -n ci delete deploy/ci-smoke-app
```

