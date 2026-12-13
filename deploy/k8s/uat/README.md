# UAT environment (Plan A)

Same images, separate workloads, same Kubernetes cluster and PostgreSQL instance.
Data is isolated by schema/Redis DB/COS bucket.

```
host:        uat.agtim.xyz
namespace:   agents-im
DB:          same database, schema `uat` (role `agents_im_uat`, search_path=uat)
Redis:       DB 1
COS:         agents-im-oss-uat-1258497695
images:      ghcr.io/wujunhui99/agents_im/*:uat1
```

## Apply

```bash
kubectl apply -f deploy/k8s/uat.yaml
kubectl apply -f deploy/k8s/ingress-uat.yaml
```

`deploy/k8s/ingress-uat.yaml` is the **only** Ingress that defines
`agents-im-uat`. `deploy/k8s/uat.yaml` used to contain a second Ingress with the
same name whose `/auth/google` and `/auth/github` prefixes sent
`/auth/{google,github}/complete` to `oauth-uat`; because the two manifests owned
the same object, applying `uat.yaml` after a routing fix silently restored the
broken 404 route. Do not reintroduce an Ingress into `uat.yaml`; the static gate
`scripts/verify/verify-uat-oauth.sh` fails if a second owner appears.

UAT social-login routing:

| Path | Backend |
| --- | --- |
| `/auth/google/start`, `/callback`, `/exchange` | `oauth-uat:8089` |
| `/auth/google/complete` | `web:80` (SPA completion page) |
| `/auth/github/start`, `/callback`, `/exchange` | `oauth-uat:8089` |
| `/auth/github/complete` | `web:80` (SPA completion page) |
| other `/auth/*` | `api-gateway-uat:8080` |
| `/credit/*` | `credit-uat:8092` |

## UAT-only routes ConfigMap

`api-gateway-uat` reads `agents-im-routes-uat`, not the shared `agents-im-routes`
that the production `api-gateway` mounts. The route table is validated against the
binary's compiled handler names at startup, so a UAT-only route added to the shared
ConfigMap would make the not-yet-upgraded production gateway crashloop on its next
restart. Publish the UAT table with:

```bash
kubectl -n agents-im create configmap agents-im-routes-uat \
  --from-file=routes.yaml=deploy/k8s/routes.yaml --dry-run=client -o yaml | kubectl apply -f -
```

Server-side resources (not stored in git):

- secret `agents-im-secrets-uat` (copy of `agents-im-secrets` with UAT DATABASE_URL / COS bucket)
- configmap `agents-im-etc-uat` (copy of `agents-im-etc` with `*-uat` RPC service names)
- Cloudflare Tunnel ingress rule for `uat.agtim.xyz`

⚠️ `agents-im-etc-uat` is a manual copy, and the **gateway downlink target is
easy to get wrong**: `msg-rpc.yaml` must not keep the production
`Gateway.Target: msg-gateway-headless…`, because that Service selects
`app: msg-gateway` (production pods only). UAT WebSocket clients connect to
`msg-gateway-uat`, so a broadcast to the production gateway is silently
`routed/offline` and no realtime frame ever reaches the browser. `uat.yaml`
already pins `MESSAGES_GATEWAY_TARGET=msg-gateway-uat-headless.agents-im.svc.cluster.local:9101`
on `Deployment/msg-rpc-uat` (the env override wins over the ConfigMap since the
agent-reply realtime fix), and `Service/msg-gateway-uat-headless` provides the
UAT-only fanout endpoint. When (re)creating the ConfigMap, set the same value in
`msg-rpc.yaml` so a rollback to an older image still routes UAT pushes
correctly. `scripts/verify/verify-deploy-static.sh` fails if the Service or the
env override disappears.

The tunnel rule is in `/etc/cloudflared/config.yml` on the server; `uat.agtim.xyz`
routes to `http://127.0.0.1:80` (Traefik), while production hosts use HTTPS origin.

## Rollout strategy

Every `*-uat` Deployment is `RollingUpdate` with `maxUnavailable: 0`,
`maxSurge: 1`, `minReadySeconds: 10`, `terminationGracePeriodSeconds: 30` and a
`preStop: sleep 5` hook, and none uses `hostNetwork`. A UAT release therefore
starts the replacement pod, waits for `/readyz` (or the gRPC/TCP readiness
probe) and only then removes the old pod; Service endpoints never reach zero.

Apply/roll one UAT workload at a time on the 2C4G node (a surge adds one pod):

```bash
kubectl -n agents-im rollout status deploy/<service>-uat --timeout=180s
kubectl -n agents-im get endpoints <service>-uat -w
```

`deploy/k8s/uat.yaml` is applied by hand, not by `scripts/deploy-k3s.sh`, so the
production release waves do not cover it. Use `kubectl apply` on a single
changed workload when possible.

## Shared `web` Deployment

UAT does **not** have its own frontend workload. `uat.agtim.xyz/` (and
`/auth/{google,github}/complete`) is served by the same `Deployment/web` and the
same `web` image as production `agtim.xyz`.

Consequences:

