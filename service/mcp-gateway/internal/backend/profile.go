package backend

import (
	"context"
	"strings"
	"time"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/identity/rpc/userclient"
	userpb "github.com/wujunhui99/agents_im_protocol/user/v1"
)

// UserProfile is the external projection of one account profile. It never
// carries an internal account id: UserID is always the hum_/agt_ public id.
type UserProfile struct {
	UserID        string `json:"user_id"`
	Email         string `json:"email,omitempty"`
	DisplayName   string `json:"display_name,omitempty"`
	Name          string `json:"name,omitempty"`
	Gender        string `json:"gender,omitempty"`
	BirthDate     string `json:"birth_date,omitempty"`
	Region        string `json:"region,omitempty"`
	AccountType   string `json:"account_type,omitempty"`
	AvatarMediaID string `json:"avatar_media_id,omitempty"`
	AvatarURL     string `json:"avatar_url,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`
	UpdatedAt     string `json:"updated_at,omitempty"`
}

// ProfilePatch carries only the mutable profile fields. A nil pointer means
// "leave unchanged"; an explicit empty string is passed through so the domain
// validates or clears it (birth_date/region) exactly like the web API.
type ProfilePatch struct {
	DisplayName *string
	Name        *string
	Gender      *string
	BirthDate   *string
	Region      *string
}

// UserProfileBackend exposes the identity profile capabilities that are safe
// for an Agent token. Human login/password/passkey flows are deliberately not
// part of this port.
type UserProfileBackend interface {
	GetMyProfile(ctx context.Context, userID string) (*UserProfile, error)
	GetUserProfile(ctx context.Context, userID string) (*UserProfile, error)
	GetUserByEmail(ctx context.Context, email string) (*UserProfile, error)
	UpdateMyProfile(ctx context.Context, userID string, patch ProfilePatch) (*UserProfile, error)
	UpdateMyAvatar(ctx context.Context, userID, mediaID string) (*UserProfile, error)
}

// GetMyProfile returns this Agent's own profile, including its account email.
func (b *RPCBackend) GetMyProfile(ctx context.Context, userID string) (*UserProfile, error) {
	return b.getUserByID(ctx, userID, true)
}

// GetUserProfile returns another account's public profile. Email is omitted to
// avoid turning a public id into an email disclosure oracle.
func (b *RPCBackend) GetUserProfile(ctx context.Context, userID string) (*UserProfile, error) {
	return b.getUserByID(ctx, userID, false)
}

func (b *RPCBackend) getUserByID(ctx context.Context, userID string, includeEmail bool) (*UserProfile, error) {
	if b.users == nil {
		return nil, apperror.Internal("identity backend is not configured")
	}
	resp, err := b.users.GetUserByID(ctx, &userclient.GetUserByIDRequest{UserId: userID})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	profile, ok := userProfileFromPB(resp.GetUser(), includeEmail)
	if !ok {
		return nil, apperror.Internal("profile public projection is unavailable")
	}
	return profile, nil
}

// GetUserByEmail looks up one account by its exact email. The caller already
// supplies the email, so the normalized email is echoed back for confirmation.
func (b *RPCBackend) GetUserByEmail(ctx context.Context, email string) (*UserProfile, error) {
	if b.users == nil {
		return nil, apperror.Internal("identity backend is not configured")
	}
	resp, err := b.users.GetUserByEmail(ctx, &userclient.GetUserByEmailRequest{Email: email})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	profile, ok := userProfileFromPB(resp.GetUser(), true)
	if !ok {
		return nil, apperror.Internal("profile public projection is unavailable")
	}
	return profile, nil
}

// UpdateMyProfile applies a partial profile update to the authenticated Agent.
func (b *RPCBackend) UpdateMyProfile(ctx context.Context, userID string, patch ProfilePatch) (*UserProfile, error) {
	if b.users == nil {
		return nil, apperror.Internal("identity backend is not configured")
	}
	resp, err := b.users.UpdateUserProfile(ctx, &userclient.UpdateUserProfileRequest{
		UserId:      userID,
		DisplayName: patch.DisplayName,
		Name:        patch.Name,
		Gender:      patch.Gender,
		BirthDate:   patch.BirthDate,
		Region:      patch.Region,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	profile, ok := userProfileFromPB(resp.GetUser(), true)
	if !ok {
		return nil, apperror.Internal("profile public projection is unavailable")
	}
	return profile, nil
}

// UpdateMyAvatar sets the authenticated Agent's avatar to an already uploaded,
// ready avatar-purpose media object it owns.
func (b *RPCBackend) UpdateMyAvatar(ctx context.Context, userID, mediaID string) (*UserProfile, error) {
	if b.users == nil {
		return nil, apperror.Internal("identity backend is not configured")
	}
	resp, err := b.users.UpdateUserAvatar(ctx, &userclient.UpdateUserAvatarRequest{
		UserId:        userID,
		AvatarMediaId: mediaID,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	profile, ok := userProfileFromPB(resp.GetUser(), true)
	if !ok {
		return nil, apperror.Internal("profile public projection is unavailable")
	}
	return profile, nil
}

func userProfileFromPB(entity *userpb.UserEntity, includeEmail bool) (*UserProfile, bool) {
	if entity == nil {
		return nil, false
	}
	userID := publicOrInternal(entity.GetPublicUserId(), entity.GetUserId())
	if !IsAccountPublicID(userID) {
		return nil, false
	}
	profile := &UserProfile{
		UserID:        userID,
		DisplayName:   entity.GetDisplayName(),
		Name:          entity.GetName(),
		Gender:        entity.GetGender(),
		BirthDate:     entity.GetBirthDate(),
		Region:        entity.GetRegion(),
		AccountType:   entity.GetAccountType(),
		AvatarMediaID: publicOrInternal(entity.GetPublicAvatarMediaId(), entity.GetAvatarMediaId()),
		AvatarURL:     entity.GetAvatarUrl(),
		CreatedAt:     rfc3339FromUnixMilli(entity.GetCreatedAt()),
		UpdatedAt:     rfc3339FromUnixMilli(entity.GetUpdatedAt()),
	}
	if includeEmail {
		profile.Email = entity.GetEmail()
	}
	return profile, true
}

func publicOrInternal(public, internal string) string {
	if value := strings.TrimSpace(public); value != "" {
		return value
	}
	return strings.TrimSpace(internal)
}

func rfc3339FromUnixMilli(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}
