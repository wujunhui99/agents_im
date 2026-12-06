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
- Shared/infra resources are applied first without application Deployments. Selected application Deployments are then rendered and applied in dependency waves (provider RPCs, `user-rpc`, APIs/workers), with at most four concurrent rollouts per batch, so `Recreate` cannot start every image pull and dependency-sensitive process simultaneously.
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
- `Service/web:80` is the `/` backend of **both** `agtim.xyz` (production) and
  `uat.agtim.xyz` (UAT ingress), and also serves `/auth/{google,github}/complete`.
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
- `web` is the only workload without `hostNetwork`, so two pods can coexist.
  Every other Deployment stays `Recreate`: they bind a fixed host port on the
  single node, so a second pod would collide and the rollout would deadlock.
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

Static gate (`scripts/verify/verify-deploy-static.sh`) asserts: `web` is
`RollingUpdate` with `maxUnavailable: 0`, `maxSurge: 1`, `replicas: 1` and
`minReadySeconds >= 10`; every other Deployment is `Recreate`; no kustomize
patch rewrites `/spec/strategy`; every rendered Deployment declares a strategy;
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
`https://agtim.xyz` and `https://uat.agtim.xyz` at the same time. The rolling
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

Most backend deployments use `hostNetwork: true`. This makes port conflicts and node-level networking issues more likely than in ordinary pod networking.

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
