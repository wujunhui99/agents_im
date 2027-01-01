package credit

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/publicid"
)

// PostgresStore is the PostgreSQL implementation of Store. Every balance
// mutation runs in one transaction that first locks the account row, then
// lazily expires grants, then applies the requested operation. Reads take the
// lock-free path unless the lazy-expiry gate is due, and the most recent
// balance is kept in a short-lived process cache (see balance_cache.go).
type PostgresStore struct {
	pool    *pgxpool.Pool
	balance *balanceCache
}

// schemaIdentifierPattern bounds the optional search_path schema to a single
// SQL identifier; it is applied as a connection startup parameter, never
// interpolated into queries.
var schemaIdentifierPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// applySearchPath sets the pool's connection search_path when schema is
// non-empty. Empty leaves the role/database default untouched so UAT's
// search_path=uat_credit keeps working.
func applySearchPath(cfg *pgxpool.Config, schema string) error {
	schema = strings.TrimSpace(schema)
	if schema == "" {
		return nil
	}
	if !schemaIdentifierPattern.MatchString(schema) {
		return errors.New("credit: invalid schema identifier")
	}
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	return nil
}

// NewPostgresStore opens a pool and verifies connectivity. schema optionally
// selects the PostgreSQL search_path for the unqualified credit table names.
func NewPostgresStore(ctx context.Context, dsn, schema string) (*PostgresStore, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, errors.New("credit: datasource is empty")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("credit: parse datasource: %w", err)
	}
	if err := applySearchPath(cfg, schema); err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("credit: open postgres pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("credit: ping postgres: %w", err)
	}
	return &PostgresStore{pool: pool, balance: newBalanceCache()}, nil
}

// Close releases the pool.
func (s *PostgresStore) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// Ping checks database connectivity.
func (s *PostgresStore) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return errors.New("credit: store is not configured")
	}
	return s.pool.Ping(ctx)
}

type accountRow struct {
	AccountID          string
	OwnerType          string
	OwnerID            string
	Currency           string
	Total              string
	Available          string
	PermanentAvailable string
	ExpiringAvailable  string
	Frozen             string
	Used               string
	Version            int64
	UpdatedAt          time.Time
	NextExpiryAt       *time.Time
	ExpiryDue          bool
}

func (r accountRow) account() Account {
	return Account{
		AccountID:          r.AccountID,
		OwnerType:          r.OwnerType,
		OwnerID:            r.OwnerID,
		Currency:           r.Currency,
		Total:              r.Total,
		Available:          r.Available,
		PermanentAvailable: r.PermanentAvailable,
		ExpiringAvailable:  r.ExpiringAvailable,
		Frozen:             r.Frozen,
		Used:               r.Used,
		Version:            r.Version,
		UpdatedAt:          r.UpdatedAt,
		NextExpiryAt:       r.NextExpiryAt,
	}
}

func (r accountRow) snapshot(total, available string) Account {
	account := r.account()
	account.Total = total
	account.Available = available
	// The ledger does not snapshot the permanent/expiring split, so replay
	// responses omit it rather than show a split that may not match the
	// historical balances.
	account.PermanentAvailable = ""
	account.ExpiringAvailable = ""
	return account
}

// lockAccount selects and locks one account row. found=false means the account
// does not exist. enough reports whether available_amount >= amount.
func (s *PostgresStore) lockAccount(ctx context.Context, tx pgx.Tx, ownerType, ownerID, currency, amount string) (accountRow, bool, bool, error) {
	var row accountRow
	var enough bool
	err := tx.QueryRow(ctx, `
select account_id, owner_type, owner_id, currency,
       total_amount::text, available_amount::text,
       permanent_available::text, expiring_available::text,
       frozen_amount::text, used_amount::text,
       version, updated_at, next_expiry_at,
       (available_amount >= $4::numeric) as enough,
       (next_expiry_at is not null and next_expiry_at <= now()) as expiry_due
from credit_account
where owner_type = $1 and owner_id = $2 and currency = $3
for update
`, ownerType, ownerID, currency, amount).Scan(
		&row.AccountID, &row.OwnerType, &row.OwnerID, &row.Currency,
		&row.Total, &row.Available, &row.PermanentAvailable, &row.ExpiringAvailable,
		&row.Frozen, &row.Used,
		&row.Version, &row.UpdatedAt, &row.NextExpiryAt, &enough, &row.ExpiryDue,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return accountRow{}, false, false, nil
	}
	if err != nil {
		return accountRow{}, false, false, fmt.Errorf("credit: lock account: %w", err)
	}
	return row, true, enough, nil
}

// readAccount reads one account without opening a transaction and without
// taking a row lock. The statement sees a single MVCC snapshot, which is all a
// read needs; the store only upgrades to lockAccount when the expiry gate says
// a grant may be due, because that path mutates the account.
func (s *PostgresStore) readAccount(ctx context.Context, ownerType, ownerID, currency string) (accountRow, bool, error) {
	var row accountRow
	err := s.pool.QueryRow(ctx, `
select account_id, owner_type, owner_id, currency,
       total_amount::text, available_amount::text,
       permanent_available::text, expiring_available::text,
       frozen_amount::text, used_amount::text,
       version, updated_at, next_expiry_at,
       (next_expiry_at is not null and next_expiry_at <= now()) as expiry_due
from credit_account
where owner_type = $1 and owner_id = $2 and currency = $3
`, ownerType, ownerID, currency).Scan(
		&row.AccountID, &row.OwnerType, &row.OwnerID, &row.Currency,
		&row.Total, &row.Available, &row.PermanentAvailable, &row.ExpiringAvailable,
		&row.Frozen, &row.Used,
		&row.Version, &row.UpdatedAt, &row.NextExpiryAt, &row.ExpiryDue,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return accountRow{}, false, nil
	}
	if err != nil {
		return accountRow{}, false, fmt.Errorf("credit: read account: %w", err)
	}
	return row, true, nil
}

// invalidateBalance drops the process cache entry for one account. Every
// balance mutation calls it after the transaction returns (commit or rollback);
// a rollback invalidates needlessly, which costs one extra database read and is
// always safe.
func (s *PostgresStore) invalidateBalance(ownerType, ownerID, currency string) {
	s.balance.delete(balanceCacheKey(ownerType, ownerID, currency))
}

