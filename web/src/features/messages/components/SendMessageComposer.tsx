import { FileText, Image as ImageIcon, SendHorizontal } from 'lucide-react';
import { useEffect, useMemo, useRef, useState, type ChangeEvent, type FormEvent } from 'react';
import { Button } from '../../../components/ui/Button';
import { TextField } from '../../../components/ui/TextField';
import { useI18n } from '../../../i18n';
import type { DraftRestore } from './ChatWindow';
import type { AttachmentKind, MentionTarget } from '../types';

type MemberOption = { userId: string; displayName: string };

export function SendMessageComposer({
  onSend,
  onSendAttachment,
  sending,
  mentionCandidates = [],
  draftRestore = null,
}: {
  onSend: (content: string, mentions: MentionTarget[]) => void;
  onSendAttachment: (file: File, kind: AttachmentKind) => void;
  sending: boolean;
  // 群成员候选（已排除自己）；非群聊传空数组 → 不启用 @ 选择。
  mentionCandidates?: MemberOption[];
  /** A failed send restores the exact text instead of losing the draft. */
  draftRestore?: DraftRestore | null;
}) {
  const { t } = useI18n();
  const [draft, setDraft] = useState('');
  // 已选中的 @ 成员（可能有重复的 displayName，发送时按文本里是否仍存在 @token 过滤）。
  const [selectedMentions, setSelectedMentions] = useState<MentionTarget[]>([]);
  const [pickerOpen, setPickerOpen] = useState(false);
  const restoredKeyRef = useRef<number | null>(null);
  const trimmedDraft = draft.trim();

  const atEnabled = mentionCandidates.length > 0;

  useEffect(() => {
    if (!draftRestore || restoredKeyRef.current === draftRestore.key) {
      return;
    }
    restoredKeyRef.current = draftRestore.key;
    setDraft(draftRestore.text);
  }, [draftRestore]);

  // 发送时保留仍在文本里的 @token 对应的成员（用户删了 @xxx 就不再唤醒）。
  const activeMentions = useMemo(() => {
    return selectedMentions.filter((mention) => draft.includes(`@${mention.displayName}`));
  }, [selectedMentions, draft]);

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (sending || !trimmedDraft) return;
    onSend(trimmedDraft, activeMentions);
    setDraft('');
    setSelectedMentions([]);
    setPickerOpen(false);
  }

  function handleDraftChange(value: string) {
    setDraft(value);
    if (!atEnabled) return;
    // 末字符是 @ 时弹出成员选择。
    setPickerOpen(value.endsWith('@'));
  }

  function handlePickMember(member: MemberOption) {
    // 把光标处的触发 @ 替换成 "@昵称 "，并记录被 @ 成员。
    setDraft((current) => `${current.endsWith('@') ? current.slice(0, -1) : current}@${member.displayName} `);
    setSelectedMentions((current) => [...current, { userId: member.userId, displayName: member.displayName }]);
    setPickerOpen(false);
  }

  function handleAttachmentChange(event: ChangeEvent<HTMLInputElement>, kind: AttachmentKind) {
    const file = event.currentTarget.files?.[0];
    event.currentTarget.value = '';
    if (!file || sending) return;
    onSendAttachment(file, kind);
  }

  return (
    <form className="message-composer" aria-label={t('messages.composer.aria')} noValidate onSubmit={handleSubmit}>
      <label className={`message-attachment-button${sending ? ' is-disabled' : ''}`} title={t('messages.composer.sendImage')}>
        <ImageIcon size={18} aria-hidden="true" />
        <span className="sr-only">{t('messages.composer.sendImage')}</span>
        <input
          className="sr-only"
          type="file"
          accept="image/jpeg,image/png,image/webp,image/gif,image/*"
          aria-label={t('messages.composer.sendImage')}
          disabled={sending}
          onChange={(event) => handleAttachmentChange(event, 'image')}
        />
      </label>
      <label className={`message-attachment-button${sending ? ' is-disabled' : ''}`} title={t('messages.composer.sendFile')}>
        <FileText size={18} aria-hidden="true" />
        <span className="sr-only">{t('messages.composer.sendFile')}</span>
        <input
          className="sr-only"
          type="file"
          aria-label={t('messages.composer.sendFile')}
          disabled={sending}
          onChange={(event) => handleAttachmentChange(event, 'file')}
        />
      </label>
      <div className="message-composer-input">
        {pickerOpen && atEnabled ? (
          <ul className="mention-picker" role="listbox" aria-label={t('messages.composer.mentionList')}>
            {mentionCandidates.map((member) => (
              <li key={member.userId}>
                <button
                  type="button"
                  className="mention-picker-option"
                  role="option"
                  aria-selected={false}
                  onClick={() => handlePickMember(member)}
                >
                  @{member.displayName}
                </button>
              </li>
            ))}
          </ul>
        ) : null}
        <TextField
          label={t('messages.composer.inputLabel')}
          hideLabel
          value={draft}
          placeholder={
            atEnabled ? t('messages.composer.placeholderWithMention') : t('messages.composer.placeholder')
          }
          disabled={sending}
          onChange={(event) => handleDraftChange(event.target.value)}
          fieldClassName="message-composer-field"
        />
      </div>
      <Button className="message-send-button" type="submit" disabled={sending || !trimmedDraft}>
        <SendHorizontal size={17} aria-hidden="true" />
        <span>{sending ? t('messages.composer.sending') : t('messages.composer.send')}</span>
      </Button>
    </form>
  );
}
