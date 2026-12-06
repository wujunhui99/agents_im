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
- Credit service is not deployed for UAT yet; its `credit` schema is shared.
