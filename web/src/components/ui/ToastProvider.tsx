import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { useI18n } from '../../i18n';

export type ToastTone = 'info' | 'success' | 'error';

export type ToastInput = {
  message: string;
  tone?: ToastTone;
  /** Milliseconds on screen; defaults to 3000 like the product spec. */
  duration?: number;
};

type ToastRecord = {
  id: number;
  message: string;
  tone: ToastTone;
  duration: number;
};

type ToastContextValue = {
  showToast: (input: ToastInput) => void;
};

const ToastContext = createContext<ToastContextValue | null>(null);
const noopToast: ToastContextValue = { showToast: () => undefined };

let nextToastId = 1;

/**
 * App-level toast region. Connection/status messages go through here (or a
 * page-local transient banner) instead of staying in the page body forever.
 */
export function ToastProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const [toasts, setToasts] = useState<ToastRecord[]>([]);
  const timers = useRef(new Map<number, number>());

  const dismiss = useCallback((id: number) => {
    const timer = timers.current.get(id);
    if (timer !== undefined) {
      window.clearTimeout(timer);
      timers.current.delete(id);
    }
    setToasts((current) => current.filter((toast) => toast.id !== id));
  }, []);

  const showToast = useCallback(
    (input: ToastInput) => {
      const id = nextToastId++;
      const toast: ToastRecord = {
        id,
        message: input.message,
        tone: input.tone ?? 'info',
        duration: input.duration ?? 3000,
      };
      setToasts((current) => [...current.slice(-2), toast]);
      const timer = window.setTimeout(() => dismiss(id), toast.duration);
      timers.current.set(id, timer);
    },
    [dismiss],
  );

  useEffect(
    () => () => {
      for (const timer of timers.current.values()) {
        window.clearTimeout(timer);
      }
      timers.current.clear();
    },
    [],
  );

  const value = useMemo(() => ({ showToast }), [showToast]);

  return (
    <ToastContext.Provider value={value}>
      {children}
      <div className="toast-region" aria-live="polite" aria-atomic="false">
        {toasts.map((toast) => (
          <div
            key={toast.id}
            className={`toast toast-${toast.tone}`}
            role={toast.tone === 'error' ? 'alert' : 'status'}
          >
            <span>{toast.message}</span>
            <button
              type="button"
              className="toast-dismiss icon-touch-target"
              aria-label={t('common.action.dismissNotification')}
              onClick={() => dismiss(toast.id)}
            >
              ×
            </button>
          </div>
        ))}
      </div>
    </ToastContext.Provider>
  );
}

/**
 * Safe outside a provider: pages rendered directly in tests fall back to a
 * no-op instead of throwing, while the app always mounts ToastProvider.
 */
export function useToast(): ToastContextValue {
  return useContext(ToastContext) ?? noopToast;
}
