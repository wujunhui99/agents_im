package agent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/billing"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/engine"
	"github.com/wujunhui99/agents_im/service/agent/runtime/internal/lock"
)

// Processor executes one inbox conversation at a time.
type Processor struct {
	store  Store
	credit CreditClient
	engine engine.Engine
	sender ReplySender
	locks  *lock.Keyed
	metric Metrics

	agentID         string
	defaultProvider string
	reserveAmount   int64
	promptPrice     int64
	compPrice       int64
	pricing         billing.PriceTable
	now             func() time.Time
	maxReplyRunes   int
	builder         ContextBuilder
	replyTimeout    time.Duration
	staleAfter      time.Duration
}

// ProcessorConfig configures a Processor.
type ProcessorConfig struct {
	AgentID           string
	ReserveAmount     string
	PricePer1KPrompt  string
	PricePer1KComp    string
	Pricing           billing.PriceTable
	MaxRecentMessages int
	MaxContextChars   int
	MaxReplyRunes     int
	DefaultProvider   string
	ReplyTimeout      time.Duration
	StaleRunAfter     time.Duration
}

// NewProcessor validates dependencies and builds the orchestrator.
func NewProcessor(cfg ProcessorConfig, store Store, credit CreditClient, eng engine.Engine, sender ReplySender, metric Metrics) (*Processor, error) {
	if store == nil {
		return nil, errors.New("agent: store is required")
	}
	if eng == nil {
		return nil, errors.New("agent: engine is required")
	}
	if sender == nil {
		return nil, errors.New("agent: reply sender is required")
	}
	if strings.TrimSpace(cfg.AgentID) == "" {
		return nil, errors.New("agent: agent id is required")
	}
	reserve, err := billing.ParseAmount4(cfg.ReserveAmount)
	if err != nil {
		return nil, fmt.Errorf("agent: reserve amount: %w", err)
	}
	promptPrice, err := billing.ParseAmount4(cfg.PricePer1KPrompt)
	if err != nil {
		return nil, fmt.Errorf("agent: prompt price: %w", err)
	}
	compPrice, err := billing.ParseAmount4(cfg.PricePer1KComp)
	if err != nil {
		return nil, fmt.Errorf("agent: completion price: %w", err)
	}
	if cfg.Pricing == (billing.PriceTable{}) {
		cfg.Pricing = billing.DefaultPriceTable()
	}
	if cfg.ReplyTimeout <= 0 {
		cfg.ReplyTimeout = 45 * time.Second
	}
	if cfg.StaleRunAfter <= 0 {
		cfg.StaleRunAfter = 5 * time.Minute
	}
	return &Processor{
		store:           store,
		credit:          credit,
		engine:          eng,
		sender:          sender,
		locks:           lock.New(),
		metric:          metric,
		agentID:         strings.TrimSpace(cfg.AgentID),
		defaultProvider: strings.ToLower(strings.TrimSpace(cfg.DefaultProvider)),
		reserveAmount:   reserve,
		promptPrice:     promptPrice,
		compPrice:       compPrice,
		pricing:         cfg.Pricing,
		now:             time.Now,
		maxReplyRunes:   cfg.MaxReplyRunes,
		builder: ContextBuilder{
			MaxMessages: cfg.MaxRecentMessages,
			MaxChars:    cfg.MaxContextChars,
		},
		replyTimeout: cfg.ReplyTimeout,
		staleAfter:   cfg.StaleRunAfter,
	}, nil
}

// AgentID returns the configured internal Agent.
func (p *Processor) AgentID() string { return p.agentID }

