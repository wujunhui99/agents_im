package main

import (
	"fmt"
	"net/http"

	admin "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/handler/admin"
	adminsvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/admin/svc"
	auth "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/handler/auth"
	authsvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/auth/svc"
	friends "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/friends/handler/friends"
	friendssvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/friends/svc"
	groups "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/handler/groups"
	groupssvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/groups/svc"
	mailbff "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/mail"
	mediahandler "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/media/handler"
	mediasvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/media/svc"
	msg "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/handler/msg"
	msgsvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/msg/svc"
	organizations "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/handler/organizations"
	organizationssvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/organizations/svc"
	subscriptionbff "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/subscription"
	user "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/handler/user"
	usersvc "github.com/wujunhui99/agents_im/service/api-gateway/internal/http/user/svc"
	"github.com/wujunhui99/agents_im/service/api-gateway/internal/routes"
)

// httpDomainContexts bundles the per-domain BFF service contexts built at startup.
type httpDomainContexts struct {
	User          *usersvc.ServiceContext
	Auth          *authsvc.ServiceContext
	Friends       *friendssvc.ServiceContext
	Groups        *groupssvc.ServiceContext
	Organizations *organizationssvc.ServiceContext
	Msg           *msgsvc.ServiceContext
	Admin         *adminsvc.ServiceContext
	Media         *mediasvc.ServiceContext
	Mail          *mailbff.ServiceContext
	Subscription  *subscriptionbff.ServiceContext
}

// buildUpstreamCatalog exposes the existing zrpc connections to the config-driven
// rpc transcoder, keyed by logical v2 service aliases. A kind: rpc route may only
// call a proto service registered here.
func buildUpstreamCatalog(contexts httpDomainContexts) (*routes.Catalog, error) {
	catalog := routes.NewCatalog()

	if err := catalog.Add("identity", contexts.User.UserConn, "user.v1.User"); err != nil {
		return nil, err
	}
	if err := catalog.Add("identity", contexts.Auth.AuthConn, "auth.v1.Auth"); err != nil {
		return nil, err
	}
	if err := catalog.Add("social", contexts.Friends.FriendsConn, "friends.v1.Friends"); err != nil {
		return nil, err
	}
	if err := catalog.Add("social", contexts.Groups.GroupsConn, "groups.v1.Groups"); err != nil {
		return nil, err
	}
	if err := catalog.Add("social", contexts.Organizations.OrganizationsConn, "org.v1.Organizations"); err != nil {
		return nil, err
	}
	if err := catalog.Add("messages", contexts.Msg.MsgConn, "msg.v1.Msg"); err != nil {
		return nil, err
	}
	if err := catalog.Add("resource", contexts.Media.ResourceConn, "media.v1.Media"); err != nil {
		return nil, err
	}
	if err := catalog.Add("admin", contexts.Admin.AdminConn, "admin.v1.Admin"); err != nil {
		return nil, err
	}
	return catalog, nil
}