- A `web` release changes the SPA for production and UAT at the same time. There
  is no separate UAT frontend version to roll back to.
- `Deployment/web` uses `RollingUpdate` with `maxUnavailable: 0`,
  `maxSurge: 1` and `minReadySeconds: 10` (same as the `*-uat` workloads). A web
  rollout keeps at least one Ready pod behind Traefik, but the release window
  still touches both hosts: UAT will briefly run the new bundle before
  production does, or the other way around, depending on which pod the Service
  balances to.
- Before this fix the shared Deployment used `Recreate`, so each web release
  deleted the only pod and both hosts answered Traefik's plain-text
  `no available server` for tens of seconds. See
  `docs/deployment-k3s-pitfalls.md`.
- Verify a web release during the rollout window (endpoints, not just
  `kubectl get deploy`):

  ```bash
  kubectl -n agents-im get endpoints web -w
  while true; do curl -sS -o /dev/null -w '%{http_code}\n' https://uat.agtim.xyz/; sleep 1; done
  ```

Do not scale `web` up permanently for UAT: the 2C4G node is the constraint, and
`maxUnavailable: 0` already provides availability during rollouts.

## Resource usage

Measured idle on the 2C4G node:

```
8 UAT pods in deploy/k8s/uat.yaml (identity/social/msg-rpc/resource-rpc,
api-gateway/msg-gateway/oauth/credit)
requests: 8 x 20m CPU / 64Mi = 160m CPU / 512Mi
limits:   8 x 200m CPU / 256Mi = 1.6 CPU / 2Gi
node used: ~2.50GiB -> ~2.57GiB (+~71MiB, page cache included)
```

A rolling update adds one surge pod (20m/64Mi request, 200m/256Mi limit) for the
duration of that rollout; the deploy script defaults to one Deployment at a time
so UAT and production surges never stack up.

## Isolation

- `public` schema is production; `uat` schema is UAT.
- UAT role has `search_path=uat`, so all unqualified model queries stay in UAT.
- Hardcoded `"public".` qualifiers were removed in commit `c5647e26`.
- Credit runs as `credit-uat`; `uat.agtim.xyz/credit` forwards the browser JWT to
  `credit-uat:8092`. Its `credit` schema is shared with production.

## OAuth clients

UAT uses dedicated OAuth clients, not the production ones:

| Provider | Client ID | Redirect URI |
|---|---|---|
| Google | `771247481758-72ml23qja3vfh5dm1ukb8hdr905n3gs1.apps.googleusercontent.com` | `https://uat.agtim.xyz/auth/google/callback` |
| GitHub | `Ov23li2UvacKP2v3OvIi` | `https://uat.agtim.xyz/auth/github/callback` |

Client secrets live only in the server-side secret `agents-im-secrets-uat`
as `GOOGLE_CLIENT_SECRET` / `GITHUB_CLIENT_SECRET`. Never commit them.

## Google OIDC egress

The Seoul cluster reaches `accounts.google.com`, `oauth2.googleapis.com` and
`www.googleapis.com` directly, so both environments must leave
`GOOGLE_FETCH_PROXY` empty. `cimd.agtim.xyz` (the old CIMD fetch proxy worker)
has no public DNS record any more. Pointing `GOOGLE_FETCH_PROXY` at it makes
every `/auth/google/start` fail during OIDC discovery with
`dial tcp: lookup cimd.agtim.xyz ... no such host`, which the API reports as
`SERVICE_UNAVAILABLE` / `google login provider is unavailable`.

Check the live Deployments after applying manifests:

```bash
kubectl -n agents-im get deploy oauth oauth-uat \
  -o jsonpath='{range .items[*]}{.metadata.name}: {range .spec.template.spec.containers[0].env[?(@.name=="GOOGLE_FETCH_PROXY")]}{.value}{end}{"\n"}{end}'
```

If either Deployment still has the old proxy env, the deploy owner removes it
(this triggers a normal rolling update):

```bash
kubectl -n agents-im set env deploy/oauth GOOGLE_FETCH_PROXY- GOOGLE_FETCH_SECRET-
kubectl -n agents-im set env deploy/oauth-uat GOOGLE_FETCH_PROXY- GOOGLE_FETCH_SECRET-
```

Production uses its own OAuth client
(`771247481758-l3p445ff8pb0o9vmqn9ngpbra3vth4tu.apps.googleusercontent.com`) with
redirect URI `https://agtim.xyz/auth/google/callback`. Both redirect URIs must
exist in the corresponding Google Cloud Console client. If Google shows
`redirect_uri_mismatch`, add the exact URI there; this repository cannot change
Google Console.

Verify after rollout (expect `302` and a `Location` on `accounts.google.com`):

```bash
curl -sS -o /dev/null -w '%{http_code} %{redirect_url}\n' https://uat.agtim.xyz/auth/google/start
curl -sS -o /dev/null -w '%{http_code} %{redirect_url}\n' https://agtim.xyz/auth/google/start
```

The oauth service logs the real provider error, keyed by the response
`trace_id`, e.g. `google oauth: start: provider unavailable
(reason=oidc_discovery): ...`. It never logs the client secret.