// ProcessConversation drains one conversation's pending human messages.
func (p *Processor) ProcessConversation(ctx context.Context, pending PendingConversation) error {
	if strings.TrimSpace(pending.ConversationID) == "" {
		return nil
	}
	unlock := p.locks.Lock(pending.ConversationID)
	defer unlock()

	inbound, err := p.store.MessagesAfter(ctx, pending.ConversationID, pending.LastSeenSeq, pending.MaxSeq)
	if err != nil {
		return err
	}
	if len(inbound) == 0 {
		return p.store.AdvanceState(ctx, p.agentID, pending.ConversationID, pending.MaxSeq)
	}

	// Only human text messages trigger a reply. Messages from another Agent or
	// already-AI messages are skipped (recursion guard) but still advance the
	// cursor so they cannot poison the inbox.
	var trigger *InboundMessage
	for i := range inbound {
		message := inbound[i]
		if message.IsFromAgent() || message.Origin == int64(2) {
			continue
		}
		if strings.TrimSpace(message.Text) == "" {
			continue
		}
		if trigger == nil || message.Seq > trigger.Seq {
			copied := message
			trigger = &copied
		}
	}
	if trigger == nil {
		return p.store.AdvanceState(ctx, p.agentID, pending.ConversationID, pending.MaxSeq)
	}

	started := time.Now()
	runID := "run_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	idempotencyKey := IdempotencyKey(p.agentID, pending.ConversationID, trigger.InternalID)
	run := Run{
		RunID:            runID,
		AgentAccountID:   p.agentID,
		ConversationID:   pending.ConversationID,
		TriggerMessageID: trigger.InternalID,
		IdempotencyKey:   idempotencyKey,
		Status:           RunStatusPending,
	}
	created, err := p.store.CreateRun(ctx, run)
	if err != nil {
		return err
	}
	if !created {
		return p.handleExistingRun(ctx, pending, idempotencyKey)
	}

	profile, err := p.store.Agent(ctx, p.agentID)
	if err != nil {
		return p.failRun(ctx, run, pending, err)
	}
	if !strings.EqualFold(strings.TrimSpace(profile.Status), "active") {
		return p.failRun(ctx, run, pending, fmt.Errorf("agent profile status %q is not active", profile.Status))
	}

	ownerType, ownerID, err := p.store.CreditOwner(ctx, trigger.SenderID)
	if err != nil {
		return p.failRun(ctx, run, pending, err)
	}
	if ownerID == "" {
		return p.failRun(ctx, run, pending, fmt.Errorf("sender %q has no public id for credit billing", trigger.SenderID))
	}

	reserved := int64(0)
	if p.credit != nil && p.reserveAmount > 0 {
		reserved = p.reserveAmount
		if err := p.credit.Reserve(ctx, ownerType, ownerID, runID, billing.FormatAmount4(reserved)); err != nil {
			// The reservation failed, so there is nothing to refund; the user
			// gets a visible failed run instead of a free reply.
			return p.failRun(ctx, run, pending, fmt.Errorf("reserve credit: %w", err))
		}
	}
	attemptProvider := strings.TrimSpace(profile.ModelProvider)
	if attemptProvider == "" {
		attemptProvider = p.defaultProvider
	}
	if err := p.store.MarkRunRunning(ctx, runID, attemptProvider, modelName(profile), reserved); err != nil {
		p.refundQuietly(ctx, ownerType, ownerID, runID, reserved)
		return p.failRun(ctx, run, pending, err)
	}

	history, err := p.store.RecentMessages(ctx, pending.ConversationID, trigger.Seq, p.builder.MaxMessages)
	if err != nil {
		p.refundQuietly(ctx, ownerType, ownerID, runID, reserved)
		return p.failRun(ctx, run, pending, err)
	}
	window, err := p.builder.Build(profile, history, *trigger)
	if err != nil {
		p.refundQuietly(ctx, ownerType, ownerID, runID, reserved)
		return p.failRun(ctx, run, pending, err)
	}

	replyCtx, cancel := context.WithTimeout(ctx, p.replyTimeout)
	response, err := p.engine.Generate(replyCtx, engine.Request{
		SystemPrompt: window.SystemPrompt,
		Provider:     profile.ModelProvider,
		Model:        modelName(profile),
		Messages:     window.Messages,
	})
	cancel()
	if err != nil {
		p.refundQuietly(ctx, ownerType, ownerID, runID, reserved)
		finished := p.failRun(ctx, run, pending, fmt.Errorf("generate reply: %w", err))
		p.recordMetric(RunStatusFailed, started)
		return finished
	}

	replyText := SanitizeReply(response.Text, p.maxReplyRunes)
	if replyText == "" {
		p.refundQuietly(ctx, ownerType, ownerID, runID, reserved)
		return p.failRun(ctx, run, pending, errors.New("model returned an empty reply"))
	}

	usage := response.Usage
	if usage.PromptTokens == 0 && usage.CompletionTokens == 0 {
		usage = EstimateUsage(window.SystemPrompt, window.Messages, replyText)
	}
	rate := billing.Rate{
		CacheHitPer1K:   p.promptPrice,
		CacheMissPer1K:  p.promptPrice,
		CompletionPer1K: p.compPrice,
	}
	if deepSeekRate, ok := p.pricing.RatesFor(attemptProvider, modelName(profile), p.now()); ok {
		rate = deepSeekRate
	}
	actual := rate.Cost(usage.PromptTokens, usage.CompletionTokens, usage.CachedTokens)
	settlement := billing.Settle(reserved, actual)

	// Send first: a reply that never reached the IM pipeline must refund in full.
	replyID, err := p.sender.SendReply(ctx, Reply{
		AgentID:         p.agentID,
		ReceiverID:      trigger.SenderID,
		Text:            replyText,
		TriggerPublicID: trigger.PublicOrInternalID(),
		RunID:           runID,
	})
	if err != nil {
		p.refundQuietly(ctx, ownerType, ownerID, runID, reserved)
		finished := p.failRun(ctx, run, pending, fmt.Errorf("send reply: %w", err))
		p.recordMetric(RunStatusFailed, started)
		return finished
	}

	charged := int64(0)
	if p.credit != nil {
		charged = settlement.Charged
	}
	if p.credit != nil && settlement.Extra > 0 {
		if err := p.credit.ChargeExtra(ctx, ownerType, ownerID, runID, billing.FormatAmount4(settlement.Extra)); err != nil {
			// Under-billing is visible in logs/metrics; never fail a delivered
			// reply because the overage debit failed.
			log.Printf("agent-runtime: run %s overage %s not charged: %v", runID, billing.FormatAmount4(settlement.Extra), err)
		} else {
			charged = actual
		}
	}
	if p.credit != nil && settlement.Refund > 0 {
		if err := p.credit.Refund(ctx, ownerType, ownerID, runID, billing.FormatAmount4(settlement.Refund), "agent run unused reserve"); err != nil {
			log.Printf("agent-runtime: run %s unused reserve %s not refunded: %v", runID, billing.FormatAmount4(settlement.Refund), err)
		}
	}

	usedProvider := strings.TrimSpace(response.Provider)
	if usedProvider == "" {
		usedProvider = attemptProvider
	}
	if err := p.store.MarkRunSucceeded(ctx, runID, usedProvider, usage.PromptTokens, usage.CompletionTokens, usage.CachedTokens, charged, replyID); err != nil {
		log.Printf("agent-runtime: run %s succeeded but state update failed: %v", runID, err)
	}
	if err := p.store.AdvanceState(ctx, p.agentID, pending.ConversationID, pending.MaxSeq); err != nil {
		log.Printf("agent-runtime: advance state after run %s: %v", runID, err)
	}
	p.recordMetric(RunStatusSucceeded, started)
	return nil
}

