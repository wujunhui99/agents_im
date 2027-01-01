# k3s Deployment Pitfalls and Runbook

This document records deployment/k3s issues that have already happened in this project and the checks to run before claiming a release is healthy.

## Scope

- Repository: `agents_im`
- Kubernetes namespace: `agents-im`
- Production deploy path: Drone CI `deploy-main` pipeline (`.drone.yml`, `https://drone.agenticim.xyz`) plus `scripts/deploy-k3s.sh` (GitHub Actions is retired)
- Secrets and server connection details must never be copied into docs or chat. Use `[REDACTED]` for DSNs, tokens, hosts, credentials, keys, and connection strings.

## Release verification checklist

Before reporting success, verify all three layers:

1. Drone CI
   - Check the exact `main` commit SHA.
   - Check the `deploy-main` pipeline build for that SHA at `https://drone.agenticim.xyz`.
   - If a build fails or hangs, inspect the step logs; do not infer success from local tests.
2. k3s runtime
   - Run `kubectl -n agents-im get deploy,pods -o wide`.
   - Every deployment should show `READY 1/1` and every pod should be `Running`.
   - For failed rollouts, inspect logs for the affected deployment, including `--previous` for CrashLoopBackOff.
3. Application/E2E
   - Use the real public URL and real API paths.
   - If PostgreSQL was cleared, old test accounts and friendships may not exist; recreate test data through supported flows before E2E.

## Pitfall: CI green is not enough

A deploy pipeline can complete image build/apply steps while runtime pods still fail or remain unavailable. Always check k3s after the Drone deploy:

```bash
kubectl -n agents-im get deploy,pods -o wide
kubectl -n agents-im rollout status deploy/<service> --timeout=180s
kubectl -n agents-im logs deploy/<service> --tail=120 --previous || kubectl -n agents-im logs deploy/<service> --tail=120
```

Common signs:

- `CrashLoopBackOff`
- `0/1` READY
- rollout timeout
- old and new pods mixed during rollout

## Pitfall: protobuf descriptor conflicts can crash only at runtime

Observed failure:

```text
panic: proto: file "auth.proto" is already registered
See https://protobuf.dev/reference/go/faq#namespace-conflict
```

Impact:

- `auth-rpc` entered `CrashLoopBackOff` even though local package tests could pass.
- Reverting the feature commit did not immediately remove the failure until the runtime deployment was restarted/updated.

Root cause pattern:

- Generated protobuf descriptors used inconsistent source names such as `auth.proto`/`user.proto` while other generated files use `proto/<service>.proto`.
- Duplicate generated descriptors or mixed generation paths can register the same proto file name more than once in one binary.

Immediate mitigation used:

```bash
kubectl -n agents-im set env deployment/auth-rpc GOLANG_PROTOBUF_REGISTRATION_CONFLICT=warn
kubectl -n agents-im rollout status deploy/auth-rpc --timeout=180s
```

Repository-side compatibility guard:

- `deploy/k8s/deployments.yaml` sets `GOLANG_PROTOBUF_REGISTRATION_CONFLICT=warn` for `auth-rpc` until the protobuf generation paths are normalized.

Long-term fix:

- Regenerate all protobuf artifacts consistently from repository root with stable paths and `go_package` values.
- Avoid committing duplicate generated `.pb.go` outputs for the same proto service.
- Add a runtime import/boot smoke test for RPC binaries that can catch init-time protobuf panics before deployment.

## Pitfall: full Deployment apply can revert images

Do not run `kubectl apply -k deploy/k8s` against production while `deploy/k8s` includes Deployment resources. Applying Deployment manifests can overwrite runtime image tags for services unrelated to the current release.

Current mitigation:

