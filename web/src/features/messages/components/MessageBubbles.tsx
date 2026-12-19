import { Download, FileText, Image as ImageIcon, RefreshCw } from 'lucide-react';
import { useEffect, useMemo, useState, type ReactNode } from 'react';
import type { GetMediaDownloadURLOptions, MediaApi } from '../../../api/media';
import { Button } from '../../../components/ui/Button';
import { Modal } from '../../../components/ui/Modal';
import { useI18n } from '../../../i18n';
import type { ChatMessage } from '../../../models/messages';
import type { MediaDownloadHandler } from '../types';
import {
  fileDisplayLabel,
  fileMessageFilename,
  fileMessageMetadata,
  imageDisplayLabel,
  imageMessageFilename,
  parseFileMessagePayload,
  parseImageMessagePayload,
} from '../utils/mediaUtils';

function mediaDownloadOptions(serverMsgId?: string): GetMediaDownloadURLOptions | undefined {
  const msgId = serverMsgId?.trim();
  return msgId ? { msgId } : undefined;
}

// freshMediaUrl 返回服务端随消息下发的短 TTL presigned URL（属主域签发，客户端直连对象存储）。
// 留 30s 余量，避免拿到即将过期的地址；没有或过期则回退到 download-url 端点。
function freshMediaUrl(message: ChatMessage): string | undefined {
  const url = message.mediaUrl?.trim();
  if (!url) return undefined;
  const expiresAt = message.mediaUrlExpiresAt ?? 0;
  if (expiresAt > 0 && expiresAt - Date.now() < 30_000) return undefined;
  return url;
}

export function FileMessageBubble({
  message,
  mediaApi,
  downloadMedia,
  onStatus,
  metadata,
}: {
  message: ChatMessage;
  mediaApi: MediaApi;
  downloadMedia: MediaDownloadHandler;
  onStatus: (status: string) => void;
  metadata: ReactNode;
}) {
  const { t } = useI18n();
  const payload = useMemo(() => parseFileMessagePayload(message.content), [message.content]);
  const mediaId = payload.mediaId;
  const filename = fileMessageFilename(payload);
  const label = fileDisplayLabel(payload);
  const fileMeta = fileMessageMetadata(payload);
  const [downloadError, setDownloadError] = useState('');
  const [downloading, setDownloading] = useState(false);

  async function handleDownload() {
    if (!mediaId) {
      const msg = t('messages.media.missingFile');
      setDownloadError(msg);
      onStatus(msg);
      return;
    }
    setDownloading(true);
    setDownloadError('');
    const cached = freshMediaUrl(message);
    if (cached) {
      downloadMedia(cached, filename);
      onStatus(t('messages.media.fileDownloadReady'));
      setDownloading(false);
      return;
    }
    try {
      const result = await mediaApi.getDownloadURL(mediaId, mediaDownloadOptions(message.serverMsgId));
      downloadMedia(result.downloadUrl, filename);
      onStatus(t('messages.media.fileDownloadReady'));
    } catch {
      const msg = t('messages.media.fileDownloadFailed');
      setDownloadError(msg);
      onStatus(msg);
    } finally {
      setDownloading(false);
    }
  }

  return (
    <div className={`file-message-card file-message-card-${message.direction}`}>
      <div className="file-message-content">
        <span className="file-message-icon" aria-hidden="true"><FileText size={22} /></span>
        <span className="file-message-main">
          <span className="file-message-title">{label}</span>
          {fileMeta ? <span className="file-message-metadata">{fileMeta}</span> : null}
        </span>
        <span className="file-message-actions">
          <Button
            variant="icon"
            size="small"
            className="file-download-button"
            type="button"
            aria-label={t('messages.media.downloadAria', { name: label })}
            onClick={handleDownload}
            disabled={downloading}
          >
            <Download size={16} />
          </Button>
          <span className="file-message-status">{metadata}</span>
        </span>
      </div>
      {downloadError ? <p className="file-message-error" role="alert">{downloadError}</p> : null}
    </div>
  );
}

