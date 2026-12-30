package logic

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/wujunhui99/agents_im/pkg/apperror"
	"github.com/wujunhui99/agents_im/pkg/objectstorage"
	publicidpg "github.com/wujunhui99/agents_im/pkg/publicid/pg"
	"github.com/wujunhui99/agents_im/service/resource/rpc/internal/media/model"
	"github.com/wujunhui99/agents_im/service/resource/rpc/internal/media/svc"
	"github.com/wujunhui99/agents_im_protocol/media/v1"
)

// wantAppCode 断言 helper 返回的 apperror 码（helper 不经 rpcerror.ToStatus，故不能看 gRPC status）。
func wantAppCode(t *testing.T, err error, code apperror.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected apperror code %s, got nil", code)
	}
	if got := apperror.From(err).Code; got != code {
		t.Fatalf("expected apperror code %s, got %s (%v)", code, got, err)
	}
}

// issue #704：入站 public_id（med_/hum_）与旧数字 id 双读、出站补齐 public 字段。
// 这些用例用 fake Directory 注入映射，证明 media-rpc 自身不需要真实 PG 也能完成解析。

const (
	testInternalMediaID    int64 = 58537781550383104
	testInternalOwner            = "323130844539310080"
	testMediaPublic              = "med_0123456789abcdefghijkl" // 22 base62 chars
	testOwnerPublic              = "hum_0123456789ABCDEFGHIJKL" // 22 base62 chars
	testAgentPublic              = "agt_0123456789ABCDEFGHIJKL" // 22 base62 chars
	testUnknownMediaPublic       = "med_zzzzzzzzzzzzzzzzzzzzzz"
	testUnknownOwnerPublic       = "hum_zzzzzzzzzzzzzzzzzzzzzz"
)

// fakePublicIDDirectory 是 svc.PublicIDDirectory 的测试替身：按 map 返回映射，未命中报
// model.ErrNotFound（与 pkg/publicid/pg 一致）。
type fakePublicIDDirectory struct {
	media         map[string]publicidpg.Resolved
	accounts      map[string]publicidpg.Resolved
	mediaPublic   map[string]string
	accountPublic map[string]string
	err           error
}

func newFakePublicIDDirectory() *fakePublicIDDirectory {
	internalMedia := strconv.FormatInt(testInternalMediaID, 10)
	return &fakePublicIDDirectory{
		media: map[string]publicidpg.Resolved{
			testMediaPublic: {Internal: internalMedia, Public: testMediaPublic},
		},
		accounts: map[string]publicidpg.Resolved{
			testOwnerPublic: {Internal: testInternalOwner, Public: testOwnerPublic},
			testAgentPublic: {Internal: testInternalOwner, Public: testAgentPublic},
		},
		mediaPublic:   map[string]string{internalMedia: testMediaPublic},
		accountPublic: map[string]string{testInternalOwner: testOwnerPublic},
	}
}

func (d *fakePublicIDDirectory) Media(_ context.Context, ref string) (publicidpg.Resolved, error) {
	if d.err != nil {
		return publicidpg.Resolved{}, d.err
	}
	resolved, ok := d.media[ref]
	if !ok {
		return publicidpg.Resolved{}, model.ErrNotFound
	}
	return resolved, nil
}

func (d *fakePublicIDDirectory) MediaPublicIDs(_ context.Context, internalIDs []string) (map[string]string, error) {
	if d.err != nil {
		return nil, d.err
	}
	out := make(map[string]string, len(internalIDs))
	for _, id := range internalIDs {
		if publicID, ok := d.mediaPublic[id]; ok {
			out[id] = publicID
		}
	}
	return out, nil
}

func (d *fakePublicIDDirectory) Account(_ context.Context, ref string) (publicidpg.Resolved, error) {
	if d.err != nil {
		return publicidpg.Resolved{}, d.err
	}
	resolved, ok := d.accounts[ref]
	if !ok {
		return publicidpg.Resolved{}, model.ErrNotFound
	}
	return resolved, nil
}