- `scripts/deploy-k3s.sh` renders `deploy/k8s`, substitutes safe immutable application image tags before apply, and still applies Deployment spec/config changes.
- It uses `${IMAGE_TAG}` only for selected services and keeps currently deployed images for non-selected services.
- Each selected backend Deployment uses its own immutable `ghcr.io/wujunhui99/agents_im/<service>:${IMAGE_TAG}` image containing only `/app/service`; the web Deployment uses `web:${IMAGE_TAG}`.
- Shared/infra resources are applied first without application Deployments. Selected application Deployments are then rendered and applied in dependency waves (provider RPCs, `auth`, APIs/workers), one Deployment at a time by default (`DEPLOY_ROLLOUT_PARALLELISM=1`), so a 2C4G node never runs several `maxSurge` pods at once and a rollout cannot start every image pull / dependency-sensitive process simultaneously.
- It does not run post-apply `kubectl set image`; image safety is handled in the rendered manifest before apply.
- Business Deployment manifest images use a placeholder tag instead of a mutable tag, and `scripts/test-no-latest-images.sh` prevents runtime `:latest` usage from returning.
- `scripts/test-deploy-k3s.sh` has regression coverage for web-only and config-only deploys.

Verification:

```bash
bash scripts/test-deploy-k3s.sh
bash scripts/test-no-latest-images.sh
```

## Pitfall: `Recreate` on the shared `web` Deployment blanks uat.agtim.xyz

Observed failure (plain-text body from Traefik, normally 502/503):

```text
no available server
```

`no available server` is Traefik's own body for a router with **zero ready
backends**. It is not an application error, and it disappears on its own once a
pod becomes Ready.

Root cause:

- `Deployment/web` ran `replicas: 1` with `strategy: Recreate`.
- `Service/web:80` is the `/` backend of `agtim.io` (production, plus the old
  `agtim.xyz` / `www.agtim.xyz` / `agenticim.xyz` / `www.agenticim.xyz` / `www.agtim.io` redirect hosts) and `uat.agtim.xyz` (UAT ingress),
  and also serves `/auth/{google,github}/complete`.
- On `kubectl set image deploy/web ...`, a template change or a config-only
  restart, `Recreate` deletes the only pod **before** the replacement is pulled,
  started and Ready. During that window the Service has no endpoints, so Traefik
  answers `no available server`; tens of seconds later the new pod is Ready and
  the site returns 200 again.
- `deploy/k8s/kustomization.yaml` had a blanket Deployment patch that rewrote
  `/spec/strategy` to `Recreate` **at render time**. It silently overrode the
  manifest, so editing only `deploy/k8s/deployments.yaml` would not have fixed
  the rendered output that `scripts/deploy-k3s.sh` applies.

Current posture:

- `Deployment/web` is `RollingUpdate` with `maxUnavailable: 0`, `maxSurge: 1`,
  `minReadySeconds: 10` and `replicas: 1`. UAT stays cheap (no permanent second
  replica); a rollout runs two pods only for its duration.
- No app Deployment uses `hostNetwork` any more, so two pods can coexist on the
  single node and the same RollingUpdate posture applies to every service
  (see the zero-downtime section below).
- `strategy` must be declared in each manifest. Do **not** add a kustomize
  patch for `/spec/strategy`.
- Probes: readiness and liveness use `GET /` on port `http` with
  `timeoutSeconds: 3` (the 1s default can kill a healthy nginx that is
  CPU-throttled at its `100m` limit). Readiness `periodSeconds: 5`. `/` is the
  readiness contract because it only returns 200 when the image really contains
  `index.html`; a missing SPA entry document fails readiness instead of serving
  a blank page.
- No PodDisruptionBudget: `maxUnavailable: 0` already guarantees a Ready pod
  during a rollout, while `minAvailable: 1` on a single replica would block node
  drains on this single-node cluster.

Static gate (`scripts/verify/verify-deploy-static.sh`) asserts: every registry
Deployment (including `web`) is `RollingUpdate` with `maxUnavailable: 0`,
`maxSurge: 1`, `replicas: 1`, `minReadySeconds >= 5` (`web` >= 10), no
`hostNetwork`/`hostPort`, a `preStop` sleep and a 30s grace period; Service
selectors/targetPorts still match the container ports; the `*-uat` Deployments
carry the same posture; no kustomize patch rewrites `/spec/strategy`; every
rendered Deployment declares a strategy; migrations run before `apply_manifests`;
and the web probes hit `/` served by the nginx SPA fallback.

