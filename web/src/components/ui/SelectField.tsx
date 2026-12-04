import { ChevronDown } from 'lucide-react';
import { useId, type ReactNode, type SelectHTMLAttributes } from 'react';

type SelectFieldProps = Omit<SelectHTMLAttributes<HTMLSelectElement>, 'size'> & {
  label: string;
  hideLabel?: boolean;
  fieldClassName?: string;
  children: ReactNode;
};

/**
 * 与 TextField 共用 `.md-text-field` 外壳的下拉框，保证高度、圆角、背景和
 * focus ring 一致；label 通过 `htmlFor` 关联到 `<select>`。
 */
export function SelectField({
  label,
  hideLabel = false,
  fieldClassName = '',
  className = '',
  id,
  children,
  ...props
}: SelectFieldProps) {
  const generatedId = useId();
  const selectId = id ?? generatedId;
  const labelClassName = hideLabel ? 'sr-only' : 'md-text-field-label';
  const classes = ['md-text-field', 'md-select-field', fieldClassName].filter(Boolean).join(' ');
  const controlClasses = ['md-text-field-control', 'md-select-field-control', className].filter(Boolean).join(' ');

  return (
    <label className={classes} htmlFor={selectId}>
      <span className={labelClassName}>{label}</span>
      <span className={controlClasses}>
        <select id={selectId} aria-label={hideLabel ? label : undefined} {...props}>
          {children}
        </select>
        <ChevronDown aria-hidden="true" size={16} className="md-select-field-chevron" />
      </span>
    </label>
  );
}
