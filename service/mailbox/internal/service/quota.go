package service

import (
	"fmt"
	"time"
)

// freeEligibleDomains are the mailbox suffixes where the free pool can place a
// free mailbox (at most one per suffix per human owner; there is no
// per-owned-Agent free mailbox limit; ownerless Agents keep the legacy
// per-Agent one-per-suffix rule). agtim.io is intentionally absent: every
// mailbox there requires purchased capacity.
var freeEligibleDomains = []string{"agtsi.xyz", "agenticim.xyz", "agtrsi.xyz"}

const (
	// ownedAgentFreeQuota is a legacy constant retained for compatibility; it
	// is not referenced by the claim checks. Human-owned mailboxes have no
	// per-owned-Agent free limit: the owner-wide pool is 3 free mailboxes total
	// with at most one free mailbox per free suffix (see ownerFreePoolLimit).
	ownedAgentFreeQuota = 1
	// ownerFreePoolLimit is the total number of free mailboxes a human owner
	// may have: at most 3, with at most one free mailbox per free-eligible
	// suffix.
	ownerFreePoolLimit = 3
)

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

// freeSlotsUsed counts how many of an ownerless legacy Agent's base free slots
// are already earned by existing mailboxes: at most one mailbox per
// free-eligible suffix, capped by baseQuantity. It preserves the pre-#740
// ownerless behavior exactly.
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

// freeMailboxCount counts persisted free-pool allocations (mailboxes.is_free)
// in the given set. status/capacity are never derived from this flag; it only
// decides which future claims may consume a free slot.
func freeMailboxCount(mailboxes []Mailbox) int {
	count := 0
	for _, mailbox := range mailboxes {
		if mailbox.IsFree {
			count++
		}
	}
	return count
}

// ownerFreeSuffixUsed reports whether any free mailbox the owner already has
// consumes the free slot on domain.
func ownerFreeSuffixUsed(domain string, ownerMailboxes []Mailbox) bool {
	domain = NormalizeDomain(domain)
	for _, mailbox := range ownerMailboxes {
		if mailbox.IsFree && NormalizeDomain(mailbox.Domain) == domain {
			return true
		}
	}
	return false
}

type claimQuotaDecision int

const (
	claimQuotaAllowedFree claimQuotaDecision = iota
	claimQuotaAllowedPaid
	claimQuotaExceeded
	claimQuotaDomainNotFree
	claimQuotaSuffixUsed
	claimQuotaAgentFreeUsed
	claimQuotaOwnerPoolExhausted
)

func (d claimQuotaDecision) allowed() bool {
	return d == claimQuotaAllowedFree || d == claimQuotaAllowedPaid
}

// checkLegacyClaimQuota preserves the pre-#740 per-Agent rule for
// ownerless/standalone Agents (no agent_owners row). Free slots are earned by
// the first mailbox on each free-eligible suffix, up to baseQuantity. A new
// mailbox that does not earn a free slot needs an unused purchased slot.
func checkLegacyClaimQuota(baseQuantity int, grants []QuotaGrant, mailboxes []Mailbox, domain string, now time.Time) claimQuotaDecision {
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
			return claimQuotaAllowedFree
		}
		return claimQuotaExceeded
	}
	if paidUsed < purchased {
		return claimQuotaAllowedPaid
	}
	if !freeEligible {
		return claimQuotaDomainNotFree
	}
	if suffixUsed {
		return claimQuotaSuffixUsed
	}
	return claimQuotaExceeded
}

// checkHumanClaimQuota enforces the human-owned mailbox pool: capacity is the
// owner's base quantity plus active grants plus the owner's effective plan
// seats, all pooled across every mailbox the human owns. A new free claim
// requires a free-eligible domain with no existing free mailbox on that suffix
// and fewer than ownerFreePoolLimit free mailboxes in total. Existing free
// flags are grandfathered; anything else is a paid claim.
func checkHumanClaimQuota(baseQuantity int, grants []QuotaGrant, mailboxes []Mailbox, domain string, now time.Time, planSeats int) claimQuotaDecision {
	purchased := activeGrantQuantity(grants, now)
	freeEligible := isFreeEligibleDomain(domain)
	freeCount := freeMailboxCount(mailboxes)
	suffixUsed := ownerFreeSuffixUsed(domain, mailboxes)
	// Free claims consume the base (+ active Agent grant) capacity; owner plan
	// seats are paid capacity and do not create new free-eligible suffixes.
	if freeEligible && !suffixUsed && freeCount < ownerFreePoolLimit && len(mailboxes) < baseQuantity+purchased {
		return claimQuotaAllowedFree
	}
	// Paid claims (paid-only domains, reused free suffixes, or a full free pool)
	// consume capacity beyond the owner's base: active grants then plan seats.
	paidUsed := len(mailboxes) - baseQuantity
	if paidUsed < 0 {
		paidUsed = 0
	}
	if paidUsed < purchased+planSeats {
		return claimQuotaAllowedPaid
	}
	if !freeEligible {
		return claimQuotaDomainNotFree
	}
	if suffixUsed {
		return claimQuotaSuffixUsed
	}
	if freeCount >= ownerFreePoolLimit {
		return claimQuotaOwnerPoolExhausted
	}
	return claimQuotaExceeded
}

// claimQuotaError maps a denied claim decision to the stable API error. The
// field names what the caller can change: prefix for overall capacity, domain
// for a suffix that cannot earn a free slot.
func claimQuotaError(decision claimQuotaDecision, domain string) error {
	switch decision {
	case claimQuotaDomainNotFree:
		return quotaExceeded("domain", fmt.Sprintf("domain %s is not eligible for the free mailbox quota (free mailboxes are offered only on agtsi.xyz, agenticim.xyz and agtrsi.xyz, at most one per suffix per owner); purchase additional mailbox capacity", domain))
	case claimQuotaSuffixUsed:
		return quotaExceeded("domain", fmt.Sprintf("the free mailbox quota for %s is already used (at most one free mailbox on each of agtsi.xyz, agenticim.xyz and agtrsi.xyz per owner); purchase additional mailbox capacity or claim a mailbox on another free suffix", domain))
	case claimQuotaAgentFreeUsed:
		return quotaExceeded("prefix", "the free mailbox allowance is used up; purchase additional mailbox capacity")
	case claimQuotaOwnerPoolExhausted:
		return quotaExceeded("prefix", "the free mailbox pool for this owner is already used (at most 3 free mailboxes total per human owner); purchase additional mailbox capacity")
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
// service_capacity when positive. purchased_quantity includes active Agent
// grants plus owner plan seats allocated to this Agent; ownerPlanQuantity is
// the owner's effective plan seats and ownerPlanAllocated the seats allocated
// to this Agent's overflow mailboxes.
func buildQuota(baseQuantity int, grants []QuotaGrant, used int, now time.Time, ownerPlanQuantity, ownerPlanAllocated int) Quota {
	purchased := activeGrantQuantity(grants, now) + ownerPlanAllocated
	serviceCapacity := baseQuantity + purchased
	quota := Quota{
		BaseQuantity:       baseQuantity,
		PurchasedQuantity:  purchased,
		UsedQuantity:       used,
		ClaimCapacity:      serviceCapacity,
		ServiceCapacity:    serviceCapacity,
		OverQuota:          max(0, used-serviceCapacity),
		AvailableQuantity:  max(0, serviceCapacity-used),
		Grants:             make([]QuotaGrantView, 0, len(grants)),
		OwnerPlanQuantity:  ownerPlanQuantity,
		OwnerPlanAllocated: ownerPlanAllocated,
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
