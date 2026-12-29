import { Mail } from 'lucide-react';

export function Brand({ inverted = false }: { inverted?: boolean }) {
  return (
    <span className={`brand${inverted ? ' brand--inverted' : ''}`}>
      <span className="brand__mark" aria-hidden="true">
        <Mail size={18} strokeWidth={2} />
      </span>
      <span className="brand__text">
        <span className="brand__name">Agent Mail</span>
        <span className="brand__domain mono">mail.agtim.io</span>
      </span>
    </span>
  );
}
