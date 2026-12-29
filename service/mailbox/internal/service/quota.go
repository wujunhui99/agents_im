package service

import "time"

// grantStatus derives a grant's status: revoked wins, then active when
// starts_at <= now < expires_at, else expired. Status is never stored.
func grantStatus(grant QuotaGrant, now time.Time) string {
	if grant.RevokedAt != nil {
		return GrantStatusRevoked
	}
	if !now.Before(grant.StartsAt) && now.Before(grant.ExpiresAt) {
		return GrantStatusActive
	}
	return GrantStatusExpired
}

// activeGrantQuantity sums the quantity of grants that currently contribute
// capacity (non-revoked and starts_at <= now < expires_at).
func activeGrantQuantity(grants []QuotaGrant, now time.Time) int {
	total := 0
	for _, grant := range grants {
		if grantStatus(grant, now) == GrantStatusActive {
			total += grant.Quantity
		}
	}
	return total
}

// buildQuota derives all capacity fields. used counts every mailbox including
// read-only ones; available never goes negative; over_quota is used minus
// service_capacity when positive.
func buildQuota(baseQuantity int, grants []QuotaGrant, used int, now time.Time) Quota {
	purchased := activeGrantQuantity(grants, now)
	serviceCapacity := baseQuantity + purchased
	quota := Quota{
		BaseQuantity:      baseQuantity,
		PurchasedQuantity: purchased,
		UsedQuantity:      used,
		ClaimCapacity:     serviceCapacity,
		ServiceCapacity:   serviceCapacity,
		OverQuota:         max(0, used-serviceCapacity),
		AvailableQuantity: max(0, serviceCapacity-used),
		Grants:            make([]QuotaGrantView, 0, len(grants)),
	}
	for _, grant := range grants {
		quota.Grants = append(quota.Grants, QuotaGrantView{
			GrantID:   grant.GrantID,
			Quantity:  grant.Quantity,
			StartsAt:  grant.StartsAt,
			ExpiresAt: grant.ExpiresAt,
			Status:    grantStatus(grant, now),
		})
	}
	return quota
}

// assignMailboxStatuses sets derived statuses on already ordered mailboxes:
// the first service_capacity entries (primary first, then oldest) are active,
// all remaining ones are read_only. It never mutates storage.
func assignMailboxStatuses(mailboxes []Mailbox, serviceCapacity int) {
	if serviceCapacity < 0 {
		serviceCapacity = 0
	}
	for i := range mailboxes {
		if i < serviceCapacity {
			mailboxes[i].Status = MailboxStatusActive
		} else {
			mailboxes[i].Status = MailboxStatusReadOnly
		}
	}
}
