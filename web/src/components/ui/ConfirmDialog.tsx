import { useRef } from 'react';
import { Button } from './Button';
import { Modal } from './Modal';

type ConfirmDialogProps = {
  open: boolean;
  title: string;
  description: string;
  confirmLabel: string;
  cancelLabel: string;
  closeLabel: string;
  busy?: boolean;
  destructive?: boolean;
  onConfirm: () => void;
  onClose: () => void;
};

/** Confirmation dialog used for destructive navigation (logout, revoke). */
export function ConfirmDialog({
  open,
  title,
  description,
  confirmLabel,
  cancelLabel,
  closeLabel,
  busy = false,
  destructive = false,
  onConfirm,
  onClose,
}: ConfirmDialogProps) {
  const cancelRef = useRef<HTMLButtonElement | null>(null);
  return (
    <Modal
      open={open}
      role="alertdialog"
      title={title}
      description={description}
      closeLabel={closeLabel}
      onClose={busy ? () => undefined : onClose}
      hideCloseButton
      initialFocusRef={cancelRef}
      className="confirm-dialog"
      footer={
        <>
          <Button ref={cancelRef} variant="text" onClick={onClose} disabled={busy}>
            {cancelLabel}
          </Button>
          <Button
            variant={destructive ? 'filled' : 'tonal'}
            className={destructive ? 'destructive-button' : undefined}
            onClick={onConfirm}
            loading={busy}
          >
            {confirmLabel}
          </Button>
        </>
      }
    />
  );
}