Release-window verification — do not report a web release from
`kubectl get deploy` alone:

```bash
# 1. Endpoints must never reach 0 while the rollout runs.
kubectl -n agents-im get endpoints web -w

# 2. In another shell, poll the public URL during the rollout.
while true; do
  printf '%s ' "$(date +%H:%M:%S)"
  curl -sS -o /dev/null -w '%{http_code}\n' https://uat.agtim.xyz/
  sleep 1
done

# 3. The old pod must stay until the new one is Ready.
kubectl -n agents-im rollout status deploy/web --timeout=180s
kubectl -n agents-im get pods -l app=web -w
```

Expected: `endpoints web` always lists at least one ready address, `curl` never
prints `502`/`503`, and two pods coexist briefly (`maxSurge: 1`) before the old
one terminates.

Shared-environment note: UAT and production share the same `web` Deployment and
the same `web` image. A web release therefore changes the SPA at
`https://agtim.io` and `https://uat.agtim.xyz` at the same time. The rolling
update removes the availability gap; it does not separate the two environments.

Residual risks:

- Requests already in flight on the terminating pod can still be reset while it
  is removed from endpoints. This is a per-request edge, not a window of
  `no available server`.
- A slow GHCR pull now delays the rollout instead of causing an outage. A pull
  that exceeds `rollout status --timeout=180s` still fails the deploy, but the
  old pod keeps serving throughout.
- Cloudflare Tunnel (`/etc/cloudflared/config.yml`, `uat.agtim.xyz` ->
  `http://127.0.0.1:80`) has no origin failover. If Traefik itself is down the
  same plain-text error appears; this fix only covers "no ready web endpoints".

## Zero-downtime rollouts for every app Deployment (issue #704)

### What changed

All application Deployments (`auth`, `social`, `messages`,
`api-gateway`, `msg-gateway`, `oauth`, `admin`, `resource`, `credit`,
`mcp-gateway`, `web`) used `strategy: Recreate`; everything except `web` also
used `hostNetwork: true` + `dnsPolicy: ClusterFirstWithHostNet` and a fixed host
port. `Recreate` deleted the only pod before the replacement was Ready, so every
release had a window with zero Service endpoints.

They now use:

```yaml
strategy: { type: RollingUpdate, rollingUpdate: { maxUnavailable: 0, maxSurge: 1 } }
minReadySeconds: 10
terminationGracePeriodSeconds: 30          # pod spec
lifecycle: { preStop: { exec: { command: ["sleep", "5"] } } }   # container
```

`hostNetwork` and `dnsPolicy: ClusterFirstWithHostNet` were removed from every
app Deployment. Inter-service calls already resolve ClusterIP DNS
(`auth:9090`, `dns:///social:9092`,
`msg-gateway-headless.agents-im.svc.cluster.local:9101`), so no config needed to
change. `agents-im-minio-proxy` (the last `hostNetwork` + `Recreate` workload)
was deleted: MinIO moved in-cluster and `agents-im-minio` selects `app: minio`.
`scripts/deploy-k3s.sh` keeps a tombstone `kubectl delete deployment
agents-im-minio-proxy` so an old cluster prunes it on the next deploy.

### hostNetwork audit (why it was safe to remove it)

