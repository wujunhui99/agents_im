import { Bell, ChevronRight, MoreHorizontal, UsersRound } from 'lucide-react';
import type { ComponentType } from 'react';
import { Badge } from './Badge';
import { ListItem } from './ListItem';

type Accent = 'green' | 'blue' | 'purple' | 'orange' | 'gray';

type ActionRowProps = {
  label: string;
  helper: string;
  accent: Accent;
  badge?: string;
  icon?: ComponentType<{ size?: number }>;
  trailingIcon?: ComponentType<{ size?: number }>;
  onClick?: () => void;
  /** 即将上线/不可用的入口：不渲染 chevron，行本身标记为 disabled。 */
  disabled?: boolean;
  /** disabled 行的可访问名称（例如「即将上线」的占位入口）。 */
  disabledAriaLabel?: string;
};

export function ActionRow({
  label,
  helper,
  accent,
  badge,
  icon,
  trailingIcon,
  onClick,
  disabled = false,
  disabledAriaLabel,
}: ActionRowProps) {
  const LeadingIcon = icon ?? defaultIconForAccent(accent);
  const interactive = Boolean(onClick) && !disabled;
  // 只有可点击的行才默认显示 chevron；显式传入的图标始终保留。
  const TrailingIcon = trailingIcon === undefined ? (interactive ? ChevronRight : null) : trailingIcon;

  return (
    <ListItem
      className={`action-row${disabled ? ' action-row-disabled' : ''}`}
      onClick={interactive ? onClick : undefined}
      disabled={disabled}
      ariaLabel={disabled ? (disabledAriaLabel ?? label) : interactive ? label : undefined}
      ariaDisabled={disabled || undefined}
      leading={
        <div className={`action-icon action-${accent}`}>
          <LeadingIcon size={19} />
        </div>
      }
      headline={label}
      supportingText={helper}
      trailing={
        <>
          {badge ? <Badge className="row-badge">{badge}</Badge> : null}
          {TrailingIcon ? <TrailingIcon size={18} /> : null}
        </>
      }
    />
  );
}

function defaultIconForAccent(accent: Accent) {
  if (accent === 'gray') {
    return MoreHorizontal;
  }

  if (accent === 'green') {
    return UsersRound;
  }

  return Bell;
}
