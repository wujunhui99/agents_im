import { ChangeEvent, FormEvent, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { CreditCard, Laptop, Mail, MessageSquareWarning, Settings, ShieldCheck } from 'lucide-react';
import type { UserProfile, UserProfilePatch } from '../api/user';
import { createApiClient } from '../api/client';
import { createCreditApi, type CreditApi } from '../api/credit';
import type { MyAgentsApi } from '../api/myAgents';
import type { AgentApprovalsApi } from '../api/agentApprovals';
import { prefetchCredit } from '../features/credit/creditSnapshot';
import type { CreditTopUpSelection } from '../features/credit/creditPlans';
import { readStoredSession } from '../auth/session';
import { ActionRow } from '../components/ui/ActionRow';
import { Avatar } from '../components/ui/Avatar';
import { Button } from '../components/ui/Button';
import { Card } from '../components/ui/Card';
import { CreditTopUpCard } from '../components/CreditTopUpCard';
import { MyAgentsCard } from '../components/MyAgentsCard';
import { AgentFriendApprovalsCard } from '../components/AgentFriendApprovalsCard';
import { PasskeySecurityItem } from '../components/PasskeySecurityItem';
import { ListCard } from '../components/ui/ListCard';
import { RegionSelect } from '../components/RegionSelect';
import { SelectField } from '../components/ui/SelectField';
import { TextField } from '../components/ui/TextField';
import { useI18n, type TranslationKey } from '../i18n';
import { useMediaQuery } from '../utils/useMediaQuery';
import {
  formatBirthDateForDisplay,
  formatBirthDateInput,
  normalizeBirthDateText,
  validateBirthDate,
  type BirthDateErrorReason,
} from '../utils/birthDate';
import { avatarText, firstNonEmpty, normalizeGender, profileDisplayName, type ProfileGender } from '../utils/profileDisplay';
import { normalizeRegionValue, regionDisplayName } from '../utils/regionOptions';

type ProfileDraft = {
  display_name: string;
  gender: ProfileGender;
  birth_date: string;
  region: string;
};

const GENDER_OPTIONS: ReadonlyArray<{ value: ProfileGender; labelKey: string }> = [
  { value: 'male', labelKey: 'me.gender.male' },
  { value: 'female', labelKey: 'me.gender.female' },
  { value: 'unknown', labelKey: 'me.gender.unknown' },
];

const BIRTH_DATE_ERROR_KEYS: Record<BirthDateErrorReason, TranslationKey> = {
  format: 'me.birthDate.invalidFormat',
  invalidDate: 'me.birthDate.invalidDate',
  future: 'me.birthDate.future',
};

const BIRTH_DATE_ERROR_ID = 'me-birth-date-error';

type MePageProps = {
  profile: UserProfile;
  onUpdateProfile: (patch: UserProfilePatch) => Promise<void>;
  onUploadAvatar: (file: File) => Promise<UserProfile>;
  onAvatarUpdated?: (profile: UserProfile) => void;
  onOpenFeedback?: () => void;
  /** 打开 Credit 明细页（`/me/credit`）；未传时仅展示余额与充值入口。 */
  onOpenCredit?: () => void;
  /** 打开订阅与套餐页（`/me/subscription`）。 */
  onOpenSubscription?: () => void;
  /** App 注入带 JWT 的 client；独立渲染（测试）时回退到本地 session。 */
  creditApi?: CreditApi;
  /** 我的 Agents（归属身份 + 免费配额）；测试可注入 fake。 */
  myAgentsApi?: MyAgentsApi;
  /** 跨所有者 Agent 好友审批；测试可注入 fake。 */
  agentApprovalsApi?: AgentApprovalsApi;
  /** 充值入口：具体支付链路由 App 注入（当前为 Pancake hosted checkout）。 */
  onTopUp?: (selection: CreditTopUpSelection) => void;
  topUpBusy?: boolean;
  topUpError?: string;
  /** 退出登录按钮随页面一起滚动，避免固定在列表下方遮住「收藏/设置」。 */
  onLogout?: () => void;
};

export function MePage({
  profile,
  onUpdateProfile,
  onUploadAvatar,
  onAvatarUpdated,
  onOpenFeedback,
  onOpenCredit,
  onOpenSubscription,
  creditApi,
  myAgentsApi,
  agentApprovalsApi,
  onTopUp,
  topUpBusy,
  topUpError,
  onLogout,
}: MePageProps) {
  const { locale, t, translateError } = useI18n();
  const [isEditing, setIsEditing] = useState(false);
  const [draft, setDraft] = useState<ProfileDraft>(() => createDraft(profile));
  const [isSaving, setIsSaving] = useState(false);
  const [error, setError] = useState('');
  const [birthDateError, setBirthDateError] = useState('');
  const [avatarStatus, setAvatarStatus] = useState('');
  const [isUploadingAvatar, setIsUploadingAvatar] = useState(false);
  const [avatarURL, setAvatarURL] = useState(profile.avatar_url ?? '');
  const [birthDateRevision, setBirthDateRevision] = useState(0);
  const birthDateInputRef = useRef<HTMLInputElement | null>(null);
  const pendingBirthDateCaret = useRef<number | null>(null);
  // 「更多」默认展开，但标题与展开/收起按钮始终可见：
  // 桌面 577px 高时收藏/设置落在首屏外，也有明确的展开入口而不是凭空截断。
  const [moreOpen, setMoreOpen] = useState(true);
  const useNativeDateInput = useMediaQuery('(max-width: 767px)');
  const visibleProfile = { ...profile, avatar_url: avatarURL };
  // OAuth 首登会把 provider 头像 URL 写入 avatar_url，但 avatar_media_id 仍为空：
  // 用户并未在站内设置头像，加载失败时应静默回退默认头像，不提示“头像加载失败”。
  const hasConfiguredAvatar = Boolean(profile.avatar_media_id?.trim());
  const fallbackCreditApi = useMemo(
    () => createCreditApi(createApiClient({ getToken: () => readStoredSession()?.token })),
    [],
  );
  const effectiveCreditApi = creditApi ?? fallbackCreditApi;

  useEffect(() => {
    setDraft(createDraft(profile));
  }, [profile]);

  useEffect(() => {
    setAvatarURL(profile.avatar_url ?? '');
  }, [profile.avatar_url]);

  async function handleAvatarChange(event: ChangeEvent<HTMLInputElement>) {
    const file = event.currentTarget.files?.[0];
    event.currentTarget.value = '';
    if (!file || isUploadingAvatar) {
      return;
    }

    setAvatarStatus(t('me.avatar.uploadingStatus'));
    setIsUploadingAvatar(true);
    try {
      const updatedProfile = await onUploadAvatar(file);
      setAvatarURL(updatedProfile.avatar_url ?? '');
      onAvatarUpdated?.(updatedProfile);
      setAvatarStatus(t('me.avatar.updated'));
    } catch (caughtError) {
      const hasBackendMessage = caughtError instanceof Error && caughtError.message.trim() !== '';
      const detail = translateError(caughtError, 'me.avatar.uploadFailedGeneric');
      setAvatarStatus(
        hasBackendMessage ? t('me.avatar.uploadFailed', { detail }) : t('me.avatar.uploadFailedGeneric'),
      );
    } finally {
      setIsUploadingAvatar(false);
    }
  }

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError('');
    setBirthDateError('');

    const birthDate = validateBirthDate(draft.birth_date);
    if (!birthDate.ok) {
      setBirthDateError(t(BIRTH_DATE_ERROR_KEYS[birthDate.reason]));
      return;
    }

    setIsSaving(true);
    try {
      await onUpdateProfile({
        display_name: draft.display_name.trim(),
        gender: draft.gender,
        // 后端固定使用 YYYY-MM-DD；空字符串表示清空。
        birth_date: birthDate.value,
        region: draft.region.trim(),
      });
      setIsEditing(false);
    } catch (caughtError) {
      setError(translateError(caughtError, 'me.save.failed'));
    } finally {
      setIsSaving(false);
    }
  }

  function cancelEdit() {
    setDraft(createDraft(profile));
    setError('');
    setBirthDateError('');
    setIsEditing(false);
  }

  function handleBirthDateChange(event: ChangeEvent<HTMLInputElement>) {
    const input = event.currentTarget;
    const rawValue = input.value;
    const result = formatBirthDateInput(rawValue, {
      previousValue: draft.birth_date,
      inputType: (event.nativeEvent as InputEvent).inputType,
      caret: input.selectionStart ?? rawValue.length,
    });

    setBirthDateError('');
    pendingBirthDateCaret.current = result.caret;
    setDraft((current) => ({ ...current, birth_date: result.value }));
    // 输入被格式化但字符串恰好没变（例如多敲了一个 `/`）时 React 不会重渲染，
    // 用 revision 强制跑一次光标修正，避免 DOM 里残留未规范化的值。
    setBirthDateRevision((current) => current + 1);
  }

  // 受控 input 重渲染后浏览器会把光标放到末尾；按格式化结果恢复光标。
  useLayoutEffect(() => {
    const input = birthDateInputRef.current;
    if (!input || pendingBirthDateCaret.current === null) {
      return;
    }
    const caret = pendingBirthDateCaret.current;
    pendingBirthDateCaret.current = null;
    if (input.value !== draft.birth_date) {
      input.value = draft.birth_date;
    }
    input.setSelectionRange(caret, caret);
  }, [birthDateRevision, draft.birth_date]);

  function handleBirthDateBlur() {
    setDraft((current) => ({ ...current, birth_date: normalizeBirthDateText(current.birth_date) }));
  }

  function handleAvatarLoadError() {
    if (!hasConfiguredAvatar) {
      return;
    }
    setAvatarStatus(t('me.avatar.loadFailed'));
  }

  return (
    <div className="page-stack me-page">
      <Card className="profile-card" variant="elevated">
        <div className="profile-avatar-stack">
          <Avatar
            label={profileInitial(visibleProfile)}
            color="green"
            size="large"
            src={visibleProfile.avatar_url}
            alt={t('common.avatarAlt', { name: profileDisplayName(visibleProfile) })}
            onImageError={handleAvatarLoadError}
          />
          <label className={`avatar-upload-control${isUploadingAvatar ? ' is-disabled' : ''}`}>
            <span>{isUploadingAvatar ? t('me.avatar.uploading') : t('me.avatar.change')}</span>
            <input
              className="sr-only"
              type="file"
              accept="image/jpeg,image/png,image/webp"
              aria-label={t('me.avatar.uploadAria')}
              disabled={isUploadingAvatar}
              onChange={handleAvatarChange}
            />
          </label>
        </div>
        <div className="profile-main">
          <strong>{profileDisplayName(visibleProfile)}</strong>
          <p>{t('me.profile.email', { email: visibleProfile.email ?? t('me.profile.unbound') })}</p>
          <p>
            {t('me.profile.region', {
              region: visibleProfile.region?.trim()
                ? regionDisplayName(visibleProfile.region, locale)
                : t('me.profile.regionUnset'),
            })}
          </p>
          {avatarStatus ? (
            <p className="profile-avatar-status" role="status">
              {avatarStatus}
            </p>
          ) : null}
        </div>
        <Button
          variant="tonal"
          size="small"
          className="profile-edit-button"
          aria-label={t('me.profile.editAria')}
          onClick={() => setIsEditing(true)}
        >
          <span>{t('common.action.edit')}</span>
        </Button>
      </Card>

      <CreditTopUpCard
        profile={visibleProfile}
        creditApi={effectiveCreditApi}
        onOpenLedger={onOpenCredit}
        onTopUp={onTopUp}
        onPrefetch={() => prefetchCredit(profile.user_id, effectiveCreditApi)}
        topUpBusy={topUpBusy}
        topUpError={topUpError}
      />

      <MyAgentsCard api={myAgentsApi} />
      <AgentFriendApprovalsCard api={agentApprovalsApi} />

      <Card className="account-security-card me-card" variant="elevated">
        <header className="me-card-header">
          <span className="me-card-icon" aria-hidden="true">
            <ShieldCheck size={20} />
          </span>
          <div>
            <h2>{t('me.security.title')}</h2>
            <p>{t('me.security.helper')}</p>
          </div>
        </header>
        <ul className="account-security-list">
          <li>
            <span className="account-security-row-icon" aria-hidden="true"><Mail size={17} /></span>
            <span className="account-security-copy">
              <strong>{t('me.security.email')}</strong>
              <span>{profile.email ?? t('me.profile.unbound')}</span>
            </span>
          </li>
          <PasskeySecurityItem />
          <li>
            <span className="account-security-row-icon" aria-hidden="true"><Laptop size={17} /></span>
            <span className="account-security-copy">
              <strong>{t('me.security.devices')}</strong>
              <span>{t('me.security.devicesPlaceholder')}</span>
            </span>
            <Button variant="outlined" size="small" disabled title={t('me.security.unavailable')}>
              {t('me.security.logoutAll')}
            </Button>
          </li>
        </ul>
      </Card>

      {isEditing ? (
        <ListCard ariaLabel={t('me.edit.aria')} className="profile-edit-card">
          <form className="profile-edit-form" onSubmit={handleSubmit} noValidate>
            <TextField
              label={t('me.field.displayName')}
              value={draft.display_name}
              onChange={(event) => setDraft((current) => ({ ...current, display_name: event.target.value }))}
              fieldClassName="profile-field"
            />
            <SelectField
              label={t('me.field.gender')}
              value={draft.gender}
              onChange={(event) =>
                setDraft((current) => ({ ...current, gender: normalizeGender(event.target.value) }))
              }
              fieldClassName="profile-field"
            >
              {GENDER_OPTIONS.map((option) => (
                <option key={option.value} value={option.value}>
                  {t(option.labelKey)}
                </option>
              ))}
            </SelectField>
            {useNativeDateInput ? (
              <TextField
                label={t('me.field.birthDate')}
                type="date"
                autoComplete="bday"
                value={draft.birth_date.replace(/\//g, '-')}
                onChange={(event) => {
                  setBirthDateError('');
                  setDraft((current) => ({ ...current, birth_date: event.target.value }));
                }}
                error={birthDateError || undefined}
                fieldClassName="profile-field"
              />
            ) : (
              <TextField
                label={t('me.field.birthDate')}
                type="text"
                inputMode="numeric"
                maxLength={10}
                autoComplete="off"
                placeholder={t('me.birthDate.placeholder')}
                inputRef={birthDateInputRef}
                value={draft.birth_date}
                onChange={handleBirthDateChange}
                onBlur={handleBirthDateBlur}
                aria-invalid={birthDateError ? true : undefined}
                aria-describedby={birthDateError ? BIRTH_DATE_ERROR_ID : undefined}
                fieldClassName="profile-field"
              />
            )}
            {birthDateError ? (
              <p id={BIRTH_DATE_ERROR_ID} className="form-error" role="alert">
                {birthDateError}
              </p>
            ) : null}
            <RegionSelect
              label={t('me.field.region')}
              value={draft.region}
              onChange={(next) => setDraft((current) => ({ ...current, region: next }))}
              fieldClassName="profile-field"
            />
            {error ? <p className="form-error">{error}</p> : null}
            <div className="profile-form-actions">
              <Button variant="tonal" className="secondary-button" onClick={cancelEdit}>
                {t('common.action.cancel')}
              </Button>
              <Button type="submit" className="primary-button" disabled={isSaving}>
                {isSaving ? t('common.action.saving') : t('common.action.save')}
              </Button>
            </div>
          </form>
        </ListCard>
      ) : null}

      <section className="me-more-section" aria-labelledby="me-more-heading">
        <header className="me-section-header">
          <h2 id="me-more-heading">{t('me.more.title')}</h2>
          <Button
            variant="text"
            size="small"
            aria-expanded={moreOpen}
            aria-controls="me-more-items"
            onClick={() => setMoreOpen((current) => !current)}
          >
            {moreOpen ? t('common.action.collapse') : t('common.action.expand')}
          </Button>
        </header>
        <div id="me-more-items">
          {moreOpen ? (
            <ListCard>
              <ActionRow
                label={t('me.subscription.title')}
                helper={t('me.subscription.helper')}
                accent="green"
                icon={CreditCard}
                onClick={onOpenSubscription}
              />
              <ActionRow
                label={t('me.feedback.title')}
                helper={t('me.feedback.helper')}
                accent="blue"
                icon={MessageSquareWarning}
                onClick={onOpenFeedback}
              />
              <ActionRow
                label={t('me.favorites.title')}
                helper={t('me.favorites.helper')}
                accent="orange"
                badge={t('common.badge.placeholder')}
              />
              <ActionRow
                label={t('me.settings.title')}
                helper={t('me.settings.helper')}
                accent="gray"
                badge={t('common.badge.placeholder')}
                trailingIcon={Settings}
              />
            </ListCard>
          ) : null}
        </div>
      </section>

      {onLogout ? (
        <Button variant="tonal" className="logout-button" onClick={onLogout}>
          {t('me.logout')}
        </Button>
      ) : null}
    </div>
  );
}

function createDraft(profile: UserProfile): ProfileDraft {
  return {
    display_name: profile.display_name,
    gender: normalizeGender(profile.gender),
    birth_date: formatBirthDateForDisplay(profile.birth_date),
    region: normalizeRegionValue(profile.region),
  };
}

function profileInitial(profile: UserProfile) {
  return avatarText(firstNonEmpty(profile.display_name, profile.name) ?? '');
}
