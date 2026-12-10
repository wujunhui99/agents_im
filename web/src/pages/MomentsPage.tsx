import { Heart, ImagePlus, MessageCircle, Send, Trash2, X } from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';

import type { MediaApi } from '../api/media';
import type { ListMomentsData, Moment, MomentsApi, MomentVisibility } from '../api/moments';
import type { UserProfile } from '../api/user';
import { Avatar } from '../components/ui/Avatar';
import { Button } from '../components/ui/Button';
import { Card } from '../components/ui/Card';
import { EmptyState, ErrorState } from '../components/ui/ErrorState';
import { CardSkeleton } from '../components/ui/Skeleton';
import { SelectField } from '../components/ui/SelectField';
import { useI18n } from '../i18n';
import { uploadFileToMedia } from '../utils/mediaTransfer';

/** 产品名「朋友动态」；代码内部名 moments。 */

const MAX_IMAGES = 9;
const MAX_IMAGE_BYTES = 15 * 1024 * 1024;

type ComposerImage = {
  mediaId: string;
  previewUrl: string;
};

export type MomentsPageProps = {
  currentUser: UserProfile;
  momentsApi: MomentsApi;
  mediaApi: MediaApi;
};

type FeedState = 'loading' | 'ready' | 'error';

export function MomentsPage({ currentUser, momentsApi, mediaApi }: MomentsPageProps) {
  const { t, formatDate, translateError } = useI18n();
  const [feed, setFeed] = useState<Moment[]>([]);
  const [nextCursor, setNextCursor] = useState('');
  const [hasMore, setHasMore] = useState(false);
  const [feedNonce, setFeedNonce] = useState(0);
  const [feedState, setFeedState] = useState<FeedState>('loading');
  const [feedError, setFeedError] = useState('');
  const [loadingMore, setLoadingMore] = useState(false);

  const [content, setContent] = useState('');
  const [visibility, setVisibility] = useState<MomentVisibility>('friends');
  const [images, setImages] = useState<ComposerImage[]>([]);
  const [uploading, setUploading] = useState(false);
  const [composerError, setComposerError] = useState('');
  const [publishing, setPublishing] = useState(false);
  const [composerStatus, setComposerStatus] = useState('');
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const [busyLikeIds, setBusyLikeIds] = useState<Set<string>>(() => new Set());
  const [commentDrafts, setCommentDrafts] = useState<Record<string, string>>({});
  const [busyCommentIds, setBusyCommentIds] = useState<Set<string>>(() => new Set());
  const [actionError, setActionError] = useState('');
  const [previewUrl, setPreviewUrl] = useState<string | null>(null);
  const imagesRef = useRef<ComposerImage[]>([]);
  imagesRef.current = images;

  const currentDisplayName = currentUser.display_name || currentUser.name || currentUser.user_id;

  // 「已发布」提示 3 秒后自动消失，避免停留在一个过期的操作反馈上。
  useEffect(() => {
    if (!composerStatus) {
      return;
    }
    const timer = window.setTimeout(() => setComposerStatus(''), 3000);
    return () => window.clearTimeout(timer);
  }, [composerStatus]);

  useEffect(() => {
    let cancelled = false;
    setFeedState('loading');
    setFeedError('');
    momentsApi
      .listMoments({ limit: 20 })
      .then((data) => {
        if (cancelled) {
          return;
        }
        applyFeedPage(data, true);
        setFeedState('ready');
      })
      .catch((error: unknown) => {
        if (cancelled) {
          return;
        }
        setFeedError(translateError(error, 'moments.feed.loadFailed'));
        setFeedState('error');
      });
    return () => {
      cancelled = true;
    };
    // applyFeedPage 只依赖 setState，重新拉取由 momentsApi 身份变化触发。
  }, [momentsApi, feedNonce, translateError]);

  // 释放本地预览 URL，避免长时间停留在动态页时泄漏 object URL。
  useEffect(() => {
    return () => {
      imagesRef.current.forEach((image) => URL.revokeObjectURL(image.previewUrl));
    };
  }, []);

  function applyFeedPage(data: ListMomentsData, replace: boolean) {
    setFeed((current) => (replace ? data.moments : mergeMoments(current, data.moments)));
    setNextCursor(data.next_cursor);
    setHasMore(data.has_more);
  }

  async function loadMore() {
    if (loadingMore || !hasMore) {
      return;
    }
    setLoadingMore(true);
    setActionError('');
    try {
      const data = await momentsApi.listMoments({ cursor: nextCursor, limit: 20 });
      applyFeedPage(data, false);
    } catch (error) {
      setActionError(translateError(error, 'moments.feed.loadMoreFailed'));
    } finally {
      setLoadingMore(false);
    }
  }

  async function handleFiles(selected: FileList | null) {
    if (!selected || selected.length === 0) {
      return;
    }
    setComposerError('');
    const files = Array.from(selected);
    const remaining = MAX_IMAGES - images.length;
    if (remaining <= 0) {
      setComposerError(t('moments.compose.maxImages', { count: MAX_IMAGES }));
      return;
    }
    const accepted = files.slice(0, remaining);
    if (files.length > remaining) {
      setComposerError(t('moments.compose.maxImages', { count: MAX_IMAGES }));
    }
    const oversized = accepted.find((file) => file.size > MAX_IMAGE_BYTES);
    if (oversized) {
      setComposerError(t('moments.compose.imageTooLarge'));
      return;
    }
    setUploading(true);
    try {
      for (const file of accepted) {
        setComposerStatus(t('moments.compose.uploading', { name: file.name }));
        const uploaded = await uploadFileToMedia({ file, purpose: 'message_image', mediaApi });
        const previewUrl = URL.createObjectURL(file);
        setImages((current) => [...current, { mediaId: uploaded.mediaId, previewUrl }]);
      }
      setComposerStatus('');
    } catch (error) {
      setComposerError(translateError(error, 'moments.compose.uploadFailed'));
      setComposerStatus('');
    } finally {
      setUploading(false);
      if (fileInputRef.current) {
        fileInputRef.current.value = '';
      }
    }
  }

  function removeImage(mediaId: string) {
    setImages((current) => {
      const target = current.find((image) => image.mediaId === mediaId);
      if (target) {
        URL.revokeObjectURL(target.previewUrl);
      }
      return current.filter((image) => image.mediaId !== mediaId);
    });
  }

  async function publish() {
    const trimmed = content.trim();
    if (trimmed === '' && images.length === 0) {
      setComposerError(t('moments.compose.empty'));
      return;
    }
    setPublishing(true);
    setComposerError('');
    try {
      const result = await momentsApi.createMoment({
        content: trimmed,
        visibility,
        media_ids: images.map((image) => image.mediaId),
      });
      setFeed((current) => mergeMoments([result.moment], current));
      images.forEach((image) => URL.revokeObjectURL(image.previewUrl));
      setImages([]);
      setContent('');
      setVisibility('friends');
      setComposerStatus(t('moments.compose.published'));
    } catch (error) {
      setComposerError(translateError(error, 'moments.compose.publishFailed'));
    } finally {
      setPublishing(false);
    }
  }

  async function toggleLike(moment: Moment) {
    if (busyLikeIds.has(moment.moment_id)) {
      return;
    }
    setActionError('');
    setBusyLikeIds((current) => new Set(current).add(moment.moment_id));
    // 乐观更新：先改 UI，失败再回滚。
    const optimisticLiked = !moment.liked;
    updateMoment(moment.moment_id, (current) => ({
      ...current,
      liked: optimisticLiked,
      like_count: Math.max(0, current.like_count + (optimisticLiked ? 1 : -1)),
    }));
    try {
      const result = optimisticLiked
        ? await momentsApi.likeMoment(moment.moment_id)
        : await momentsApi.unlikeMoment(moment.moment_id);
      updateMoment(moment.moment_id, (current) => ({ ...current, liked: result.liked, like_count: result.like_count }));
    } catch (error) {
      updateMoment(moment.moment_id, (current) => ({ ...current, liked: moment.liked, like_count: moment.like_count }));
      setActionError(translateError(error, 'moments.action.failed'));
    } finally {
      setBusyLikeIds((current) => {
        const next = new Set(current);
        next.delete(moment.moment_id);
        return next;
      });
    }
  }

  async function submitComment(moment: Moment) {
    const draft = (commentDrafts[moment.moment_id] ?? '').trim();
    if (draft === '' || busyCommentIds.has(moment.moment_id)) {
      return;
    }
    setActionError('');
    setBusyCommentIds((current) => new Set(current).add(moment.moment_id));
    try {
      const result = await momentsApi.createComment(moment.moment_id, draft);
      updateMoment(moment.moment_id, (current) => ({
        ...current,
        comment_count: result.comment_count,
        comments: [...current.comments, result.comment],
      }));
      setCommentDrafts((current) => ({ ...current, [moment.moment_id]: '' }));
    } catch (error) {
      setActionError(translateError(error, 'moments.action.failed'));
    } finally {
      setBusyCommentIds((current) => {
        const next = new Set(current);
        next.delete(moment.moment_id);
        return next;
      });
    }
  }

  async function deleteMoment(moment: Moment) {
    if (!window.confirm(t('moments.delete.confirm'))) {
      return;
    }
    setActionError('');
    try {
      await momentsApi.deleteMoment(moment.moment_id);
      setFeed((current) => current.filter((item) => item.moment_id !== moment.moment_id));
    } catch (error) {
      setActionError(translateError(error, 'moments.action.failed'));
    }
  }

  function updateMoment(momentId: string, updater: (moment: Moment) => Moment) {
    setFeed((current) => current.map((item) => (item.moment_id === momentId ? updater(item) : item)));
  }

  const visibilityOptions = useMemo(
    () => [
      { value: 'public' as MomentVisibility, label: t('moments.visibility.public') },
      { value: 'friends' as MomentVisibility, label: t('moments.visibility.friends') },
      { value: 'private' as MomentVisibility, label: t('moments.visibility.private') },
    ],
    [t],
  );

  const canPublish = !publishing && !uploading && (content.trim() !== '' || images.length > 0);

  return (
    <div className="page-stack moments-page" aria-label={t('moments.page.aria')}>
      <section className="moments-header" aria-label={t('moments.header.aria')}>
        <Avatar
          label={initialOf(currentDisplayName)}
          color="green"
          size="large"
          src={currentUser.avatar_url}
          alt={t('common.avatarAlt', { name: currentDisplayName })}
        />
        <div className="moments-header-copy">
          <h2>{currentDisplayName}</h2>
          <p>{t('moments.header.subtitle')}</p>
        </div>
      </section>

      <Card variant="surface" className="moments-composer">
        <label className="sr-only" htmlFor="moments-composer-input">
          {t('moments.compose.placeholder')}
        </label>
        <textarea
          id="moments-composer-input"
          className="moments-composer-input"
          placeholder={t('moments.compose.placeholder')}
          value={content}
          rows={3}
          maxLength={2000}
          onChange={(event) => {
            setContent(event.target.value);
            setComposerStatus('');
          }}
          disabled={publishing}
        />

        {images.length > 0 ? (
          <ul className="moments-compose-previews" aria-label={t('moments.compose.previewsAria')}>
            {images.map((image) => (
              <li key={image.mediaId} className="moments-compose-preview">
                <img src={image.previewUrl} alt={t('moments.compose.previewAlt')} />
                <Button
                  type="button"
                  variant="icon"
                  size="small"
                  className="moments-preview-remove"
                  aria-label={t('moments.compose.removeImage')}
                  onClick={() => removeImage(image.mediaId)}
                >
                  <X size={14} />
                </Button>
              </li>
            ))}
          </ul>
        ) : null}

        <div className="moments-composer-toolbar">
          <div className="moments-composer-tools">
            <input
              ref={fileInputRef}
              className="sr-only"
              type="file"
              accept="image/*"
              multiple
              aria-label={t('moments.compose.chooseImages')}
              onChange={(event) => void handleFiles(event.target.files)}
            />
            <Button
              type="button"
              variant="text"
              size="small"
              className="moments-tool-button"
              onClick={() => fileInputRef.current?.click()}
              disabled={uploading || publishing || images.length >= MAX_IMAGES}
            >
              <ImagePlus size={17} />
              <span>{t('moments.compose.addImages')}</span>
            </Button>
            <SelectField
              label={t('moments.compose.visibilityLabel')}
              hideLabel
              className="moments-visibility-select"
              value={visibility}
              disabled={publishing}
              onChange={(event) => setVisibility(event.target.value as MomentVisibility)}
            >
              {visibilityOptions.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </SelectField>
          </div>
          <Button type="button" variant="filled" size="small" onClick={() => void publish()} disabled={!canPublish}>
            {publishing ? t('moments.compose.publishing') : t('moments.compose.publish')}
          </Button>
        </div>

        {composerStatus ? (
          <p className="moments-status" role="status">
            {composerStatus}
          </p>
        ) : null}
        {composerError ? (
          <p className="form-error" role="alert">
            {composerError}
          </p>
        ) : null}
      </Card>

      {actionError ? (
        <p className="form-error" role="alert">
          {actionError}
        </p>
      ) : null}

      {feedState === 'loading' ? (
        <div className="moments-skeleton" role="status" aria-label={t('moments.feed.loading')}>
          <CardSkeleton lines={3} />
          <CardSkeleton lines={2} />
        </div>
      ) : null}
      {feedState === 'error' ? (
        <ErrorState
          title={t('moments.feed.loadFailed')}
          description={feedError}
          retryLabel={t('common.action.retry')}
          onRetry={() => setFeedNonce((value) => value + 1)}
        />
      ) : null}
      {feedState === 'ready' && feed.length === 0 ? (
        <EmptyState title={t('moments.feed.empty')} />
      ) : null}

      <div className="moments-feed">
        {feed.map((moment) => {
          const authorName = moment.author.display_name || moment.author.name || moment.author.user_id;
          const busyLike = busyLikeIds.has(moment.moment_id);
          const busyComment = busyCommentIds.has(moment.moment_id);
          return (
            <Card key={moment.moment_id} variant="surface" className="moments-card" aria-label={t('moments.card.aria', { name: authorName })}>
              <header className="moments-card-header">
                <Avatar
                  label={initialOf(authorName)}
                  color="blue"
                  src={moment.author.avatar_url}
                  alt={t('common.avatarAlt', { name: authorName })}
                />
                <div className="moments-card-meta">
                  <p className="moments-author">{authorName}</p>
                  <p className="moments-time">
                    <time dateTime={moment.created_at}>{formatMomentTime(moment.created_at, formatDate)}</time>
                    <span className={`moments-visibility moments-visibility-${moment.visibility}`}>
                      {t(`moments.visibility.${moment.visibility}`)}
                    </span>
                  </p>
                </div>
                {moment.can_delete ? (
                  <Button
                    type="button"
                    variant="icon"
                    size="small"
                    className="moments-delete"
                    aria-label={t('moments.delete.aria')}
                    onClick={() => void deleteMoment(moment)}
                  >
                    <Trash2 size={16} />
                  </Button>
                ) : null}
              </header>

              {moment.content ? <p className="moments-content">{moment.content}</p> : null}

              {moment.images.length > 0 ? (
                <div className={`moments-image-grid moments-image-grid-${gridClassFor(moment.images.length)}`}>
                  {moment.images.map((image, index) => (
                    <button
                      key={image.media_id}
                      type="button"
                      className="moments-image-cell"
                      aria-label={t('moments.image.open', { index: index + 1 })}
                      onClick={() => setPreviewUrl(image.url)}
                    >
                      {image.url ? (
                        <img src={image.url} alt={t('moments.image.alt', { index: index + 1 })} loading="lazy" />
                      ) : (
                        <span className="moments-image-fallback">{t('moments.image.unavailable')}</span>
                      )}
                    </button>
                  ))}
                </div>
              ) : null}

              <div className="moments-actions">
                <Button
                  type="button"
                  variant="text"
                  size="small"
                  className={`moments-action${moment.liked ? ' is-active' : ''}`}
                  aria-pressed={moment.liked}
                  aria-label={moment.liked ? t('moments.action.unlike') : t('moments.action.like')}
                  disabled={busyLike}
                  onClick={() => void toggleLike(moment)}
                >
                  <Heart size={17} fill={moment.liked ? 'currentColor' : 'none'} />
                  <span>{moment.like_count > 0 ? formatCount(moment.like_count) : t('moments.action.like')}</span>
                </Button>
                <span className="moments-action moments-action-static">
                  <MessageCircle size={17} />
                  <span>{moment.comment_count > 0 ? formatCount(moment.comment_count) : t('moments.action.comment')}</span>
                </span>
              </div>

              {moment.comments.length > 0 ? (
                <ul className="moments-comments" aria-label={t('moments.comments.aria')}>
                  {moment.comments.map((comment) => {
                    const commentAuthor = comment.author.display_name || comment.author.name || comment.author.user_id;
                    return (
                      <li key={comment.comment_id} className="moments-comment">
                        <span className="moments-comment-author">{commentAuthor}</span>
                        <span className="moments-comment-content">{comment.content}</span>
                      </li>
                    );
                  })}
                </ul>
              ) : null}

              <div className="moments-comment-form">
                <input
                  className="moments-comment-input"
                  type="text"
                  maxLength={500}
                  value={commentDrafts[moment.moment_id] ?? ''}
                  placeholder={t('moments.comment.placeholder')}
                  aria-label={t('moments.comment.aria', { name: authorName })}
                  onChange={(event) =>
                    setCommentDrafts((current) => ({ ...current, [moment.moment_id]: event.target.value }))
                  }
                  onKeyDown={(event) => {
                    if (event.key === 'Enter') {
                      event.preventDefault();
                      void submitComment(moment);
                    }
                  }}
                  disabled={busyComment}
                />
                <Button
                  type="button"
                  variant="icon"
                  size="small"
                  className="moments-comment-send"
                  aria-label={t('moments.comment.send')}
                  disabled={busyComment || (commentDrafts[moment.moment_id] ?? '').trim() === ''}
                  onClick={() => void submitComment(moment)}
                >
                  <Send size={16} />
                </Button>
              </div>
            </Card>
          );
        })}
      </div>

      {feedState === 'ready' && hasMore ? (
        <div className="moments-load-more">
          <Button type="button" variant="tonal" className="compact-command" disabled={loadingMore} onClick={() => void loadMore()}>
            {loadingMore ? t('moments.feed.loadingMore') : t('moments.feed.loadMore')}
          </Button>
        </div>
      ) : null}

      {previewUrl ? (
        <div
          className="moments-preview-overlay"
          role="dialog"
          aria-modal="true"
          aria-label={t('moments.image.previewAria')}
          onClick={() => setPreviewUrl(null)}
        >
          <img src={previewUrl} alt={t('moments.image.previewAria')} onClick={(event) => event.stopPropagation()} />
          <Button
            type="button"
            variant="icon"
            className="moments-preview-close"
            aria-label={t('moments.image.close')}
            onClick={() => setPreviewUrl(null)}
          >
            <X size={20} />
          </Button>
        </div>
      ) : null}
    </div>
  );
}

function mergeMoments(primary: Moment[], secondary: Moment[]): Moment[] {
  const seen = new Set<string>();
  const merged: Moment[] = [];
  for (const moment of [...primary, ...secondary]) {
    if (seen.has(moment.moment_id)) {
      continue;
    }
    seen.add(moment.moment_id);
    merged.push(moment);
  }
  return merged;
}

function gridClassFor(count: number): string {
  if (count === 1) {
    return 'single';
  }
  if (count === 2) {
    return 'two';
  }
  if (count === 4) {
    return 'four';
  }
  return 'nine';
}

function initialOf(name: string): string {
  return name.trim().slice(0, 1).toUpperCase() || '?';
}

function formatCount(value: number): string {
  return value > 99 ? '99+' : String(value);
}

function formatMomentTime(value: string, formatDate: ReturnType<typeof useI18n>['formatDate']): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return value;
  }
  return formatDate(date, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

export default MomentsPage;
