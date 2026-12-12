import { Search, X } from 'lucide-react';
import { TextField } from './TextField';

type SearchBoxProps = {
  placeholder: string;
  ariaLabel?: string;
  value?: string;
  onChange?: (value: string) => void;
  clearLabel?: string;
};

export function SearchBox({ placeholder, ariaLabel, value, onChange, clearLabel }: SearchBoxProps) {
  const controlled = value !== undefined;
  return (
    <TextField
      label={ariaLabel ?? placeholder}
      hideLabel
      type="search"
      value={controlled ? value : undefined}
      placeholder={placeholder}
      leadingIcon={<Search size={17} />}
      fieldClassName="search-box"
      onChange={controlled && onChange ? (event) => onChange(event.target.value) : undefined}
      trailing={
        controlled && value && onChange && clearLabel ? (
          <button
            type="button"
            className="search-clear icon-touch-target"
            aria-label={clearLabel}
            onClick={() => onChange('')}
          >
            <X size={16} aria-hidden="true" />
          </button>
        ) : undefined
      }
    />
  );
}