// handleExistingRun resolves an idempotency conflict without double charging.
func (p *Processor) handleExistingRun(ctx context.Context, pending PendingConversation, idempotencyKey string) error {
	existing, err := p.store.GetRunByIdempotencyKey(ctx, idempotencyKey)
	if err != nil {
		return err
	}
	switch existing.Status {
	case RunStatusSucceeded, RunStatusFailed, RunStatusRefunded:
		if p.metric != nil {
			p.metric.RunSkipped("duplicate_" + existing.Status)
		}
		return p.store.AdvanceState(ctx, p.agentID, pending.ConversationID, pending.MaxSeq)
	case RunStatusPending, RunStatusRunning:
		// A live worker owns it; a stale recovery will finish it. Do not
		// advance the cursor, otherwise the reply could be lost forever.
		if p.metric != nil {
			p.metric.RunSkipped("in_flight")
		}
		return nil
	default:
		return fmt.Errorf("agent: unknown run status %q", existing.Status)
	}
}

// failRun marks the run failed and advances the cursor so a poison message does
// not spin forever. The caller is responsible for any refund.
func (p *Processor) failRun(ctx context.Context, run Run, pending PendingConversation, cause error) error {
	if markErr := p.store.MarkRunFailed(ctx, run.RunID, cause.Error()); markErr != nil {
		log.Printf("agent-runtime: mark run %s failed: %v", run.RunID, markErr)
	}
	if advanceErr := p.store.AdvanceState(ctx, p.agentID, pending.ConversationID, pending.MaxSeq); advanceErr != nil {
		log.Printf("agent-runtime: advance state after failed run %s: %v", run.RunID, advanceErr)
	}
	return cause
}

