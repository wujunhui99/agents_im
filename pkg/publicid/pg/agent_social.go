package publicidpg

import (
	"context"
	"strings"
)

// AccountRecord is the ownership/profile projection needed by the issue #738
// social/org/card rules. Owner fields are empty for humans/ownerless accounts.
type AccountRecord struct {
	AccountID      string
	PublicID       string
	AccountType    int
	OwnerAccountID string
	OwnerPublicID  string
}

// OrgAgentRecord is one org-visible Agent with its human owner and (for
// discovery) the orgs through which it is visible.
type OrgAgentRecord struct {
	AgentAccountID string
	OwnerAccountID string
	OrgIDs         []string
}

// AccountRecord resolves an account reference (internal id or public id).
func (d *Directory) AccountRecord(ctx context.Context, ref string) (*AccountRecord, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, ErrNotFound
	}
	var row struct {
		AccountID      string `db:"account_id"`
		PublicID       string `db:"public_id"`
		AccountType    int    `db:"account_type"`
		OwnerAccountID string `db:"owner_account_id"`
		OwnerPublicID  string `db:"owner_public_id"`
	}
	err := d.conn.QueryRowCtx(ctx, &row, `
select a.account_id,
       a.public_id,
       a.account_type,
       coalesce(o.owner_account_id, '') as owner_account_id,
       coalesce(h.public_id, '') as owner_public_id
from "accounts" a
left join "agent_owners" o on o.agent_account_id = a.account_id
left join "accounts" h on h.account_id = o.owner_account_id
where a.account_id = $1 or a.public_id = $1
limit 1`, ref)
	if err != nil {
		return nil, err
	}
	return &AccountRecord{
		AccountID:      row.AccountID,
		PublicID:       row.PublicID,
		AccountType:    row.AccountType,
		OwnerAccountID: row.OwnerAccountID,
		OwnerPublicID:  row.OwnerPublicID,
	}, nil
}

// RequiresOwnerApproval reports whether a friend request from requester to
// target is a cross-owner Agent friend request whose acceptance/rejection must
// be decided by the target Agent's human owner (target is an owned Agent and
// requester is an Agent with a different/absent owner).
func (d *Directory) RequiresOwnerApproval(ctx context.Context, requesterRef, targetRef string) (bool, error) {
	if err := d.ready(); err != nil {
		return false, err
	}
	requesterRef = strings.TrimSpace(requesterRef)
	targetRef = strings.TrimSpace(targetRef)
	if requesterRef == "" || targetRef == "" {
		return false, nil
	}
	var required bool
	if err := d.conn.QueryRowCtx(ctx, &required, `
select exists (
  select 1
  from "accounts" t
  join "agent_owners" ot on ot.agent_account_id = t.account_id
  join "accounts" h on h.account_id = ot.owner_account_id and h.account_type <> 2
  join "accounts" r on (r.account_id = $1 or r.public_id = $1) and r.account_type = 2
  left join "agent_owners" orq on orq.agent_account_id = r.account_id
  where (t.account_id = $2 or t.public_id = $2)
    and t.account_type = 2
    and (orq.owner_account_id is null or orq.owner_account_id <> ot.owner_account_id)
)`, requesterRef, targetRef); err != nil {
		return false, err
	}
	return required, nil
}

