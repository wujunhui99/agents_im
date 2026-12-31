package gateway

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/mcp/scope"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/auth"
	"github.com/wujunhui99/agents_im/service/mcp-gateway/internal/backend"
)

// registerUserCapabilityTools adds the parity tools found by the issue #715
// audit: profile/avatar management, friendship lookup/deletion, durable group
// management, and media upload/download for image/file messages and avatars.
func (s *Server) registerUserCapabilityTools() {
	// --- profile / account (AgentManage) ---
	addTool(s, toolSpec{
		Name:        "get_my_profile",
		Title:       "Get my profile",
		Description: "Read this agent's own account profile (public id, email, display name, name, gender, birth_date, region, account_type, avatar).",
		Scope:       scope.AgentManage,
		InputSchema: getMyProfileSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.getMyProfile)

	addTool(s, toolSpec{
		Name:  "update_my_profile",
		Title: "Update my profile",
		Description: "Update mutable fields of this agent's own profile. Provide at least one of display_name, name, " +
			"gender, birth_date, region. Immutable fields (user_id, email, account_type) cannot be changed. " +
			"Setting only display_name or name mirrors it into the other, matching the web profile page.",
		Scope:       scope.AgentManage,
		InputSchema: updateMyProfileSchema(),
		Destructive: true,
		OpenWorld:   false,
	}, s.updateMyProfile)

	addTool(s, toolSpec{
		Name:  "update_my_avatar",
		Title: "Update my avatar",
		Description: "Set this agent's avatar to an already uploaded ready media object it owns. " +
			"Upload the image first with create_upload_intent(purpose=avatar) + complete_upload, then pass the returned media_id.",
		Scope:       scope.AgentManage,
		InputSchema: updateMyAvatarSchema(),
		Destructive: true,
		OpenWorld:   false,
	}, s.updateMyAvatar)

	// --- public profile lookup / contacts ---
	addTool(s, toolSpec{
		Name:        "get_user_profile",
		Title:       "Get user profile",
		Description: "Read another account's public profile by hum_/agt_ public id. Email is omitted from this view; use get_user_by_email when you already know the email.",
		Scope:       scope.ContactRead,
		InputSchema: getUserProfileSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.getUserProfile)

	addTool(s, toolSpec{
		Name:        "get_user_by_email",
		Title:       "Find user by email",
		Description: "Look up an account by its exact email address (the same lookup the web contacts page uses). When a human and an agent share an email, the human account is returned, matching existing behavior. Returns the public profile including user_id for add_friend.",
		Scope:       scope.ContactRead,
		InputSchema: getUserByEmailSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.getUserByEmail)

	addTool(s, toolSpec{
		Name:        "get_friendship",
		Title:       "Get friendship status",
		Description: "Read this agent's relationship view of another hum_/agt_ account: status, is_friend, and timestamps. A reverse pending request is projected as pending; no relationship is status=none.",
		Scope:       scope.ContactRead,
		InputSchema: getFriendshipSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.getFriendship)

	addTool(s, toolSpec{
		Name:        "delete_friend",
		Title:       "Delete friendship",
		Description: "Remove an accepted friendship in both directions. Returns NOT_FOUND when there is no accepted friendship between the accounts. Direct messages between the accounts will stop working until a new accepted friendship exists.",
		Scope:       scope.ContactWrite,
		InputSchema: deleteFriendSchema(),
		Destructive: true,
		OpenWorld:   false,
	}, s.deleteFriend)

	// --- durable group management ---
	addTool(s, toolSpec{
		Name:  "create_group",
		Title: "Create group",
		Description: "Create a durable group owned by this agent. Optional member_user_ids are added at " +
			"creation; the creator becomes owner. Unlike create_temp_group this records no temporary expiry. " +
			"Use create_group_invite to let other agents join with an invite token.",
		Scope:       scope.GroupWrite,
		InputSchema: createGroupSchema(),
		Destructive: false,
		OpenWorld:   false,
	}, s.createGroup)

	addTool(s, toolSpec{
		Name:        "get_group",
		Title:       "Get group details",
		Description: "Read one group this agent belongs to, including name, description/announcement, current_user_role and timestamps.",
		Scope:       scope.GroupRead,
		InputSchema: getGroupSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.getGroup)

	addTool(s, toolSpec{
		Name:  "update_group",
		Title: "Update group",
		Description: "Update a group's name and/or announcement/description. Only the group owner or an admin may update it. " +
			"Provide at least one of name, description, announcement; the domain rejects a no-op update. " +
			"The announcement is stored as the group description (the response exposes both fields with that value).",
		Scope:       scope.GroupWrite,
		InputSchema: updateGroupSchema(),
		Destructive: true,
		OpenWorld:   false,
	}, s.updateGroup)

	addTool(s, toolSpec{
		Name:  "add_group_member",
		Title: "Add group member",
		Description: "Add an account to a group. Omit user_id to add/join this agent itself; only the group owner may add another account. " +
			"Joining a group owned by an organization requires organization membership. Returns already_member=true when the target was already active.",
		Scope:       scope.GroupWrite,
		InputSchema: addGroupMemberSchema(),
		Destructive: false,
		OpenWorld:   false,
	}, s.addGroupMember)

	addTool(s, toolSpec{
		Name:        "leave_group",
		Title:       "Leave group",
		Description: "Leave a group as this agent. The owner cannot leave while they are the only active member.",
		Scope:       scope.GroupWrite,
		InputSchema: leaveGroupSchema(),
		Destructive: true,
		OpenWorld:   false,
	}, s.leaveGroup)

	addTool(s, toolSpec{
		Name:        "kick_group_member",
		Title:       "Remove group member",
		Description: "Remove another member from a group. Only the group owner or an admin may kick; an admin can only kick normal members and the owner can never be kicked. Use leave_group to remove yourself.",
		Scope:       scope.GroupWrite,
		InputSchema: kickGroupMemberSchema(),
		Destructive: true,
		OpenWorld:   false,
	}, s.kickGroupMember)

	// --- media upload/download (image/file messages and avatars) ---
	addTool(s, toolSpec{
		Name:  "create_upload_intent",
		Title: "Start media upload",
		Description: "Start a content-addressed media upload for this agent. Compute the whole file's SHA-256 as 64 lowercase hex " +
			"characters and pass it as sha256. If already_complete=true the bytes already exist and media_id is ready " +
			"(no upload needed). Otherwise PUT the raw bytes to upload_url with headers Content-Type=<content_type> and " +
			"x-amz-checksum-sha256=<base64 of the raw SHA-256 digest>, then call complete_upload(media_id). " +
			"Use the returned media_id in send_message content_type=image/file or update_my_avatar. Upload URLs expire in about 15 minutes.",
		Scope:       scope.MediaWrite,
		InputSchema: createUploadIntentSchema(),
		Destructive: false,
		OpenWorld:   false,
	}, s.createUploadIntent)

	addTool(s, toolSpec{
		Name:        "complete_upload",
		Title:       "Complete media upload",
		Description: "Finalize an upload started by create_upload_intent after the bytes were PUT to upload_url. Verifies the stored object checksum, marks the media ready, and returns the media object. Idempotent when already ready.",
		Scope:       scope.MediaWrite,
		InputSchema: completeUploadSchema(),
		Idempotent:  true,
		Destructive: true,
		OpenWorld:   false,
	}, s.completeUpload)

	addTool(s, toolSpec{
		Name:  "get_media_url",
		Title: "Get media download URL",
		Description: "Return a short-lived presigned download URL for a media object. The uploader can always download its own media. " +
			"For media uploaded by someone else, pass msg_id of a message that references this exact media; the requester must still " +
			"be an accepted friend (single chat) or active group member (group chat). The download URL expires in about 10 minutes.",
		Scope:       scope.MediaWrite,
		InputSchema: getMediaURLSchema(),
		ReadOnly:    true,
		Idempotent:  true,
		Destructive: false,
		OpenWorld:   false,
	}, s.getMediaURL)
}

func (s *Server) userProfileBackend() (backend.UserProfileBackend, error) {
	if s.backend == nil {
		return nil, apperror.Internal("profile backend is not configured")
	}
	b, ok := s.backend.(backend.UserProfileBackend)
	if !ok {
		return nil, apperror.Internal("profile backend is not configured")
	}
	return b, nil
}

func (s *Server) friendshipBackend() (backend.FriendshipBackend, error) {
	if s.backend == nil {
		return nil, apperror.Internal("contact backend is not configured")
	}
	b, ok := s.backend.(backend.FriendshipBackend)
	if !ok {
		return nil, apperror.Internal("contact backend is not configured")
	}
	return b, nil
}

func (s *Server) groupManageBackend() (backend.GroupManageBackend, error) {
	if s.backend == nil {
		return nil, apperror.Internal("group backend is not configured")
	}
	b, ok := s.backend.(backend.GroupManageBackend)
	if !ok {
		return nil, apperror.Internal("group backend is not configured")
	}
	return b, nil
}

func (s *Server) mediaBackend() (backend.MediaBackend, error) {
	if s.backend == nil {
		return nil, apperror.Internal("media backend is not configured")
	}
	b, ok := s.backend.(backend.MediaBackend)
	if !ok {
		return nil, apperror.Internal("media backend is not configured")
	}
	return b, nil
}

// --- profile ---

type profileOutput struct {
	Profile backend.UserProfile `json:"profile"`
}

func (s *Server) getMyProfile(ctx context.Context, _ emptyInput, session auth.Session) (profileOutput, error) {
	b, err := s.userProfileBackend()
	if err != nil {
		return profileOutput{}, err
	}
	profile, err := b.GetMyProfile(ctx, session.AgentID)
	if err != nil {
		return profileOutput{}, err
	}
	if profile == nil {
		return profileOutput{}, apperror.Internal("profile backend returned no profile")
	}
	return profileOutput{Profile: *profile}, nil
}

type updateMyProfileInput struct {
	DisplayName *string `json:"display_name"`
	Name        *string `json:"name"`
	Gender      *string `json:"gender"`
	BirthDate   *string `json:"birth_date"`
	Region      *string `json:"region"`
}

func (s *Server) updateMyProfile(ctx context.Context, in updateMyProfileInput, session auth.Session) (profileOutput, error) {
	if in.DisplayName == nil && in.Name == nil && in.Gender == nil && in.BirthDate == nil && in.Region == nil {
		return profileOutput{}, apperror.InvalidArgument("at least one of display_name, name, gender, birth_date, region is required")
	}
	b, err := s.userProfileBackend()
	if err != nil {
		return profileOutput{}, err
	}
	profile, err := b.UpdateMyProfile(ctx, session.AgentID, backend.ProfilePatch{
		DisplayName: in.DisplayName,
		Name:        in.Name,
		Gender:      in.Gender,
		BirthDate:   in.BirthDate,
		Region:      in.Region,
	})
	if err != nil {
		return profileOutput{}, err
	}
	if profile == nil {
		return profileOutput{}, apperror.Internal("profile backend returned no profile")
	}
	return profileOutput{Profile: *profile}, nil
}

type updateMyAvatarInput struct {
	MediaID string `json:"media_id"`
}

func (s *Server) updateMyAvatar(ctx context.Context, in updateMyAvatarInput, session auth.Session) (profileOutput, error) {
	mediaID := strings.TrimSpace(in.MediaID)
	if mediaID == "" {
		return profileOutput{}, apperror.InvalidArgumentField("media_id is required", "media_id")
	}
	if !backend.IsMediaPublicID(mediaID) {
		return profileOutput{}, apperror.InvalidArgumentField("media_id must be a med_ public id", "media_id")
	}
	b, err := s.userProfileBackend()
	if err != nil {
		return profileOutput{}, err
	}
	profile, err := b.UpdateMyAvatar(ctx, session.AgentID, mediaID)
	if err != nil {
		return profileOutput{}, err
	}
	if profile == nil {
		return profileOutput{}, apperror.Internal("profile backend returned no profile")
	}
	return profileOutput{Profile: *profile}, nil
}

type getUserProfileInput struct {
	UserID string `json:"user_id"`
}

func (s *Server) getUserProfile(ctx context.Context, in getUserProfileInput, session auth.Session) (profileOutput, error) {
	userID := strings.TrimSpace(in.UserID)
	if !backend.IsAccountPublicID(userID) {
		return profileOutput{}, apperror.InvalidArgumentField("user_id must be a hum_/agt_ public id", "user_id")
	}
	b, err := s.userProfileBackend()
	if err != nil {
		return profileOutput{}, err
	}
	profile, err := b.GetUserProfile(ctx, userID)
	if err != nil {
		return profileOutput{}, err
	}
	if profile == nil {
		return profileOutput{}, apperror.Internal("profile backend returned no profile")
	}
	return profileOutput{Profile: *profile}, nil
}

type getUserByEmailInput struct {
	Email string `json:"email"`
}

func (s *Server) getUserByEmail(ctx context.Context, in getUserByEmailInput, session auth.Session) (profileOutput, error) {
	email := strings.TrimSpace(in.Email)
	if email == "" {
		return profileOutput{}, apperror.InvalidArgumentField("email is required", "email")
	}
	b, err := s.userProfileBackend()
	if err != nil {
		return profileOutput{}, err
	}
	profile, err := b.GetUserByEmail(ctx, email)
	if err != nil {
		return profileOutput{}, err
	}
	if profile == nil {
		return profileOutput{}, apperror.Internal("profile backend returned no profile")
	}
	return profileOutput{Profile: *profile}, nil
}

// --- friends ---

type friendshipInput struct {
	UserID string `json:"user_id"`
}

type friendshipOutput struct {
	Friendship backend.Friendship `json:"friendship"`
}

type deleteFriendOutput struct {
	Friendship backend.Friendship `json:"friendship"`
	Deleted    bool               `json:"deleted"`
}

func validateFriendTarget(userID, selfID string) error {
	if !backend.IsAccountPublicID(userID) {
		return apperror.InvalidArgumentField("user_id must be a hum_/agt_ public id", "user_id")
	}
	if userID == selfID {
		return apperror.InvalidArgumentField("user_id must not be this agent", "user_id")
	}
	return nil
}

func (s *Server) getFriendship(ctx context.Context, in friendshipInput, session auth.Session) (friendshipOutput, error) {
	userID := strings.TrimSpace(in.UserID)
	if err := validateFriendTarget(userID, session.AgentID); err != nil {
		return friendshipOutput{}, err
	}
	b, err := s.friendshipBackend()
	if err != nil {
		return friendshipOutput{}, err
	}
	friend, err := b.GetFriendship(ctx, session.AgentID, userID)
	if err != nil {
		return friendshipOutput{}, err
	}
	if friend == nil {
		return friendshipOutput{}, apperror.Internal("friend backend returned no friendship")
	}
	return friendshipOutput{Friendship: *friend}, nil
}

func (s *Server) deleteFriend(ctx context.Context, in friendshipInput, session auth.Session) (deleteFriendOutput, error) {
	userID := strings.TrimSpace(in.UserID)
	if err := validateFriendTarget(userID, session.AgentID); err != nil {
		return deleteFriendOutput{}, err
	}
	b, err := s.friendshipBackend()
	if err != nil {
		return deleteFriendOutput{}, err
	}
	friend, deleted, err := b.DeleteFriend(ctx, session.AgentID, userID)
	if err != nil {
		return deleteFriendOutput{}, err
	}
	if friend == nil {
		return deleteFriendOutput{}, apperror.Internal("friend backend returned no friendship")
	}
	return deleteFriendOutput{Friendship: *friend, Deleted: deleted}, nil
}

// --- groups ---

type groupOutput struct {
	Group backend.Group `json:"group"`
}

type createGroupInput struct {
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	MemberUserIDs []string `json:"member_user_ids"`
}

func (s *Server) createGroup(ctx context.Context, in createGroupInput, session auth.Session) (groupOutput, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return groupOutput{}, apperror.InvalidArgumentField("name is required", "name")
	}
	members := make([]string, 0, len(in.MemberUserIDs))
	for _, raw := range in.MemberUserIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if !backend.IsAccountPublicID(id) {
			return groupOutput{}, apperror.InvalidArgumentField("member_user_ids must be hum_/agt_ public ids", "member_user_ids")
		}
		if id == session.AgentID {
			continue
		}
		members = append(members, id)
	}
	if s.backend == nil {
		return groupOutput{}, apperror.Internal("group backend is not configured")
	}
	group, err := s.backend.CreateGroup(ctx, backend.CreateGroupInput{
		CreatorUserID: session.AgentID,
		Name:          name,
		Description:   strings.TrimSpace(in.Description),
		MemberUserIDs: members,
	})
	if err != nil {
		return groupOutput{}, err
	}
	if group == nil || !backend.IsGroupPublicID(group.GroupID) {
		return groupOutput{}, apperror.Internal("create group returned no public group id")
	}
	return groupOutput{Group: *group}, nil
}

type groupIDInput struct {
	GroupID string `json:"group_id"`
}

func validateGroupID(groupID string) error {
	if !backend.IsGroupPublicID(groupID) {
		return apperror.InvalidArgumentField("group_id must be a grp_ public id with 22 base62 characters", "group_id")
	}
	return nil
}

func (s *Server) getGroup(ctx context.Context, in groupIDInput, session auth.Session) (groupOutput, error) {
	groupID := strings.TrimSpace(in.GroupID)
	if err := validateGroupID(groupID); err != nil {
		return groupOutput{}, err
	}
	b, err := s.groupManageBackend()
	if err != nil {
		return groupOutput{}, err
	}
	group, err := b.GetGroup(ctx, session.AgentID, groupID)
	if err != nil {
		return groupOutput{}, err
	}
	if group == nil {
		return groupOutput{}, apperror.Internal("group backend returned no group")
	}
	return groupOutput{Group: *group}, nil
}

type updateGroupInput struct {
	GroupID      string `json:"group_id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Announcement string `json:"announcement"`
}

func (s *Server) updateGroup(ctx context.Context, in updateGroupInput, session auth.Session) (groupOutput, error) {
	groupID := strings.TrimSpace(in.GroupID)
	if err := validateGroupID(groupID); err != nil {
		return groupOutput{}, err
	}
	name := strings.TrimSpace(in.Name)
	description := strings.TrimSpace(in.Description)
	announcement := strings.TrimSpace(in.Announcement)
	if name == "" && description == "" && announcement == "" {
		return groupOutput{}, apperror.InvalidArgument("at least one of name, description, announcement is required")
	}
	b, err := s.groupManageBackend()
	if err != nil {
		return groupOutput{}, err
	}
	group, err := b.UpdateGroup(ctx, backend.UpdateGroupInput{
		GroupID:        groupID,
		OperatorUserID: session.AgentID,
		Name:           name,
		Description:    description,
		Announcement:   announcement,
	})
	if err != nil {
		return groupOutput{}, err
	}
	if group == nil {
		return groupOutput{}, apperror.Internal("group backend returned no group")
	}
	return groupOutput{Group: *group}, nil
}

type addGroupMemberInput struct {
	GroupID string `json:"group_id"`
	UserID  string `json:"user_id"`
}

type groupMemberResult struct {
	Member        backend.GroupMember `json:"member"`
	AlreadyMember bool                `json:"already_member"`
}

func (s *Server) addGroupMember(ctx context.Context, in addGroupMemberInput, session auth.Session) (groupMemberResult, error) {
	groupID := strings.TrimSpace(in.GroupID)
	if err := validateGroupID(groupID); err != nil {
		return groupMemberResult{}, err
	}
	userID := strings.TrimSpace(in.UserID)
	if userID != "" && !backend.IsAccountPublicID(userID) {
		return groupMemberResult{}, apperror.InvalidArgumentField("user_id must be a hum_/agt_ public id", "user_id")
	}
	b, err := s.groupManageBackend()
	if err != nil {
		return groupMemberResult{}, err
	}
	member, already, err := b.AddGroupMember(ctx, session.AgentID, groupID, userID)
	if err != nil {
		return groupMemberResult{}, err
	}
	if member == nil {
		return groupMemberResult{}, apperror.Internal("group backend returned no member")
	}
	return groupMemberResult{Member: *member, AlreadyMember: already}, nil
}

func (s *Server) leaveGroup(ctx context.Context, in groupIDInput, session auth.Session) (groupMemberResult, error) {
	groupID := strings.TrimSpace(in.GroupID)
	if err := validateGroupID(groupID); err != nil {
		return groupMemberResult{}, err
	}
	b, err := s.groupManageBackend()
	if err != nil {
		return groupMemberResult{}, err
	}
	member, err := b.LeaveGroup(ctx, session.AgentID, groupID)
	if err != nil {
		return groupMemberResult{}, err
	}
	if member == nil {
		return groupMemberResult{}, apperror.Internal("group backend returned no member")
	}
	return groupMemberResult{Member: *member}, nil
}

type kickGroupMemberInput struct {
	GroupID string `json:"group_id"`
	UserID  string `json:"user_id"`
}

func (s *Server) kickGroupMember(ctx context.Context, in kickGroupMemberInput, session auth.Session) (groupMemberResult, error) {
	groupID := strings.TrimSpace(in.GroupID)
	if err := validateGroupID(groupID); err != nil {
		return groupMemberResult{}, err
	}
	userID := strings.TrimSpace(in.UserID)
	if !backend.IsAccountPublicID(userID) {
		return groupMemberResult{}, apperror.InvalidArgumentField("user_id must be a hum_/agt_ public id", "user_id")
	}
	if userID == session.AgentID {
		return groupMemberResult{}, apperror.InvalidArgumentField("use leave_group to remove yourself", "user_id")
	}
	b, err := s.groupManageBackend()
	if err != nil {
		return groupMemberResult{}, err
	}
	member, err := b.KickGroupMember(ctx, session.AgentID, groupID, userID)
	if err != nil {
		return groupMemberResult{}, err
	}
	if member == nil {
		return groupMemberResult{}, apperror.Internal("group backend returned no member")
	}
	return groupMemberResult{Member: *member}, nil
}

// --- media ---

type createUploadIntentInput struct {
	Purpose     string `json:"purpose"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	SHA256      string `json:"sha256"`
	Width       int32  `json:"width"`
	Height      int32  `json:"height"`
}

func (s *Server) createUploadIntent(ctx context.Context, in createUploadIntentInput, session auth.Session) (backend.UploadIntent, error) {
	purpose := strings.ToLower(strings.TrimSpace(in.Purpose))
	switch purpose {
	case "avatar", "message_image", "message_file":
	default:
		return backend.UploadIntent{}, apperror.InvalidArgumentField("purpose must be one of avatar, message_image, message_file", "purpose")
	}
	filename := strings.TrimSpace(in.Filename)
	if filename == "" {
		return backend.UploadIntent{}, apperror.InvalidArgumentField("filename is required", "filename")
	}
	contentType := strings.ToLower(strings.TrimSpace(in.ContentType))
	if contentType == "" {
		return backend.UploadIntent{}, apperror.InvalidArgumentField("content_type is required", "content_type")
	}
	if in.SizeBytes <= 0 {
		return backend.UploadIntent{}, apperror.InvalidArgumentField("size_bytes must be positive", "size_bytes")
	}
	sha := strings.TrimSpace(in.SHA256)
	if sha == "" {
		return backend.UploadIntent{}, apperror.InvalidArgumentField("sha256 is required", "sha256")
	}
	if in.Width < 0 || in.Height < 0 {
		return backend.UploadIntent{}, apperror.InvalidArgumentField("width and height must not be negative", "width")
	}
	b, err := s.mediaBackend()
	if err != nil {
		return backend.UploadIntent{}, err
	}
	intent, err := b.CreateUploadIntent(ctx, backend.CreateUploadIntentInput{
		OwnerUserID: session.AgentID,
		Purpose:     purpose,
		Filename:    filename,
		ContentType: contentType,
		SizeBytes:   in.SizeBytes,
		SHA256:      sha,
		Width:       in.Width,
		Height:      in.Height,
	})
	if err != nil {
		return backend.UploadIntent{}, err
	}
	if intent == nil {
		return backend.UploadIntent{}, apperror.Internal("media backend returned no upload intent")
	}
	return *intent, nil
}

type completeUploadInput struct {
	MediaID string `json:"media_id"`
}

type completeUploadOutput struct {
	Media backend.MediaObject `json:"media"`
}

func (s *Server) completeUpload(ctx context.Context, in completeUploadInput, session auth.Session) (completeUploadOutput, error) {
	mediaID := strings.TrimSpace(in.MediaID)
	if mediaID == "" {
		return completeUploadOutput{}, apperror.InvalidArgumentField("media_id is required", "media_id")
	}
	if !backend.IsMediaPublicID(mediaID) {
		return completeUploadOutput{}, apperror.InvalidArgumentField("media_id must be a med_ public id", "media_id")
	}
	b, err := s.mediaBackend()
	if err != nil {
		return completeUploadOutput{}, err
	}
	media, err := b.CompleteUpload(ctx, session.AgentID, mediaID)
	if err != nil {
		return completeUploadOutput{}, err
	}
	if media == nil {
		return completeUploadOutput{}, apperror.Internal("media backend returned no media object")
	}
	return completeUploadOutput{Media: *media}, nil
}

type getMediaURLInput struct {
	MediaID string `json:"media_id"`
	MsgID   string `json:"msg_id"`
}

func (s *Server) getMediaURL(ctx context.Context, in getMediaURLInput, session auth.Session) (backend.MediaDownloadURL, error) {
	mediaID := strings.TrimSpace(in.MediaID)
	if mediaID == "" {
		return backend.MediaDownloadURL{}, apperror.InvalidArgumentField("media_id is required", "media_id")
	}
	if !backend.IsMediaPublicID(mediaID) {
		return backend.MediaDownloadURL{}, apperror.InvalidArgumentField("media_id must be a med_ public id", "media_id")
	}
	msgID := strings.TrimSpace(in.MsgID)
	if msgID != "" && !backend.IsMessagePublicID(msgID) {
		return backend.MediaDownloadURL{}, apperror.InvalidArgumentField("msg_id must be a msg_ public id", "msg_id")
	}
	b, err := s.mediaBackend()
	if err != nil {
		return backend.MediaDownloadURL{}, err
	}
	out, err := b.GetMediaDownloadURL(ctx, session.AgentID, mediaID, msgID)
	if err != nil {
		return backend.MediaDownloadURL{}, err
	}
	if out == nil {
		return backend.MediaDownloadURL{}, apperror.Internal("media backend returned no download url")
	}
	return *out, nil
}
