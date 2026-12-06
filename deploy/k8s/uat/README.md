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

Server-side resources (not stored in git):

- secret `agents-im-secrets-uat` (copy of `agents-im-secrets` with UAT DATABASE_URL / COS bucket)
- configmap `agents-im-etc-uat` (copy of `agents-im-etc` with `*-uat` RPC service names)
- Cloudflare Tunnel ingress rule for `uat.agtim.xyz`

The tunnel rule is in `/etc/cloudflared/config.yml` on the server; `uat.agtim.xyz`
routes to `http://127.0.0.1:80` (Traefik), while production hosts use HTTPS origin.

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
