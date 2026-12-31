import { Check, Copy } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { Button } from './ui/Button';

type CopyButtonProps = {
  value: string;
  label: string;
  copiedLabel: string;
  failedLabel: string;
  ariaLabel?: string;
  className?: string;
  variant?: 'filled' | 'tonal' | 'outlined' | 'text';
  size?: 'small' | 'medium';
};

async function writeClipboard(value: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(value);
      return true;
    }
  } catch {
    // Fall through to the legacy copy path below.
  }
  try {
    const area = document.createElement('textarea');
    area.value = value;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    const copied = document.execCommand('copy');
    document.body.removeChild(area);
    return copied;
  } catch {
    return false;
  }
}

export function CopyButton({
  value,
  label,
  copiedLabel,
  failedLabel,
  ariaLabel,
  className,
  variant = 'outlined',
  size = 'small',
}: CopyButtonProps) {
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle');
  const timer = useRef<number | null>(null);

  useEffect(
    () => () => {
      if (timer.current !== null) {
        window.clearTimeout(timer.current);
      }
    },
    [],
  );

  const copy = async () => {
    const copied = await writeClipboard(value);
    setState(copied ? 'copied' : 'failed');
    if (timer.current !== null) {
      window.clearTimeout(timer.current);
    }
    timer.current = window.setTimeout(() => setState('idle'), 1800);
  };

  const text = state === 'copied' ? copiedLabel : state === 'failed' ? failedLabel : label;
  return (
    <Button
      variant={variant}
      size={size}
      className={className}
      aria-label={ariaLabel}
      title={label}
      onClick={() => {
        void copy();
      }}
    >
      {state === 'copied' ? (
        <Check size={14} aria-hidden="true" />
      ) : (
        <Copy size={14} aria-hidden="true" />
      )}
      <span aria-live="polite">{text}</span>
    </Button>
  );
}