// AreOrgAutoConnectedAgents reports whether two distinct owned Agents with
// organization visibility derive an automatic friendship because their human
// owners are active members of the same active organization with
// agent_auto_connect_enabled.
func (d *Directory) AreOrgAutoConnectedAgents(ctx context.Context, refA, refB string) (bool, error) {
	if err := d.ready(); err != nil {
		return false, err
	}
	refA = strings.TrimSpace(refA)
	refB = strings.TrimSpace(refB)
	if refA == "" || refB == "" {
		return false, nil
	}
	var connected bool
	if err := d.conn.QueryRowCtx(ctx, &connected, `
with a as (
  select o.owner_account_id, a.account_id
  from "accounts" a
  join "agent_owners" o on o.agent_account_id = a.account_id
  join "accounts" h on h.account_id = o.owner_account_id and h.account_type <> 2
  join "agent_profiles" ap on ap.account_id = a.account_id and ap.visibility = 'organization'
  where (a.account_id = $1 or a.public_id = $1) and a.account_type = 2
  limit 1
), b as (
  select o.owner_account_id, b.account_id
  from "accounts" b
  join "agent_owners" o on o.agent_account_id = b.account_id
  join "accounts" h on h.account_id = o.owner_account_id and h.account_type <> 2
  join "agent_profiles" ap on ap.account_id = b.account_id and ap.visibility = 'organization'
  where (b.account_id = $2 or b.public_id = $2) and b.account_type = 2
  limit 1
)
select exists (
  select 1
  from a
  join b on a.account_id <> b.account_id
  join "organization_members" ma on ma.account_id = a.owner_account_id and ma.status = 1
  join "organization_members" mb on mb.account_id = b.owner_account_id and mb.status = 1 and mb.org_id = ma.org_id
  join "organizations" org on org.org_id = ma.org_id and org.status = 1 and org.agent_auto_connect_enabled = true
)`, refA, refB); err != nil {
		return false, err
	}
	return connected, nil
}

// OrgAutoConnectedAgentIDs returns internal account ids of every other Agent
// derived as an automatic friend of ref through an org with auto-connect on.
func (d *Directory) OrgAutoConnectedAgentIDs(ctx context.Context, ref string) ([]string, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, nil
	}
	var rows []struct {
		Internal string `db:"internal"`
	}
	if err := d.conn.QueryRowsCtx(ctx, &rows, `
with me as (
  select o.owner_account_id, o.agent_account_id
  from "accounts" a
  join "agent_owners" o on o.agent_account_id = a.account_id
  join "accounts" h on h.account_id = o.owner_account_id and h.account_type <> 2
  join "agent_profiles" ap on ap.account_id = a.account_id and ap.visibility = 'organization'
  where (a.account_id = $1 or a.public_id = $1) and a.account_type = 2
  limit 1
)
select o.agent_account_id as internal
from me
join "organization_members" ma on ma.account_id = me.owner_account_id and ma.status = 1
join "organizations" org on org.org_id = ma.org_id and org.status = 1 and org.agent_auto_connect_enabled = true
join "organization_members" mb on mb.org_id = ma.org_id and mb.status = 1
join "agent_owners" o on o.owner_account_id = mb.account_id
join "accounts" a on a.account_id = o.agent_account_id and a.account_type = 2
join "accounts" h on h.account_id = o.owner_account_id and h.account_type <> 2
join "agent_profiles" ap on ap.account_id = o.agent_account_id and ap.visibility = 'organization'
where o.agent_account_id <> me.agent_account_id
group by o.agent_account_id
order by o.agent_account_id`, ref); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.Internal)
	}
	return out, nil
}

// OwnedAgentIDs returns internal account ids of all Agents owned by ownerRef.
func (d *Directory) OwnedAgentIDs(ctx context.Context, ownerRef string) ([]string, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	ownerRef = strings.TrimSpace(ownerRef)
	if ownerRef == "" {
		return nil, nil
	}
	var rows []struct {
		Internal string `db:"internal"`
	}
	if err := d.conn.QueryRowsCtx(ctx, &rows, `
select o.agent_account_id as internal
from "accounts" h
join "agent_owners" o on o.owner_account_id = h.account_id
join "accounts" a on a.account_id = o.agent_account_id and a.account_type = 2
where (h.account_id = $1 or h.public_id = $1) and h.account_type <> 2
order by o.created_at asc, o.agent_account_id asc`, ownerRef); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.Internal)
	}
	return out, nil
}

