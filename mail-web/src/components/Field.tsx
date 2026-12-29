import type { InputHTMLAttributes, ReactNode } from 'react';
import type { LucideIcon } from 'lucide-react';

export function Field({
  id,
  label,
  error,
  hint,
  children,
}: {
  id: string;
  label: string;
  error?: string | null;
  hint?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className={`field${error ? ' field--invalid' : ''}`}>
      <label className="field__label" htmlFor={id}>
        {label}
      </label>
      {children}
      {error ? (
        <p className="field__error" id={`${id}-error`} role="alert">
          {error}
        </p>
      ) : hint ? (
        <p className="field__hint" id={`${id}-hint`}>
          {hint}
        </p>
      ) : null}
    </div>
  );
}

type TextInputProps = InputHTMLAttributes<HTMLInputElement> & {
  icon?: LucideIcon;
  invalid?: boolean;
};

export function TextInput({ icon: Icon, invalid = false, className, ...rest }: TextInputProps) {
  return (
    <div className="input-shell">
      {Icon ? <Icon className="input-shell__icon" size={16} aria-hidden="true" /> : null}
      <input
        {...rest}
        className={`input${Icon ? ' input--with-icon' : ''}${invalid ? ' input--invalid' : ''}${className ? ` ${className}` : ''}`}
        aria-invalid={invalid || undefined}
      />
    </div>
  );
}
