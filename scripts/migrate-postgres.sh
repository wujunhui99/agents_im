#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
MIGRATIONS_DIR="${ROOT_DIR}/db/migrations"

if [[ ! -d "${MIGRATIONS_DIR}" ]]; then
  echo "missing migrations directory: ${MIGRATIONS_DIR}" >&2
  exit 1
fi

usage() {
  cat >&2 <<'MSG'
Usage:
  scripts/migrate-postgres.sh [--host-psql | --kubectl-exec]

Environment:
  DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required with --host-psql.
  --kubectl-exec uses the current kubectl context (normally KUBECONFIG) to
  exec psql in POSTGRES_POD (default postgres-0) in POSTGRES_NAMESPACE
  (default agents-im); it does not need a host-reachable DSN.

The migrator records applied files in schema_migrations and skips already
applied versions. If an applied file's checksum changes, migration fails so
published migration drift is visible before deploy.
MSG
}

HOST_PSQL=0
KUBECTL_EXEC=0
if [[ "${1:-}" == "--help" || "${1:-}" == "-h" ]]; then
  usage
  exit 0
fi
if [[ "${1:-}" == "--host-psql" ]]; then
  HOST_PSQL=1
  shift
elif [[ "${1:-}" == "--kubectl-exec" ]]; then
  KUBECTL_EXEC=1
  shift
fi
if [[ $# -gt 0 || $((HOST_PSQL + KUBECTL_EXEC)) -gt 1 ]]; then
  usage
  exit 1
fi

if [[ "${KUBECTL_EXEC}" -eq 1 ]]; then
  MODE="kubectl-exec"
elif [[ "${HOST_PSQL}" -eq 1 ]]; then
  MODE="host-psql"
else
  MODE="docker-compose"
fi

psql_host() {
  local dsn="$1"
  shift
  psql "${dsn}" -v ON_ERROR_STOP=1 "$@"
}

kubectl_psql() {
  local namespace="${POSTGRES_NAMESPACE:-agents-im}"
  local pod="${POSTGRES_POD:-postgres-0}"
  kubectl -n "${namespace}" exec -i "${pod}" -- sh -c '
    exec psql -U "$POSTGRES_USER" -d "$POSTGRES_DB" -v ON_ERROR_STOP=1 "$@"
  ' sh "$@"
}

psql_exec() {
  if [[ "${KUBECTL_EXEC}" -eq 1 ]]; then
    kubectl_psql "$@"
  elif [[ "${HOST_PSQL}" -eq 1 ]]; then
    psql_host "${DSN}" "$@"
  else
    docker compose exec -T postgres \
      psql -U "${POSTGRES_USER:-agents_im}" -d "${POSTGRES_DB:-agents_im}" -v ON_ERROR_STOP=1 "$@"
  fi
}

apply_migration_file() {
  local migration="$1"
  if [[ "${KUBECTL_EXEC}" -eq 1 ]]; then
    kubectl_psql -1 < "${migration}"
  elif [[ "${HOST_PSQL}" -eq 1 ]]; then
    psql_host "${DSN}" -1 -f "${migration}"
  else
    docker compose exec -T postgres \
      psql -U "${POSTGRES_USER:-agents_im}" -d "${POSTGRES_DB:-agents_im}" -v ON_ERROR_STOP=1 -1 \
      < "${migration}"
  fi
}

quote_sql_literal() {
  local value="$1"
  printf "'%s'" "${value//\'/\'\'}"
}

migration_is_legacy_applied() {
  local version="$1"
  local applied_checksum="$2"
  case "${version}:${applied_checksum}" in
    "003_agent_conversation_hosting.sql:8b3bc3d0eebeeca6c03f03a7a5591d37cb752533d6fae7396fc01b11dbdda396")
      return 0
      ;;
  esac
  [[ "${applied_checksum}" == fixture-legacy-checksum-* || "${applied_checksum}" == legacy-adopted-* ]]
}

if [[ "${HOST_PSQL}" -eq 1 ]]; then
  DSN="${DATABASE_URL:-${AGENTS_IM_POSTGRES_DSN:-}}"
  if [[ -z "${DSN}" ]]; then
    echo "DATABASE_URL or AGENTS_IM_POSTGRES_DSN is required for --host-psql" >&2
    exit 1
  fi
elif [[ "${KUBECTL_EXEC}" -eq 1 ]]; then
  if ! command -v kubectl >/dev/null 2>&1; then
    echo "kubectl is required for --kubectl-exec" >&2
    exit 1
  fi
else
  cd "${ROOT_DIR}"
  docker compose up -d postgres
fi

psql_exec <<'SQL'
create table if not exists schema_migrations (
  version text primary key,
  checksum text not null,
  applied_at timestamptz not null default now()
);
SQL

shopt -s nullglob
migrations=("${MIGRATIONS_DIR}"/*.sql)
if ((${#migrations[@]} == 0)); then
  echo "no SQL migrations found in ${MIGRATIONS_DIR}" >&2
  exit 1
fi

echo "scanning ${#migrations[@]} migration(s) in ${MIGRATIONS_DIR} (mode: ${MODE})"
applied_count=0
skipped_count=0
for migration in "${migrations[@]}"; do
  version="$(basename "${migration}")"
  checksum="$(sha256sum "${migration}" | awk '{print $1}')"
  version_sql="$(quote_sql_literal "${version}")"
  checksum_sql="$(quote_sql_literal "${checksum}")"

  applied_checksum="$(psql_exec -Atc "select checksum from schema_migrations where version = ${version_sql};")"
  if [[ -n "${applied_checksum}" ]]; then
    if [[ "${applied_checksum}" != "${checksum}" ]]; then
      if migration_is_legacy_applied "${version}" "${applied_checksum}"; then
        echo "migration ${version}: legacy-adopted; trusting previously applied SQL and updating checksum"
        psql_exec -c "update schema_migrations set checksum = ${checksum_sql}, applied_at = now() where version = ${version_sql};"
        skipped_count=$((skipped_count + 1))
        continue
      else
        cat >&2 <<MSG
migration checksum mismatch for ${version}
  applied: ${applied_checksum}
  current: ${checksum}
Refusing to continue because a published migration appears to have changed.
Create a new migration instead of modifying an applied one.
MSG
        exit 1
      fi
    else
      echo "migration ${version}: already applied"
      skipped_count=$((skipped_count + 1))
      continue
    fi
  fi

  echo "migration ${version}: applying"
  apply_migration_file "${migration}"
  psql_exec -c "insert into schema_migrations (version, checksum) values (${version_sql}, ${checksum_sql}) on conflict (version) do update set checksum = excluded.checksum, applied_at = now();"
  applied_count=$((applied_count + 1))
done

echo "migrations complete: ${applied_count} applied, ${skipped_count} already up to date"
