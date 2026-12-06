package credit

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wujunhui99/agents_im/pkg/apperror"
)

const (
	// DefaultCurrency is used when the request omits currency.
	DefaultCurrency = "USD"
	// DefaultExpiresInDays is the default validity of an admin grant.
	DefaultExpiresInDays = 28
	// MaxExpiresInDays bounds a grant term to ten years.
	MaxExpiresInDays = 3650
	// DefaultLedgerLimit is the default ledger page size.
	DefaultLedgerLimit = 50
	// MaxLedgerLimit is the maximum ledger page size.
	MaxLedgerLimit = 200
)

var (
	ownerIDPattern     = regexp.MustCompile(`^(hum|agt|org)_[0-9A-Za-z]{1,64}$`)
	grantIDPattern     = regexp.MustCompile(`^grt_[0-9A-Za-z]{1,64}$`)
	currencyPattern    = regexp.MustCompile(`^[A-Z]{3}$`)
	idempotencyPattern = regexp.MustCompile(`^\S{1,128}$`)
	bizTypePattern     = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)
	reservedBizTypes   = map[string]struct{}{"grant": {}, "revoke": {}, "expire": {}}
)

// Store is the persistence contract used by Service. The only production
// implementation is PostgresStore; tests use fakes.
type Store interface {
	Grant(ctx context.Context, in GrantInput) (GrantResult, error)
	Revoke(ctx context.Context, in RevokeInput) (RevokeResult, error)
	Spend(ctx context.Context, in SpendInput) (SpendResult, error)
	ForceExpire(ctx context.Context, in ForceExpireInput) (ForceExpireResult, error)
	Balance(ctx context.Context, in BalanceInput) (BalanceResult, error)
	Ledger(ctx context.Context, in LedgerInput) (LedgerPage, error)
	Reconcile(ctx context.Context, in ReconcileInput) (ReconcileResult, error)
	Ping(ctx context.Context) error
}

// Service validates and normalizes credit requests before handing them to the
// store. All balance-changing semantics live in the store's transaction.
type Service struct {
	store Store
}

// NewService wraps a store.
func NewService(store Store) *Service {
	return &Service{store: store}
}

// Ping checks the store (used by /healthz).
func (s *Service) Ping(ctx context.Context) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("credit: store is not configured")
	}
	return s.store.Ping(ctx)
}

// Grant validates and applies an admin grant.
func (s *Service) Grant(ctx context.Context, in GrantInput) (GrantResult, error) {
	normalized, err := normalizeGrantInput(in)
	if err != nil {
		return GrantResult{}, err
	}
	return s.store.Grant(ctx, normalized)
}

// Revoke validates and applies an admin revoke.
func (s *Service) Revoke(ctx context.Context, in RevokeInput) (RevokeResult, error) {
	normalized, err := normalizeRevokeInput(in)
	if err != nil {
		return RevokeResult{}, err
	}
	return s.store.Revoke(ctx, normalized)
}

// Spend validates and applies a spend.
func (s *Service) Spend(ctx context.Context, in SpendInput) (SpendResult, error) {
	normalized, err := normalizeSpendInput(in)
	if err != nil {
		return SpendResult{}, err
	}
	return s.store.Spend(ctx, normalized)
}

// ForceExpire validates and applies an admin force-expire.
func (s *Service) ForceExpire(ctx context.Context, in ForceExpireInput) (ForceExpireResult, error) {
	normalized, err := normalizeForceExpireInput(in)
	if err != nil {
		return ForceExpireResult{}, err
	}
	return s.store.ForceExpire(ctx, normalized)
}

// Reconcile validates and runs the read-only ledger reconciliation.
func (s *Service) Reconcile(ctx context.Context, in ReconcileInput) (ReconcileResult, error) {
	ownerType, ownerID, currency, err := normalizeOwnerCurrency(in.OwnerType, in.OwnerID, in.Currency)
	if err != nil {
		return ReconcileResult{}, err
	}
	return s.store.Reconcile(ctx, ReconcileInput{
		OwnerType: ownerType,
		OwnerID:   ownerID,
		Currency:  currency,
	})
}

// Balance validates and reads one balance (triggering lazy expiry).
func (s *Service) Balance(ctx context.Context, in BalanceInput) (BalanceResult, error) {
	ownerType, ownerID, currency, err := normalizeOwnerCurrency(in.OwnerType, in.OwnerID, in.Currency)
	if err != nil {
		return BalanceResult{}, err
	}
	return s.store.Balance(ctx, BalanceInput{
		OwnerType: ownerType,
		OwnerID:   ownerID,
		Currency:  currency,
	})
}

