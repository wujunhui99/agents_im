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

Server-side resources (not stored in git):

- secret `agents-im-secrets-uat` (copy of `agents-im-secrets` with UAT DATABASE_URL / COS bucket)
- configmap `agents-im-etc-uat` (copy of `agents-im-etc` with `*-uat` RPC service names)
- Cloudflare Tunnel ingress rule for `uat.agtim.xyz`

The tunnel rule is in `/etc/cloudflared/config.yml` on the server; `uat.agtim.xyz`
routes to `http://127.0.0.1:80` (Traefik), while production hosts use HTTPS origin.

## Shared `web` Deployment

UAT does **not** have its own frontend workload. `uat.agtim.xyz/` (and
`/auth/{google,github}/complete`) is served by the same `Deployment/web` and the
same `web` image as production `agtim.xyz`.

Consequences:

- A `web` release changes the SPA for production and UAT at the same time. There
  is no separate UAT frontend version to roll back to.
- `Deployment/web` now uses `RollingUpdate` with `maxUnavailable: 0`,
  `maxSurge: 1` and `minReadySeconds: 10`. A web rollout keeps at least one
  Ready pod behind Traefik, but the release window still touches both hosts: UAT
  will briefly run the new bundle before production does, or the other way
  around, depending on which pod the Service balances to.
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
7 UAT pods
requests: 7 x 20m CPU / 64Mi = 140m CPU / 448Mi
limits:   7 x 200m CPU / 256Mi = 1.4 CPU / 1.75Gi
node used: ~2.50GiB -> ~2.57GiB (+~71MiB, page cache included)
```

## Isolation

- `public` schema is production; `uat` schema is UAT.
- UAT role has `search_path=uat`, so all unqualified model queries stay in UAT.
- Hardcoded `"public".` qualifiers were removed in commit `c5647e26`.
- Credit service is not deployed for UAT yet; its `credit` schema is shared.

## OAuth clients

UAT uses dedicated OAuth clients, not the production ones:

| Provider | Client ID | Redirect URI |
|---|---|---|
| Google | `771247481758-72ml23qja3vfh5dm1ukb8hdr905n3gs1.apps.googleusercontent.com` | `https://uat.agtim.xyz/auth/google/callback` |
| GitHub | `Ov23li2UvacKP2v3OvIi` | `https://uat.agtim.xyz/auth/github/callback` |

Client secrets live only in the server-side secret `agents-im-secrets-uat`
as `GOOGLE_CLIENT_SECRET` / `GITHUB_CLIENT_SECRET`. Never commit them.
