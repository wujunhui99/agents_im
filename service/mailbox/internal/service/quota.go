package service

import (
	"fmt"
	"time"
)

// freeEligibleDomains are the mailbox suffixes where the free pool can place a
// free mailbox (at most one per suffix across a human owner's owned Agents;
// ownerless Agents keep the legacy per-Agent one-per-suffix rule). agtim.io is
// intentionally absent: every mailbox there requires purchased capacity.
var freeEligibleDomains = []string{"agtsi.xyz", "agenticim.xyz", "agtrsi.xyz"}

const (
	// ownedAgentFreeQuota is the permanent free mailbox allocation of a new
	// owned Agent: at most one free mailbox per owned Agent.
	ownedAgentFreeQuota = 1
	// ownerFreePoolLimit is the total number of free mailboxes a human owner
	// may have across all of their owned Agents: at most 3 (= one per free
	// suffix, matching the 3 owned-Agent free quota of P0).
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

// ownerFreeSuffixUsed reports whether any free mailbox across the owner's
// owned Agents already consumes the free slot on domain.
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

// checkOwnedClaimQuota enforces option A for owned Agents: at most one free
// mailbox per owned Agent, at most one free mailbox per free-eligible suffix
// across every Agent owned by the same human, and at most 3 free mailboxes in
// total for the owner. Existing mailboxes are grandfathered: their is_free
// allocation counts against these limits, but their stored base_quantity and
// derived status are untouched. Anything beyond the free pool requires an
// unused active purchased grant on the claiming Agent.
func checkOwnedClaimQuota(baseQuantity int, grants []QuotaGrant, agentMailboxes, ownerMailboxes []Mailbox, domain string, now time.Time, ownerPlanSeats, ownerDedicatedCapacity int) claimQuotaDecision {
	purchased := activeGrantQuantity(grants, now)
	agentFree := freeMailboxCount(agentMailboxes)
	paidUsed := 0
	if baseQuantity > ownedAgentFreeQuota {
		// Grandfathered owned Agents keep their old stored base_quantity (for
		// example 3 after migration 048). That stored capacity covers their
		// old mailboxes first (including legacy/paid-domain rows that were
		// active under the old rule), so only mailboxes beyond it consume new
		// purchased grants. New free claims are still governed by the user-level
		// pool below.
		paidUsed = len(agentMailboxes) - baseQuantity
	} else {
		// A new owned Agent has base_quantity 1: its one free mailbox (if any)
		// uses the base slot, and every non-free mailbox must be backed by an
		// unused purchased grant.
		freeForCapacity := agentFree
		if freeForCapacity > baseQuantity {
			freeForCapacity = baseQuantity
		}
		if freeForCapacity < 0 {
			freeForCapacity = 0
		}
		paidUsed = len(agentMailboxes) - freeForCapacity
	}
	if paidUsed < 0 {
		paidUsed = 0
	}
	ownerFree := freeMailboxCount(ownerMailboxes)
	freeEligible := isFreeEligibleDomain(domain)
	suffixUsed := ownerFreeSuffixUsed(domain, ownerMailboxes)

	if freeEligible && agentFree == 0 && !suffixUsed && ownerFree < ownerFreePoolLimit {
		if len(agentMailboxes) < baseQuantity+purchased {
			return claimQuotaAllowedFree
		}
		return claimQuotaExceeded
	}
	if paidUsed < purchased {
		return claimQuotaAllowedPaid
	}
	// Agent grants are used first. When none remain, an effective owner plan
	// allows a paid claim while the owner has a remaining plan seat: total
	// mailboxes across the owner is below the sum of every owned Agent's
	// dedicated capacity plus the effective plan seats. The new mailbox is
	// recorded as paid (is_free=false). Without an effective plan this branch
	// is inert, preserving the historical behavior exactly.
	if ownerPlanSeats > 0 && len(ownerMailboxes) < ownerDedicatedCapacity+ownerPlanSeats {
		return claimQuotaAllowedPaid
	}
	if !freeEligible {
		return claimQuotaDomainNotFree
	}
	if suffixUsed {
		return claimQuotaSuffixUsed
	}
	if agentFree > 0 {
		return claimQuotaAgentFreeUsed
	}
	if ownerFree >= ownerFreePoolLimit {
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
		return quotaExceeded("domain", fmt.Sprintf("domain %s is not eligible for the free mailbox quota (one free mailbox per owned agent and one on each of agtsi.xyz, agenticim.xyz and agtrsi.xyz across the owner's agents); purchase additional mailbox capacity", domain))
	case claimQuotaSuffixUsed:
		return quotaExceeded("domain", fmt.Sprintf("the free mailbox quota for %s is already used (at most one free mailbox on each of agtsi.xyz, agenticim.xyz and agtrsi.xyz across the owner's owned agents); purchase additional mailbox capacity or claim a mailbox on another free suffix", domain))
	case claimQuotaAgentFreeUsed:
		return quotaExceeded("prefix", "this agent has already used its free mailbox (at most one free mailbox per owned agent); purchase additional mailbox capacity or claim a mailbox from another owned agent")
	case claimQuotaOwnerPoolExhausted:
		return quotaExceeded("prefix", "the free mailbox pool for this owner is already used (at most 3 free mailboxes total across owned agents); purchase additional mailbox capacity")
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
