import { useId, useState, type InputHTMLAttributes, type ReactNode, type Ref } from 'react';
import { Eye, EyeOff } from 'lucide-react';
import { useI18n } from '../../i18n';

type TextFieldProps = Omit<InputHTMLAttributes<HTMLInputElement>, 'size'> & {
  label: string;
  leadingIcon?: ReactNode;
  trailing?: ReactNode;
  hideLabel?: boolean;
  fieldClassName?: string;
  /** Message shown below the field and wired through aria-describedby. */
  error?: string;
  /** Need to manipulate the caret/selection? Pass the native input ref. */
  inputRef?: Ref<HTMLInputElement>;
};

export function TextField({
  label,
  leadingIcon,
  trailing,
  hideLabel = false,
  fieldClassName = '',
  className = '',
  id,
  inputRef,
  error,
  ...props
}: TextFieldProps) {
  const generatedId = useId();
  const inputId = id ?? generatedId;
  const errorId = `${inputId}-error`;
  const labelClassName = hideLabel ? 'sr-only' : 'md-text-field-label';
  const classes = ['md-text-field', fieldClassName, error ? 'md-text-field-invalid' : '']
    .filter(Boolean)
    .join(' ');
  const controlClasses = ['md-text-field-control', className].filter(Boolean).join(' ');

  return (
    <div className={classes}>
      <label className="md-text-field-label-row" htmlFor={inputId}>
        <span className={labelClassName}>{label}</span>
        <span className={controlClasses}>
          {leadingIcon ? <span className="md-text-field-leading">{leadingIcon}</span> : null}
          <input
            ref={inputRef}
            id={inputId}
            aria-label={hideLabel ? label : undefined}
            aria-invalid={error ? true : props['aria-invalid']}
            aria-describedby={error ? errorId : props['aria-describedby']}
            {...props}
          />
          {trailing ? <span className="md-text-field-trailing">{trailing}</span> : null}
        </span>
      </label>
      {error ? (
        <span id={errorId} className="md-text-field-error form-error" role="alert">
          {error}
        </span>
      ) : null}
    </div>
  );
}

type PasswordFieldProps = Omit<TextFieldProps, 'type' | 'trailing'>;

/**
 * Password input with a 44px visibility toggle. The accessible label flips
 * between show/hide so screen-reader users always know the next action.
 */
export function PasswordField({ label, ...props }: PasswordFieldProps) {
  const { t } = useI18n();
  const [visible, setVisible] = useState(false);

  return (
    <TextField
      {...props}
      label={label}
      type={visible ? 'text' : 'password'}
      autoCapitalize={props.autoCapitalize ?? 'none'}
      spellCheck={props.spellCheck ?? false}
      trailing={
        <button
          type="button"
          className="password-visibility-toggle icon-touch-target"
          aria-label={visible ? t('auth.field.hidePassword') : t('auth.field.showPassword')}
          aria-pressed={visible}
          onClick={() => setVisible((current) => !current)}
        >
          {visible ? <EyeOff size={18} aria-hidden="true" /> : <Eye size={18} aria-hidden="true" />}
        </button>
      }
    />
  );
}
