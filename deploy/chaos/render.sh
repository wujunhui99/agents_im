#!/usr/bin/env bash
# Render the isolated chaos app overlay with a pinned image tag and refuse to
# emit anything that could touch production.
#
# Usage:
#   CHAOS_IMAGE_TAG=<immutable-sha> ./deploy/chaos/render.sh > /tmp/chaos-app.yaml
#   CHAOS_IMAGE_TAG=<sha> ./deploy/chaos/render.sh | kubectl apply --dry-run=server -f -
#   CHAOS_IMAGE_TAG=<sha> ./deploy/chaos/render.sh | kubectl apply -f -
#
# The overlay borrows files from deploy/k8s, so it needs
# --load-restrictor LoadRestrictionsNone; that is why this wrapper exists.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")"

: "${CHAOS_IMAGE_TAG:?set CHAOS_IMAGE_TAG to an immutable image tag (a commit sha, never 'latest')}"

if [[ "${CHAOS_IMAGE_TAG}" == "latest" || "${CHAOS_IMAGE_TAG}" == "__IMAGE_TAG_REQUIRED__" ]]; then
  echo "CHAOS_IMAGE_TAG must be an immutable tag, got '${CHAOS_IMAGE_TAG}'" >&2
  exit 1
fi

if ! command -v envsubst >/dev/null 2>&1; then
  echo "envsubst is required (gettext); on macOS: brew install gettext" >&2
  exit 1
fi

rendered="$(mktemp)"
trap 'rm -f "${rendered}"' EXIT

kubectl kustomize --load-restrictor LoadRestrictionsNone app > "${rendered}"

# ---- isolation assertions -------------------------------------------------
# These fail the render instead of letting a future base edit leak into the
# drill. Keep them strict: this output is applied by humans under time pressure.
fail() {
  echo "REFUSING to emit chaos manifests: $*" >&2
  exit 1
}

if grep -qE '^[[:space:]]*namespace:[[:space:]]*agents-im[[:space:]]*$' "${rendered}"; then
  fail "a resource still targets namespace agents-im"
fi
if grep -q 'agents-im\.svc\.cluster\.local' "${rendered}"; then
  fail "a production in-cluster DNS name is present"
fi
if grep -qE '^[[:space:]]*hostNetwork:[[:space:]]*true' "${rendered}"; then
  fail "hostNetwork: true is present"
fi
if grep -qE '^[[:space:]]*nodePort:' "${rendered}"; then
  fail "a NodePort is present"
fi
if grep -qE '^kind:[[:space:]]*(Ingress|ClusterIssuer|DaemonSet|PersistentVolumeClaim)$' "${rendered}"; then
  fail "an ingress/cluster-scoped/observability resource leaked into the overlay"
fi
if grep -q '__IMAGE_TAG_REQUIRED__' "${rendered}"; then
  fail "an image tag was not substituted"
fi

envsubst '${CHAOS_IMAGE_TAG}' < "${rendered}"
echo "render OK: isolated app overlay (namespace agents-im-chaos only)" >&2