func (d *fakePublicIDDirectory) AccountPublicIDs(_ context.Context, internalIDs []string) (map[string]string, error) {
	if d.err != nil {
		return nil, d.err
	}
	out := make(map[string]string, len(internalIDs))
	for _, id := range internalIDs {
		if publicID, ok := d.accountPublic[id]; ok {
			out[id] = publicID
		}
	}
	return out, nil
}

func TestResolveMediaIDAcceptsPublicAndLegacy(t *testing.T) {
	ctx := context.Background()
	dir := newFakePublicIDDirectory()

	got, err := resolveMediaID(ctx, &svc.ServiceContext{Directory: dir}, testMediaPublic)
	if err != nil || got != testInternalMediaID {
		t.Fatalf("resolve med_ ref: got %d, %v; want %d", got, err, testInternalMediaID)
	}

	// 旧数字 id 走快速路径，不要求 Directory 已接线。
	got, err = resolveMediaID(ctx, &svc.ServiceContext{}, strconv.FormatInt(testInternalMediaID, 10))
	if err != nil || got != testInternalMediaID {
		t.Fatalf("resolve legacy numeric ref: got %d, %v", got, err)
	}

	// 合法 med_ 但库中不存在 → NotFound。
	_, err = resolveMediaID(ctx, &svc.ServiceContext{Directory: dir}, testUnknownMediaPublic)
	wantAppCode(t, err, apperror.CodeNotFound)

	// 畸形 / 错误前缀 → InvalidArgument。
	_, err = resolveMediaID(ctx, &svc.ServiceContext{Directory: dir}, "med_short")
	wantAppCode(t, err, apperror.CodeInvalidArgument)
	_, err = resolveMediaID(ctx, &svc.ServiceContext{Directory: dir}, testOwnerPublic)
	wantAppCode(t, err, apperror.CodeInvalidArgument)
}

func TestResolveOwnerUserIDAcceptsPublicAndLegacy(t *testing.T) {
	ctx := context.Background()
	dir := newFakePublicIDDirectory()

	got, err := resolveOwnerUserID(ctx, &svc.ServiceContext{Directory: dir}, testOwnerPublic)
	if err != nil || got != testInternalOwner {
		t.Fatalf("resolve hum_ ref: got %q, %v; want %q", got, err, testInternalOwner)
	}

	// Agent-owned media (issue #715): agt_ public ids resolve through the same
	// accounts directory and land on the internal account id used for ownership.
	got, err = resolveOwnerUserID(ctx, &svc.ServiceContext{Directory: dir}, testAgentPublic)
	if err != nil || got != testInternalOwner {
		t.Fatalf("resolve agt_ ref: got %q, %v; want %q", got, err, testInternalOwner)
	}

	// 旧数字 account_id 原样返回，不要求 Directory 已接线。
	got, err = resolveOwnerUserID(ctx, &svc.ServiceContext{}, testInternalOwner)
	if err != nil || got != testInternalOwner {
		t.Fatalf("resolve legacy numeric owner: got %q, %v", got, err)
	}

	_, err = resolveOwnerUserID(ctx, &svc.ServiceContext{Directory: dir}, testUnknownOwnerPublic)
	wantAppCode(t, err, apperror.CodeNotFound)

	_, err = resolveOwnerUserID(ctx, &svc.ServiceContext{Directory: dir}, "hum_short")
	wantAppCode(t, err, apperror.CodeInvalidArgument)
	_, err = resolveOwnerUserID(ctx, &svc.ServiceContext{Directory: dir}, testMediaPublic)
	wantAppCode(t, err, apperror.CodeInvalidArgument)
}

