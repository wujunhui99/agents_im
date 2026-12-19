import {
  useCallback,
  useEffect,
  useId,
  useRef,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactNode,
  type RefObject,
} from 'react';
import { createPortal } from 'react-dom';
import { X } from 'lucide-react';

const FOCUSABLE_SELECTOR = [
  'a[href]',
  'button:not([disabled])',
  'input:not([disabled])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[tabindex]:not([tabindex="-1"])',
].join(', ');

export type ModalProps = {
  open: boolean;
  title: string;
  description?: string;
  /** Accessible label for the close (X) button, already translated. */
  closeLabel: string;
  onClose: () => void;
  children?: ReactNode;
  footer?: ReactNode;
  className?: string;
  role?: 'dialog' | 'alertdialog';
  /** Element focused when the dialog opens. Defaults to the first focusable. */
  initialFocusRef?: RefObject<HTMLElement | null>;
  /** Hide the X button (e.g. blocking confirmations that own their actions). */
  hideCloseButton?: boolean;
};

/**
 * Shared modal: portal, focus trap, initial focus, Escape, focus restore and
 * scroll lock. Used by the passkey prompt, image preview, workspace switcher
 * and confirmations so every dialog behaves the same.
 */
export function Modal({
  open,
  title,
  description,
  closeLabel,
  onClose,
  children,
  footer,
  className = '',
  role = 'dialog',
  initialFocusRef,
  hideCloseButton = false,
}: ModalProps) {
  const titleId = useId();
  const descriptionId = useId();
  const panelRef = useRef<HTMLDivElement | null>(null);
  const restoreFocusRef = useRef<HTMLElement | null>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  const getFocusable = useCallback((): HTMLElement[] => {
    const panel = panelRef.current;
    if (!panel) {
      return [];
    }
    return Array.from(panel.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter(
      (element) => !element.closest('[hidden], [aria-hidden="true"]'),
    );
  }, []);

  // Save/restore focus, focus the requested target and lock body scroll.
  useEffect(() => {
    if (!open) {
      return undefined;
    }
    restoreFocusRef.current =
      document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';

    // Run after the portal has painted so layout-dependent focus works.
    const frame = window.requestAnimationFrame(() => {
      const target = initialFocusRef?.current ?? getFocusable()[0] ?? panelRef.current;
      target?.focus?.();
    });

    return () => {
      window.cancelAnimationFrame(frame);
      document.body.style.overflow = previousOverflow;
      const restore = restoreFocusRef.current;
      if (restore && restore.isConnected) {
        restore.focus();
      }
    };
  }, [getFocusable, initialFocusRef, open]);

  useEffect(() => {
    if (!open) {
      return undefined;
    }
    function handleKeyDown(event: KeyboardEvent) {
      if (event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        onCloseRef.current();
        return;
      }
      if (event.key !== 'Tab') {
        return;
      }
      const focusable = getFocusable();
      if (focusable.length === 0) {
        event.preventDefault();
        panelRef.current?.focus();
        return;
      }
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      const active = document.activeElement;
      if (event.shiftKey) {
        if (active === first || !panelRef.current?.contains(active)) {
          event.preventDefault();
          last.focus();
        }
      } else if (active === last || !panelRef.current?.contains(active)) {
        event.preventDefault();
        first.focus();
      }
    }

    document.addEventListener('keydown', handleKeyDown, true);
    return () => document.removeEventListener('keydown', handleKeyDown, true);
  }, [getFocusable, open]);

  if (!open || typeof document === 'undefined') {
    return null;
  }

  const descriptionProps = description ? { 'aria-describedby': descriptionId } : {};

  return createPortal(
    <div
      className="modal-overlay"
      data-testid="modal-overlay"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) {
          onClose();
        }
      }}
    >
      <div
        ref={panelRef}
        className={['modal-panel', className].filter(Boolean).join(' ')}
        role={role}
        aria-modal="true"
        aria-labelledby={titleId}
        {...descriptionProps}
        tabIndex={-1}
      >
        <header className="modal-header">
          <h2 id={titleId}>{title}</h2>
          {hideCloseButton ? null : (
            <button
              type="button"
              className="modal-close icon-touch-target"
              aria-label={closeLabel}
              onClick={onClose}
            >
              <X size={20} aria-hidden="true" />
            </button>
          )}
        </header>
        {description ? (
          <p id={descriptionId} className="modal-description">
            {description}
          </p>
        ) : null}
        <div className="modal-body">{children}</div>
        {footer ? <footer className="modal-footer">{footer}</footer> : null}
      </div>
    </div>,
    document.body,
  );
}

/** Keep focus inside an arbitrary container (used by non-Modal overlays). */
export function trapTabKey(
  event: ReactKeyboardEvent,
  container: HTMLElement | null,
  onEscape?: () => void,
) {
  if (event.key === 'Escape' && onEscape) {
    event.preventDefault();
    onEscape();
    return;
  }
  if (event.key !== 'Tab' || !container) {
    return;
  }
  const focusable = Array.from(container.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR));
  if (focusable.length === 0) {
    event.preventDefault();
    container.focus();
    return;
  }
  const first = focusable[0];
  const last = focusable[focusable.length - 1];
  if (event.shiftKey && document.activeElement === first) {
    event.preventDefault();
    last.focus();
  } else if (!event.shiftKey && document.activeElement === last) {
    event.preventDefault();
    first.focus();
  }
}
