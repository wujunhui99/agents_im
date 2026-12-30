package backend

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/social/rpc/organizationsclient"
	"google.golang.org/grpc/status"
)

// Organization is the public projection of one organization membership.
type Organization struct {
	OrgID           string `json:"org_id"`
	Name            string `json:"name"`
	Description     string `json:"description,omitempty"`
	CurrentUserRole string `json:"current_user_role,omitempty"`
	MemberCount     int32  `json:"member_count"`
	MaxMembers      int32  `json:"max_members,omitempty"`
	InviteCode      string `json:"invite_code,omitempty"`
	Status          string `json:"status,omitempty"`
	CreatedAt       string `json:"created_at,omitempty"`
	UpdatedAt       string `json:"updated_at,omitempty"`
}

// OrganizationMember is the public projection of one membership row.
type OrganizationMember struct {
	OrgID     string `json:"org_id"`
	AccountID string `json:"account_id"`
	Role      string `json:"role"`
	Status    string `json:"status"`
	JoinedAt  string `json:"joined_at,omitempty"`
}

// OrganizationCreateInput is the normalized create_organization request.
type OrganizationCreateInput struct {
	Name        string
	Description string
	MaxMembers  int32
}

// OrgBackend is the organizations-domain port used by the mail/org tools and
// Agent REST API. Membership is always verified by the organizations domain
// using the authenticated Agent account id; client-supplied account ids are
// never trusted.
type OrgBackend interface {
	CreateOrganization(ctx context.Context, accountID string, in OrganizationCreateInput) (*Organization, error)
	ListOrganizations(ctx context.Context, accountID string) ([]Organization, error)
	JoinOrganization(ctx context.Context, accountID, inviteCode string) (*OrganizationMember, bool, error)
	RequireOrganizationMembership(ctx context.Context, accountID, orgID string) (*Organization, error)
}

// OrgRPCBackend maps the org tools onto social-rpc's org.v1.Organizations
// service.
type OrgRPCBackend struct {
	orgs organizationsclient.Organizations
}

// NewOrgRPCBackend builds the organization adapter from the generated client.
func NewOrgRPCBackend(orgs organizationsclient.Organizations) *OrgRPCBackend {
	return &OrgRPCBackend{orgs: orgs}
}

// IsOrganizationPublicID reports whether value is an org_ public id.
func IsOrganizationPublicID(value string) bool {
	kind, err := publicid.Parse(strings.TrimSpace(value))
	return err == nil && kind == publicid.KindOrg
}

func organizationFromPB(org *organizationsclient.Organization) *Organization {
	if org == nil {
		return nil
	}
	publicID := strings.TrimSpace(org.GetPublicOrgId())
	if publicID == "" {
		publicID = strings.TrimSpace(org.GetOrgId())
	}
	if !IsOrganizationPublicID(publicID) {
		return nil
	}
	return &Organization{
		OrgID:           publicID,
		Name:            org.GetName(),
		Description:     org.GetDescription(),
		CurrentUserRole: org.GetCurrentUserRole(),
		MemberCount:     org.GetMemberCount(),
		MaxMembers:      org.GetMaxMembers(),
		InviteCode:      org.GetInviteCode(),
		Status:          org.GetStatus(),
		CreatedAt:       org.GetCreatedAt(),
		UpdatedAt:       org.GetUpdatedAt(),
	}
}

func organizationMemberFromPB(member *organizationsclient.OrganizationMember) *OrganizationMember {
	if member == nil {
		return nil
	}
	orgID := strings.TrimSpace(member.GetPublicOrgId())
	if orgID == "" {
		orgID = strings.TrimSpace(member.GetOrgId())
	}
	if !IsOrganizationPublicID(orgID) {
		return nil
	}
	accountID := strings.TrimSpace(member.GetPublicAccountId())
	if accountID == "" {
		accountID = strings.TrimSpace(member.GetAccountId())
	}
	if !IsAccountPublicID(accountID) {
		return nil
	}
	return &OrganizationMember{
		OrgID:     orgID,
		AccountID: accountID,
		Role:      member.GetRole(),
		Status:    member.GetStatus(),
		JoinedAt:  member.GetJoinedAt(),
	}
}

