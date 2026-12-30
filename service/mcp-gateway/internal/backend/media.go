package backend

import (
	"context"
	"strings"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/publicid"
	"github.com/wujunhui99/agents_im/pkg/rpcerror"
	"github.com/wujunhui99/agents_im/service/msg/rpc/msgclient"
	"github.com/wujunhui99/agents_im/service/resource/rpc/mediaclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/friendsclient"
	"github.com/wujunhui99/agents_im/service/social/rpc/groupsclient"
)

// CreateUploadIntentInput is the normalized media upload intent request.
type CreateUploadIntentInput struct {
	OwnerUserID string
	Purpose     string
	Filename    string
	ContentType string
	SizeBytes   int64
	SHA256      string
	Width       int32
	Height      int32
}

// UploadIntent is the public projection of one media upload intent.
type UploadIntent struct {
	MediaID         string `json:"media_id"`
	ObjectKey       string `json:"object_key"`
	UploadURL       string `json:"upload_url,omitempty"`
	ExpiresAt       int64  `json:"expires_at,omitempty"`
	AlreadyComplete bool   `json:"already_complete"`
}

// MediaObject is the public projection of one media object.
type MediaObject struct {
	MediaID          string `json:"media_id"`
	OwnerUserID      string `json:"owner_user_id"`
	Bucket           string `json:"bucket,omitempty"`
	ObjectKey        string `json:"object_key,omitempty"`
	ContentType      string `json:"content_type,omitempty"`
	SizeBytes        int64  `json:"size_bytes"`
	Width            int32  `json:"width,omitempty"`
	Height           int32  `json:"height,omitempty"`
	OriginalFilename string `json:"original_filename,omitempty"`
	Purpose          string `json:"purpose,omitempty"`
	Status           string `json:"status,omitempty"`
	CreatedAt        string `json:"created_at,omitempty"`
	UpdatedAt        string `json:"updated_at,omitempty"`
}

// MediaDownloadURL is the public projection of one presigned download URL.
type MediaDownloadURL struct {
	MediaID     string `json:"media_id"`
	DownloadURL string `json:"download_url"`
	ExpiresAt   int64  `json:"expires_at"`
}

// MediaBackend exposes real media upload/download capabilities for Agent tokens.
type MediaBackend interface {
	CreateUploadIntent(ctx context.Context, in CreateUploadIntentInput) (*UploadIntent, error)
	CompleteUpload(ctx context.Context, userID, mediaID string) (*MediaObject, error)
	GetMediaDownloadURL(ctx context.Context, userID, mediaID, msgID string) (*MediaDownloadURL, error)
}

// IsMediaPublicID reports whether value is a med_ public id.
func IsMediaPublicID(value string) bool { return hasKind(value, publicid.KindMed) }

