package logic

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"time"

	sharemodel "github.com/wujunhui99/agents_im/pkg/model"
	"github.com/wujunhui99/agents_im/service/auth/internal/rpc/user/model"
	"github.com/wujunhui99/agents_im/service/auth/internal/signupattr"
	"github.com/zeromicro/go-zero/core/stores/sqlx"
)

var fixedTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// fakeStore 是 accounts⋈profiles 的进程内共享存储，供 fake accounts/profiles model 复用，
// 这样 Logic 在「事务」内对两个 model 的写入落在同一份数据上（fake 不需要真事务）。
type fakeStore struct {
	byID         map[string]*model.AccountProfile
	attributions map[string]signupattr.Attribution
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		byID:         map[string]*model.AccountProfile{},
		attributions: map[string]signupattr.Attribution{},
	}
}

// fakeSignupAttributionModel records attribution writes on the shared fake
// store so tests can assert the atomic account+attribution behavior.
type fakeSignupAttributionModel struct {
	store *fakeStore
}

func (m *fakeSignupAttributionModel) Insert(_ context.Context, _ sqlx.Session, accountID string, attr signupattr.Attribution) error {
	if m.store.attributions == nil {
		m.store.attributions = map[string]signupattr.Attribution{}
	}
	if _, exists := m.store.attributions[accountID]; !exists {
		m.store.attributions[accountID] = attr.Normalize()
	}
	return nil
}

// --- fakeAccountsModel implements model.AccountsModel ---

type fakeAccountsModel struct {
	store *fakeStore
}

func newFakeAccountsModel(store *fakeStore) *fakeAccountsModel {
	return &fakeAccountsModel{store: store}
}

func (m *fakeAccountsModel) WithSession(_ sqlx.Session) model.AccountsModel { return m }

func (m *fakeAccountsModel) Transact(ctx context.Context, fn func(ctx context.Context, session sqlx.Session) error) error {
	return fn(ctx, nil)
}

func (m *fakeAccountsModel) Insert(_ context.Context, data *model.Accounts) (sql.Result, error) {
	return m.InsertAccount(context.Background(), data)
}

func (m *fakeAccountsModel) InsertAccount(_ context.Context, data *model.Accounts) (sql.Result, error) {
	rec := m.store.byID[data.AccountId]
	if rec == nil {
		rec = &model.AccountProfile{}
		m.store.byID[data.AccountId] = rec
	}
	rec.AccountID = data.AccountId
	rec.PublicID = data.PublicId
	rec.AccountType = data.AccountType
	rec.EmailNormalized = data.EmailNormalized
	rec.EmailVerifiedAt = data.EmailVerifiedAt
	rec.AccountCreatedAt = fixedTime
	rec.AccountUpdatedAt = fixedTime
	return nil, nil
}

func (m *fakeAccountsModel) FindAccountProfileByID(_ context.Context, accountID string) (*model.AccountProfile, error) {
	if rec, ok := m.store.byID[accountID]; ok {
		clone := *rec
		return &clone, nil
	}
	for _, rec := range m.store.byID {
		if rec.PublicID == accountID {
			clone := *rec
			return &clone, nil
		}
	}
	return nil, model.ErrNotFound
}

func (m *fakeAccountsModel) FindAccountProfileByEmail(_ context.Context, email string) (*model.AccountProfile, error) {
	for _, rec := range m.store.byID {
		if rec.EmailNormalized == email && sharemodel.AccountKindForDB(rec.AccountType) == sharemodel.AccountKindHuman {
			clone := *rec
			return &clone, nil
		}
	}
	return nil, model.ErrNotFound
}

func (m *fakeAccountsModel) ExistsByEmail(_ context.Context, email string) (bool, error) {
	for _, rec := range m.store.byID {
		if rec.EmailNormalized == email {
			return true, nil
		}
	}
	return false, nil
}

func (m *fakeAccountsModel) FindAccountProfileByEmailAndKind(_ context.Context, email string, kind sharemodel.AccountKind) (*model.AccountProfile, error) {
	for _, rec := range m.store.byID {
		if rec.EmailNormalized == email && sharemodel.AccountKindForDB(rec.AccountType) == kind {
			clone := *rec
			return &clone, nil
		}
	}
	return nil, model.ErrNotFound
}

func (m *fakeAccountsModel) ExistsByEmailAndKind(_ context.Context, email string, kind sharemodel.AccountKind) (bool, error) {
	for _, rec := range m.store.byID {
		if rec.EmailNormalized == email && sharemodel.AccountKindForDB(rec.AccountType) == kind {
			return true, nil
		}
	}
	return false, nil
}

func (m *fakeAccountsModel) SetEmailVerified(_ context.Context, email string, kind sharemodel.AccountKind, verifiedAt time.Time) (*model.AccountProfile, error) {
	for _, rec := range m.store.byID {
		if rec.EmailNormalized == email && sharemodel.AccountKindForDB(rec.AccountType) == kind {
			if !rec.EmailVerifiedAt.Valid {
				rec.EmailVerifiedAt = sql.NullTime{Time: verifiedAt, Valid: true}
			}
			clone := *rec
			return &clone, nil
		}
	}
	return nil, model.ErrNotFound
}