// GetMedia：med_ 入参解析到内部行，出站同时带 internal 与 public 字段（行内 public_id 为空
// 的存量行由 Directory 映射）。
func TestGetMediaResolvesPublicRefAndFillsPublicFields(t *testing.T) {
	row := readyMediaRow(testInternalMediaID, testInternalOwner, model.MediaPurposeAvatar, "image/png", 128)
	svcCtx := &svc.ServiceContext{MediaModel: newFakeMediaModel(row), Directory: newFakePublicIDDirectory()}

	resp, err := NewGetMediaLogic(context.Background(), svcCtx).GetMedia(&media.GetMediaRequest{MediaId: testMediaPublic})
	if err != nil {
		t.Fatalf("GetMedia(med_): %v", err)
	}
	if resp.GetMediaId() != strconv.FormatInt(testInternalMediaID, 10) {
		t.Fatalf("internal media_id = %q, want legacy decimal (unchanged)", resp.GetMediaId())
	}
	if resp.GetOwnerUserId() != testInternalOwner {
		t.Fatalf("internal owner_user_id = %q, want %q (unchanged)", resp.GetOwnerUserId(), testInternalOwner)
	}
	if resp.GetPublicMediaId() != testMediaPublic {
		t.Fatalf("public_media_id = %q, want %q", resp.GetPublicMediaId(), testMediaPublic)
	}
	if resp.GetPublicOwnerUserId() != testOwnerPublic {
		t.Fatalf("public_owner_user_id = %q, want %q", resp.GetPublicOwnerUserId(), testOwnerPublic)
	}
}

// 行内已有 public_id：直接复用；Directory 未接线时 public_owner_user_id 回退内部 id。
func TestGetMediaUsesStoredPublicIDAndFallsBack(t *testing.T) {
	row := readyMediaRow(testInternalMediaID, testInternalOwner, model.MediaPurposeAvatar, "image/png", 128)
	row.PublicId = testMediaPublic
	svcCtx := &svc.ServiceContext{MediaModel: newFakeMediaModel(row)}

	resp, err := NewGetMediaLogic(context.Background(), svcCtx).GetMedia(&media.GetMediaRequest{
		MediaId: strconv.FormatInt(testInternalMediaID, 10),
	})
	if err != nil {
		t.Fatalf("GetMedia(numeric): %v", err)
	}
	if resp.GetPublicMediaId() != testMediaPublic {
		t.Fatalf("public_media_id = %q, want stored %q", resp.GetPublicMediaId(), testMediaPublic)
	}
	if resp.GetPublicOwnerUserId() != testInternalOwner {
		t.Fatalf("public_owner_user_id = %q, want internal fallback %q", resp.GetPublicOwnerUserId(), testInternalOwner)
	}
}

// CreateUploadIntent 两条落库路径（pending / 秒传 ready）都要写 public_id，并解析 hum_ owner。
func TestCreateUploadIntentMintsMediaPublicID(t *testing.T) {
	ctx := context.Background()
	dir := newFakePublicIDDirectory()

	t.Run("pending", func(t *testing.T) {
		fm := newFakeMediaModel()
		svcCtx := &svc.ServiceContext{
			MediaModel: fm, MediaIDGen: newMediaIDGen(t), Store: newMemStore(),
			Bucket: "agents-im-media", Directory: dir,
		}
		resp, err := NewCreateUploadIntentLogic(ctx, svcCtx).CreateUploadIntent(&media.CreateUploadIntentRequest{
			OwnerUserId: testOwnerPublic,
			Purpose:     purposeMessageImage,
			Filename:    "cat.jpg",
			ContentType: "image/jpeg",
			SizeBytes:   1024,
			Sha256:      strings.Repeat("a", 64),
		})
		if err != nil {
			t.Fatalf("CreateUploadIntent: %v", err)
		}
		mediaID, err := strconv.ParseInt(resp.GetMediaId(), 10, 64)
		if err != nil {
			t.Fatalf("bad internal media id %q: %v", resp.GetMediaId(), err)
		}
		stored := fm.rows[mediaID]
		if stored == nil {
			t.Fatalf("row %d not persisted", mediaID)
		}
		if stored.UploaderId != testInternalOwner {
			t.Fatalf("stored uploader_id = %q, want resolved internal %q", stored.UploaderId, testInternalOwner)
		}
		if !strings.HasPrefix(stored.PublicId, "med_") {
			t.Fatalf("stored public_id = %q, want minted med_ id", stored.PublicId)
		}
		if resp.GetPublicMediaId() != stored.PublicId {
			t.Fatalf("response public_media_id = %q, want stored %q", resp.GetPublicMediaId(), stored.PublicId)
		}
	})

	t.Run("instant", func(t *testing.T) {
		sha := strings.Repeat("b", 64)
		finalKey := finalObjectKey(sha)
		existing := &model.MediaObjects{
			MediaId: 4242, UploaderId: "111000111000111000", Bucket: "agents-im-media",
			ObjectKey: finalKey, OriginalFilename: "first.jpg", ContentType: "image/jpeg",
			SizeBytes: 2048, Purpose: model.MediaPurposeMessageImage, Status: model.MediaStatusReady,
			DigestAlgo: model.MediaDigestAlgoSHA256, PublicId: "med_4242424242424242424242",
		}
		fm := newFakeMediaModel(existing)
		svcCtx := &svc.ServiceContext{
			MediaModel: fm, MediaIDGen: newMediaIDGen(t), Store: newMemStore(),
			Bucket: "agents-im-media", Directory: dir,
		}
		resp, err := NewCreateUploadIntentLogic(ctx, svcCtx).CreateUploadIntent(&media.CreateUploadIntentRequest{
			OwnerUserId: testOwnerPublic,
			Purpose:     purposeMessageImage,
			Filename:    "again.jpg",
			ContentType: "image/jpeg",
			SizeBytes:   2048,
			Sha256:      sha,
		})
		if err != nil {
			t.Fatalf("CreateUploadIntent(instant): %v", err)
		}
		mediaID, _ := strconv.ParseInt(resp.GetMediaId(), 10, 64)
		stored := fm.rows[mediaID]
		if stored == nil || !strings.HasPrefix(stored.PublicId, "med_") {
			t.Fatalf("instant row missing minted public_id: %+v", stored)
		}
		if resp.GetPublicMediaId() != stored.PublicId {
			t.Fatalf("instant response public_media_id = %q, want stored %q", resp.GetPublicMediaId(), stored.PublicId)
		}
	})
}

