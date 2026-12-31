// social 领域 HTTP API 的组装：静态路由表（routes.yaml）与迁入本服务的
// friends / groups / organizations BFF handler。鉴权与限流由边缘 api-gateway
// 负责；pkg/domainhttp 把网关注入的 X-Agents-* headers 还原成 ctxuser claims。
package main

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/wujunhui99/agents_im/pkg/domainhttp"
	"github.com/wujunhui99/agents_im/pkg/observability"
	"github.com/wujunhui99/agents_im/service/social/internal/config"
	friends "github.com/wujunhui99/agents_im/service/social/internal/http/friends/handler/friends"
	friendssvc "github.com/wujunhui99/agents_im/service/social/internal/http/friends/svc"
	groups "github.com/wujunhui99/agents_im/service/social/internal/http/groups/handler/groups"
	groupssvc "github.com/wujunhui99/agents_im/service/social/internal/http/groups/svc"
	organizations "github.com/wujunhui99/agents_im/service/social/internal/http/organizations/handler/organizations"
	organizationssvc "github.com/wujunhui99/agents_im/service/social/internal/http/organizations/svc"
)

//go:embed routes.yaml
var socialRoutesYAML []byte

// httpServiceContexts 汇总迁入本服务的 BFF handler 所依赖的 ServiceContext。
type httpServiceContexts struct {
	Friends       *friendssvc.ServiceContext
	Groups        *groupssvc.ServiceContext
	Organizations *organizationssvc.ServiceContext
}

// newHTTPServiceContexts 构造 handler 需要的 gRPC 客户端（领域自调用 +
// identity 用户资料聚合）。DeviceAuth 传 nil：鉴权已在边缘 gateway 完成，
// handler/svc 也不使用 DeviceAuth 字段；pkg/domainhttp 负责还原身份 claims。
func newHTTPServiceContexts(c config.Config) (*httpServiceContexts, error) {
	friendsCtx, err := friendssvc.NewServiceContext(c.Friends, nil)
	if err != nil {
		return nil, fmt.Errorf("build friends http context: %w", err)
	}
	groupsCtx, err := groupssvc.NewServiceContext(c.Groups, nil)
	if err != nil {
		return nil, fmt.Errorf("build groups http context: %w", err)
	}
	organizationsCtx, err := organizationssvc.NewServiceContext(c.Organizations, nil)
	if err != nil {
		return nil, fmt.Errorf("build organizations http context: %w", err)
	}
	return &httpServiceContexts{
		Friends:       friendsCtx,
		Groups:        groupsCtx,
		Organizations: organizationsCtx,
	}, nil
}

// buildHTTPHandler 注册静态路由表里的全部 handler，并暴露 /healthz 存活探针。
func buildHTTPHandler(contexts *httpServiceContexts) (http.Handler, error) {
	if contexts == nil || contexts.Friends == nil || contexts.Groups == nil || contexts.Organizations == nil {
		return nil, errors.New("social http service contexts are required")
	}
	handlers := map[string]http.HandlerFunc{
		// friends domain.
		"friends.add_friend":                   friends.AddFriendHandler(contexts.Friends),
		"friends.list_friends":                 friends.ListFriendsHandler(contexts.Friends),
		"friends.delete_friend":                friends.DeleteFriendHandler(contexts.Friends),
		"friends.get_friendship":               friends.GetFriendshipHandler(contexts.Friends),
		"friends.list_friend_requests":         friends.ListFriendRequestsHandler(contexts.Friends),
		"friends.accept_friend_request":        friends.AcceptFriendRequestHandler(contexts.Friends),
		"friends.reject_friend_request":        friends.RejectFriendRequestHandler(contexts.Friends),
		"friends.list_agent_friend_requests":   friends.ListAgentFriendRequestsHandler(contexts.Friends),
		"friends.approve_agent_friend_request": friends.ApproveAgentFriendRequestHandler(contexts.Friends),
		"friends.reject_agent_friend_request":  friends.RejectAgentFriendRequestHandler(contexts.Friends),

		// groups domain.
		"groups.create_group": groups.CreateGroupHandler(contexts.Groups),
		"groups.list_groups":  groups.ListGroupsHandler(contexts.Groups),
		"groups.get_group":    groups.GetGroupHandler(contexts.Groups),
		"groups.update_group": groups.UpdateGroupHandler(contexts.Groups),
		"groups.add_member":   groups.AddMemberHandler(contexts.Groups),
		"groups.list_members": groups.ListMembersHandler(contexts.Groups),
		"groups.kick_member":  groups.KickMemberHandler(contexts.Groups),
		"groups.leave_group":  groups.LeaveGroupHandler(contexts.Groups),

		// organizations domain.
		"organizations.create_organization":              organizations.CreateOrganizationHandler(contexts.Organizations),
		"organizations.list_organizations":               organizations.ListOrganizationsHandler(contexts.Organizations),
		"organizations.get_organization":                 organizations.GetOrganizationHandler(contexts.Organizations),
		"organizations.update_organization":              organizations.UpdateOrganizationHandler(contexts.Organizations),
		"organizations.add_member":                       organizations.AddMemberHandler(contexts.Organizations),
		"organizations.remove_member":                    organizations.RemoveMemberHandler(contexts.Organizations),
		"organizations.join_organization":                organizations.JoinOrganizationHandler(contexts.Organizations),
		"organizations.list_members":                     organizations.ListMembersHandler(contexts.Organizations),
		"organizations.leave_organization":               organizations.LeaveOrganizationHandler(contexts.Organizations),
		"organizations.list_organization_agents":         organizations.ListOrganizationAgentsHandler(contexts.Organizations),
		"organizations.get_organization_agent_policy":    organizations.GetOrganizationAgentPolicyHandler(contexts.Organizations),
		"organizations.update_organization_agent_policy": organizations.UpdateOrganizationAgentPolicyHandler(contexts.Organizations),
	}
	domainHandler, err := domainhttp.NewHandler("social", socialRoutesYAML, handlers)
	if err != nil {
		return nil, err
	}
	// /healthz 在路由表之外保留为进程存活探针；其余路径全部交给领域路由表。
	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/healthz" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "ok")
			return
		}
		domainHandler.ServeHTTP(w, r)
	})
	return observability.TraceMiddleware(root), nil
}
