import React, { useEffect } from 'react';
import { Icon } from './Icons';

export function Modal({
  open,
  onClose,
  title,
  subtitle,
  wide = false,
  children,
  footer,
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  subtitle?: string;
  wide?: boolean;
  children: React.ReactNode;
  footer?: React.ReactNode;
}) {
  useEffect(() => {
    if (!open) return;
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => {
      document.body.style.overflow = prevOverflow;
      window.removeEventListener('keydown', onKey);
    };
  }, [open, onClose]);

  return (
    <div
      className={`gr-modal-live ${open ? 'is-open' : ''}`}
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
      role="dialog"
      aria-modal="true"
      aria-hidden={!open}
    >
      <div className={`gr-modal ${wide ? 'gr-modal--wide' : ''}`}>
        <div className="gr-modal__head">
          <div>
            <h3 className="gr-h3">{title}</h3>
            {subtitle && <p className="gr-caption" style={{ marginTop: 4 }}>{subtitle}</p>}
          </div>
          <button type="button" className="gr-iconbtn gr-iconbtn--sm" onClick={onClose} aria-label="Close">
            <Icon name="x" />
          </button>
        </div>
        <div className="gr-modal__body">{children}</div>
        {footer && <div className="gr-modal__foot">{footer}</div>}
      </div>
    </div>
  );
}

export function RawResponseModal({
  open,
  onClose,
  title,
  subtitle,
  raw,
  onCopy,
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  subtitle?: string;
  raw: string;
  onCopy?: () => void;
}) {
  return (
    <Modal
      open={open}
      onClose={onClose}
      title={title}
      subtitle={subtitle}
      wide
      footer={
        <>
          <button
            type="button"
            className="gr-btn gr-btn--secondary"
            onClick={() => {
              navigator.clipboard?.writeText(raw || '');
              onCopy?.();
            }}
          >
            <Icon name="copy" /> Copy Raw Payload
          </button>
          <button type="button" className="gr-btn gr-btn--primary" onClick={onClose}>
            Close
          </button>
        </>
      }
    >
      <pre className="gr-rawbox">{raw || 'No raw response captured.'}</pre>
    </Modal>
  );
}

export function formatDuration(seconds: number): string {
  if (seconds <= 0) return 'Disabled';
  if (seconds < 60) return `${seconds}s`;
  const mins = Math.floor(seconds / 60);
  const secs = seconds % 60;
  if (mins < 60) return secs === 0 ? `${mins}m` : `${mins}m ${secs}s`;
  const hrs = Math.floor(mins / 60);
  const remMins = mins % 60;
  if (hrs < 24) return remMins === 0 ? `${hrs}h` : `${hrs}h ${remMins}m`;
  const days = Math.floor(hrs / 24);
  const remHrs = hrs % 24;
  return remHrs === 0 ? `${days}d` : `${days}d ${remHrs}h`;
}

export function formatTimeAgo(iso: string | null): string {
  if (!iso) return 'Never';
  const diff = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000));
  if (diff < 5) return 'Just now';
  if (diff < 60) return `${diff}s ago`;
  if (diff < 3600) return `${Math.floor(diff / 60)}m ago`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h ago`;
  return new Date(iso).toLocaleDateString();
}