func organizationRPCError(err error) error {
	if err == nil {
		return nil
	}
	const orgMemberLimitPrefix = "ORG_MEMBER_LIMIT_REACHED: "
	if st, ok := status.FromError(err); ok {
		if strings.HasPrefix(st.Message(), orgMemberLimitPrefix) {
			return apperror.OrgMemberLimitReached(strings.TrimPrefix(st.Message(), orgMemberLimitPrefix))
		}
	}
	return rpcerror.FromStatus(err)
}

// CreateOrganization creates an organization owned by the authenticated Agent.
func (b *OrgRPCBackend) CreateOrganization(ctx context.Context, accountID string, in OrganizationCreateInput) (*Organization, error) {
	if b == nil || b.orgs == nil {
		return nil, apperror.ServiceUnavailable("organizations service is unavailable")
	}
	resp, err := b.orgs.CreateOrganization(ctx, &organizationsclient.CreateOrganizationRequest{
		CreatorAccountId: accountID,
		Name:             in.Name,
		Description:      in.Description,
		MaxMembers:       in.MaxMembers,
	})
	if err != nil {
		return nil, organizationRPCError(err)
	}
	org := organizationFromPB(resp.GetOrganization())
	if org == nil {
		return nil, apperror.Internal("organizations service returned an invalid organization")
	}
	return org, nil
}

// ListOrganizations lists the organizations the authenticated Agent belongs to.
func (b *OrgRPCBackend) ListOrganizations(ctx context.Context, accountID string) ([]Organization, error) {
	if b == nil || b.orgs == nil {
		return nil, apperror.ServiceUnavailable("organizations service is unavailable")
	}
	resp, err := b.orgs.ListOrganizations(ctx, &organizationsclient.ListOrganizationsRequest{AccountId: accountID})
	if err != nil {
		return nil, organizationRPCError(err)
	}
	organizations := make([]Organization, 0, len(resp.GetOrganizations()))
	for _, item := range resp.GetOrganizations() {
		if org := organizationFromPB(item); org != nil {
			organizations = append(organizations, *org)
		}
	}
	return organizations, nil
}

// JoinOrganization joins an organization with an invite code.
func (b *OrgRPCBackend) JoinOrganization(ctx context.Context, accountID, inviteCode string) (*OrganizationMember, bool, error) {
	if b == nil || b.orgs == nil {
		return nil, false, apperror.ServiceUnavailable("organizations service is unavailable")
	}
	resp, err := b.orgs.JoinOrganization(ctx, &organizationsclient.JoinOrganizationRequest{
		AccountId:  accountID,
		InviteCode: inviteCode,
	})
	if err != nil {
		return nil, false, organizationRPCError(err)
	}
	member := organizationMemberFromPB(resp.GetMember())
	if member == nil {
		return nil, false, apperror.Internal("organizations service returned an invalid member")
	}
	return member, resp.GetAlreadyMember(), nil
}

// RequireOrganizationMembership asks the organizations domain to resolve orgID
// and enforce that accountID is an active member. It returns the organization
// with its canonical public id.
func (b *OrgRPCBackend) RequireOrganizationMembership(ctx context.Context, accountID, orgID string) (*Organization, error) {
	if b == nil || b.orgs == nil {
		return nil, apperror.ServiceUnavailable("organizations service is unavailable")
	}
	resp, err := b.orgs.GetOrganization(ctx, &organizationsclient.GetOrganizationRequest{
		OrgId:              orgID,
		RequesterAccountId: accountID,
	})
	if err != nil {
		return nil, organizationRPCError(err)
	}
	org := organizationFromPB(resp.GetOrganization())
	if org == nil {
		return nil, apperror.Internal("organizations service returned an invalid organization")
	}
	return org, nil
}
