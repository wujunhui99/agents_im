#!/usr/bin/env bash
# UAT social-login routing gate.
#
# Regression: /auth/google/complete and /auth/github/complete were routed to
# oauth-uat while the SPA completion page lives in the web image, so a real
# Google login ended on oauth's "404 page not found". A duplicate
# Ingress/agents-im-uat in deploy/k8s/uat.yaml could also silently restore that
# route on the next workload deploy. This gate pins the single UAT ingress and
# the UAT-only OAuth URLs so neither can regress without a test failure.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "${SCRIPT_DIR}/lib.sh"
cd "$(git rev-parse --show-toplevel)"

require_files \
  deploy/k8s/ingress-uat.yaml \
  deploy/k8s/uat.yaml \
  deploy/k8s/configmap.yaml

python3 - <<'PY'
import glob
import sys
import yaml


def load_all(path):
    with open(path, encoding="utf-8") as f:
        return [doc for doc in yaml.safe_load_all(f) if doc]


def fail(message):
    print(f"verify-uat-oauth: {message}", file=sys.stderr)
    sys.exit(1)


ingress_docs = load_all("deploy/k8s/ingress-uat.yaml")
ingresses = [doc for doc in ingress_docs if doc.get("kind") == "Ingress"]
if len(ingresses) != 1:
    fail(f"deploy/k8s/ingress-uat.yaml must define exactly one Ingress, found {len(ingresses)}")
ingress = ingresses[0]
if ingress.get("metadata", {}).get("name") != "agents-im-uat":
    fail("deploy/k8s/ingress-uat.yaml must own Ingress agents-im-uat")

rules = ingress.get("spec", {}).get("rules") or []
hosts = [rule.get("host") for rule in rules]
if hosts != ["uat.agtim.xyz"]:
    fail(f"UAT ingress hosts = {hosts!r}, want ['uat.agtim.xyz']")

routes = {}
for rule in rules:
    for path in (rule.get("http") or {}).get("paths") or []:
        backend = (path.get("backend") or {}).get("service") or {}
        port = ((backend.get("port") or {}).get("number"))
        routes[path.get("path")] = (path.get("pathType"), backend.get("name"), port)

expected = {
    "/auth/google/start": ("Exact", "oauth-uat", 8089),
    "/auth/google/callback": ("Exact", "oauth-uat", 8089),
    "/auth/google/exchange": ("Exact", "oauth-uat", 8089),
    "/auth/google/complete": ("Prefix", "web-uat", 80),
    "/auth/github/start": ("Exact", "oauth-uat", 8089),
    "/auth/github/callback": ("Exact", "oauth-uat", 8089),
    "/auth/github/exchange": ("Exact", "oauth-uat", 8089),
    "/auth/github/complete": ("Prefix", "web-uat", 80),
    "/auth": ("Prefix", "api-gateway-uat", 8080),
    "/credit": ("Prefix", "credit-uat", 8092),
    "/ws": ("Prefix", "msg-gateway-uat", 8084),
    "/": ("Prefix", "web-uat", 80),
}
for path, want in expected.items():
    got = routes.get(path)
    if got != want:
        fail(f"UAT ingress route {path} = {got!r}, want {want!r}")

# The completion page is an SPA document owned by the web image. Routing it to
# oauth-uat (or any oauth backend) is the exact 404 regression this gate exists
# for, in UAT and in production.
for manifest in glob.glob("deploy/k8s/*.yaml"):
    for doc in load_all(manifest):
        if doc.get("kind") != "Ingress":
            continue
        for rule in doc.get("spec", {}).get("rules") or []:
            for path in (rule.get("http") or {}).get("paths") or []:
                service = ((path.get("backend") or {}).get("service") or {}).get("name") or ""
                if str(path.get("path", "")).endswith("/complete") and service.startswith("oauth"):
                    fail(f"{manifest}: {path.get('path')} must go to web, not {service}")

# A second Ingress with the same name would replace this one when
# `kubectl apply -f deploy/k8s/uat.yaml` runs. There must be one owner only.
owners = []
for manifest in glob.glob("deploy/k8s/*.yaml"):
    for doc in load_all(manifest):
        if doc.get("kind") == "Ingress" and doc.get("metadata", {}).get("name") == "agents-im-uat":
            owners.append(manifest)