// Ledger validates and reads one ledger page (triggering lazy expiry).
func (s *Service) Ledger(ctx context.Context, in LedgerInput) (LedgerPage, error) {
	ownerType, ownerID, currency, err := normalizeOwnerCurrency(in.OwnerType, in.OwnerID, in.Currency)
	if err != nil {
		return LedgerPage{}, err
	}
	limit, err := normalizeLedgerLimit(in.Limit)
	if err != nil {
		return LedgerPage{}, err
	}
	cursor, err := normalizeLedgerCursor(in.Cursor)
	if err != nil {
		return LedgerPage{}, err
	}
	return s.store.Ledger(ctx, LedgerInput{
		OwnerType: ownerType,
		OwnerID:   ownerID,
		Currency:  currency,
		Limit:     limit,
		Cursor:    cursor,
	})
}

func normalizeGrantInput(in GrantInput) (GrantInput, error) {
	ownerType, ownerID, currency, err := normalizeOwnerCurrency(in.OwnerType, in.OwnerID, in.Currency)
	if err != nil {
		return GrantInput{}, err
	}
	amount, err := normalizePositiveAmount(in.Amount)
	if err != nil {
		return GrantInput{}, err
	}
	key, err := normalizeIdempotencyKey(in.IdempotencyKey)
	if err != nil {
		return GrantInput{}, err
	}
	grantKind := strings.ToLower(strings.TrimSpace(in.GrantKind))
	if grantKind == "" {
		grantKind = string(GrantKindExpiring)
	}
	if !GrantKind(grantKind).Valid() {
		return GrantInput{}, apperror.InvalidArgument("grant_kind must be expiring or permanent")
	}
	days := 0
	var expiresAt *time.Time
	if GrantKind(grantKind) == GrantKindExpiring {
		if in.ExpiresAt != nil {
			t := in.ExpiresAt.UTC()
			if !t.After(time.Now().Add(time.Minute)) {
				return GrantInput{}, apperror.InvalidArgument("expires_at must be in the future")
			}
			if t.After(time.Now().AddDate(10, 0, 0)) {
				return GrantInput{}, apperror.InvalidArgument("expires_at must be within 10 years")
			}
			expiresAt = &t
		} else {
			days = in.ExpiresInDays
			if days == 0 {
				days = DefaultExpiresInDays
			}
			if days < 1 || days > MaxExpiresInDays {
				return GrantInput{}, apperror.InvalidArgument(fmt.Sprintf("expires_in_days must be between 1 and %d", MaxExpiresInDays))
			}
		}
	}
	return GrantInput{
		OwnerType:      ownerType,
		OwnerID:        ownerID,
		Currency:       currency,
		Amount:         amount,
		GrantKind:      grantKind,
		ExpiresInDays:  days,
		ExpiresAt:      expiresAt,
		Reason:         normalizeReason(in.Reason),
		IdempotencyKey: key,
		OperatorID:     normalizeOperator(in.OperatorID, "admin"),
	}, nil
}

func normalizeRevokeInput(in RevokeInput) (RevokeInput, error) {
	ownerType, ownerID, currency, err := normalizeOwnerCurrency(in.OwnerType, in.OwnerID, in.Currency)
	if err != nil {
		return RevokeInput{}, err
	}
	amount, err := normalizePositiveAmount(in.Amount)
	if err != nil {
		return RevokeInput{}, err
	}
	key, err := normalizeIdempotencyKey(in.IdempotencyKey)
	if err != nil {
		return RevokeInput{}, err
	}
	return RevokeInput{
		OwnerType:      ownerType,
		OwnerID:        ownerID,
		Currency:       currency,
		Amount:         amount,
		Reason:         normalizeReason(in.Reason),
		IdempotencyKey: key,
		OperatorID:     normalizeOperator(in.OperatorID, "admin"),
	}, nil
}

func normalizeForceExpireInput(in ForceExpireInput) (ForceExpireInput, error) {
	ownerType, ownerID, currency, err := normalizeOwnerCurrency(in.OwnerType, in.OwnerID, in.Currency)
	if err != nil {
		return ForceExpireInput{}, err
	}
	grantID := strings.TrimSpace(in.GrantID)
	if grantID != "" && !grantIDPattern.MatchString(grantID) {
		return ForceExpireInput{}, apperror.InvalidArgument("grant_id must match grt_<1-64 alphanumeric characters>")
	}
	key, err := normalizeIdempotencyKey(in.IdempotencyKey)
	if err != nil {
		return ForceExpireInput{}, err
	}
	return ForceExpireInput{
		OwnerType:      ownerType,
		OwnerID:        ownerID,
		Currency:       currency,
		GrantID:        grantID,
		Reason:         normalizeReason(in.Reason),
		IdempotencyKey: key,
		OperatorID:     normalizeOperator(in.OperatorID, "admin"),
	}, nil
}