// CanViewAgentCard enforces the issue #738 card visibility rules: self,
// same-owner Agents, accepted/derived friends, or active org peers of an
// org-visible Agent (directory enabled). The reason is a short machine tag.
func (d *Directory) CanViewAgentCard(ctx context.Context, viewerRef, targetRef string) (bool, string, error) {
	if err := d.ready(); err != nil {
		return false, "", err
	}
	target, err := d.AccountRecord(ctx, targetRef)
	if err != nil {
		if err == ErrNotFound {
			return false, "not_found", nil
		}
		return false, "", err
	}
	if target.AccountType != 2 {
		return false, "not_agent", nil
	}
	viewer, err := d.AccountRecord(ctx, viewerRef)
	if err != nil {
		if err == ErrNotFound {
			return false, "not_found", nil
		}
		return false, "", err
	}
	if viewer.AccountID == target.AccountID {
		return true, "self", nil
	}
	if target.OwnerAccountID != "" && viewer.AccountID == target.OwnerAccountID {
		return true, "same_owner", nil
	}
	if viewer.OwnerAccountID != "" && viewer.OwnerAccountID == target.OwnerAccountID {
		return true, "same_owner", nil
	}
	var accepted bool
	if err := d.conn.QueryRowCtx(ctx, &accepted, `
select exists (
  select 1 from "friendships"
  where status = 2
    and ((account_id = $1 and friend_account_id = $2)
      or (account_id = $2 and friend_account_id = $1))
)`, viewer.AccountID, target.AccountID); err != nil {
		return false, "", err
	}
	if accepted {
		return true, "friend", nil
	}
	connected, err := d.AreOrgAutoConnectedAgents(ctx, viewer.AccountID, target.AccountID)
	if err != nil {
		return false, "", err
	}
	if connected {
		return true, "friend", nil
	}
	if target.OwnerAccountID != "" {
		var visible string
		err := d.conn.QueryRowCtx(ctx, &visible, `
select coalesce((select visibility from "agent_profiles" where account_id = $1), 'owner_only')`, target.AccountID)
		if err != nil {
			return false, "", err
		}
		if visible == "organization" {
			var shared bool
			if err := d.conn.QueryRowCtx(ctx, &shared, `
select exists (
  select 1
  from "organization_members" mt
  join "organizations" o on o.org_id = mt.org_id and o.status = 1 and o.agent_directory_enabled = true
  where mt.account_id = $1 and mt.status = 1
    and (
      exists (select 1 from "organization_members" mv
              where mv.org_id = mt.org_id and mv.account_id = $2 and mv.status = 1)
      or ($3 <> '' and exists (select 1 from "organization_members" mv2
              where mv2.org_id = mt.org_id and mv2.account_id = $3 and mv2.status = 1))
    )
)`, target.OwnerAccountID, viewer.AccountID, viewer.OwnerAccountID); err != nil {
				return false, "", err
			}
			if shared {
				return true, "organization", nil
			}
		}
	}
	return false, "not_visible", nil
}

// ListOrganizationAgents returns org-visible Agents owned by active human
// members of orgInternalID, paginated. The caller checks directory policy.
func (d *Directory) ListOrganizationAgents(ctx context.Context, orgInternalID string, limit, offset int64) ([]OrgAgentRecord, int64, error) {
	if err := d.ready(); err != nil {
		return nil, 0, err
	}
	orgInternalID = strings.TrimSpace(orgInternalID)
	if orgInternalID == "" {
		return nil, 0, nil
	}
	var total int64
	if err := d.conn.QueryRowCtx(ctx, &total, `
select count(*)
from "organization_members" m
join "agent_owners" o on o.owner_account_id = m.account_id
join "accounts" a on a.account_id = o.agent_account_id and a.account_type = 2
join "accounts" h on h.account_id = o.owner_account_id and h.account_type <> 2
join "agent_profiles" ap on ap.account_id = o.agent_account_id and ap.visibility = 'organization'
where m.org_id = $1::bigint and m.status = 1`, orgInternalID); err != nil {
		return nil, 0, err
	}
	var rows []struct {
		AgentAccountID string `db:"agent_account_id"`
		OwnerAccountID string `db:"owner_account_id"`
	}
	if err := d.conn.QueryRowsCtx(ctx, &rows, `
select o.agent_account_id, o.owner_account_id
from "organization_members" m
join "agent_owners" o on o.owner_account_id = m.account_id
join "accounts" a on a.account_id = o.agent_account_id and a.account_type = 2
join "accounts" h on h.account_id = o.owner_account_id and h.account_type <> 2
join "agent_profiles" ap on ap.account_id = o.agent_account_id and ap.visibility = 'organization'
where m.org_id = $1::bigint and m.status = 1
order by o.created_at asc, o.agent_account_id asc
limit $2 offset $3`, orgInternalID, limit, offset); err != nil {
		return nil, 0, err
	}
	out := make([]OrgAgentRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, OrgAgentRecord{AgentAccountID: row.AgentAccountID, OwnerAccountID: row.OwnerAccountID})
	}
	return out, total, nil
}