| Question | Finding |
| --- | --- |
| External fixed ports? | No. Public traffic enters through Traefik Ingress → ClusterIP Services. The only NodePort is `web:30080`, which is pod-network based. Cloudflare Tunnel maps `uat.agtim.xyz` to Traefik on `127.0.0.1:80`, not to a service port. |
| Source-IP dependent? | No. Traefik preserves the client address via `X-Forwarded-For` / `X-Real-IP`; the pod source IP seen by services is the Traefik pod either way. `RemoteAddr` (the ingress pod IP) is only logged/presence metadata, not used for authorization; gateway request logs add `client_ip` from the forwarded first hop (#886). |
| `hostPort`? | None anywhere in `deploy/`. |
| Ingress/Service coverage? | Every exposed service has a ClusterIP Service; `msg-gateway-headless` (ClusterIP None, `publishNotReadyAddresses: true`) carries the gRPC push fanout. |
| Loopback assumptions? | `auth` dials `127.0.0.1:9090` for its own in-process user service. That stays the pod's own loopback without `hostNetwork`. |
| Health/log/metrics ports? | Probes use the container ports; logs are collected by the Alloy DaemonSet from pod logs; `/metrics` was already cluster-private (ingress must not route it). |

Kept as-is: the `wsfanout` prototype (`Recreate`, not behind Traefik), `loki`
(`Recreate`), Drone, and the `payment-bff` manifest (not part of the
kustomization).

### Release order and resource budget (single node, 2C4G)

`scripts/deploy-k3s.sh` applies shared/infra resources first, then rolls app
Deployments in dependency waves:

1. providers: `social`, `messages`, `resource`, `admin`;
2. `auth` (startup backfill depends on the providers);
3. the rest: `api-gateway`, `msg-gateway`, `oauth`, `mcp-gateway`, `credit`, `web`.

`DEPLOY_ROLLOUT_PARALLELISM` now defaults to **1**: one extra `maxSurge` pod at a
time. Raising it lets N Deployments surge simultaneously and can OOM the node.
The largest app pod is `api-gateway`/`msg-gateway` (50m CPU / 96Mi request,
500m / 512Mi limit), so a single surge adds at most 50m CPU / 96Mi request
(500m / 512Mi limit) while the old pod keeps serving.

Migrations run in `main()` before `apply_manifests`; the Drone path runs
`scripts/migrate-postgres.sh` first and then passes `SKIP_MIGRATIONS=true`. A new
pod therefore never starts against a half-migrated schema.

### Readiness

- `api-gateway /readyz` probes the real RPC targets + Redis (admin/resource
  optional).
- `msg-gateway /readyz` checks the WS server, message backend and presence store.
- `oauth /readyz` pings PostgreSQL.
- `mcp-gateway /readyz` pings PostgreSQL and its RPC backend.
- `credit /healthz` (used for both probes) pings PostgreSQL.
- The gRPC RPCs use TCP readiness: their process builds the DB/model clients
  during startup and exits on failure, so "listening" only happens after the
  dependency wiring succeeded.

### Residual risks

- **Snowflake machine id**: `messages` and `resource` pin
  `AGENTS_IM_SNOWFLAKE_MACHINE_ID=0` because they are single-replica
  Deployments. During the maxSurge window two pods mint ids with machine 0; two
  ids minted in the same millisecond can collide. `messages.message_id` and the
  media primary key reject duplicates, so the symptom is one write error, not
  silent overwrite. The durable fix is a StatefulSet + `POD_NAME` ordinal (or a
  machine-id lease); do it before running these two at a steady replica count > 1.
- **WebSocket connections**: a rolling `msg-gateway` keeps the old pod until the
  new one is Ready, but existing WS connections on the terminating pod are still
  closed by `preStop`/SIGTERM. Clients reconnect; there is no window with zero
  gateway ready endpoints. In-flight RPCs/HTTP requests on the terminating pod
  can be reset in the same way.
- **Prometheus scrape path**: `/metrics` is cluster-private. If an external
  Prometheus scraped `nodeIP:<port>` directly it must switch to the Service/pod
  (the hostNetwork port is gone). The in-cluster Prometheus is unaffected.
- **Direct node-port consumers**: anything that reached a pod through the node
  IP and its host port (not through Ingress) stops working after this change.
  The ingress audit above found none; re-check before deploying custom clients.

### Verification during a rollout

```bash
kubectl -n agents-im get endpoints <service> -w    # never 0 ready addresses
kubectl -n agents-im rollout status deploy/<service> --timeout=180s
kubectl -n agents-im get pods -l app=<service> -w    # 2 pods briefly, then 1
while true; do curl -sS -o /dev/null -w '%{http_code}\n' https://agtim.io/healthz; sleep 1; done
```

### Rollback

`kubectl -n agents-im rollout undo deploy/<service>` reuses the previous
ReplicaSet under the same RollingUpdate policy, so rollback is also
zero-downtime. If the change itself must be reverted, re-apply the previous
manifest (image tag + `Recreate`/`hostNetwork`) — but deleting a hostNetwork
`Recreate` Deployment first is only needed to free host ports, which no longer
exist.

## Pitfall: registry cache export can make hot builds slower

The Drone runner uses a persistent BuildKit container and volume. Go module and build cache mounts therefore survive between builds without uploading a `mode=max` cache to GHCR. Exporting backend registry caches on every `main` build added roughly one minute to the measured hot path while duplicating large snapshots.

Current policy:

- build only detector-selected service images, with bounded parallelism;
- keep `DRONE_EXPORT_BACKEND_CACHE=false` on `deploy-main`;
- retain registry cache import as cold-runner assistance and keep web cache export enabled;
- create the persistent builder with `scripts/ci/buildkitd.toml`: prefer recent cache mounts, cap total BuildKit use near 20GB, and target 30GB free disk;
- inspect BuildKit disk usage during maintenance; buildkitd applies the configured GC policies automatically.

```bash
docker exec buildx_buildkit_agents-im-drone-builder0 buildctl du
```

## Pitfall: config-only deploys still restart services

Config-only changes can still affect runtime because ConfigMaps/Secrets and deployment templates roll pods. Drone now restarts only detector-selected rollout services rather than every app service. Treat config-only deploys as real releases:

- inspect rollout status for affected services;
- inspect logs if readiness does not become green;
- verify the deployed images did not unintentionally change.

## Pitfall: MailRPC endpoint lists must stay list-shaped

`auth-api` exposes `POST /auth/register/email-code`, but the service-layout BFF calls `auth-rpc`; `auth-rpc` owns the Mail RPC client and builds it from `MailRPC.Endpoints`. The endpoint value must be a YAML list in both local examples and k3s configs:

```yaml
MailRPC:
  Endpoints:
    - <third-rpc-service-endpoint>
```

Do not use scalar syntax such as `Endpoints: <third-rpc-service-endpoint>`. The static verification gate rejects scalar `MailRPC.Endpoints` in auth-rpc configs so the email-code path does not boot without a configured mail client.

## Pitfall: hostNetwork concentrates failures on one node

> Historical: app Deployments no longer use `hostNetwork` (issue #704). The
> retired `agents-im-minio-proxy` was the last one; this section is kept for
> debugging any future workload that opts back in.

A `hostNetwork: true` workload makes port conflicts and node-level networking
issues more likely than in ordinary pod networking.

Checks:

```bash
kubectl -n agents-im get deploy,pods -o wide
kubectl -n agents-im describe pod <pod>
```

Look for:

- bind/listen failures;
- readiness probes failing because the service did not bind the expected host port;
- several services scheduled to the same node with conflicting ports.

## Pitfall: PostgreSQL destructive resets invalidate E2E assumptions

When PostgreSQL is cleared, old accounts, profiles, auth credentials, friendships, groups, messages, and media metadata are gone. Do not reuse prior browser sessions or assume old test accounts still exist.

After a reset:

1. confirm schema exists;
2. recreate test accounts using supported auth/register or seed scripts;
3. recreate friendships/conversations if the UI flow requires them;
4. run E2E from a fresh browser/session state.

## PostgreSQL schema introspection commands

Use these on the server without printing credentials:

```bash
docker exec agents-im-postgres sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "\dt public.*"'
docker exec agents-im-postgres sh -lc 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "SELECT table_name,column_name,data_type,is_nullable,column_default FROM information_schema.columns WHERE table_schema='"'"'public'"'"' ORDER BY table_name,ordinal_position"'
```

Do not paste raw environment variables or DSNs into reports.

## Standard failure triage order

1. Identify latest main SHA and corresponding Actions runs.
2. If CI failed, inspect CI logs first.
3. If deploy failed or hangs, inspect deploy logs and k3s state.
4. For `CrashLoopBackOff`, read `--previous` logs before restarting again.
5. Apply the smallest mitigation needed to restore service.
6. Commit durable manifest/script/doc changes so manual fixes are not lost on the next deploy.
7. Re-run local verification and monitor a fresh deploy.
