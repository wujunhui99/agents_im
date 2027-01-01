import { Check, Copy } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { useI18n } from '../i18n';

type CopyButtonProps = {
  value: string;
  label?: string;
  iconOnly?: boolean;
  dark?: boolean;
  className?: string;
  ariaLabel?: string;
};

export function CopyButton({
  value,
  label,
  iconOnly = false,
  dark = false,
  className,
  ariaLabel,
}: CopyButtonProps) {
  const { t } = useI18n();
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle');
  const timer = useRef<number | null>(null);
  const buttonLabel = label ?? t('common.copy');

  useEffect(
    () => () => {
      if (timer.current !== null) {
        window.clearTimeout(timer.current);
      }
    },
    [],
  );

  const copy = async () => {
    let copied = false;
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(value);
        copied = true;
      }
    } catch {
      copied = false;
    }
    if (!copied) {
      try {
        const area = document.createElement('textarea');
        area.value = value;
        area.setAttribute('readonly', '');
        area.style.position = 'fixed';
        area.style.opacity = '0';
        document.body.appendChild(area);
        area.select();
        copied = document.execCommand('copy');
        document.body.removeChild(area);
      } catch {
        copied = false;
      }
    }
    setState(copied ? 'copied' : 'failed');
    if (timer.current !== null) {
      window.clearTimeout(timer.current);
    }
    timer.current = window.setTimeout(() => setState('idle'), 1800);
  };

  const text =
    state === 'copied' ? t('common.copied') : state === 'failed' ? t('common.copyFailed') : buttonLabel;
  return (
    <button
      type="button"
      className={`copy-btn${dark ? ' copy-btn--dark' : ''}${className ? ` ${className}` : ''}`}
      onClick={() => {
        void copy();
      }}
      aria-label={ariaLabel ?? t('common.copyAria', { label: buttonLabel, value })}
      title={buttonLabel}
    >
      {state === 'copied' ? (
        <Check size={14} aria-hidden="true" />
      ) : (
        <Copy size={14} aria-hidden="true" />
      )}
      {!iconOnly && <span aria-live="polite">{text}</span>}
    </button>
  );
}