// ensureAccount creates the account if needed and returns it locked. The
// account_id is minted before the insert; a losing ON CONFLICT discards it.
func (s *PostgresStore) ensureAccount(ctx context.Context, tx pgx.Tx, ownerType, ownerID, currency string) (accountRow, error) {
	accountID, err := publicid.New(publicid.KindCrd)
	if err != nil {
		return accountRow{}, fmt.Errorf("credit: mint account id: %w", err)
	}
	if _, err := tx.Exec(ctx, `
insert into credit_account (account_id, owner_type, owner_id, currency)
values ($1, $2, $3, $4)
on conflict (owner_type, owner_id, currency) do nothing
`, accountID, ownerType, ownerID, currency); err != nil {
		return accountRow{}, fmt.Errorf("credit: create account: %w", err)
	}
	row, found, _, err := s.lockAccount(ctx, tx, ownerType, ownerID, currency, "0.0000")
	if err != nil {
		return accountRow{}, err
	}
	if !found {
		return accountRow{}, errors.New("credit: account disappeared after upsert")
	}
	return row, nil
}

func (s *PostgresStore) refreshAccount(ctx context.Context, tx pgx.Tx, ownerType, ownerID, currency, amount string) (accountRow, bool, error) {
	row, found, enough, err := s.lockAccount(ctx, tx, ownerType, ownerID, currency, amount)
	if err != nil {
		return accountRow{}, false, err
	}
	if !found {
		return accountRow{}, false, errors.New("credit: account disappeared while locked")
	}
	return row, enough, nil
}

type expiringGrant struct {
	GrantID   string
	Available string
	HasAmount bool
	ExpiresAt time.Time
}

// maybeLazyExpire is the O(1) gate in front of lazy expiry. The locked account
// carries next_expiry_at; only when it is due do we look at the grant table.
func (s *PostgresStore) maybeLazyExpire(ctx context.Context, tx pgx.Tx, account accountRow) error {
	if !account.ExpiryDue {
		return nil
	}
	return s.lazyExpire(ctx, tx, account.AccountID)
}

// lazyExpire moves every due expiring grant's available amount to expired_amount,
// decrements the account's available and total, and appends one expire ledger
// row per non-zero grant. It must only run when next_expiry_at says something
// is due; it re-derives next_expiry_at afterwards so the next request is O(1).
func (s *PostgresStore) lazyExpire(ctx context.Context, tx pgx.Tx, accountID string) error {
	rows, err := tx.Query(ctx, `
select grant_id, available_amount::text, (available_amount > 0), expires_at
from credit_grant
where account_id = $1
  and grant_kind = 'expiring'
  and status in ('active', 'exhausted')
  and expires_at <= now()
order by expires_at, created_at, grant_id
for update
`, accountID)
	if err != nil {
		return fmt.Errorf("credit: select expiring grants: %w", err)
	}
	var grants []expiringGrant
	for rows.Next() {
		var grant expiringGrant
		if err := rows.Scan(&grant.GrantID, &grant.Available, &grant.HasAmount, &grant.ExpiresAt); err != nil {
			rows.Close()
			return fmt.Errorf("credit: scan expiring grant: %w", err)
		}
		grants = append(grants, grant)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("credit: iterate expiring grants: %w", err)
	}

	for _, grant := range grants {
		if !grant.HasAmount {
			if err := s.markGrantExpired(ctx, tx, grant.GrantID); err != nil {
				return err
			}
			continue
		}
		if _, _, _, err := s.expireGrantNow(ctx, tx, accountID, grant.GrantID, grant.Available,
			grant.GrantID, "system", "lazy expiry"); err != nil {
			return err
		}
	}
	if _, err := s.recomputeNextExpiry(ctx, tx, accountID); err != nil {
		return err
	}
	return nil
}