if owners != ["deploy/k8s/ingress-uat.yaml"]:
    fail(f"Ingress agents-im-uat must be defined once in deploy/k8s/ingress-uat.yaml, found {owners!r}")

uat_docs = load_all("deploy/k8s/uat.yaml")
if any(doc.get("kind") == "Ingress" for doc in uat_docs):
    fail("deploy/k8s/uat.yaml must not define an Ingress (routing lives in ingress-uat.yaml)")

# Session isolation: every UAT workload that touches Redis must use DB 1 and
# run with AGENTS_IM_ENV=uat, so a UAT login can never write the production
# active-session keys (Redis DB 0 / production schema). oauth-uat and
# identity-rpc-uat are the two services that persist a social login session.
session_owners = set()
for doc in uat_docs:
    if doc.get("kind") != "Deployment":
        continue
    name = doc.get("metadata", {}).get("name", "")
    env = {}
    for container in ((doc.get("spec", {}).get("template", {}).get("spec", {}) or {}).get("containers") or []):
        for entry in container.get("env") or []:
            if "value" in entry:
                env[entry.get("name")] = entry["value"]
    if "REDIS_DB" in env or "AGENTS_IM_ENV" in env:
        if env.get("REDIS_DB") != "1":
            fail(f"{name}: REDIS_DB = {env.get('REDIS_DB')!r}, want '1' for UAT isolation")
        if env.get("AGENTS_IM_ENV") != "uat":
            fail(f"{name}: AGENTS_IM_ENV = {env.get('AGENTS_IM_ENV')!r}, want 'uat'")
        session_owners.add(name)
for required in ("oauth-uat", "identity-rpc-uat"):
    if required not in session_owners:
        fail(f"{required} must declare AGENTS_IM_ENV=uat and REDIS_DB=1")

oauth = None
for doc in uat_docs:
    if doc.get("kind") == "Deployment" and doc.get("metadata", {}).get("name") == "oauth-uat":
        oauth = doc
        break
if oauth is None:
    fail("deploy/k8s/uat.yaml: Deployment oauth-uat is required")

env = {}
for item in ((oauth.get("spec", {}).get("template", {}).get("spec", {}) or {}).get("containers") or []):
    for entry in item.get("env") or []:
        if "value" in entry:
            env[entry.get("name")] = entry["value"]

uat_expected = {
    "AGENTS_IM_ENV": "uat",
    "REDIS_DB": "1",
    "GOOGLE_REDIRECT_URL": "https://uat.agtim.xyz/auth/google/callback",
    "GOOGLE_COMPLETE_URL": "https://uat.agtim.xyz/auth/google/complete",
    "GITHUB_REDIRECT_URL": "https://uat.agtim.xyz/auth/github/callback",
    "GITHUB_COMPLETE_URL": "https://uat.agtim.xyz/auth/github/complete",
    # UAT is not a .agtim.io subdomain: keep host-only cookies and no mail return.
    "SSO_COOKIE_DOMAIN": "",
    "MAIL_WEB_BASE_URL": "",
    # Seoul 集群直连 Google OIDC；cimd.agtim.xyz 已无公网 DNS 记录，配置
    # fetch proxy 会让 /auth/google/start 在 discovery 阶段 503。
    "GOOGLE_FETCH_PROXY": "",
}
for key, want in uat_expected.items():
    got = env.get(key)
    if got != want:
        fail(f"oauth-uat env {key} = {got!r}, want {want!r}")

# The shared configmap still carries the production defaults; UAT must override
# every OAuth URL above, and production must never point at UAT.
configmap = (load_all("deploy/k8s/configmap.yaml")[0].get("data") or {})
if configmap.get("GOOGLE_REDIRECT_URL") != "https://agtim.io/auth/google/callback":
    fail("production configmap GOOGLE_REDIRECT_URL changed")
if configmap.get("GOOGLE_COMPLETE_URL") != "https://agtim.io/auth/google/complete":
    fail("production configmap GOOGLE_COMPLETE_URL changed")
for key, value in configmap.items():
    if isinstance(value, str) and "uat.agtim.xyz" in value:
        fail(f"production configmap {key} must not reference uat.agtim.xyz")

print("verify-uat-oauth: ok")
PY
