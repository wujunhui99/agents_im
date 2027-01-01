# Monorepo CI/CD

The repository builds multiple services from one tree. A push must build and
deploy only the services affected by the changed paths.

## Layout

```
.woodpecker/
  auth.yaml
  social.yaml
  messages.yaml
  msg-gateway.yaml
  api-gateway.yaml
  resource.yaml
  auth.yaml
  credit.yaml
  web.yaml
  mcp-gateway.yaml   # build only (no UAT workload)
  admin.yaml     # build only (no UAT workload)
  payment-bff.yaml   # build only (shared with production)
  migration.yaml     # db/migrations/**, run once
  ci-config.yaml     # .woodpecker/** YAML validation
```

`scripts/ci/service-map.yaml` is the reviewable mapping of service path,
UAT Deployment and container name.

## Path rules

Each service workflow uses `when.path.include` with:

- its own `service/<name>/**`;
- `pkg/**`, `go.mod`, `go.sum`, `Dockerfile`;
- `deploy/k8s/deployments.yaml`, `deploy/k8s/uat.yaml`, `deploy/k8s/etc/**`;
- `scripts/services.json`.

Changing a shared path intentionally fans out to every Go service. That is
deliberate: over-building is safer than shipping a stale shared package.

PR verification (`.woodpecker/pr-verify.yaml`) runs `go test` for the changed
Go packages through buildkitd (`ci/pr-go-tests.Dockerfile`); pushes to
`main`/`uat` do not rerun unit tests.

## Build and deploy

- BuildKit (`ci/buildkitd`, persistent PVC) builds
  `zot.ci.svc.cluster.local:5000/agents-im/<service>:<sha>`.
  See [BUILDKIT.md](BUILDKIT.md) for deployment, cache/GC, rollback and
  benchmarks. Go services must build `--opt target=backend` because the root
  Dockerfile's final stage is `web`.
- Kubelet pulls the same image through `127.0.0.1:30500` (K3s registry config).
- Deploy steps use `ci/woodpecker-deployer-kubeconfig` and patch only the
  matching `<service>-uat` Deployment.
- Unchanged services are neither built nor restarted.
- Images are tagged with `CI_COMMIT_SHA`; there is no `latest` deploy.

## Migration

`migration.yaml` is a separate workflow, so it runs once per migration change,
not once per service. It requires the Woodpecker secret `database_url` and uses:

```bash
bash scripts/migrate-postgres.sh --host-psql
```

Run it only against the intended database; production migrations need a
separate approval/environment.

## CI config validation

`ci-config.yaml` runs on `.woodpecker/**` and parses every workflow with PyYAML.
Locally, use the real linter:

```bash
woodpecker-cli lint .woodpecker/credit.yaml
```

## Adding a service

1. Add its path and UAT target to `scripts/ci/service-map.yaml`.
2. Add a workflow using the same template.
3. Add shared paths so `pkg/**` / `go.mod` / `Dockerfile` changes fan out.
4. Add a Woodpecker repo secret only if the build needs one.

## Registry retention

The dedicated CI host runs Zot and buildkitd outside the Kubernetes cluster.
`scripts/ci/prune-zot-tags.py` runs daily from the `ci-zot-prune` systemd
timer there. It keeps the tags referenced by current Deployments in the
`agents-im` namespace plus the most recent 5 tags per repository (override
with `--keep-recent`), deletes the rest through the registry API, and lets
Zot `storage.gc=true` reclaim the blobs. Preview with
`--dry-run --verbose`. The script reads the `zot_username`/`zot_password`
Woodpecker secrets from the SQLite database at runtime; never copy them into
unit files or logs.
