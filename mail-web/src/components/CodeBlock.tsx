import { useI18n } from '../i18n';
import { CopyButton } from './CopyButton';

export function CodeBlock({
  label,
  code,
  copyLabel,
}: {
  label: string;
  code: string;
  copyLabel?: string;
}) {
  const { t } = useI18n();
  return (
    <div className="code-block">
      <div className="code-block__head">
        <span className="code-block__dots" aria-hidden="true">
          <span />
          <span />
          <span />
        </span>
        <span className="code-block__label mono">{label}</span>
        <CopyButton value={code} label={copyLabel ?? t('common.copy')} dark />
      </div>
      <pre className="code-block__pre">
        <code>{code}</code>
      </pre>
    </div>
  );
}
