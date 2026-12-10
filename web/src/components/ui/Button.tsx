import type { ButtonHTMLAttributes, ReactNode, Ref } from 'react';

type ButtonVariant = 'filled' | 'tonal' | 'outlined' | 'text' | 'icon';
type ButtonSize = 'small' | 'medium';

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement> & {
  children: ReactNode;
  variant?: ButtonVariant;
  size?: ButtonSize;
  /** Shows an inline spinner and blocks interaction while true. */
  loading?: boolean;
  ref?: Ref<HTMLButtonElement>;
};

export function Button({
  children,
  className = '',
  variant = 'filled',
  size = 'medium',
  type = 'button',
  loading = false,
  disabled,
  ref,
  ...props
}: ButtonProps) {
  const classes = ['md-button', `md-button-${variant}`, `md-button-${size}`, className]
    .filter(Boolean)
    .join(' ');

  return (
    <button
      ref={ref}
      type={type}
      className={classes}
      {...props}
      disabled={disabled || loading}
      aria-busy={loading ? true : props['aria-busy']}
    >
      {loading ? <span className="md-button-spinner" aria-hidden="true" /> : null}
      {children}
    </button>
  );
}