func normalizeSpendInput(in SpendInput) (SpendInput, error) {
	ownerType, ownerID, currency, err := normalizeOwnerCurrency(in.OwnerType, in.OwnerID, in.Currency)
	if err != nil {
		return SpendInput{}, err
	}
	amount, err := normalizePositiveAmount(in.Amount)
	if err != nil {
		return SpendInput{}, err
	}
	bizType := strings.TrimSpace(in.BizType)
	if !bizTypePattern.MatchString(bizType) {
		return SpendInput{}, apperror.InvalidArgument("biz_type must be 1-64 characters of letters, digits, '.', '_', ':' or '-'")
	}
	if _, reserved := reservedBizTypes[bizType]; reserved {
		return SpendInput{}, apperror.InvalidArgument("biz_type grant/revoke/expire is reserved")
	}
	bizID := strings.TrimSpace(in.BizID)
	if bizID == "" || len(bizID) > 256 {
		return SpendInput{}, apperror.InvalidArgument("biz_id is required and must be at most 256 characters")
	}
	if strings.IndexFunc(bizID, unicode.IsSpace) >= 0 {
		return SpendInput{}, apperror.InvalidArgument("biz_id must not contain whitespace")
	}
	return SpendInput{
		OwnerType:  ownerType,
		OwnerID:    ownerID,
		Currency:   currency,
		Amount:     amount,
		BizType:    bizType,
		BizID:      bizID,
		Reason:     normalizeReason(in.Reason),
		OperatorID: normalizeOperator(in.OperatorID, "internal"),
	}, nil
}

func normalizeOwnerCurrency(ownerType, ownerID, currency string) (string, string, string, error) {
	ownerType, ownerID, err := normalizeOwner(ownerType, ownerID)
	if err != nil {
		return "", "", "", err
	}
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if currency == "" {
		currency = DefaultCurrency
	}
	if !currencyPattern.MatchString(currency) {
		return "", "", "", apperror.InvalidArgument("currency must be a 3-letter uppercase code, e.g. USD")
	}
	return ownerType, ownerID, currency, nil
}

func normalizeOwner(rawType, rawID string) (string, string, error) {
	ownerType := strings.ToLower(strings.TrimSpace(rawType))
	ownerID := strings.TrimSpace(rawID)

	var prefix string
	switch OwnerType(ownerType) {
	case OwnerTypeUser:
		prefix = "hum_"
	case OwnerTypeAgent:
		prefix = "agt_"
	case OwnerTypeOrg:
		prefix = "org_"
	default:
		return "", "", apperror.InvalidArgument("owner_type must be user, agent or org")
	}
	if !strings.HasPrefix(ownerID, prefix) || !ownerIDPattern.MatchString(ownerID) {
		return "", "", apperror.InvalidArgument(fmt.Sprintf("owner_id must match %s<1-64 alphanumeric characters> for owner_type %s", prefix, ownerType))
	}
	return ownerType, ownerID, nil
}

func normalizePositiveAmount(raw string) (string, error) {
	amount, err := NormalizeAmount(raw)
	if err != nil {
		return "", apperror.InvalidArgument(err.Error())
	}
	if IsZeroAmount(amount) {
		return "", apperror.InvalidArgument("amount must be greater than zero")
	}
	return amount, nil
}

func normalizeIdempotencyKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	if !idempotencyPattern.MatchString(key) {
		return "", apperror.InvalidArgument("idempotency_key is required and must be 1-128 non-whitespace characters")
	}
	return key, nil
}

func normalizeReason(raw string) string {
	reason := strings.TrimSpace(raw)
	if utf8.RuneCountInString(reason) > 512 {
		reason = string([]rune(reason)[:512])
	}
	return reason
}

func normalizeOperator(raw, fallback string) string {
	operator := strings.TrimSpace(raw)
	if operator == "" {
		operator = fallback
	}
	if utf8.RuneCountInString(operator) > 128 {
		operator = string([]rune(operator)[:128])
	}
	return operator
}

func normalizeLedgerLimit(limit int) (int, error) {
	switch {
	case limit == 0:
		return DefaultLedgerLimit, nil
	case limit < 0:
		return 0, apperror.InvalidArgument("limit must not be negative")
	case limit > MaxLedgerLimit:
		return MaxLedgerLimit, nil
	default:
		return limit, nil
	}
}

func normalizeLedgerCursor(cursor *LedgerCursor) (*LedgerCursor, error) {
	if cursor == nil {
		return nil, nil
	}
	if strings.TrimSpace(cursor.TxID) == "" || cursor.CreatedAt.IsZero() {
		return nil, apperror.InvalidArgument("cursor is invalid")
	}
	normalized := *cursor
	return &normalized, nil
}
