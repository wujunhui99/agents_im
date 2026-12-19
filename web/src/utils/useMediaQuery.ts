import { useEffect, useState } from 'react';

/**
 * SSR/jsdom-safe media query hook. Returns false when matchMedia is missing
 * (tests keep the desktop/text-input path unless they opt in).
 */
export function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(() => {
    try {
      return typeof window !== 'undefined' && typeof window.matchMedia === 'function'
        ? window.matchMedia(query).matches
        : false;
    } catch {
      return false;
    }
  });

  useEffect(() => {
    try {
      if (typeof window.matchMedia !== 'function') {
        return undefined;
      }
      const media = window.matchMedia(query);
      const update = () => setMatches(media.matches);
      update();
      media.addEventListener?.('change', update);
      return () => media.removeEventListener?.('change', update);
    } catch {
      return undefined;
    }
  }, [query]);

  return matches;
}
