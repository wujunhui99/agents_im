// Command agent-seed creates or updates one platform-internal AI Agent.
//
// An internal Agent is a normal accounts row with account_type=2 and an
// agt_ public id, but it has no auth_credentials, no agent_credentials and no
// oauth_clients: it can never log in from the public internet. Its only
// credential is an internal service token (typ=service_agent) minted from the
// shared JWT secret by this command or by the runtime itself.
//
// The command is idempotent: the synthetic email `<slug>@internal.local` is the
// seed key, and re-running updates display name / description / model / prompt
// instead of creating a second account. It is safe for UAT and never touches
// production unless pointed at it explicitly.
//
// Example (UAT):
//
//	DATABASE_URL='postgres://...' JWT_ACCESS_SECRET='...' \
//	go run ./cmd/agent-seed \
//	  -slug=helper -display-name='AI 小助手' \
//	  -description='平台内部 AI 助手' \
//	  -model-provider=mock -model=mock-chat \
//	  -system-prompt='你是 agents_im 的 AI 助手...' \
//	  -print-token
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wujunhui99/agents_im/pkg/auth/token"
	"github.com/wujunhui99/agents_im/pkg/idgen"
	"github.com/wujunhui99/agents_im/pkg/publicid"
)

type seedResult struct {
	AccountID      string `json:"account_id"`
	PublicID       string `json:"public_id,omitempty"`
	Email          string `json:"email"`
	DisplayName    string `json:"display_name"`
	AgentKind      string `json:"agent_kind"`
	Status         string `json:"status"`
	Model          string `json:"model"`
	OwnerID        string `json:"owner_account_id"`
	Created        bool   `json:"created"`
	ServiceToken   string `json:"service_token,omitempty"`
	TokenExpiresAt string `json:"token_expires_at,omitempty"`
}

func main() {
	var (
		slug         = flag.String("slug", "", "stable seed key; email becomes <slug>@internal.local (required)")
		email        = flag.String("email", "", "override the synthetic email (still must be unique per agent)")
		displayName  = flag.String("display-name", "", "public display name (default: slug)")
		description  = flag.String("description", "", "public description shown to users")
		avatarURL    = flag.String("avatar-url", "", "durable avatar URL persisted in profiles.avatar_url")
		avatarMedia  = flag.String("avatar-media-id", "", "optional media_objects.media_id (decimal) for the avatar")
		provider     = flag.String("model-provider", "mock", "OpenAI-compatible provider id (mock|openai|deepseek|...)")
		modelName    = flag.String("model", "mock-chat", "model name passed to the provider")
		systemPrompt = flag.String("system-prompt", "", "system prompt used by the runtime")
		owner        = flag.String("owner", "", "owner account (internal id or public id); default: first admin")
		dbURL        = flag.String("db", "", "PostgreSQL DSN (default: DATABASE_URL)")
		printToken   = flag.Bool("print-token", false, "print a freshly minted internal service token")
		tokenTTL     = flag.Duration("token-ttl", 24*time.Hour, "service token TTL when -print-token is set")
	)
	flag.Parse()

	if strings.TrimSpace(*slug) == "" {
		log.Fatal("agent-seed: -slug is required")
	}
	if strings.TrimSpace(*dbURL) == "" {
		*dbURL = strings.TrimSpace(os.Getenv("DATABASE_URL"))
	}
	if *dbURL == "" {
		log.Fatal("agent-seed: -db or DATABASE_URL is required")
	}
	if strings.TrimSpace(*displayName) == "" {
		*displayName = *slug
	}
	seedEmail := strings.TrimSpace(*email)
	if seedEmail == "" {
		seedEmail = strings.ToLower(strings.TrimSpace(*slug)) + "@internal.local"
	}
	if !strings.Contains(seedEmail, "@") {
		log.Fatalf("agent-seed: invalid email %q", seedEmail)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, *dbURL)
	if err != nil {
		log.Fatalf("agent-seed: connect database: %v", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		log.Fatalf("agent-seed: ping database: %v", err)
	}

	ownerID := strings.TrimSpace(*owner)
	if ownerID == "" {
		if err := pool.QueryRow(ctx, `select account_id from accounts where account_type = 0 order by created_at asc limit 1`).Scan(&ownerID); err != nil {
			log.Fatalf("agent-seed: no admin owner found (pass -owner): %v", err)
		}
	} else {
		if err := pool.QueryRow(ctx, `select account_id from accounts where account_id = $1 or public_id = $1 limit 1`, ownerID).Scan(&ownerID); err != nil {
			log.Fatalf("agent-seed: owner %q not found: %v", *owner, err)
		}
	}

	result, err := seed(ctx, pool, seedInput{
		slug:         strings.ToLower(strings.TrimSpace(*slug)),
		email:        strings.ToLower(seedEmail),
		displayName:  strings.TrimSpace(*displayName),
		description:  strings.TrimSpace(*description),
		avatarURL:    strings.TrimSpace(*avatarURL),
		avatarMedia:  strings.TrimSpace(*avatarMedia),
		provider:     strings.TrimSpace(*provider),
		model:        strings.TrimSpace(*modelName),
		systemPrompt: strings.TrimSpace(*systemPrompt),
		ownerID:      ownerID,
	})
	if err != nil {
		log.Fatalf("agent-seed: %v", err)
	}

	if *printToken {
		secret := strings.TrimSpace(os.Getenv("JWT_ACCESS_SECRET"))
		if secret == "" {
			log.Fatal("agent-seed: JWT_ACCESS_SECRET is required for -print-token")
		}
		manager := token.NewHMACTokenManager(secret, *tokenTTL)
		raw, claims, err := manager.IssueServiceAgent(result.AccountID, result.PublicID, result.Email, *tokenTTL)
		if err != nil {
			log.Fatalf("agent-seed: mint service token: %v", err)
		}
		result.ServiceToken = raw
		result.TokenExpiresAt = claims.ExpiresAt.Format(time.RFC3339)
	}

	encoded, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		log.Fatalf("agent-seed: encode result: %v", err)
	}
	fmt.Println(string(encoded))
}

