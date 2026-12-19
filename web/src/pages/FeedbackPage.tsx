import { useState, type ChangeEvent, type FormEvent } from 'react';
import { CircleHelp, ImagePlus, Lightbulb, MessageSquareWarning, Sparkles, type LucideIcon } from 'lucide-react';
import type { SubmitFeedbackRequest } from '../api/feedback';
import { createMediaApi, type MediaApi } from '../api/media';
import { uploadFileToMedia } from '../utils/mediaTransfer';
import { Button } from '../components/ui/Button';
import { ListCard } from '../components/ui/ListCard';
import { TextField } from '../components/ui/TextField';
import { useI18n } from '../i18n';

type FeedbackPageProps = {
  onSubmitFeedback?: (request: SubmitFeedbackRequest) => Promise<void>;
  mediaApi?: MediaApi;
  uploadFetch?: typeof fetch;
};

type FeedbackDraft = {
  category: string;
  title: string;
  content: string;
  contact: string;
};

type FeedbackCategoryOption = {
  value: string;
  labelKey: string;
  helperKey: string;
  icon: LucideIcon;
};

type UploadedFeedbackAttachment = {
  mediaId: string;
  filename: string;
  sizeBytes: number;
  contentType: string;
};

const feedbackCategories: FeedbackCategoryOption[] = [
  {
    value: 'bug',
    labelKey: 'feedback.category.bug',
    helperKey: 'feedback.category.bugHelper',
    icon: MessageSquareWarning,
  },
  {
    value: 'poor_experience',
    labelKey: 'feedback.category.experience',
    helperKey: 'feedback.category.experienceHelper',
    icon: Sparkles,
  },
  {
    value: 'feature_request',
    labelKey: 'feedback.category.feature',
    helperKey: 'feedback.category.featureHelper',
    icon: Lightbulb,
  },
  {
    value: 'other',
    labelKey: 'feedback.category.other',
    helperKey: 'feedback.category.otherHelper',
    icon: CircleHelp,
  },
];

function defaultFeedbackDraft(): FeedbackDraft {
  return { category: 'bug', title: '', content: '', contact: '' };
}

