package service

import (
	"fmt"
	"time"
)

// freeEligibleDomains are the mailbox suffixes where the Agent's base free
// quota grants one free mailbox each (at most one per suffix). agtim.io is
// intentionally absent: every mailbox there requires purchased capacity.
var freeEligibleDomains = []string{"agtsi.xyz", "agenticim.xyz", "agtrsi.xyz"}

// isFreeEligibleDomain reports whether domain can earn a free mailbox slot.
func isFreeEligibleDomain(domain string) bool {
	domain = NormalizeDomain(domain)
	for _, eligible := range freeEligibleDomains {
		if domain == eligible {
			return true
		}
	}
	return false
}

// freeSlotsUsed counts how many of the Agent's base free slots are already
// earned by existing mailboxes: at most one mailbox per free-eligible suffix,
// capped by baseQuantity. Remaining mailboxes consume purchased capacity.
func freeSlotsUsed(baseQuantity int, mailboxes []Mailbox) int {
	if baseQuantity <= 0 {
		return 0
	}
	seen := make(map[string]struct{}, len(freeEligibleDomains))
	for _, mailbox := range mailboxes {
		domain := NormalizeDomain(mailbox.Domain)
		if isFreeEligibleDomain(domain) {
			seen[domain] = struct{}{}
		}
	}
	used := len(seen)
	if used > baseQuantity {
		used = baseQuantity
	}
	return used
}

func suffixAlreadyClaimed(domain string, mailboxes []Mailbox) bool {
	domain = NormalizeDomain(domain)
	for _, mailbox := range mailboxes {
		if NormalizeDomain(mailbox.Domain) == domain {
			return true
		}
	}
	return false
}

type claimQuotaDecision int

const (
	claimQuotaAllowed claimQuotaDecision = iota
	claimQuotaExceeded
	claimQuotaDomainNotFree
	claimQuotaSuffixUsed
)

// checkClaimQuota decides whether a new mailbox in domain fits the Agent's
// quota. Free slots are earned only by the first mailbox on each free-eligible
// suffix, up to baseQuantity. A new mailbox that does not earn a free slot
// (agtim.io, a duplicate suffix, or once the free slots are exhausted) needs an
// unused purchased slot. Total capacity remains baseQuantity + active grants;
// existing mailboxes are never invalidated by this check.
func checkClaimQuota(baseQuantity int, grants []QuotaGrant, mailboxes []Mailbox, domain string, now time.Time) claimQuotaDecision {
	purchased := activeGrantQuantity(grants, now)
	freeUsed := freeSlotsUsed(baseQuantity, mailboxes)
	paidUsed := len(mailboxes) - freeUsed
	if paidUsed < 0 {
		paidUsed = 0
	}
	freeEligible := isFreeEligibleDomain(domain)
	suffixUsed := suffixAlreadyClaimed(domain, mailboxes)

	if freeEligible && !suffixUsed && freeUsed < baseQuantity {
		if len(mailboxes) < baseQuantity+purchased {
			return claimQuotaAllowed
		}
		return claimQuotaExceeded
	}
	if paidUsed < purchased {
		return claimQuotaAllowed
	}
	if !freeEligible {
		return claimQuotaDomainNotFree
	}
	if suffixUsed {
		return claimQuotaSuffixUsed
	}
	return claimQuotaExceeded
}

// claimQuotaError maps a denied claim decision to the stable API error. The
// field names what the caller can change: prefix for overall capacity, domain
// for a suffix that cannot earn a free slot.
func claimQuotaError(decision claimQuotaDecision, domain string) error {
	switch decision {
	case claimQuotaDomainNotFree:
		return quotaExceeded("domain", fmt.Sprintf("domain %s is not eligible for the free mailbox quota (one free mailbox each on agtsi.xyz, agenticim.xyz and agtrsi.xyz); purchase additional mailbox capacity", domain))
	case claimQuotaSuffixUsed:
		return quotaExceeded("domain", fmt.Sprintf("the free mailbox quota for %s is already used (one free mailbox each on agtsi.xyz, agenticim.xyz and agtrsi.xyz); purchase additional mailbox capacity or claim a mailbox on another free suffix", domain))
	default:
		return quotaExceeded("prefix", "mailbox quota exceeded; purchase additional mailbox capacity or use an existing mailbox")
	}
}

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