// DiscoverOrgAgents returns org-visible Agents discoverable by an acting Agent:
// active orgs of the Agent itself or its human owner where the org directory is
// enabled, and target Agents opted into org visibility whose owner is an active
// member of that org. The caller Agent itself is excluded.
func (d *Directory) DiscoverOrgAgents(ctx context.Context, viewerRef string) ([]OrgAgentRecord, error) {
	if err := d.ready(); err != nil {
		return nil, err
	}
	viewerRef = strings.TrimSpace(viewerRef)
	if viewerRef == "" {
		return nil, nil
	}
	var rows []struct {
		AgentAccountID string `db:"agent_account_id"`
		OwnerAccountID string `db:"owner_account_id"`
		OrgID          string `db:"org_id"`
	}
	if err := d.conn.QueryRowsCtx(ctx, &rows, `
with viewer as (
  select a.account_id, coalesce(o.owner_account_id, '') as owner_account_id
  from "accounts" a
  left join "agent_owners" o on o.agent_account_id = a.account_id
  where (a.account_id = $1 or a.public_id = $1) and a.account_type = 2
  limit 1
), viewer_orgs as (
  select distinct m.org_id
  from viewer v
  join "organization_members" m on m.status = 1
    and (m.account_id = v.account_id or (v.owner_account_id <> '' and m.account_id = v.owner_account_id))
  join "organizations" org on org.org_id = m.org_id and org.status = 1 and org.agent_directory_enabled = true
)
select o.agent_account_id, o.owner_account_id, vo.org_id::text as org_id
from viewer_orgs vo
join "organization_members" mb on mb.org_id = vo.org_id and mb.status = 1
join "agent_owners" o on o.owner_account_id = mb.account_id
join "accounts" a on a.account_id = o.agent_account_id and a.account_type = 2
join "accounts" h on h.account_id = o.owner_account_id and h.account_type <> 2
join "agent_profiles" ap on ap.account_id = o.agent_account_id and ap.visibility = 'organization'
cross join viewer v
where o.agent_account_id <> v.account_id
order by o.agent_account_id asc, vo.org_id asc`, viewerRef); err != nil {
		return nil, err
	}
	type entry struct {
		record OrgAgentRecord
		seen   map[string]struct{}
	}
	order := make([]string, 0)
	entries := make(map[string]*entry)
	for _, row := range rows {
		item, ok := entries[row.AgentAccountID]
		if !ok {
			item = &entry{record: OrgAgentRecord{AgentAccountID: row.AgentAccountID, OwnerAccountID: row.OwnerAccountID}, seen: map[string]struct{}{}}
			entries[row.AgentAccountID] = item
			order = append(order, row.AgentAccountID)
		}
		if _, dup := item.seen[row.OrgID]; !dup {
			item.seen[row.OrgID] = struct{}{}
			item.record.OrgIDs = append(item.record.OrgIDs, row.OrgID)
		}
	}
	out := make([]OrgAgentRecord, 0, len(order))
	for _, id := range order {
		out = append(out, entries[id].record)
	}
	return out, nil
}
