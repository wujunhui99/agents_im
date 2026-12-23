# Database migrations

- `uat` uses the UAT DSN (`database_url_uat`, schema `uat`); `main` uses the
  production DSN (`database_url_prod`, `public` schema). Never share a DSN or a
  Woodpecker secret across environments.
- Migrations run only from the integration branch (`uat` or `main`) after the
  change is merged. Feature branches never run database migrations.
- A published migration file is immutable. Create a new numbered migration
  instead of editing one that has already been applied; the migrator checks
  `schema_migrations` checksums and refuses drift.
- Migrations run with `scripts/migrate-postgres.sh --host-psql`, one SQL file
  per transaction. Service workflows depend on the migration workflow when it
  is present in the same pipeline.
- Prefer additive, expand/contract changes that are compatible with the
  previous application version. Backfills, drops, and other destructive
  changes need an explicit maintenance plan and backup.

Retry note: UAT migration needs the owner role with `search_path=uat`; the app role is not allowed to create migration tables.

Production migration ledger baseline verified on 2026-12-23; new migrations are tracked from this point.