export function ImageMessageBubble({
  message,
  mediaApi,
  downloadMedia,
  onStatus,
  metadata,
}: {
  message: ChatMessage;
  mediaApi: MediaApi;
  downloadMedia: MediaDownloadHandler;
  onStatus: (status: string) => void;
  metadata: ReactNode;
}) {
  const { t } = useI18n();
  const payload = useMemo(() => parseImageMessagePayload(message.content), [message.content]);
  const mediaId = payload.mediaId;
  const serverMsgId = message.serverMsgId;
  const filename = imageMessageFilename(payload);
  const label = imageDisplayLabel(payload);
  const [imageUrl, setImageUrl] = useState('');
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [downloadError, setDownloadError] = useState('');
  const [downloading, setDownloading] = useState(false);
  const [previewOpen, setPreviewOpen] = useState(false);

  useEffect(() => {
    let cancelled = false;
    if (!mediaId) {
      setImageUrl('');
      setLoadError(t('messages.media.imageMissing'));
      return () => { cancelled = true; };
    }
    const cached = freshMediaUrl(message);
    if (cached) {
      setImageUrl(cached);
      setLoading(false);
      setLoadError('');
      return () => { cancelled = true; };
    }
    setLoading(true);
    setLoadError('');
    mediaApi
      .getDownloadURL(mediaId, mediaDownloadOptions(serverMsgId))
      .then((result) => { if (!cancelled) setImageUrl(result.downloadUrl); })
      .catch(() => {
        if (!cancelled) {
          const msg = t('messages.media.imageLoadFailed');
          setLoadError(msg);
          onStatus(msg);
        }
      })
      .finally(() => { if (!cancelled) setLoading(false); });
    return () => { cancelled = true; };
  }, [mediaApi, mediaId, message.mediaUrl, message.mediaUrlExpiresAt, onStatus, serverMsgId, t]);

  async function retryLoad() {
    if (!mediaId || loading) return;
    setLoading(true);
    setLoadError('');
    try {
      const result = await mediaApi.getDownloadURL(mediaId, mediaDownloadOptions(serverMsgId));
      setImageUrl(result.downloadUrl);
    } catch {
      const msg = t('messages.media.imageLoadFailed');
      setLoadError(msg);
      onStatus(msg);
    } finally {
      setLoading(false);
    }
  }

  async function handleDownload() {
    if (!mediaId) {
      const msg = t('messages.media.imageMissing');
      setDownloadError(msg);
      onStatus(msg);
      return;
    }
    setDownloading(true);
    setDownloadError('');
    try {
      const result = await mediaApi.getDownloadURL(mediaId, mediaDownloadOptions(serverMsgId));
      downloadMedia(result.downloadUrl, filename);
      onStatus(t('messages.media.imageDownloadReady'));
    } catch {
      const msg = t('messages.media.imageDownloadFailed');
      setDownloadError(msg);
      onStatus(msg);
    } finally {
      setDownloading(false);
    }
  }

  return (
    <>
      <div className={`image-message-card image-message-card-${message.direction}`}>
        <div className="image-message-frame">
          {imageUrl ? (
            <button className="image-preview-button" type="button" aria-label={t('messages.media.previewAria', { name: label })} onClick={() => setPreviewOpen(true)}>
              <img src={imageUrl} alt={label} />
            </button>
          ) : (
            <button
              className="image-preview-button image-preview-placeholder"
              type="button"
              aria-label={loadError ? t('messages.media.reloadAria', { name: label }) : label}
              onClick={retryLoad}
              disabled={!mediaId || loading}
            >
              <ImageIcon size={22} />
              <span>{loading ? t('messages.media.loadingImage') : loadError || t('messages.media.imageMissing')}</span>
              {loadError ? <RefreshCw size={14} /> : null}
            </button>
          )}
        </div>
        <div className="image-message-actions">
          <span className="image-message-filename">{filename}</span>
          <Button
            variant="icon"
            size="small"
            className="image-download-button"
            type="button"
            aria-label={t('messages.media.downloadAria', { name: label })}
            onClick={handleDownload}
            disabled={downloading}
          >
            <Download size={16} />
          </Button>
          <span className="image-message-status">{metadata}</span>
        </div>
        {downloadError ? <p className="image-message-error" role="alert">{downloadError}</p> : null}
      </div>
      {previewOpen ? (
        <ImagePreviewDialog
          imageUrl={imageUrl}
          label={label}
          filename={filename}
          onClose={() => setPreviewOpen(false)}
          onDownload={handleDownload}
          downloading={downloading}
          error={downloadError || loadError}
        />
      ) : null}
    </>
  );
}

function ImagePreviewDialog({
  imageUrl,
  label,
  filename,
  onClose,
  onDownload,
  downloading,
  error,
}: {
  imageUrl: string;
  label: string;
  filename: string;
  onClose: () => void;
  onDownload: () => void;
  downloading: boolean;
  error: string;
}) {
  const { t } = useI18n();
  return (
    <Modal
      open
      title={t('messages.media.imagePreview')}
      closeLabel={t('messages.media.closePreview')}
      onClose={onClose}
      className="image-preview-dialog"
      footer={
        <Button variant="tonal" onClick={onDownload} loading={downloading}>
          <Download size={18} aria-hidden="true" />
          <span>{t('messages.media.downloadAria', { name: label })}</span>
        </Button>
      }
    >
      <div className="image-preview-toolbar">
        <span>{filename}</span>
      </div>
      <div className="image-preview-content">
        {imageUrl ? (
          <img src={imageUrl} alt={t('messages.media.previewAlt', { name: label })} />
        ) : (
          <p>{error || t('messages.media.imageLoading')}</p>
        )}
      </div>
      {error ? (
        <p className="image-preview-error" role="alert">
          {error}
        </p>
      ) : null}
    </Modal>
  );
}