func (p *Processor) refundQuietly(ctx context.Context, ownerType, ownerID, runID string, reserved int64) {
	if p.credit == nil || reserved <= 0 || ownerID == "" {
		return
	}
	if err := p.credit.Refund(ctx, ownerType, ownerID, runID, billing.FormatAmount4(reserved), "agent run failed refund"); err != nil {
		log.Printf("agent-runtime: refund run %s amount %s failed: %v", runID, billing.FormatAmount4(reserved), err)
	}
}

// RecoverStale finishes runs abandoned by a crash.
//
// A run whose reply already reached messages is marked succeeded (not refunded);
// otherwise the reservation is refunded through the same idempotency key as a
// normal failure refund, so retries cannot double-refund.
func (p *Processor) RecoverStale(ctx context.Context) {
	if p.staleAfter <= 0 {
		p.staleAfter = 5 * time.Minute
	}
	runs, err := p.store.StaleRuns(ctx, time.Now().Add(-p.staleAfter))
	if err != nil {
		log.Printf("agent-runtime: list stale runs: %v", err)
		return
	}
	for _, run := range runs {
		if hasReply, err := p.store.HasReplyForRun(ctx, run.RunID); err != nil {
			log.Printf("agent-runtime: stale run %s reply check: %v", run.RunID, err)
			continue
		} else if hasReply {
			if err := p.store.MarkRunSucceeded(ctx, run.RunID, run.Provider, run.PromptTokens, run.CompletionTokens, run.CachedTokens, run.CreditCharged, ""); err != nil {
				log.Printf("agent-runtime: recover stale run %s: %v", run.RunID, err)
			}
			continue
		}
		senderID, err := p.store.RunTriggerSender(ctx, run.TriggerMessageID)
		if err == nil {
			ownerType, ownerID, ownerErr := p.store.CreditOwner(ctx, senderID)
			if ownerErr == nil {
				p.refundQuietly(ctx, ownerType, ownerID, run.RunID, run.CreditReserved-run.CreditCharged)
			}
		}
		if err := p.store.MarkRunFailed(ctx, run.RunID, "stale run recovered after crash"); err != nil {
			log.Printf("agent-runtime: mark stale run %s failed: %v", run.RunID, err)
		}
	}
}

func (p *Processor) recordMetric(status string, started time.Time) {
	if p.metric != nil {
		p.metric.RunFinished(status, time.Since(started))
	}
}

func modelName(profile AgentProfile) string {
	if strings.TrimSpace(profile.ModelName) != "" {
		return strings.TrimSpace(profile.ModelName)
	}
	return "default"
}
