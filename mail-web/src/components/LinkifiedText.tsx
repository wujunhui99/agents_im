import type { ReactNode } from 'react';

const URL_PATTERN = /(https?:\/\/[^\s<>"']+)/g;

export function LinkifiedText({ text }: { text: string }) {
  const parts = text.split(URL_PATTERN);
  const nodes: ReactNode[] = parts.map((part, index) => {
    if (index % 2 === 1) {
      return (
        <a key={`${index}-${part}`} href={part} target="_blank" rel="noopener noreferrer">
          {part}
        </a>
      );
    }
    return part;
  });
  return <>{nodes}</>;
}