func (b *RPCBackend) CreateUploadIntent(ctx context.Context, in CreateUploadIntentInput) (*UploadIntent, error) {
	if b.media == nil {
		return nil, apperror.Internal("media backend is not configured")
	}
	resp, err := b.media.CreateUploadIntent(ctx, &mediaclient.CreateUploadIntentRequest{
		OwnerUserId: in.OwnerUserID,
		Purpose:     in.Purpose,
		Filename:    in.Filename,
		ContentType: in.ContentType,
		SizeBytes:   in.SizeBytes,
		Sha256:      in.SHA256,
		Width:       in.Width,
		Height:      in.Height,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	mediaID := publicOrInternal(resp.GetPublicMediaId(), resp.GetMediaId())
	if !IsMediaPublicID(mediaID) {
		return nil, apperror.Internal("media public projection is unavailable")
	}
	return &UploadIntent{
		MediaID:         mediaID,
		ObjectKey:       resp.GetObjectKey(),
		UploadURL:       resp.GetUploadUrl(),
		ExpiresAt:       resp.GetExpiresAt(),
		AlreadyComplete: resp.GetAlreadyComplete(),
	}, nil
}

func (b *RPCBackend) CompleteUpload(ctx context.Context, userID, mediaID string) (*MediaObject, error) {
	if b.media == nil {
		return nil, apperror.Internal("media backend is not configured")
	}
	resp, err := b.media.CompleteUpload(ctx, &mediaclient.CompleteUploadRequest{
		OwnerUserId: userID,
		MediaId:     mediaID,
	})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	obj, ok := mediaObjectFromPB(resp.GetMedia())
	if !ok {
		return nil, apperror.Internal("media public projection is unavailable")
	}
	return obj, nil
}

// GetMediaDownloadURL mirrors the BFF media download authorization: the
// uploader may always download; otherwise msg_id must reference this exact
// media object in a conversation the requester can still access (accepted
// friendship for single chats, active membership for groups). Only after that
// check does media-rpc issue the presigned GET URL.
func (b *RPCBackend) GetMediaDownloadURL(ctx context.Context, userID, mediaID, msgID string) (*MediaDownloadURL, error) {
	if b.media == nil {
		return nil, apperror.Internal("media backend is not configured")
	}
	meta, err := b.media.GetMedia(ctx, &mediaclient.GetMediaRequest{MediaId: mediaID})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	ownerPublic := publicOrInternal(meta.GetPublicOwnerUserId(), meta.GetOwnerUserId())
	if ownerPublic != userID && meta.GetOwnerUserId() != userID {
		if strings.TrimSpace(msgID) == "" {
			return nil, apperror.InvalidArgumentField("msg_id is required to download media you did not upload", "msg_id")
		}
		if b.msg == nil {
			return nil, apperror.Internal("message backend is not configured")
		}
		ref, err := b.msg.GetMessageRef(ctx, &msgclient.GetMessageRefRequest{ServerMsgId: msgID, RequesterAccountId: userID})
		if err != nil {
			return nil, rpcerror.FromStatus(err)
		}
		canonicalMediaID := publicOrInternal(meta.GetPublicMediaId(), meta.GetMediaId())
		if canonicalMediaID == "" {
			canonicalMediaID = mediaID
		}
		if ref.GetMediaId() == "" || ref.GetMediaId() != canonicalMediaID {
			return nil, apperror.Forbidden("media object is not referenced by this message")
		}
		switch ref.GetChatType() {
		case "single":
			peer := strings.TrimSpace(ref.GetPeerAccountId())
			if peer == "" || b.friends == nil {
				return nil, apperror.Forbidden("media object is not accessible by requester")
			}
			friendship, err := b.friends.GetFriendship(ctx, &friendsclient.GetFriendshipRequest{UserId: userID, FriendId: peer})
			if err != nil {
				return nil, rpcerror.FromStatus(err)
			}
			if !friendship.GetFriendship().GetIsFriend() {
				return nil, apperror.Forbidden("media object is not accessible by requester")
			}
		case "group":
			groupID := strings.TrimSpace(ref.GetGroupId())
			if groupID == "" || b.groups == nil {
				return nil, apperror.Forbidden("media object is not accessible by requester")
			}
			membership, err := b.groups.IsMember(ctx, &groupsclient.IsMemberRequest{GroupId: groupID, UserId: userID})
			if err != nil {
				return nil, rpcerror.FromStatus(err)
			}
			if !membership.GetIsMember() {
				return nil, apperror.Forbidden("media object is not accessible by requester")
			}
		default:
			return nil, apperror.Forbidden("media object is not accessible by requester")
		}
	}
	resp, err := b.media.GetDownloadURL(ctx, &mediaclient.GetDownloadURLRequest{MediaId: mediaID})
	if err != nil {
		return nil, rpcerror.FromStatus(err)
	}
	outID := publicOrInternal(resp.GetPublicMediaId(), resp.GetMediaId())
	if !IsMediaPublicID(outID) {
		outID = mediaID
	}
	return &MediaDownloadURL{
		MediaID:     outID,
		DownloadURL: resp.GetDownloadUrl(),
		ExpiresAt:   resp.GetExpiresAt(),
	}, nil
}

func mediaObjectFromPB(item *mediaclient.MediaObject) (*MediaObject, bool) {
	if item == nil {
		return nil, false
	}
	mediaID := publicOrInternal(item.GetPublicMediaId(), item.GetMediaId())
	if !IsMediaPublicID(mediaID) {
		return nil, false
	}
	return &MediaObject{
		MediaID:          mediaID,
		OwnerUserID:      publicOrInternal(item.GetPublicOwnerUserId(), item.GetOwnerUserId()),
		Bucket:           item.GetBucket(),
		ObjectKey:        item.GetObjectKey(),
		ContentType:      item.GetContentType(),
		SizeBytes:        item.GetSizeBytes(),
		Width:            item.GetWidth(),
		Height:           item.GetHeight(),
		OriginalFilename: item.GetOriginalFilename(),
		Purpose:          item.GetPurpose(),
		Status:           item.GetStatus(),
		CreatedAt:        item.GetCreatedAt(),
		UpdatedAt:        item.GetUpdatedAt(),
	}, true
}