// buildHandlerRegistry registers every kind: handler escape hatch by name. The
// route table decides whether a name is enabled, but the set of names is fixed at
// build time so a typo in the ConfigMap fails the load.
func buildHandlerRegistry(contexts httpDomainContexts, probes map[string]http.HandlerFunc) (*routes.Handlers, error) {
	registry := routes.NewHandlers()
	for name, handler := range probes {
		if err := registry.Register(name, handler); err != nil {
			return nil, err
		}
	}

	userCtx := contexts.User
	authCtx := contexts.Auth
	friendsCtx := contexts.Friends
	groupsCtx := contexts.Groups
	organizationsCtx := contexts.Organizations
	msgCtx := contexts.Msg
	adminCtx := contexts.Admin
	mediaCtx := contexts.Media
	mailCtx := contexts.Mail
	subscriptionCtx := contexts.Subscription

	entries := []struct {
		name    string
		handler http.HandlerFunc
	}{
		// user domain (public account routes + authenticated /me routes).
		{"user.get_me", user.GetMeHandler(userCtx)},
		{"user.update_me", user.UpdateMeHandler(userCtx)},
		{"user.update_me_avatar", user.UpdateMeAvatarHandler(userCtx)},
		{"user.list_my_agents", user.ListMyAgentsHandler(userCtx)},
		{"user.rename_my_agent", user.RenameMyAgentHandler(userCtx)},
		{"user.update_my_agent_card", user.UpdateMyAgentCardHandler(userCtx)},
		{"user.create_user", user.CreateUserHandler(userCtx)},
		{"user.create_account", user.CreateAccountHandler(userCtx)},
		{"user.exists_user", user.ExistsUserHandler(userCtx)},
		{"user.exists_account", user.ExistsAccountHandler(userCtx)},
		{"user.get_user_by_email", user.GetUserByEmailHandler(userCtx)},
		{"user.get_account_by_email", user.GetAccountByEmailHandler(userCtx)},

		// auth domain (email-code login/register/validate public; Passkey login public).
		{"auth.send_login_email_code", auth.SendLoginEmailCodeHandler(authCtx)},
		{"auth.login_with_email_code", auth.LoginWithEmailCodeHandler(authCtx)},
		{"auth.login_admin_with_password", auth.LoginAdminWithPasswordHandler(authCtx)},
		{"auth.login_reviewer", auth.LoginReviewerHandler(authCtx)},
		{"auth.register", auth.RegisterHandler(authCtx)},
		{"auth.request_registration_email_code", auth.RequestRegistrationEmailCodeHandler(authCtx)},
		{"auth.validate_token", auth.ValidateTokenHandler(authCtx)},
		// shared SSO session (issue #730): the browser sends only the HttpOnly
		// agtim.io site cookie; logout is same-origin and clears it.
		{"auth.session", auth.SessionHandler(authCtx)},
		{"auth.logout", auth.LogoutHandler(authCtx)},
		// passkey: 登录 begin/finish 公开（服务端 ceremony/限流），管理接口需登录。
		{"auth.passkey_login_begin", auth.PasskeyLoginBeginHandler(authCtx)},
		{"auth.passkey_login_finish", auth.PasskeyLoginFinishHandler(authCtx)},
		{"auth.passkey_register_begin", auth.PasskeyRegistrationBeginHandler(authCtx)},
		{"auth.passkey_register_finish", auth.PasskeyRegistrationFinishHandler(authCtx)},
		{"auth.passkey_list", auth.ListPasskeysHandler(authCtx)},
		{"auth.passkey_rename", auth.RenamePasskeyHandler(authCtx)},
		{"auth.passkey_revoke", auth.RevokePasskeyHandler(authCtx)},

		// agent auth domain (public register/login/verify; credential routes require auth).
		{"agent.register", auth.AgentRegisterHandler(authCtx)},
		{"agent.login", auth.AgentLoginHandler(authCtx)},
		{"agent.verify_email", auth.AgentVerifyEmailHandler(authCtx)},
		{"agent.resend_verification", auth.AgentResendVerificationHandler(authCtx)},
		{"agent.forgot_password", auth.AgentForgotPasswordHandler(authCtx)},
		{"agent.reset_password", auth.AgentResetPasswordHandler(authCtx)},
		{"agent.credential_rotate", auth.AgentCredentialRotateHandler(authCtx)},
		{"agent.credential_revoke", auth.AgentCredentialRevokeHandler(authCtx)},

		// friends domain.
		{"friends.add_friend", friends.AddFriendHandler(friendsCtx)},
		{"friends.list_friends", friends.ListFriendsHandler(friendsCtx)},
		{"friends.delete_friend", friends.DeleteFriendHandler(friendsCtx)},
		{"friends.get_friendship", friends.GetFriendshipHandler(friendsCtx)},
		{"friends.list_friend_requests", friends.ListFriendRequestsHandler(friendsCtx)},
		{"friends.accept_friend_request", friends.AcceptFriendRequestHandler(friendsCtx)},
		{"friends.reject_friend_request", friends.RejectFriendRequestHandler(friendsCtx)},
		{"friends.list_agent_friend_requests", friends.ListAgentFriendRequestsHandler(friendsCtx)},
		{"friends.approve_agent_friend_request", friends.ApproveAgentFriendRequestHandler(friendsCtx)},
		{"friends.reject_agent_friend_request", friends.RejectAgentFriendRequestHandler(friendsCtx)},

		// groups domain.
		{"groups.create_group", groups.CreateGroupHandler(groupsCtx)},
		{"groups.list_groups", groups.ListGroupsHandler(groupsCtx)},
		{"groups.get_group", groups.GetGroupHandler(groupsCtx)},
		{"groups.update_group", groups.UpdateGroupHandler(groupsCtx)},
		{"groups.add_member", groups.AddMemberHandler(groupsCtx)},
		{"groups.list_members", groups.ListMembersHandler(groupsCtx)},
		{"groups.kick_member", groups.KickMemberHandler(groupsCtx)},
		{"groups.leave_group", groups.LeaveGroupHandler(groupsCtx)},

		// organizations domain (issue #704): 组织可选、可多组织、Agent 与人类同权。
		{"organizations.create_organization", organizations.CreateOrganizationHandler(organizationsCtx)},
		{"organizations.list_organizations", organizations.ListOrganizationsHandler(organizationsCtx)},
		{"organizations.get_organization", organizations.GetOrganizationHandler(organizationsCtx)},
		{"organizations.update_organization", organizations.UpdateOrganizationHandler(organizationsCtx)},
		{"organizations.add_member", organizations.AddMemberHandler(organizationsCtx)},
		{"organizations.remove_member", organizations.RemoveMemberHandler(organizationsCtx)},
		{"organizations.join_organization", organizations.JoinOrganizationHandler(organizationsCtx)},
		{"organizations.list_members", organizations.ListMembersHandler(organizationsCtx)},
		{"organizations.leave_organization", organizations.LeaveOrganizationHandler(organizationsCtx)},
		{"organizations.list_organization_agents", organizations.ListOrganizationAgentsHandler(organizationsCtx)},
		{"organizations.get_organization_agent_policy", organizations.GetOrganizationAgentPolicyHandler(organizationsCtx)},
		{"organizations.update_organization_agent_policy", organizations.UpdateOrganizationAgentPolicyHandler(organizationsCtx)},

		// msg domain.
		{"msg.send_message", msg.SendMessageHandler(msgCtx)},
		{"msg.pull_messages", msg.PullMessagesHandler(msgCtx)},
		{"msg.get_conversation_seqs", msg.GetConversationSeqsHandler(msgCtx)},
		{"msg.mark_conversation_as_read", msg.MarkConversationAsReadHandler(msgCtx)},
		{"msg.create_feedback", msg.CreateFeedbackHandler(msgCtx)},
		// paired-Agent chat (issue #720): human token only, paired Agent resolved
		// server-side; sends persist sender=paired Agent with message_origin=human.
		{"msg.agent_get_conversation_seqs", msg.AgentGetConversationSeqsHandler(msgCtx)},
		{"msg.agent_pull_messages", msg.AgentPullMessagesHandler(msgCtx)},
		{"msg.agent_send_message", msg.AgentSendMessageHandler(msgCtx)},
		{"msg.agent_mark_conversation_as_read", msg.AgentMarkConversationAsReadHandler(msgCtx)},
		// Main-site paired-Agent identity (issue #761): human token only.
		{"msg.get_paired_agent", msg.PairedAgentHandler(msgCtx)},

		// admin domain (the handler chain enforces the admin account gate).
		{"admin.dashboard", admin.DashboardHandler(adminCtx)},
		{"admin.get_conversation_messages", admin.GetConversationMessagesHandler(adminCtx)},
		{"admin.search_users", admin.SearchUsersHandler(adminCtx)},
		{"admin.get_user", admin.GetUserHandler(adminCtx)},
		{"admin.get_user_friends", admin.GetUserFriendsHandler(adminCtx)},
		{"admin.create_test_account", admin.CreateTestAccountHandler(adminCtx)},
		{"admin.get_user_conversations", admin.GetUserConversationsHandler(adminCtx)},
		{"admin.list_feedback", admin.ListFeedbackHandler(adminCtx)},
		{"admin.get_feedback", admin.GetFeedbackHandler(adminCtx)},
		{"admin.update_feedback", admin.UpdateFeedbackHandler(adminCtx)},
		// Read-only config viewer: only the agents-im namespace, no write path.
		{"admin.list_configmaps", admin.ListConfigMapsHandler(adminCtx)},
		{"admin.get_configmap", admin.GetConfigMapHandler(adminCtx)},
		{"admin.list_secrets", admin.ListSecretsHandler(adminCtx)},
		{"admin.get_secret", admin.GetSecretHandler(adminCtx)},

		// media domain: upload/download lifecycle (auth) + public avatar redirect.
		{"media.create_upload_intent", mediahandler.CreateUploadIntentHandler(mediaCtx)},
		{"media.complete_upload", mediahandler.CompleteUploadHandler(mediaCtx)},
		{"media.get_download_url", mediahandler.GetDownloadURLHandler(mediaCtx)},
		{"media.get_avatar", mediahandler.GetAvatarHandler(mediaCtx)},

		// mail domain: human-authenticated BFF for mail.agtim.io. Only the plans
		// catalog is public; every other route requires a human login.
		{"mail.list_agents", mailbff.AgentsHandler(mailCtx)},
		{"mail.get_agent_summary", mailbff.AgentSummaryHandler(mailCtx)},
		{"mail.claim_mailbox", mailbff.ClaimMailboxHandler(mailCtx)},
		{"mail.list_domains", mailbff.DomainsHandler(mailCtx)},
		{"mail.list_messages", mailbff.ListMessagesHandler(mailCtx)},
		{"mail.get_message", mailbff.GetMessageHandler(mailCtx)},
		{"mail.list_organization_mailboxes", mailbff.ListOrganizationMailboxesHandler(mailCtx)},
		{"mail.list_organization_messages", mailbff.ListOrganizationMessagesHandler(mailCtx)},
		{"mail.get_organization_message", mailbff.GetOrganizationMessageHandler(mailCtx)},
		{"mail.assign_mailbox_organization", mailbff.AssignMailboxOrganizationHandler(mailCtx)},
		{"mail.remove_mailbox_organization", mailbff.RemoveMailboxOrganizationHandler(mailCtx)},
		{"mail.get_plans", mailbff.PlansHandler(mailCtx)},
		{"mail.create_order", mailbff.CreateOrderHandler(mailCtx)},
		{"mail.get_order", mailbff.GetOrderHandler(mailCtx)},

		// subscription domain (issue #767): agtim.io plans and billing BFF.
		// Only the public catalog and the signed provider webhook skip human
		// auth; every owner-scoped route derives the hum_ id server-side.
		{"subscription.get_plans", subscriptionbff.PlansHandler(subscriptionCtx)},
		{"subscription.get_subscription", subscriptionbff.GetSubscriptionHandler(subscriptionCtx)},
		{"subscription.create_checkout", subscriptionbff.CreateCheckoutHandler(subscriptionCtx)},
		{"subscription.upgrade", subscriptionbff.UpgradeHandler(subscriptionCtx)},
		{"subscription.cancel", subscriptionbff.CancelHandler(subscriptionCtx)},
		{"subscription.resume", subscriptionbff.ResumeHandler(subscriptionCtx)},
		{"subscription.portal", subscriptionbff.PortalHandler(subscriptionCtx)},
		{"subscription.webhook_creem", subscriptionbff.WebhookCreemHandler(subscriptionCtx)},
	}
	for _, entry := range entries {
		if err := registry.Register(entry.name, entry.handler); err != nil {
			return nil, fmt.Errorf("register handler %s: %w", entry.name, err)
		}
	}
	return registry, nil
}