export function FeedbackPage({ onSubmitFeedback, mediaApi = createMediaApi(), uploadFetch = fetch }: FeedbackPageProps) {
  const { t } = useI18n();
  const [feedbackDraft, setFeedbackDraft] = useState<FeedbackDraft>(() => defaultFeedbackDraft());
  const [feedbackStatus, setFeedbackStatus] = useState('');
  const [feedbackError, setFeedbackError] = useState('');
  const [feedbackSubmitting, setFeedbackSubmitting] = useState(false);
  const [feedbackAttachments, setFeedbackAttachments] = useState<File[]>([]);

  function handleFeedbackAttachmentChange(event: ChangeEvent<HTMLInputElement>) {
    const files = Array.from(event.currentTarget.files ?? []).filter((file) => file.type.startsWith('image/'));
    event.currentTarget.value = '';
    setFeedbackAttachments(files.slice(0, 4));
  }

  async function uploadFeedbackAttachments(): Promise<UploadedFeedbackAttachment[]> {
    const uploaded: UploadedFeedbackAttachment[] = [];
    for (const file of feedbackAttachments) {
      const contentType = file.type || 'application/octet-stream';
      const result = await uploadFileToMedia({
        file,
        purpose: 'message_image',
        mediaApi,
        filename: file.name,
        contentType,
        fetchImpl: uploadFetch,
      });
      uploaded.push({
        mediaId: result.mediaId,
        filename: file.name,
        sizeBytes: file.size,
        contentType,
      });
    }
    return uploaded;
  }

  async function handleFeedbackSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setFeedbackStatus('');
    setFeedbackError('');
    if (!onSubmitFeedback) {
      setFeedbackError(t('feedback.error.unavailable'));
      return;
    }
    setFeedbackSubmitting(true);
    try {
      const uploadedAttachments = await uploadFeedbackAttachments();
      await onSubmitFeedback({
        category: feedbackDraft.category,
        title: feedbackDraft.title.trim(),
        content: feedbackDraft.content.trim(),
        contact: feedbackDraft.contact.trim(),
        pageUrl: window.location.href,
        userAgent: navigator.userAgent,
        clientMeta: {
          attachmentFileNames: feedbackAttachments.map((file) => file.name),
          attachmentCount: feedbackAttachments.length,
          attachmentUploadStatus: uploadedAttachments.length === feedbackAttachments.length ? 'uploaded' : 'none',
          attachments: uploadedAttachments,
        },
      });
      setFeedbackDraft(defaultFeedbackDraft());
      setFeedbackAttachments([]);
      setFeedbackStatus(t('feedback.submit.success'));
    } catch {
      setFeedbackError(t('feedback.submit.failed'));
    } finally {
      setFeedbackSubmitting(false);
    }
  }

  return (
    <div className="page-stack feedback-page">
      <ListCard ariaLabel={t('feedback.form.aria')} className="feedback-card">
        <form className="feedback-form" onSubmit={handleFeedbackSubmit} noValidate>
          <div className="feedback-form-head">
            <span className="feedback-kicker">{t('feedback.kicker')}</span>
            <h2>{t('feedback.category.title')}</h2>
            <p>{t('feedback.category.helper')}</p>
          </div>

          <div className="feedback-category-grid" role="radiogroup" aria-label={t('feedback.category.aria')}>
            {feedbackCategories.map((category) => {
              const Icon = category.icon;
              const selected = feedbackDraft.category === category.value;
              return (
                <label className={`feedback-category-option${selected ? ' is-selected' : ''}`} key={category.value}>
                  <input
                    type="radio"
                    name="feedback-category"
                    value={category.value}
                    checked={selected}
                    onChange={() => setFeedbackDraft((current) => ({ ...current, category: category.value }))}
                  />
                  <span className="feedback-category-icon" aria-hidden="true">
                    <Icon size={18} />
                  </span>
                  <span className="feedback-category-copy">
                    <strong>{t(category.labelKey)}</strong>
                    <small>{t(category.helperKey)}</small>
                  </span>
                </label>
              );
            })}
          </div>

          <TextField
            label={t('feedback.title')}
            value={feedbackDraft.title}
            onChange={(event) => setFeedbackDraft((current) => ({ ...current, title: event.target.value }))}
            fieldClassName="feedback-field"
            placeholder={t('feedback.title.placeholder')}
            required
          />
          <label className="feedback-field feedback-textarea-field">
            <span>{t('feedback.content')}</span>
            <textarea
              aria-label={t('feedback.content')}
              value={feedbackDraft.content}
              onChange={(event) => setFeedbackDraft((current) => ({ ...current, content: event.target.value }))}
              placeholder={t('feedback.content.placeholder')}
              rows={5}
              required
            />
            <small>{t('feedback.content.helper')}</small>
          </label>
          <TextField
            label={t('feedback.contact')}
            value={feedbackDraft.contact}
            onChange={(event) => setFeedbackDraft((current) => ({ ...current, contact: event.target.value }))}
            fieldClassName="feedback-field"
            placeholder={t('feedback.contact.placeholder')}
          />

          <label className="feedback-attachment-picker">
            <span className="feedback-attachment-icon" aria-hidden="true">
              <ImagePlus size={20} />
            </span>
            <span>
              <strong>{t('feedback.attach')}</strong>
              <small>{t('feedback.attach.helper')}</small>
            </span>
            <input
              className="sr-only"
              type="file"
              accept="image/jpeg,image/png,image/webp"
              multiple
              aria-label={t('feedback.attach')}
              onChange={handleFeedbackAttachmentChange}
            />
          </label>

          {feedbackAttachments.length > 0 ? (
            <ul className="feedback-attachment-list" aria-label={t('feedback.attachments.aria')}>
              {feedbackAttachments.map((file) => (
                <li key={`${file.name}-${file.size}`}>{file.name}</li>
              ))}
            </ul>
          ) : null}

          {feedbackError ? (
            <p className="form-error" role="alert">
              {feedbackError}
            </p>
          ) : null}
          {feedbackStatus ? (
            <p className="profile-avatar-status" role="status">
              {feedbackStatus}
            </p>
          ) : null}
          <div className="profile-form-actions feedback-actions">
            <Button type="submit" className="primary-button" disabled={feedbackSubmitting}>
              {feedbackSubmitting ? '提交中' : '提交反馈'}
            </Button>
          </div>
        </form>
      </ListCard>
    </div>
  );
}