func (m *fakeAccountsModel) ListAccountProfilesByIDs(_ context.Context, accountIDs []string) ([]*model.AccountProfile, error) {
	seenRefs := map[string]struct{}{}
	seenAccounts := map[string]struct{}{}
	out := make([]*model.AccountProfile, 0, len(accountIDs))
	appendOnce := func(rec *model.AccountProfile) {
		if _, dup := seenAccounts[rec.AccountID]; dup {
			return
		}
		seenAccounts[rec.AccountID] = struct{}{}
		clone := *rec
		out = append(out, &clone)
	}
	for _, id := range accountIDs {
		if _, dup := seenRefs[id]; dup {
			continue
		}
		seenRefs[id] = struct{}{}
		if rec, ok := m.store.byID[id]; ok {
			appendOnce(rec)
			continue
		}
		for _, rec := range m.store.byID {
			if rec.PublicID == id {
				appendOnce(rec)
				break
			}
		}
	}
	return out, nil
}

func (m *fakeAccountsModel) ListAccountProfilesByType(_ context.Context, accountType int64) ([]*model.AccountProfile, error) {
	out := make([]*model.AccountProfile, 0, len(m.store.byID))
	for _, rec := range m.store.byID {
		if rec.AccountType == accountType {
			clone := *rec
			out = append(out, &clone)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccountID < out[j].AccountID })
	return out, nil
}

// SearchAccountProfiles 复刻 SQL 语义：query 空返回全部（按 created_at desc, account_id asc），
// 否则 account_id/public_id/email/display_name/name 大小写不敏感 LIKE；accountType 非 nil 时
// 按 account_type 精确筛选；最后截到 limit。
func (m *fakeAccountsModel) SearchAccountProfiles(_ context.Context, query string, accountType *int64, limit int) ([]*model.AccountProfile, error) {
	query = strings.ToLower(strings.TrimSpace(query))
	out := make([]*model.AccountProfile, 0, len(m.store.byID))
	for _, rec := range m.store.byID {
		if accountType != nil && rec.AccountType != *accountType {
			continue
		}
		if query == "" ||
			strings.Contains(strings.ToLower(rec.AccountID), query) ||
			strings.Contains(strings.ToLower(rec.PublicID), query) ||
			strings.Contains(strings.ToLower(rec.EmailNormalized), query) ||
			strings.Contains(strings.ToLower(rec.DisplayName), query) ||
			strings.Contains(strings.ToLower(rec.Name), query) {
			clone := *rec
			out = append(out, &clone)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].AccountCreatedAt.Equal(out[j].AccountCreatedAt) {
			return out[i].AccountCreatedAt.After(out[j].AccountCreatedAt)
		}
		return out[i].AccountID < out[j].AccountID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *fakeAccountsModel) CountAccounts(_ context.Context) (int64, error) {
	return int64(len(m.store.byID)), nil
}

func (m *fakeAccountsModel) CountHumanAccounts(_ context.Context) (int64, error) {
	var count int64
	for _, rec := range m.store.byID {
		if sharemodel.AccountKindForDB(rec.AccountType) == sharemodel.AccountKindHuman {
			count++
		}
	}
	return count, nil
}

// ListDailyNewHumanAccounts 复刻 SQL：按 Asia/Shanghai 自然日聚合 human 新增，连续补零。
func (m *fakeAccountsModel) ListDailyNewHumanAccounts(_ context.Context, days int) ([]model.DailyNewHumanAccounts, error) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return nil, err
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	start := today.AddDate(0, 0, -(days - 1))
	counts := map[string]int64{}
	for _, rec := range m.store.byID {
		if sharemodel.AccountKindForDB(rec.AccountType) != sharemodel.AccountKindHuman || rec.AccountCreatedAt.IsZero() {
			continue
		}
		counts[rec.AccountCreatedAt.In(loc).Format("2006-01-02")]++
	}
	out := make([]model.DailyNewHumanAccounts, 0, days)
	for i := 0; i < days; i++ {
		date := start.AddDate(0, 0, i).Format("2006-01-02")
		out = append(out, model.DailyNewHumanAccounts{Date: date, AccountCount: counts[date]})
	}
	return out, nil
}

// gen accountsModel methods unused by Logic unit tests.
func (m *fakeAccountsModel) FindOne(context.Context, string) (*model.Accounts, error) {
	panic("fakeAccountsModel.FindOne: unused")
}
func (m *fakeAccountsModel) FindOneByEmailNormalized(context.Context, string) (*model.Accounts, error) {
	panic("fakeAccountsModel.FindOneByEmailNormalized: unused")
}
func (m *fakeAccountsModel) FindOneByPublicId(context.Context, string) (*model.Accounts, error) {
	panic("fakeAccountsModel.FindOneByPublicId: unused")
}
func (m *fakeAccountsModel) Update(context.Context, *model.Accounts) error {
	panic("fakeAccountsModel.Update: unused")
}
func (m *fakeAccountsModel) Delete(context.Context, string) error {
	panic("fakeAccountsModel.Delete: unused")
}