func TestGetDownloadURLResolvesPublicRefAndFillsPublicMediaID(t *testing.T) {
	row := readyMedia(testInternalMediaID, testInternalOwner, model.MediaPurposeMessageFile, "application/pdf", 2048)
	svcCtx := &svc.ServiceContext{
		MediaModel: newFakeMediaModel(row), Store: newMemStore(), Directory: newFakePublicIDDirectory(),
	}
	resp, err := NewGetDownloadURLLogic(context.Background(), svcCtx).GetDownloadURL(&media.GetDownloadURLRequest{MediaId: testMediaPublic})
	if err != nil {
		t.Fatalf("GetDownloadURL(med_): %v", err)
	}
	if resp.GetDownloadUrl() == "" {
		t.Fatal("expected non-empty download url")
	}
	if resp.GetMediaId() != strconv.FormatInt(testInternalMediaID, 10) {
		t.Fatalf("internal media_id = %q, want legacy decimal (unchanged)", resp.GetMediaId())
	}
	if resp.GetPublicMediaId() != testMediaPublic {
		t.Fatalf("public_media_id = %q, want %q", resp.GetPublicMediaId(), testMediaPublic)
	}
}

func TestGetDownloadURLsResolvesPublicRefs(t *testing.T) {
	row := readyMedia(testInternalMediaID, testInternalOwner, model.MediaPurposeMessageFile, "application/pdf", 2048)
	svcCtx := &svc.ServiceContext{
		MediaModel: newFakeMediaModel(row), Store: newMemStore(), Directory: newFakePublicIDDirectory(),
	}
	resp, err := NewGetDownloadURLsLogic(context.Background(), svcCtx).GetDownloadURLs(&media.GetDownloadURLsRequest{
		MediaIds: []string{testMediaPublic, testUnknownMediaPublic},
	})
	if err != nil {
		t.Fatalf("GetDownloadURLs: %v", err)
	}
	if len(resp.GetUrls()) != 1 {
		t.Fatalf("urls = %d, want 1 (unknown public ref skipped)", len(resp.GetUrls()))
	}
	if resp.GetUrls()[0].GetMediaId() != strconv.FormatInt(testInternalMediaID, 10) ||
		resp.GetUrls()[0].GetPublicMediaId() != testMediaPublic {
		t.Fatalf("unexpected batch url entry: %+v", resp.GetUrls()[0])
	}
}