// expireGrantNow is the shared "expire this grant's available credit now"
// primitive used by lazy expiry and admin force-expire. The caller must hold
// the account row lock and have selected the grant FOR UPDATE.
func (s *PostgresStore) expireGrantNow(ctx context.Context, tx pgx.Tx, accountID, grantID, amount, bizID, operatorID, reason string) (totalAfter, availableAfter string, nextExpiryAt *time.Time, err error) {
	tag, err := tx.Exec(ctx, `
update credit_grant
set available_amount = 0,
    expired_amount = expired_amount + $2::numeric,
    status = 'expired'
where grant_id = $1 and status in ('active', 'exhausted') and available_amount = $2::numeric
`, grantID, amount)
	if err != nil {
		return "", "", nil, fmt.Errorf("credit: expire grant: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return "", "", nil, fmt.Errorf("credit: expire grant %s affected %d rows", grantID, tag.RowsAffected())
	}

	var version int64
	var updatedAt time.Time
	if err := tx.QueryRow(ctx, `
update credit_account
set available_amount = available_amount - $2::numeric,
    expiring_available = expiring_available - $2::numeric,
    total_amount = total_amount - $2::numeric,
    version = version + 1,
    updated_at = now()
where account_id = $1
returning total_amount::text, available_amount::text, next_expiry_at, version, updated_at
`, accountID, amount).Scan(&totalAfter, &availableAfter, &nextExpiryAt, &version, &updatedAt); err != nil {
		return "", "", nil, fmt.Errorf("credit: apply expiry to account: %w", err)
	}

	txID, err := publicid.New(publicid.KindCtx)
	if err != nil {
		return "", "", nil, fmt.Errorf("credit: mint expiry tx id: %w", err)
	}
	if err := insertLedger(ctx, tx, ledgerRow{
		TxID:           txID,
		AccountID:      accountID,
		GrantID:        grantID,
		BizType:        "expire",
		BizID:          bizID,
		Direction:      -1,
		Amount:         amount,
		BalanceAfter:   totalAfter,
		AvailableAfter: availableAfter,
		OperatorID:     operatorID,
		Reason:         reason,
	}); err != nil {
		return "", "", nil, err
	}
	return totalAfter, availableAfter, nextExpiryAt, nil
}

func (s *PostgresStore) markGrantExpired(ctx context.Context, tx pgx.Tx, grantID string) error {
	if _, err := tx.Exec(ctx, `
update credit_grant
set status = 'expired'
where grant_id = $1 and status in ('active', 'exhausted')
`, grantID); err != nil {
		return fmt.Errorf("credit: mark empty grant expired: %w", err)
	}
	return nil
}

// recomputeNextExpiry derives the next expiry pointer from active grants. The
// partial index on (account_id, expires_at) where status='active' keeps this
// O(log n); it is never a ledger scan.
func (s *PostgresStore) recomputeNextExpiry(ctx context.Context, tx pgx.Tx, accountID string) (*time.Time, error) {
	var next *time.Time
	if err := tx.QueryRow(ctx, `
update credit_account a
set next_expiry_at = (
  select min(g.expires_at)
  from credit_grant g
  where g.account_id = a.account_id and g.status = 'active' and g.grant_kind = 'expiring'
)
where a.account_id = $1
returning next_expiry_at
`, accountID).Scan(&next); err != nil {
		return nil, fmt.Errorf("credit: recompute next_expiry_at: %w", err)
	}
	return next, nil
}

type ledgerRow struct {
	TxID           string
	AccountID      string
	GrantID        string
	BizType        string
	BizID          string
	Direction      int16
	Amount         string
	BalanceAfter   string
	AvailableAfter string
	OperatorID     string
	Reason         string
}

func insertLedger(ctx context.Context, tx pgx.Tx, row ledgerRow) error {
	var grantID any
	if strings.TrimSpace(row.GrantID) != "" {
		grantID = row.GrantID
	}
	if _, err := tx.Exec(ctx, `
insert into credit_ledger
  (tx_id, account_id, grant_id, biz_type, biz_id, direction, amount,
   balance_after, available_after, operator_id, reason)
values ($1, $2, $3, $4, $5, $6, $7::numeric, $8::numeric, $9::numeric, $10, $11)
`, row.TxID, row.AccountID, grantID, row.BizType, row.BizID, row.Direction,
		row.Amount, row.BalanceAfter, row.AvailableAfter, row.OperatorID, row.Reason); err != nil {
		return fmt.Errorf("credit: insert ledger %s/%s: %w", row.BizType, row.BizID, err)
	}
	return nil
}

// Grant creates a grant (expiring or permanent) and credits the account. A repeated
// idempotency key returns the original grant plus the original balance
// snapshot without touching balances.
func (s *PostgresStore) Grant(ctx context.Context, in GrantInput) (GrantResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return GrantResult{}, fmt.Errorf("credit: begin grant: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	defer s.invalidateBalance(in.OwnerType, in.OwnerID, in.Currency)

	account, err := s.ensureAccount(ctx, tx, in.OwnerType, in.OwnerID, in.Currency)
	if err != nil {
		return GrantResult{}, err
	}
	if err := s.maybeLazyExpire(ctx, tx, account); err != nil {
		return GrantResult{}, err
	}
	account, _, err = s.refreshAccount(ctx, tx, in.OwnerType, in.OwnerID, in.Currency, "0.0000")
	if err != nil {
		return GrantResult{}, err
	}

	if replay, found, err := s.findGrantReplay(ctx, tx, account, in.IdempotencyKey); err != nil {
		return GrantResult{}, err
	} else if found {
		if err := tx.Commit(ctx); err != nil {
			return GrantResult{}, fmt.Errorf("credit: commit replayed grant: %w", err)
		}
		return replay, nil
	}

	grantID, err := publicid.New(publicid.KindGrt)
	if err != nil {
		return GrantResult{}, fmt.Errorf("credit: mint grant id: %w", err)
	}
	grantKind := in.GrantKind
	if grantKind == "" {
		grantKind = string(GrantKindExpiring)
	}
	var expiresAt *time.Time
	var status string
	if err := tx.QueryRow(ctx, `
insert into credit_grant
  (grant_id, account_id, source_type, source_biz_id, grant_kind, initial_amount, available_amount,
   used_amount, expired_amount, frozen_amount, expires_at, status, operator_id, reason)
values ($1, $2, 'admin_grant', $3, $5, $4::numeric, $4::numeric, 0, 0, 0,
        case when $5 = 'permanent' then null
             when $9::timestamptz is not null then $9::timestamptz
             else now() + make_interval(days => $6) end,
        'active', $7, $8)
returning expires_at, status
`, grantID, account.AccountID, in.IdempotencyKey, in.Amount, grantKind, in.ExpiresInDays, in.OperatorID, in.Reason, in.ExpiresAt).
		Scan(&expiresAt, &status); err != nil {
		return GrantResult{}, fmt.Errorf("credit: insert grant: %w", err)
	}

	var totalAfter, availableAfter, permanentAfter, expiringAfter string
	var version int64
	var updatedAt time.Time
	var nextExpiryAt *time.Time
	if err := tx.QueryRow(ctx, `
update credit_account
set total_amount = total_amount + $2::numeric,
    available_amount = available_amount + $2::numeric,
    expiring_available = expiring_available + case when $3 = 'expiring' then $2::numeric else 0 end,
    permanent_available = permanent_available + case when $3 = 'permanent' then $2::numeric else 0 end,
    next_expiry_at = case
      when $4::timestamptz is null then next_expiry_at
      else least(coalesce(next_expiry_at, $4::timestamptz), $4::timestamptz)
    end,
    version = version + 1,
    updated_at = now()
where account_id = $1
returning total_amount::text, available_amount::text,
          permanent_available::text, expiring_available::text,
          next_expiry_at, version, updated_at
`, account.AccountID, in.Amount, grantKind, expiresAt).Scan(
		&totalAfter, &availableAfter, &permanentAfter, &expiringAfter,
		&nextExpiryAt, &version, &updatedAt); err != nil {
		return GrantResult{}, fmt.Errorf("credit: apply grant to account: %w", err)
	}

	txID, err := publicid.New(publicid.KindCtx)
	if err != nil {
		return GrantResult{}, fmt.Errorf("credit: mint grant tx id: %w", err)
	}
	if err := insertLedger(ctx, tx, ledgerRow{
		TxID:           txID,
		AccountID:      account.AccountID,
		GrantID:        grantID,
		BizType:        "grant",
		BizID:          in.IdempotencyKey,
		Direction:      1,
		Amount:         in.Amount,
		BalanceAfter:   totalAfter,
		AvailableAfter: availableAfter,
		OperatorID:     in.OperatorID,
		Reason:         in.Reason,
	}); err != nil {
		return GrantResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return GrantResult{}, fmt.Errorf("credit: commit grant: %w", err)
	}

	return GrantResult{
		Account: Account{
			AccountID:          account.AccountID,
			OwnerType:          account.OwnerType,
			OwnerID:            account.OwnerID,
			Currency:           account.Currency,
			Total:              totalAfter,
			Available:          availableAfter,
			PermanentAvailable: permanentAfter,
			ExpiringAvailable:  expiringAfter,
			Frozen:             account.Frozen,
			Used:               account.Used,
			Version:            version,
			UpdatedAt:          updatedAt,
			NextExpiryAt:       nextExpiryAt,
		},
		Grant: Grant{
			GrantID:   grantID,
			GrantKind: grantKind,
			Amount:    in.Amount,
			ExpiresAt: expiresAt,
			Status:    status,
		},
	}, nil
}

// findGrantReplay looks up an existing admin grant by idempotency key and
// reconstructs the original response snapshot from its grant ledger row.
func (s *PostgresStore) findGrantReplay(ctx context.Context, tx pgx.Tx, account accountRow, key string) (GrantResult, bool, error) {
	var grantID, grantKind, amount, status string
	var expiresAt *time.Time
	err := tx.QueryRow(ctx, `
select grant_id, grant_kind, initial_amount::text, expires_at, status
from credit_grant
where account_id = $1 and source_type = 'admin_grant' and source_biz_id = $2
`, account.AccountID, key).Scan(&grantID, &grantKind, &amount, &expiresAt, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return GrantResult{}, false, nil
	}
	if err != nil {
		return GrantResult{}, false, fmt.Errorf("credit: find grant replay: %w", err)
	}

	result := GrantResult{
		Account: account.account(),
		Grant: Grant{
			GrantID:   grantID,
			GrantKind: grantKind,
			Amount:    amount,
			ExpiresAt: expiresAt,
			Status:    status,
		},
		Replayed: true,
	}
	result.Account.PermanentAvailable = ""
	result.Account.ExpiringAvailable = ""

	var balanceAfter, availableAfter string
	err = tx.QueryRow(ctx, `
select balance_after::text, available_after::text
from credit_ledger
where account_id = $1 and biz_type = 'grant' and biz_id = $2 and grant_id = $3
order by created_at, tx_id
limit 1
`, account.AccountID, key, grantID).Scan(&balanceAfter, &availableAfter)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, true, nil
	}
	if err != nil {
		return GrantResult{}, false, fmt.Errorf("credit: find grant ledger replay: %w", err)
	}
	result.Account = account.snapshot(balanceAfter, availableAfter)
	return result, true, nil
}

// Revoke removes available credit FEFO. It never creates a negative grant and
// never touches used buckets. It fails with InsufficientCreditError when the
// requested amount exceeds the available balance.
func (s *PostgresStore) Revoke(ctx context.Context, in RevokeInput) (RevokeResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return RevokeResult{}, fmt.Errorf("credit: begin revoke: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	defer s.invalidateBalance(in.OwnerType, in.OwnerID, in.Currency)

	account, err := s.ensureAccount(ctx, tx, in.OwnerType, in.OwnerID, in.Currency)
	if err != nil {
		return RevokeResult{}, err
	}
	if err := s.maybeLazyExpire(ctx, tx, account); err != nil {
		return RevokeResult{}, err
	}
	account, enough, err := s.refreshAccount(ctx, tx, in.OwnerType, in.OwnerID, in.Currency, in.Amount)
	if err != nil {
		return RevokeResult{}, err
	}

	if replay, found, err := s.findLedgerReplay(ctx, tx, account, "revoke", in.IdempotencyKey); err != nil {
		return RevokeResult{}, err
	} else if found {
		if err := tx.Commit(ctx); err != nil {
			return RevokeResult{}, fmt.Errorf("credit: commit replayed revoke: %w", err)
		}
		return RevokeResult{
			Account:     account.snapshot(replay.BalanceAfter, replay.AvailableAfter),
			Revoked:     replay.Amount,
			Allocations: replay.Allocations,
			Replayed:    true,
		}, nil
	}

	if !enough {
		// Lazy expiry mutated the account; commit it even though the revoke
		// itself is rejected so the expiry is not lost.
		if err := tx.Commit(ctx); err != nil {
			return RevokeResult{}, fmt.Errorf("credit: commit lazy expiry before insufficient revoke: %w", err)
		}
		return RevokeResult{}, &InsufficientCreditError{Available: account.Available, Required: in.Amount}
	}

	allocations, err := s.allocateFEFO(ctx, tx, account.AccountID, in.Amount, account.Total, account.Available, false)
	if err != nil {
		return RevokeResult{}, err
	}
	newTotal, newAvailable, newPermanent, newExpiring, newFrozen, newUsed, newNextExpiry, newVersion, updatedAt, err := s.applyDebit(ctx, tx, account.AccountID, in.Amount, false)
	if err != nil {
		return RevokeResult{}, err
	}
	// A full revoke can remove the earliest active grant; keep the expiry gate
	// pointer exact instead of leaving it on a revoked row.
	newNextExpiry, err = s.recomputeNextExpiry(ctx, tx, account.AccountID)
	if err != nil {
		return RevokeResult{}, err
	}

	for _, allocation := range allocations {
		txID, err := publicid.New(publicid.KindCtx)
		if err != nil {
			return RevokeResult{}, fmt.Errorf("credit: mint revoke tx id: %w", err)
		}
		if err := insertLedger(ctx, tx, ledgerRow{
			TxID:           txID,
			AccountID:      account.AccountID,
			GrantID:        allocation.GrantID,
			BizType:        "revoke",
			BizID:          in.IdempotencyKey,
			Direction:      -1,
			Amount:         allocation.Deduct,
			BalanceAfter:   allocation.BalanceAfter,
			AvailableAfter: allocation.AvailableAfter,
			OperatorID:     in.OperatorID,
			Reason:         in.Reason,
		}); err != nil {
			return RevokeResult{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return RevokeResult{}, fmt.Errorf("credit: commit revoke: %w", err)
	}

	return RevokeResult{
		Account: Account{
			AccountID:          account.AccountID,
			OwnerType:          account.OwnerType,
			OwnerID:            account.OwnerID,
			Currency:           account.Currency,
			Total:              newTotal,
			Available:          newAvailable,
			PermanentAvailable: newPermanent,
			ExpiringAvailable:  newExpiring,
			Frozen:             newFrozen,
			Used:               newUsed,
			Version:            newVersion,
			UpdatedAt:          updatedAt,
			NextExpiryAt:       newNextExpiry,
		},
		Revoked:     in.Amount,
		Allocations: allocationDTOs(allocations),
	}, nil
}

// Spend debits available credit FEFO. Its idempotency key is (BizType, BizID).
func (s *PostgresStore) Spend(ctx context.Context, in SpendInput) (SpendResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return SpendResult{}, fmt.Errorf("credit: begin spend: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	defer s.invalidateBalance(in.OwnerType, in.OwnerID, in.Currency)

	account, err := s.ensureAccount(ctx, tx, in.OwnerType, in.OwnerID, in.Currency)
	if err != nil {
		return SpendResult{}, err
	}
	if err := s.maybeLazyExpire(ctx, tx, account); err != nil {
		return SpendResult{}, err
	}
	account, enough, err := s.refreshAccount(ctx, tx, in.OwnerType, in.OwnerID, in.Currency, in.Amount)
	if err != nil {
		return SpendResult{}, err
	}

	if replay, found, err := s.findLedgerReplay(ctx, tx, account, in.BizType, in.BizID); err != nil {
		return SpendResult{}, err
	} else if found {
		if err := tx.Commit(ctx); err != nil {
			return SpendResult{}, fmt.Errorf("credit: commit replayed spend: %w", err)
		}
		return SpendResult{
			Account:     account.snapshot(replay.BalanceAfter, replay.AvailableAfter),
			Spent:       replay.Amount,
			Allocations: replay.Allocations,
			Replayed:    true,
		}, nil
	}

	if !enough {
		if err := tx.Commit(ctx); err != nil {
			return SpendResult{}, fmt.Errorf("credit: commit lazy expiry before insufficient spend: %w", err)
		}
		return SpendResult{}, &InsufficientCreditError{Available: account.Available, Required: in.Amount}
	}

	allocations, err := s.allocateFEFO(ctx, tx, account.AccountID, in.Amount, account.Total, account.Available, true)
	if err != nil {
		return SpendResult{}, err
	}
	newTotal, newAvailable, newPermanent, newExpiring, newFrozen, newUsed, newNextExpiry, newVersion, updatedAt, err := s.applyDebit(ctx, tx, account.AccountID, in.Amount, true)
	if err != nil {
		return SpendResult{}, err
	}

	for _, allocation := range allocations {
		txID, err := publicid.New(publicid.KindCtx)
		if err != nil {
			return SpendResult{}, fmt.Errorf("credit: mint spend tx id: %w", err)
		}
		if err := insertLedger(ctx, tx, ledgerRow{
			TxID:           txID,
			AccountID:      account.AccountID,
			GrantID:        allocation.GrantID,
			BizType:        in.BizType,
			BizID:          in.BizID,
			Direction:      -1,
			Amount:         allocation.Deduct,
			BalanceAfter:   allocation.BalanceAfter,
			AvailableAfter: allocation.AvailableAfter,
			OperatorID:     in.OperatorID,
			Reason:         in.Reason,
		}); err != nil {
			return SpendResult{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return SpendResult{}, fmt.Errorf("credit: commit spend: %w", err)
	}

	return SpendResult{
		Account: Account{
			AccountID:          account.AccountID,
			OwnerType:          account.OwnerType,
			OwnerID:            account.OwnerID,
			Currency:           account.Currency,
			Total:              newTotal,
			Available:          newAvailable,
			PermanentAvailable: newPermanent,
			ExpiringAvailable:  newExpiring,
			Frozen:             newFrozen,
			Used:               newUsed,
			Version:            newVersion,
			UpdatedAt:          updatedAt,
			NextExpiryAt:       newNextExpiry,
		},
		Spent:       in.Amount,
		Allocations: allocationDTOs(allocations),
	}, nil
}

type fefoAllocation struct {
	GrantID        string
	GrantKind      string
	Deduct         string
	BalanceAfter   string
	AvailableAfter string
	ExpiresAt      *time.Time
}

// allocateFEFO deducts amount from active grants in FEFO order: expiring grants
// by expires_at, then permanent grants by created_at (NULLS LAST). It computes every affected grant and per-row balances in a
// single SQL statement, so no decimal arithmetic happens in Go. spend=true also
// moves the amount into used_amount; spend=false only reduces available.
func (s *PostgresStore) allocateFEFO(ctx context.Context, tx pgx.Tx, accountID, amount, totalBefore, availableBefore string, spend bool) ([]fefoAllocation, error) {
	status := "revoked"
	usedExpr := "g.used_amount"
	balanceExpr := "($3::numeric - sum(deduct) over (order by expires_at asc nulls last, created_at, grant_id))"
	if spend {
		status = "exhausted"
		usedExpr = "g.used_amount + a.deduct"
		balanceExpr = "($3::numeric)"
	}
	query := fmt.Sprintf(`
with ordered as (
  select grant_id, grant_kind, available_amount, expires_at, created_at,
         coalesce(sum(available_amount) over (
           order by expires_at asc nulls last, created_at, grant_id
           rows between unbounded preceding and 1 preceding), 0) as prior
  from credit_grant
  where account_id = $1 and status = 'active' and available_amount > 0
),
alloc as (
  select grant_id, grant_kind, expires_at, created_at,
         least(available_amount, greatest($2::numeric - prior, 0)) as deduct
  from ordered
),
upd as (
  update credit_grant g
  set available_amount = g.available_amount - a.deduct,
      used_amount = %s,
      status = case when g.available_amount - a.deduct = 0 then '%s' else g.status end
  from alloc a
  where g.grant_id = a.grant_id and a.deduct > 0
  returning g.grant_id, g.grant_kind, a.expires_at, a.created_at, a.deduct
)
select grant_id,
       grant_kind,
       deduct::numeric(20,4)::text as deduct,
       %s::numeric(20,4)::text as balance_after,
       ($4::numeric - sum(deduct) over (order by expires_at asc nulls last, created_at, grant_id))::numeric(20,4)::text as available_after,
       (sum(deduct) over () = $2::numeric) as covered,
       expires_at
from upd
order by expires_at asc nulls last, created_at, grant_id
`, usedExpr, status, balanceExpr)

	rows, err := tx.Query(ctx, query, accountID, amount, totalBefore, availableBefore)
	if err != nil {
		return nil, fmt.Errorf("credit: allocate FEFO: %w", err)
	}
	defer rows.Close()

	var allocations []fefoAllocation
	for rows.Next() {
		var allocation fefoAllocation
		var covered bool
		if err := rows.Scan(&allocation.GrantID, &allocation.GrantKind, &allocation.Deduct, &allocation.BalanceAfter,
			&allocation.AvailableAfter, &covered, &allocation.ExpiresAt); err != nil {
			return nil, fmt.Errorf("credit: scan FEFO allocation: %w", err)
		}
		if !covered {
			return nil, ErrInconsistentAccount
		}
		allocations = append(allocations, allocation)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("credit: iterate FEFO allocations: %w", err)
	}
	if len(allocations) == 0 {
		return nil, ErrInconsistentAccount
	}
	return allocations, nil
}

// applyDebit updates the account after FEFO deducted its grants.
func (s *PostgresStore) applyDebit(ctx context.Context, tx pgx.Tx, accountID, amount string, spend bool) (total, available, permanent, expiring, frozen, used string, nextExpiryAt *time.Time, version int64, updatedAt time.Time, err error) {
	totalExpr := "total_amount - $2::numeric"
	usedExpr := "used_amount"
	if spend {
		totalExpr = "total_amount"
		usedExpr = "used_amount + $2::numeric"
	}
	query := fmt.Sprintf(`
update credit_account
set available_amount = available_amount - $2::numeric,
    expiring_available = expiring_available - least($2::numeric, expiring_available),
    permanent_available = permanent_available - greatest($2::numeric - expiring_available, 0),
    total_amount = %s,
    used_amount = %s,
    version = version + 1,
    updated_at = now()
where account_id = $1
returning total_amount::text, available_amount::text,
          permanent_available::text, expiring_available::text,
          frozen_amount::text, used_amount::text,
          next_expiry_at, version, updated_at
`, totalExpr, usedExpr)
	if err := tx.QueryRow(ctx, query, accountID, amount).Scan(
		&total, &available, &permanent, &expiring, &frozen, &used,
		&nextExpiryAt, &version, &updatedAt); err != nil {
		return "", "", "", "", "", "", nil, 0, time.Time{}, fmt.Errorf("credit: apply debit to account: %w", err)
	}
	return total, available, permanent, expiring, frozen, used, nextExpiryAt, version, updatedAt, nil
}

type ledgerReplay struct {
	Amount         string
	BalanceAfter   string
	AvailableAfter string
	Allocations    []Allocation
}

// findLedgerReplay reconstructs a prior revoke/spend from its ledger rows.
func (s *PostgresStore) findLedgerReplay(ctx context.Context, tx pgx.Tx, account accountRow, bizType, bizID string) (ledgerReplay, bool, error) {
	var count int
	var amount string
	if err := tx.QueryRow(ctx, `
select count(*)::int, coalesce(sum(amount), 0)::numeric(20,4)::text
from credit_ledger
where account_id = $1 and biz_type = $2 and biz_id = $3
`, account.AccountID, bizType, bizID).Scan(&count, &amount); err != nil {
		return ledgerReplay{}, false, fmt.Errorf("credit: count ledger replay: %w", err)
	}
	if count == 0 {
		return ledgerReplay{}, false, nil
	}

	// All rows of one debit operation are monotonically decreasing and share the
	// transaction timestamp, so the final balances are the minima (tx_id order is
	// random and cannot identify the last row).
	var balanceAfter, availableAfter string
	if err := tx.QueryRow(ctx, `
select min(balance_after)::numeric(20,4)::text, min(available_after)::numeric(20,4)::text
from credit_ledger
where account_id = $1 and biz_type = $2 and biz_id = $3
`, account.AccountID, bizType, bizID).Scan(&balanceAfter, &availableAfter); err != nil {
		return ledgerReplay{}, false, fmt.Errorf("credit: read ledger replay snapshot: %w", err)
	}

	rows, err := tx.Query(ctx, `
select l.grant_id, g.grant_kind, l.amount::text, g.expires_at
from credit_ledger l
join credit_grant g on g.grant_id = l.grant_id
where l.account_id = $1 and l.biz_type = $2 and l.biz_id = $3
order by g.expires_at asc nulls last, g.created_at, g.grant_id
`, account.AccountID, bizType, bizID)
	if err != nil {
		return ledgerReplay{}, false, fmt.Errorf("credit: read ledger replay allocations: %w", err)
	}
	defer rows.Close()
	var allocations []Allocation
	for rows.Next() {
		var allocation Allocation
		if err := rows.Scan(&allocation.GrantID, &allocation.GrantKind, &allocation.Amount, &allocation.ExpiresAt); err != nil {
			return ledgerReplay{}, false, fmt.Errorf("credit: scan ledger replay allocation: %w", err)
		}
		allocations = append(allocations, allocation)
	}
	if err := rows.Err(); err != nil {
		return ledgerReplay{}, false, fmt.Errorf("credit: iterate ledger replay allocations: %w", err)
	}
	return ledgerReplay{
		Amount:         amount,
		BalanceAfter:   balanceAfter,
		AvailableAfter: availableAfter,
		Allocations:    allocations,
	}, true, nil
}

// ForceExpire immediately expires available credit for an account (or one
// grant), sharing the same grant/account/ledger primitive as lazy expiry. Its
// idempotency key is stored as the expire ledger biz_id "force:<key>".
func (s *PostgresStore) ForceExpire(ctx context.Context, in ForceExpireInput) (ForceExpireResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ForceExpireResult{}, fmt.Errorf("credit: begin force expire: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	defer s.invalidateBalance(in.OwnerType, in.OwnerID, in.Currency)

	account, found, _, err := s.lockAccount(ctx, tx, in.OwnerType, in.OwnerID, in.Currency, "0.0000")
	if err != nil {
		return ForceExpireResult{}, err
	}
	if !found {
		return ForceExpireResult{}, apperror.NotFound("credit account not found")
	}
	if err := s.maybeLazyExpire(ctx, tx, account); err != nil {
		return ForceExpireResult{}, err
	}
	account, _, err = s.refreshAccount(ctx, tx, in.OwnerType, in.OwnerID, in.Currency, "0.0000")
	if err != nil {
		return ForceExpireResult{}, err
	}

	bizID := forceExpireBizID(in.IdempotencyKey)
	if replay, found, err := s.findLedgerReplay(ctx, tx, account, "expire", bizID); err != nil {
		return ForceExpireResult{}, err
	} else if found {
		if err := tx.Commit(ctx); err != nil {
			return ForceExpireResult{}, fmt.Errorf("credit: commit replayed force expire: %w", err)
		}
		return ForceExpireResult{
			Account:     account.snapshot(replay.BalanceAfter, replay.AvailableAfter),
			Expired:     replay.Amount,
			Allocations: replay.Allocations,
			Replayed:    true,
		}, nil
	}

	grants, err := s.selectForceExpireGrants(ctx, tx, account.AccountID, in.GrantID)
	if err != nil {
		return ForceExpireResult{}, err
	}
	if in.GrantID != "" && len(grants) == 0 {
		// The grant exists but has no available amount; only close its status.
		if err := s.markGrantExpired(ctx, tx, in.GrantID); err != nil {
			return ForceExpireResult{}, err
		}
	}

	allocations := make([]Allocation, 0, len(grants))
	for _, grant := range grants {
		if !grant.HasAmount {
			if err := s.markGrantExpired(ctx, tx, grant.GrantID); err != nil {
				return ForceExpireResult{}, err
			}
			continue
		}
		if _, _, _, err := s.expireGrantNow(ctx, tx, account.AccountID, grant.GrantID, grant.Available,
			bizID, in.OperatorID, in.Reason); err != nil {
			return ForceExpireResult{}, err
		}
		allocations = append(allocations, Allocation{
			GrantID:   grant.GrantID,
			GrantKind: string(GrantKindExpiring),
			Amount:    grant.Available,
			ExpiresAt: &grant.ExpiresAt,
		})
	}
	if _, err := s.recomputeNextExpiry(ctx, tx, account.AccountID); err != nil {
		return ForceExpireResult{}, err
	}
	account, _, err = s.refreshAccount(ctx, tx, in.OwnerType, in.OwnerID, in.Currency, "0.0000")
	if err != nil {
		return ForceExpireResult{}, err
	}

	var expired string
	if err := tx.QueryRow(ctx, `
select coalesce(sum(amount), 0)::numeric(20,4)::text
from credit_ledger
where account_id = $1 and biz_type = 'expire' and biz_id = $2
`, account.AccountID, bizID).Scan(&expired); err != nil {
		return ForceExpireResult{}, fmt.Errorf("credit: sum force expire ledger: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ForceExpireResult{}, fmt.Errorf("credit: commit force expire: %w", err)
	}
	return ForceExpireResult{
		Account:     account.account(),
		Expired:     expired,
		Allocations: allocations,
	}, nil
}

// selectForceExpireGrants locks the grants a force-expire will touch. A missing
// explicit grant id is a not-found; an already expired/revoked grant is invalid.
func (s *PostgresStore) selectForceExpireGrants(ctx context.Context, tx pgx.Tx, accountID, grantID string) ([]expiringGrant, error) {
	if grantID != "" {
		var status, kind string
		err := tx.QueryRow(ctx, `
select status, grant_kind from credit_grant
where account_id = $1 and grant_id = $2
for update
`, accountID, grantID).Scan(&status, &kind)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperror.NotFound("credit grant not found for this account")
		}
		if err != nil {
			return nil, fmt.Errorf("credit: lock force-expire grant: %w", err)
		}
		if kind == string(GrantKindPermanent) {
			return nil, apperror.InvalidArgument("permanent credit never expires")
		}
		switch status {
		case "active", "exhausted":
		default:
			return nil, apperror.InvalidArgument("credit grant is already " + status)
		}
	}

	query := `
select grant_id, available_amount::text, (available_amount > 0), expires_at
from credit_grant
where account_id = $1 and grant_kind = 'expiring'
  and status in ('active', 'exhausted') and available_amount > 0`
	args := []any{accountID}
	if grantID != "" {
		query += ` and grant_id = $2`
		args = append(args, grantID)
	}
	query += ` order by expires_at, created_at, grant_id for update`

	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("credit: select force-expire grants: %w", err)
	}
	defer rows.Close()
	var grants []expiringGrant
	for rows.Next() {
		var grant expiringGrant
		if err := rows.Scan(&grant.GrantID, &grant.Available, &grant.HasAmount, &grant.ExpiresAt); err != nil {
			return nil, fmt.Errorf("credit: scan force-expire grant: %w", err)
		}
		grants = append(grants, grant)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("credit: iterate force-expire grants: %w", err)
	}
	return grants, nil
}

func forceExpireBizID(key string) string {
	return "force:" + key
}

// Reconcile recomputes an account from its ledger and reports differences. It
// is read-only and intentionally does NOT run lazy expiry: it reports the
// account exactly as currently stored. This is the one admin path allowed to
// aggregate ledger rows (not a hot path).
func (s *PostgresStore) Reconcile(ctx context.Context, in ReconcileInput) (ReconcileResult, error) {
	var result ReconcileResult
	var entries int
	err := s.pool.QueryRow(ctx, `
select a.account_id, a.owner_type, a.owner_id, a.currency,
       a.total_amount::text, a.available_amount::text,
       a.permanent_available::text, a.expiring_available::text,
       a.frozen_amount::text, a.used_amount::text,
       a.version, a.updated_at, a.next_expiry_at,
       l.ledger_total::text, l.ledger_available::text, l.ledger_used::text, l.entries,
       (a.total_amount - l.ledger_total)::numeric(20,4)::text,
       (a.available_amount - l.ledger_available)::numeric(20,4)::text,
       (a.used_amount - l.ledger_used)::numeric(20,4)::text,
       (a.frozen_amount)::numeric(20,4)::text
from credit_account a
cross join lateral (
  select
    coalesce(sum(case when l.biz_type = 'grant' then l.amount
                      when l.biz_type in ('revoke', 'expire') then -l.amount
                      else 0 end), 0)::numeric(20,4) as ledger_total,
    coalesce(sum(case when l.direction = 1 then l.amount else -l.amount end), 0)::numeric(20,4) as ledger_available,
    coalesce(sum(case when l.biz_type not in ('grant', 'revoke', 'expire') and l.direction = -1
                      then l.amount else 0 end), 0)::numeric(20,4) as ledger_used,
    count(*)::int as entries
  from credit_ledger l
  where l.account_id = a.account_id
) l
where a.owner_type = $1 and a.owner_id = $2 and a.currency = $3
`, in.OwnerType, in.OwnerID, in.Currency).Scan(
		&result.Account.AccountID, &result.Account.OwnerType, &result.Account.OwnerID, &result.Account.Currency,
		&result.Account.Total, &result.Account.Available,
		&result.Account.PermanentAvailable, &result.Account.ExpiringAvailable,
		&result.Account.Frozen, &result.Account.Used,
		&result.Account.Version, &result.Account.UpdatedAt, &result.Account.NextExpiryAt,
		&result.Ledger.Total, &result.Ledger.Available, &result.Ledger.Used, &entries,
		&result.Differences.Total, &result.Differences.Available, &result.Differences.Used, &result.Differences.Frozen,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReconcileResult{}, apperror.NotFound("credit account not found")
	}
	if err != nil {
		return ReconcileResult{}, fmt.Errorf("credit: reconcile account: %w", err)
	}
	result.Ledger.Frozen = "0.0000"
	result.Entries = entries
	result.Consistent = result.Differences.Total == "0.0000" &&
		result.Differences.Available == "0.0000" &&
		result.Differences.Used == "0.0000" &&
		result.Differences.Frozen == "0.0000"
	return result, nil
}

// Balance returns the account after lazy expiry. A missing account returns a
// zero balance without creating a row.
//
// The common case is one indexed SELECT with no transaction and no row lock:
// a single-row read is already a consistent snapshot, and the expiry gate is
// part of the same row. Only when next_expiry_at is due does the read fall back
// to the locking expiry transaction. The result is cached for at most two
// seconds (bounded further by next_expiry_at) so repeated Me/ledger reads do
// not each hit PostgreSQL.
func (s *PostgresStore) Balance(ctx context.Context, in BalanceInput) (BalanceResult, error) {
	cacheKey := balanceCacheKey(in.OwnerType, in.OwnerID, in.Currency)
	if cached, ok := s.balance.get(cacheKey); ok {
		return BalanceResult{Account: cached}, nil
	}
	generation := s.balance.generationBeforeRead()

	row, found, err := s.readAccount(ctx, in.OwnerType, in.OwnerID, in.Currency)
	if err != nil {
		return BalanceResult{}, err
	}
	if !found {
		account := zeroAccount(in.OwnerType, in.OwnerID, in.Currency)
		s.balance.putIfGeneration(cacheKey, account, generation)
		return BalanceResult{Account: account}, nil
	}
	if !row.ExpiryDue {
		account := row.account()
		s.balance.putIfGeneration(cacheKey, account, generation)
		return BalanceResult{Account: account}, nil
	}

	account, err := s.balanceAfterLazyExpiry(ctx, in)
	if err != nil {
		return BalanceResult{}, err
	}
	s.balance.putIfGeneration(cacheKey, account, generation)
	return BalanceResult{Account: account}, nil
}

// balanceAfterLazyExpiry is the slow path: a due grant (or a batch of them) has
// to be expired before the balance can be returned, so the account row is
// locked and the expiry runs inside the same transaction, exactly as before.
func (s *PostgresStore) balanceAfterLazyExpiry(ctx context.Context, in BalanceInput) (Account, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Account{}, fmt.Errorf("credit: begin balance: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	account, found, _, err := s.lockAccount(ctx, tx, in.OwnerType, in.OwnerID, in.Currency, "0.0000")
	if err != nil {
		return Account{}, err
	}
	if !found {
		if err := tx.Commit(ctx); err != nil {
			return Account{}, fmt.Errorf("credit: commit missing balance: %w", err)
		}
		return zeroAccount(in.OwnerType, in.OwnerID, in.Currency), nil
	}
	if err := s.maybeLazyExpire(ctx, tx, account); err != nil {
		return Account{}, err
	}
	account, _, err = s.refreshAccount(ctx, tx, in.OwnerType, in.OwnerID, in.Currency, "0.0000")
	if err != nil {
		return Account{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Account{}, fmt.Errorf("credit: commit balance: %w", err)
	}
	return account.account(), nil
}

// Ledger returns one keyset page after lazy expiry. A missing account returns
// an empty page.
func (s *PostgresStore) Ledger(ctx context.Context, in LedgerInput) (LedgerPage, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return LedgerPage{}, fmt.Errorf("credit: begin ledger: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	account, found, _, err := s.lockAccount(ctx, tx, in.OwnerType, in.OwnerID, in.Currency, "0.0000")
	if err != nil {
		return LedgerPage{}, err
	}
	if !found {
		if err := tx.Commit(ctx); err != nil {
			return LedgerPage{}, fmt.Errorf("credit: commit missing ledger: %w", err)
		}
		return LedgerPage{Items: []LedgerEntry{}}, nil
	}
	// Reading the ledger can run lazy expiry, which changes the balance this
	// process may have cached moments ago. The account row was locked before the
	// expiry, so ExpiryDue is exactly the "did this read mutate the balance"
	// signal; only then is the cached balance dropped.
	expiryDue := account.ExpiryDue
	defer func() {
		if expiryDue {
			s.invalidateBalance(in.OwnerType, in.OwnerID, in.Currency)
		}
	}()
	if err := s.maybeLazyExpire(ctx, tx, account); err != nil {
		return LedgerPage{}, err
	}

	args := []any{account.AccountID}
	query := `
select tx_id, grant_id, biz_type, biz_id, direction, amount::text,
       balance_after::text, available_after::text, operator_id, reason, created_at
from credit_ledger
where account_id = $1`
	if in.Cursor != nil {
		query += ` and (created_at, tx_id) < ($2, $3)`
		args = append(args, in.Cursor.CreatedAt, in.Cursor.TxID)
	}
	query += fmt.Sprintf(` order by created_at desc, tx_id desc limit %d`, in.Limit+1)

	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return LedgerPage{}, fmt.Errorf("credit: query ledger: %w", err)
	}
	defer rows.Close()

	items := make([]LedgerEntry, 0, in.Limit+1)
	for rows.Next() {
		var entry LedgerEntry
		var grantID *string
		if err := rows.Scan(&entry.TxID, &grantID, &entry.BizType, &entry.BizID, &entry.Direction,
			&entry.Amount, &entry.BalanceAfter, &entry.AvailableAfter,
			&entry.OperatorID, &entry.Reason, &entry.CreatedAt); err != nil {
			return LedgerPage{}, fmt.Errorf("credit: scan ledger: %w", err)
		}
		if grantID != nil {
			entry.GrantID = *grantID
		}
		items = append(items, entry)
	}
	if err := rows.Err(); err != nil {
		return LedgerPage{}, fmt.Errorf("credit: iterate ledger: %w", err)
	}

	var nextCursor string
	if len(items) > in.Limit {
		last := items[in.Limit-1]
		nextCursor = EncodeLedgerCursor(LedgerCursor{CreatedAt: last.CreatedAt, TxID: last.TxID})
		items = items[:in.Limit]
	}
	if err := tx.Commit(ctx); err != nil {
		return LedgerPage{}, fmt.Errorf("credit: commit ledger: %w", err)
	}
	return LedgerPage{Items: items, NextCursor: nextCursor}, nil
}

func allocationDTOs(allocations []fefoAllocation) []Allocation {
	result := make([]Allocation, 0, len(allocations))
	for _, allocation := range allocations {
		result = append(result, Allocation{
			GrantID:   allocation.GrantID,
			GrantKind: allocation.GrantKind,
			Amount:    allocation.Deduct,
			ExpiresAt: allocation.ExpiresAt,
		})
	}
	return result
}

func zeroAccount(ownerType, ownerID, currency string) Account {
	return Account{
		OwnerType:          ownerType,
		OwnerID:            ownerID,
		Currency:           currency,
		Total:              "0.0000",
		Available:          "0.0000",
		PermanentAvailable: "0.0000",
		ExpiringAvailable:  "0.0000",
		Frozen:             "0.0000",
		Used:               "0.0000",
	}
}
