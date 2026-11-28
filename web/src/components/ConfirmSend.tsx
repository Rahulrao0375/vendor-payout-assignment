import { useEffect, useRef } from 'react';
import type { Payout } from '../types';
import { formatMoney } from '../lib/format';
import { Icon } from './Icon';

export function ConfirmSend({ payout, busy, onCancel, onConfirm }: { payout: Payout; busy: boolean; onCancel: () => void; onConfirm: () => void }) {
  const dialog = useRef<HTMLDivElement>(null);
  const cancel = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    if (busy) dialog.current?.focus();
    else cancel.current?.focus();
    const handleKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !busy) onCancel();
      if (event.key === 'Tab') {
        const controls = dialog.current?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)');
        if (!controls?.length) { event.preventDefault(); dialog.current?.focus(); return; }
        const first = controls[0];
        const last = controls[controls.length - 1];
        if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last.focus(); }
        if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first.focus(); }
      }
    };
    document.addEventListener('keydown', handleKey);
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => { document.removeEventListener('keydown', handleKey); document.body.style.overflow = previousOverflow; previous?.focus(); };
  }, [busy, onCancel]);
  return <div className="modal-backdrop" onMouseDown={event => { if (event.target === event.currentTarget && !busy) onCancel(); }}>
    <div className="confirm-dialog" role="dialog" aria-modal="true" aria-labelledby="send-title" aria-describedby="send-description" tabIndex={-1} ref={dialog}>
      <div className="dialog-icon"><Icon name="wallet"/></div>
      <h2 id="send-title">Send this payout?</h2>
      <p id="send-description">Mark the approved payout for <strong>{payout.vendor_code}</strong> as sent. This is the final step in its workflow.</p>
      <div className="send-amount"><span>Net payout</span><strong>{formatMoney(payout.net)}</strong><small>{payout.week} · {payout.shipment_count} shipments</small></div>
      <p className="muted small">Repeated requests are protected against duplicate sends.</p>
      <div className="dialog-actions"><button className="button secondary" ref={cancel} disabled={busy} onClick={onCancel}>Cancel</button><button className="button primary" disabled={busy} onClick={onConfirm}>{busy ? <><span className="spinner"/>Sending…</> : <>Confirm send<Icon name="arrow"/></>}</button></div>
    </div>
  </div>;
}