func TestCompleteUploadResolvesPublicRefsAndFillsPublicFields(t *testing.T) {
	const pendingID int64 = 7003
	owner := testInternalOwner
	sha := sha256Hex64("c")
	pending := pendingTmpRow(t, pendingID, owner, sha, 1024)
	store := newMemStore(objectstorageInfo(t, pending.ObjectKey, sha, 1024))
	dir := newFakePublicIDDirectory()
	// CompleteUpload 用 pendingID=7003，测试 directory 只映射 testInternalMediaID；补一条映射。
	dir.media[testMediaPublic] = publicidpg.Resolved{Internal: formatMediaID(pendingID), Public: testMediaPublic}
	dir.mediaPublic[formatMediaID(pendingID)] = testMediaPublic

	svcCtx := &svc.ServiceContext{MediaModel: newFakeMediaModel(pending), Store: store, Bucket: "agents-im-media", Directory: dir}
	resp, err := NewCompleteUploadLogic(context.Background(), svcCtx).CompleteUpload(&media.CompleteUploadRequest{
		OwnerUserId: testOwnerPublic, MediaId: testMediaPublic,
	})
	if err != nil {
		t.Fatalf("CompleteUpload(public refs): %v", err)
	}
	if resp.GetMedia().GetMediaId() != formatMediaID(pendingID) {
		t.Fatalf("internal media_id = %q, want %q", resp.GetMedia().GetMediaId(), formatMediaID(pendingID))
	}
	if resp.GetMedia().GetPublicMediaId() != testMediaPublic {
		t.Fatalf("public_media_id = %q, want %q", resp.GetMedia().GetPublicMediaId(), testMediaPublic)
	}
	if resp.GetMedia().GetPublicOwnerUserId() != testOwnerPublic {
		t.Fatalf("public_owner_user_id = %q, want %q", resp.GetMedia().GetPublicOwnerUserId(), testOwnerPublic)
	}
}

func TestValidateAvatarMediaAcceptsPublicRefs(t *testing.T) {
	row := readyMediaRow(testInternalMediaID, testInternalOwner, model.MediaPurposeAvatar, "image/jpeg", 1024)
	svcCtx := &svc.ServiceContext{MediaModel: newFakeMediaModel(row), Directory: newFakePublicIDDirectory()}
	if _, err := NewValidateAvatarMediaLogic(context.Background(), svcCtx).ValidateAvatarMedia(&media.ValidateAvatarMediaRequest{
		OwnerUserId: testOwnerPublic, MediaId: testMediaPublic,
	}); err != nil {
		t.Fatalf("ValidateAvatarMedia(public refs): %v", err)
	}
}

func TestValidateMessageMediaAcceptsPublicRefs(t *testing.T) {
	row := readyMediaRow(testInternalMediaID, testInternalOwner, model.MediaPurposeMessageImage, "image/jpeg", 1024)
	svcCtx := &svc.ServiceContext{MediaModel: newFakeMediaModel(row), Directory: newFakePublicIDDirectory()}
	content := `{"mediaId":"` + testMediaPublic + `","width":10,"height":10}`
	if _, err := NewValidateMessageMediaLogic(context.Background(), svcCtx).ValidateMessageMedia(&media.ValidateMessageMediaRequest{
		OwnerUserId: testOwnerPublic, ContentType: "image", Content: content,
	}); err != nil {
		t.Fatalf("ValidateMessageMedia(public refs): %v", err)
	}
}

// objectstorageInfo 构造一个带正确 checksum 的 OSS 对象信息（CompleteUpload 用）。
func objectstorageInfo(t *testing.T, objectKey, sha string, size int64) objectstorage.ObjectInfo {
	t.Helper()
	return objectstorage.ObjectInfo{
		ObjectKey:      objectKey,
		ContentType:    "image/jpeg",
		SizeBytes:      size,
		ChecksumSHA256: checksumB64(t, sha),
	}
}