// --- fakeProfilesModel implements model.ProfilesModel ---

type fakeProfilesModel struct {
	store *fakeStore
}

func newFakeProfilesModel(store *fakeStore) *fakeProfilesModel {
	return &fakeProfilesModel{store: store}
}

func (m *fakeProfilesModel) WithSession(_ sqlx.Session) model.ProfilesModel { return m }

func (m *fakeProfilesModel) InsertProfile(_ context.Context, in model.ProfileInsert) error {
	rec := m.store.byID[in.AccountID]
	if rec == nil {
		rec = &model.AccountProfile{AccountID: in.AccountID}
		m.store.byID[in.AccountID] = rec
	}
	rec.DisplayName = in.DisplayName
	rec.Name = in.Name
	rec.Gender = in.Gender
	rec.BirthDate = in.BirthDate
	rec.Region = in.Region
	rec.AvatarMediaID = in.AvatarMediaID
	rec.AvatarURL = in.AvatarURL
	rec.ProfileCreatedAt = fixedTime
	rec.ProfileUpdatedAt = fixedTime
	return nil
}

func (m *fakeProfilesModel) UpdateProfileFields(_ context.Context, accountID string, patch model.ProfilePatch) error {
	rec, ok := m.store.byID[accountID]
	if !ok {
		return model.ErrNotFound
	}
	if patch.DisplayName != nil {
		rec.DisplayName = *patch.DisplayName
	}
	if patch.Name != nil {
		rec.Name = *patch.Name
	}
	if patch.Gender != nil {
		rec.Gender = *patch.Gender
	}
	if patch.BirthDate != nil {
		rec.BirthDate = *patch.BirthDate
	}
	if patch.Region != nil {
		rec.Region = *patch.Region
	}
	return nil
}

func (m *fakeProfilesModel) UpdateAvatar(_ context.Context, accountID string, avatarMediaID int64, avatarURL string) error {
	rec, ok := m.store.byID[accountID]
	if !ok {
		return model.ErrNotFound
	}
	rec.AvatarMediaID = avatarMediaID
	rec.AvatarURL = avatarURL
	return nil
}

// gen profilesModel methods unused by Logic unit tests.
func (m *fakeProfilesModel) Insert(context.Context, *model.Profiles) (sql.Result, error) {
	panic("fakeProfilesModel.Insert: unused")
}
func (m *fakeProfilesModel) FindOne(context.Context, string) (*model.Profiles, error) {
	panic("fakeProfilesModel.FindOne: unused")
}
func (m *fakeProfilesModel) Update(context.Context, *model.Profiles) error {
	panic("fakeProfilesModel.Update: unused")
}
func (m *fakeProfilesModel) Delete(context.Context, string) error {
	panic("fakeProfilesModel.Delete: unused")
}

// --- fakeAgentProfilesModel implements model.AgentProfilesModel ---

type fakeAgentProfiles struct {
	store *fakeStore
	rows  map[string]*model.AgentProfile
}

func newFakeAgentProfilesModel(store *fakeStore) *fakeAgentProfiles {
	return &fakeAgentProfiles{store: store, rows: map[string]*model.AgentProfile{}}
}

func (m *fakeAgentProfiles) WithSession(_ sqlx.Session) model.AgentProfilesModel { return m }

func (m *fakeAgentProfiles) UpsertAgentProfile(_ context.Context, in model.AgentProfileInsert) error {
	m.rows[in.AccountID] = &model.AgentProfile{
		AccountID:    in.AccountID,
		Description:  in.Description,
		Capabilities: in.Capabilities,
		Model:        in.Model,
		Metadata:     in.Metadata,
		CreatedAt:    fixedTime,
		UpdatedAt:    fixedTime,
	}
	return nil
}

func (m *fakeAgentProfiles) FindAgentProfileByAccountID(_ context.Context, accountID string) (*model.AgentProfile, error) {
	row, ok := m.rows[accountID]
	if !ok {
		return nil, model.ErrNotFound
	}
	clone := *row
	return &clone, nil
}

// gen agentProfilesModel methods unused by Logic unit tests.
func (m *fakeAgentProfiles) Insert(context.Context, *model.AgentProfiles) (sql.Result, error) {
	panic("fakeAgentProfiles.Insert: unused")
}
func (m *fakeAgentProfiles) FindOne(context.Context, string) (*model.AgentProfiles, error) {
	panic("fakeAgentProfiles.FindOne: unused")
}
func (m *fakeAgentProfiles) Update(context.Context, *model.AgentProfiles) error {
	panic("fakeAgentProfiles.Update: unused")
}
func (m *fakeAgentProfiles) Delete(context.Context, string) error {
	panic("fakeAgentProfiles.Delete: unused")
}

// --- keystone fakes ---

type fakeAvatarValidator struct {
	calls int
	err   error
}

func (f *fakeAvatarValidator) ValidateAvatarMedia(_ context.Context, _ string, _ string) error {
	f.calls++
	return f.err
}