type seedInput struct {
	slug         string
	email        string
	displayName  string
	description  string
	avatarURL    string
	avatarMedia  string
	provider     string
	model        string
	systemPrompt string
	ownerID      string
}

func seed(ctx context.Context, pool *pgxpool.Pool, in seedInput) (seedResult, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return seedResult{}, fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	result := seedResult{
		Email:       in.email,
		DisplayName: in.displayName,
		AgentKind:   "internal",
		Status:      "active",
		Model:       in.model,
		OwnerID:     in.ownerID,
		Created:     false,
	}

	var accountID, publicID, existingDisplay string
	err = tx.QueryRow(ctx, `
select a.account_id, a.public_id, p.display_name
from accounts a
join profiles p on p.account_id = a.account_id
where a.email_normalized = $1 and a.account_type = 2
limit 1`, in.email).Scan(&accountID, &publicID, &existingDisplay)
	switch {
	case err == nil:
		result.AccountID = accountID
		result.PublicID = publicID
	case errors.Is(err, pgx.ErrNoRows):
		accountID, err = idgen.NewAccountString(idgen.FacetAgent)
		if err != nil {
			return seedResult{}, fmt.Errorf("mint account id: %w", err)
		}
		publicID, err = publicid.New(publicid.KindAgt)
		if err != nil {
			return seedResult{}, fmt.Errorf("mint agt_ public id: %w", err)
		}
		if _, err := tx.Exec(ctx, `
insert into accounts (account_id, public_id, account_type, email_normalized)
values ($1, $2, 2, $3)`, accountID, publicID, in.email); err != nil {
			return seedResult{}, fmt.Errorf("insert account: %w", err)
		}
		result.AccountID = accountID
		result.PublicID = publicID
		result.Created = true
	default:
		return seedResult{}, fmt.Errorf("lookup seeded agent: %w", err)
	}

	// profiles.avatar_media_id is bigint with 0 as the "no avatar" sentinel.
	mediaRef := "0"
	if in.avatarMedia != "" {
		mediaRef = in.avatarMedia
	}
	if _, err := tx.Exec(ctx, `
insert into profiles (account_id, display_name, name, avatar_media_id, avatar_url)
values ($1, $2, $2, $3::bigint, $4)
on conflict (account_id) do update
set display_name = excluded.display_name,
    name = excluded.name,
    avatar_media_id = excluded.avatar_media_id,
    avatar_url = excluded.avatar_url,
    updated_at = now()`,
		result.AccountID, in.displayName, mediaRef, in.avatarURL); err != nil {
		return seedResult{}, fmt.Errorf("upsert profile: %w", err)
	}

	if in.provider == "" {
		in.provider = "mock"
	}
	if in.model == "" {
		in.model = "mock-chat"
	}
	if _, err := tx.Exec(ctx, `
insert into agent_profiles (
  account_id, description, capabilities, model, metadata,
  agent_kind, owner_account_id, status, model_provider, model_name, system_prompt
) values ($1, $2, '[]'::jsonb, $3, $4::jsonb, 'internal', $5, 'active', $6, $7, $8)
on conflict (account_id) do update
set description = excluded.description,
    model = excluded.model,
    metadata = excluded.metadata,
    agent_kind = 'internal',
    owner_account_id = excluded.owner_account_id,
    status = excluded.status,
    model_provider = excluded.model_provider,
    model_name = excluded.model_name,
    system_prompt = excluded.system_prompt,
    updated_at = now()`,
		result.AccountID, in.description, in.model,
		fmt.Sprintf(`{"seed_key":%q,"seed_email":%q}`, in.slug, in.email),
		in.ownerID, in.provider, in.model, in.systemPrompt); err != nil {
		return seedResult{}, fmt.Errorf("upsert agent_profiles: %w", err)
	}

	result.Model = in.model
	if err := tx.Commit(ctx); err != nil {
		return seedResult{}, fmt.Errorf("commit: %w", err)
	}
	return result, nil
}
