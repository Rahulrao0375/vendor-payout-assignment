import { useCallback, useEffect, useRef, useState } from 'react';
import type { DragEvent } from 'react';
import { api, ApiError } from './lib/api';
import { getDemoImportPreview } from './lib/demo';
import { amountToPaise, formatCount, formatMoney, formatPaise, isoWeek, sampleCsv, weekLabel, weekStart } from './lib/format';
import type { Payout, PayoutPage, PayoutStatus, UploadResult } from './types';
import { Icon } from './components/Icon';
import type { IconName } from './components/Icon';
import { ConfirmSend } from './components/ConfirmSend';

type Notice = { kind: 'success' | 'error'; message: string };
type ImportReport = { name: string; result: UploadResult; recorded?: boolean };
const statusLabels: Record<PayoutStatus, string> = { DRAFT: 'Draft', APPROVED: 'Approved', SENT: 'Sent' };
const errorMessage = (error: unknown) => error instanceof Error ? error.message : 'Something went wrong. Please try again.';

function Stat({ label, value, detail, icon }: { label: string; value: string; detail: string; icon: IconName }) {
  return <article className="stat-card"><div><span className="eyebrow">{label}</span><strong className="stat-number">{value}</strong><span className="stat-detail">{detail}</span></div><span className="stat-icon"><Icon name={icon}/></span></article>;
}

function Status({ status }: { status: PayoutStatus }) {
  return <span className={`status-badge status-${status.toLowerCase()}`}><span/>{statusLabels[status]}</span>;
}

function keyForSend(id: string, cache: Map<string, string>): string {
  if (cache.has(id)) return cache.get(id)!;
  const storageKey = `vendor-payout:send:${id}`;
  let existing: string | null = null;
  try { existing = window.sessionStorage.getItem(storageKey); } catch { /* In-memory retries still remain stable. */ }
  let generated: string | null = null;
  if (!existing) {
    if (typeof crypto.randomUUID === 'function') generated = crypto.randomUUID();
    else {
      // getRandomValues also works on non-HTTPS local-network development hosts.
      const bytes = crypto.getRandomValues(new Uint8Array(16));
      bytes[6] = (bytes[6] & 0x0f) | 0x40;
      bytes[8] = (bytes[8] & 0x3f) | 0x80;
      const hex = Array.from(bytes, value => value.toString(16).padStart(2, '0')).join('');
      generated = `${hex.slice(0,8)}-${hex.slice(8,12)}-${hex.slice(12,16)}-${hex.slice(16,20)}-${hex.slice(20)}`;
    }
  }
  const key = existing || generated!;
  cache.set(id, key);
  try { window.sessionStorage.setItem(storageKey, key); } catch { /* Storage is optional, not a send prerequisite. */ }
  return key;
}

export default function App() {
  const [demoPreview] = useState(getDemoImportPreview);
  const [week, setWeek] = useState(() => demoPreview?.week ?? isoWeek());
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(10);
  const [snapshot, setSnapshot] = useState<{ key: string; data: PayoutPage } | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<{ key: string; message: string } | null>(null);
  const [refresh, setRefresh] = useState(0);
  const [notice, setNotice] = useState<Notice | null>(null);
  const [file, setFile] = useState<File | null>(null);
  const [fileError, setFileError] = useState('');
  const [dragging, setDragging] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [uploadReport, setUploadReport] = useState<ImportReport | null>(() => demoPreview
    ? { name: demoPreview.name, result: demoPreview.result, recorded: true }
    : null);
  const [calculating, setCalculating] = useState(false);
  const [pending, setPending] = useState<string | null>(null);
  const [sendPayout, setSendPayout] = useState<Payout | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const sendKeys = useRef(new Map<string, string>());
  const key = `${week}:${page}:${pageSize}`;
  const validWeek = weekStart(week) !== null;
  const data = snapshot?.key === key ? snapshot.data : null;
  const currentError = loadError?.key === key ? loadError.message : null;
  const pageCount = Math.max(1, Math.ceil((data?.total || 0) / pageSize));
  const mutationBusy = calculating || uploading || pending !== null;

  useEffect(() => {
    if (!validWeek) { setLoading(false); return; }
    const controller = new AbortController();
    setLoading(true);
    setLoadError(null);
    api.list(week, page, pageSize, controller.signal)
      .then(result => {
        if (controller.signal.aborted) return;
        const lastPage = Math.max(1, Math.ceil(result.total / pageSize));
        if (page > lastPage) { setPage(lastPage); return; }
        setSnapshot({ key, data: result });
      })
      .catch(error => {
        if (!controller.signal.aborted) setLoadError({ key, message: errorMessage(error) });
      })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [week, page, pageSize, refresh, validWeek, key]);

  const selectFile = (selected?: File) => {
    if (!selected || uploading) return;
    setUploadReport(null);
    if (!/\.csv$/i.test(selected.name)) { setFile(null); setFileError('Choose a CSV file with a .csv extension.'); return; }
    setFileError('');
    setFile(selected);
  };

  const dropFile = (event: DragEvent<HTMLDivElement>) => {
    event.preventDefault();
    setDragging(false);
    if (event.dataTransfer.files.length !== 1) { setFileError('Please upload one CSV file at a time.'); return; }
    selectFile(event.dataTransfer.files[0]);
  };

  const upload = async () => {
    if (!file || uploading) return;
    setUploading(true);
    setNotice(null);
    try {
      const result = await api.upload(file);
      setUploadReport({ name: file.name, result });
      setNotice({ kind: 'success', message: `Import finished. ${formatCount(result.inserted)} shipments added; ${formatCount(result.duplicates)} duplicates ignored.` });
    } catch (error) { setNotice({ kind: 'error', message: errorMessage(error) }); }
    finally { setUploading(false); }
  };

  const calculate = async () => {
    if (!validWeek || mutationBusy) return;
    setCalculating(true);
    setNotice(null);
    try {
      const result = await api.calculate(week);
      setNotice({ kind: 'success', message: result.payout_count > 0 ? `Payouts calculated for ${result.week}. Review the draft payouts below.` : `No shipments found for ${result.week}. Upload shipments delivered in this week to get started.` });
      setPage(1);
      setRefresh(value => value + 1);
    } catch (error) { setNotice({ kind: 'error', message: errorMessage(error) }); }
    finally { setCalculating(false); }
  };

  const approve = async (payout: Payout) => {
    if (mutationBusy) return;
    setPending(payout.id);
    setNotice(null);
    try {
      await api.approve(payout.id);
      setNotice({ kind: 'success', message: `${payout.vendor_code} approved. The payout is ready to send.` });
      setRefresh(value => value + 1);
    } catch (error) {
      setNotice({ kind: 'error', message: errorMessage(error) });
      if (error instanceof ApiError && error.status === 409) setRefresh(value => value + 1);
    } finally { setPending(null); }
  };

  const closeSend = useCallback(() => setSendPayout(null), []);
  const confirmSend = async () => {
    if (!sendPayout || pending) return;
    const payout = sendPayout;
    setPending(payout.id);
    setNotice(null);
    try {
      await api.send(payout.id, keyForSend(payout.id, sendKeys.current));
      setNotice({ kind: 'success', message: `${payout.vendor_code} payout marked as sent.` });
      setSendPayout(null);
      setRefresh(value => value + 1);
    } catch (error) {
      setNotice({ kind: 'error', message: errorMessage(error) });
      // Close to expose the error, retaining the same key if the user retries.
      setSendPayout(null);
      if (error instanceof ApiError && error.status === 409) setRefresh(value => value + 1);
    } finally { setPending(null); }
  };

  const downloadSample = () => {
    if (!validWeek) return;
    const samplePreview = demoPreview && week === demoPreview.week ? demoPreview : null;
    const url = samplePreview ? '/demo_10000.csv' : URL.createObjectURL(new Blob([sampleCsv(week)], { type: 'text/csv;charset=utf-8' }));
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = samplePreview ? samplePreview.name : `shipments-${week}.csv`;
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
    if (!samplePreview) URL.revokeObjectURL(url);
  };

  const net = (data?.items || []).reduce((total, payout) => total + amountToPaise(payout.net), 0n);
  const sentNet = (data?.items || []).reduce((total, payout) => payout.status === 'SENT' ? total + amountToPaise(payout.net) : total, 0n);
  const remainingNet = net - sentNet;
  const draftCount = (data?.items || []).filter(payout => payout.status === 'DRAFT').length;

  return <>
    <a className="skip-link" href="#main">Skip to payouts</a>
    <header className="site-header"><div className="header-inner">
      <a href="/" className="brand" aria-label="ClearLedger home"><span className="brand-mark"><i/><i/><i/><Icon name="check"/></span><span>ClearLedger<small>VENDOR OPERATIONS</small></span></a>
      <div className="header-right"><span className={`connection ${currentError ? 'offline' : ''}`}><span/>{currentError ? 'Connection issue' : loading ? 'Connecting…' : 'Workspace connected'}</span><span className="avatar" aria-label="Operations workspace">OP</span></div>
    </div></header>

    <main id="main" className="page-shell">
      <div className="breadcrumb"><span>Operations</span><Icon name="chevron"/><span>Vendor payouts</span></div>
      <section className="page-heading">
        <div><span className="section-kicker">WEEKLY SETTLEMENTS</span><h1>Every shipment. <span>Accounted for.</span></h1><p>Turn delivered shipments into accurate, approved vendor payouts.</p></div>
        <div className="week-picker"><label htmlFor="week">Payout week</label><input id="week" type="week" value={week} onChange={event => { setWeek(event.target.value); setPage(1); setNotice(null); }} aria-invalid={!validWeek} disabled={mutationBusy}/><span>{weekLabel(week)}</span></div>
      </section>

      {!validWeek && <div className="notice error" role="alert"><Icon name="info"/><span>Select a valid ISO week to view or calculate payouts.</span></div>}
      {notice && <div className={`notice ${notice.kind}`} role={notice.kind === 'error' ? 'alert' : 'status'}><Icon name={notice.kind === 'error' ? 'info' : 'check'}/><span>{notice.message}</span><button aria-label="Dismiss notification" onClick={() => setNotice(null)}><Icon name="close"/></button></div>}

      {uploadReport?.recorded && week === demoPreview?.week && <section className="notice success" aria-label="Recorded demo import"><Icon name="file"/><span><strong>Recorded demo import</strong> · {formatCount(uploadReport.result.total_rows)} rows: {formatCount(uploadReport.result.inserted)} accepted · {formatCount(uploadReport.result.errors.length)} rejected. <a href="#report-heading">View report</a></span></section>}

      <div className="stats-context">
        <span><strong>{data ? formatCount(data.total) : '—'}</strong> vendor payouts for {week || 'the selected week'}</span>
        <span><strong>{data ? formatCount(draftCount) : '—'}</strong> awaiting approval on this page</span>
      </div>
      <section className="stats-grid" aria-label="Payout overview" aria-live="polite">
        <Stat icon="wallet" label="Total net payout" value={data ? formatPaise(net) : '—'} detail="All statuses on this page · after 2% TDS"/>
        <Stat icon="check" label="Sent amount" value={data ? formatPaise(sentNet) : '—'} detail="Marked sent on this page"/>
        <Stat icon="clock" label="Remaining payable" value={data ? formatPaise(remainingNet) : '—'} detail="Draft + approved on this page"/>
      </section>

      <div className="workspace-grid">
        <div className="main-column">
          <section className="workflow-strip" aria-label="Payout workflow">
            <div><span className="step-number">1</span><div><strong>Import shipments</strong><small>Validate your CSV</small></div></div><Icon name="chevron"/>
            <div><span className="step-number">2</span><div><strong>Calculate & review</strong><small>Check every payout</small></div></div><Icon name="chevron"/>
            <div><span className="step-number last"><Icon name="check"/></span><div><strong>Approve & send</strong><small>One clear workflow</small></div></div>
          </section>

          <section className="panel payouts-panel" aria-labelledby="payout-heading">
            <div className="panel-heading"><div><div className="title-line"><h2 id="payout-heading">Weekly payouts</h2><span className="count-chip">{data?.total ?? '—'}</span></div><p>{weekLabel(week)} <span className="dot-separator">·</span> Sorted by vendor</p></div><div className="table-actions"><button className="icon-button" aria-label="Refresh payouts" onClick={() => setRefresh(value => value + 1)} disabled={loading || mutationBusy || !validWeek}><Icon name="refresh" className={loading ? 'spin' : ''}/></button><button className="button primary" onClick={calculate} disabled={!validWeek || mutationBusy} title="Create or refresh draft payouts for the selected week">{calculating ? <><span className="spinner"/>Calculating…</> : <><Icon name="refresh"/>Calculate payouts</>}</button></div></div>
            <div className="table-wrap" aria-busy={loading}>
              <table><caption className="sr-only">Vendor payouts for {week}; amounts in Indian rupees</caption><thead><tr><th scope="col">Vendor</th><th scope="col" className="number">Shipments</th><th scope="col" className="number">Gross</th><th scope="col" className="number">TDS <span>(2%)</span></th><th scope="col" className="number">Net payout</th><th scope="col">Status</th><th scope="col" className="action-cell">Action</th></tr></thead>
                <tbody>
                  {loading && !data ? Array.from({ length: 4 }, (_, row) => <tr className="skeleton-row" key={row} aria-hidden="true">{Array.from({ length: 7 }, (_, column) => <td key={column}><span className="skeleton"/></td>)}</tr>) : null}
                  {!loading && data && !currentError && data.items.map(payout => <tr key={payout.id}><td><div className="vendor-cell"><span className="vendor-avatar">{payout.vendor_code.slice(0, 2).toUpperCase()}</span><div><strong>{payout.vendor_code}</strong><small>Delivery vendor</small></div></div></td><td className="number">{formatCount(payout.shipment_count)}</td><td className="number amount">{formatMoney(payout.gross)}</td><td className="number amount muted">{formatMoney(payout.tds)}</td><td className="number amount net">{formatMoney(payout.net)}</td><td><Status status={payout.status}/></td><td className="action-cell">{payout.status === 'DRAFT' ? <button className="row-action" disabled={mutationBusy} onClick={() => approve(payout)} aria-label={`Approve payout for ${payout.vendor_code}`}>{pending === payout.id ? 'Approving…' : 'Approve'}<Icon name="arrow"/></button> : payout.status === 'APPROVED' ? <button className="row-action send" disabled={mutationBusy} onClick={() => setSendPayout(payout)} aria-label={`Send payout for ${payout.vendor_code}`}>Send<Icon name="arrow"/></button> : <span className="completed"><Icon name="check"/>Completed</span>}</td></tr>)}
                </tbody>
              </table>
              {!loading && currentError && <div className="empty-state error-state" role="alert"><span className="empty-icon"><Icon name="info"/></span><h3>We couldn’t load your payouts</h3><p>{currentError}</p><button className="button secondary" onClick={() => setRefresh(value => value + 1)}>Try again</button></div>}
              {!loading && !currentError && validWeek && data?.items.length === 0 && <div className="empty-state"><span className="empty-icon"><Icon name="inbox"/></span><h3>A fresh week, a clean slate</h3><p>Import your shipment CSV, then calculate payouts for {week}.</p><button className="button secondary" onClick={() => fileInput.current?.click()}><Icon name="upload"/>Choose a CSV file</button></div>}
              {!validWeek && <div className="empty-state"><span className="empty-icon"><Icon name="clock"/></span><h3>Choose your payout week</h3><p>Use the week selector above to start reviewing payouts.</p></div>}
            </div>
            <div className="table-footer"><p>{data && data.total > 0 ? <>Showing <strong>{formatCount((page - 1) * pageSize + 1)}–{formatCount(Math.min(page * pageSize, data.total))}</strong> of <strong>{formatCount(data.total)}</strong> vendors</> : 'No payouts to display'}</p><div className="pagination"><label htmlFor="page-size">Rows</label><select id="page-size" value={pageSize} onChange={event => { setPageSize(Number(event.target.value)); setPage(1); }} disabled={loading || mutationBusy}><option value={10}>10</option><option value={20}>20</option><option value={50}>50</option></select><button className="icon-button previous" aria-label="Previous page" disabled={page <= 1 || loading || mutationBusy || !data} onClick={() => setPage(value => value - 1)}><Icon name="chevron"/></button><span aria-live="polite">{page} / {pageCount}</span><button className="icon-button" aria-label="Next page" disabled={page >= pageCount || loading || mutationBusy || !data} onClick={() => setPage(value => value + 1)}><Icon name="chevron"/></button></div></div>
          </section>

          <div className="footnote"><Icon name="shield"/><p>Draft → Approved → Sent. Approved and sent payouts are preserved when you recalculate.</p></div>
        </div>

        <aside className="side-column" aria-label="Shipment import and rate card">
          <section className="panel import-panel" aria-labelledby="import-heading"><div className="panel-heading compact"><div><span className="mini-kicker">START HERE</span><h2 id="import-heading">Import shipments</h2><p>Good data. Accurate payouts.</p></div><span className="small-icon"><Icon name="upload"/></span></div>
            <div className={`dropzone ${dragging ? 'dragging' : ''} ${file ? 'has-file' : ''}`} onDragOver={event => { event.preventDefault(); if (!uploading) setDragging(true); }} onDragLeave={() => setDragging(false)} onDrop={dropFile}>
              <span className="upload-art"><Icon name={file ? 'file' : 'upload'}/></span><strong>{file ? file.name : 'Drop your shipment CSV'}</strong><p>{file ? `${formatCount(file.size)} bytes · ready to import` : 'or choose a file from your computer'}</p><input type="file" ref={fileInput} accept=".csv,text/csv" className="sr-only" aria-label="Shipment CSV file" disabled={uploading} onChange={event => selectFile(event.target.files?.[0])}/><button className="button secondary small-button" disabled={uploading} onClick={() => fileInput.current?.click()}>{file ? 'Change file' : 'Choose file'}</button><small>CSV format · first row must contain column names</small>
            </div>
            {fileError && <p className="field-error" role="alert">{fileError}</p>}
            <button className="button primary import-button" disabled={!file || uploading || calculating || pending !== null} onClick={upload}>{uploading ? <><span className="spinner"/>Importing shipments…</> : <><Icon name="upload"/>Import shipments</>}</button>
            <button className="text-button sample-button" onClick={downloadSample} disabled={!validWeek}><Icon name="download"/>{demoPreview && week === demoPreview.week ? `Download ${formatCount(demoPreview.result.total_rows)}-row demo CSV` : 'Download sample CSV'}</button>
            <details className="csv-help"><summary>CSV column guide<Icon name="chevron"/></summary><dl><div><dt>vendor_code</dt><dd>Vendor identifier</dd></div><div><dt>shipment_id</dt><dd>Unique across all shipments</dd></div><div><dt>delivered_at</dt><dd>YYYY-MM-DD</dd></div><div><dt>weight_kg</dt><dd>Positive decimal weight</dd></div></dl><p>Valid rows are saved. Duplicates are ignored, and rejected rows are reported.</p></details>
          </section>

          <section className="rate-card" aria-labelledby="rate-heading"><span className="mini-kicker">TRANSPARENT BY DESIGN</span><h2 id="rate-heading">Your rate card</h2><div className="rate-line"><span>First 500 shipments</span><strong>₹12.00 <small>/ each</small></strong></div><div className="rate-line"><span>Shipments 501 onwards</span><strong>₹10.00 <small>/ each</small></strong></div><div className="rate-line"><span>Weight above 5 kg</span><strong>+ ₹2.00 <small>/ each</small></strong></div><div className="rate-tax"><span>TDS deduction</span><strong>2% of gross</strong></div><p>Tiered rates apply per vendor, per ISO week. Exactly 5 kg has no surcharge.</p></section>
        </aside>
      </div>

      {uploadReport && <section className="panel import-report" aria-labelledby="report-heading"><div className="panel-heading"><div><span className="mini-kicker">{uploadReport.recorded ? 'RECORDED SAMPLE IMPORT' : 'IMPORT REPORT'}</span><h2 id="report-heading">Every row, accounted for.</h2><p>{uploadReport.name}{uploadReport.recorded && demoPreview ? ` · ${demoPreview.week}` : ''}</p></div><span className="report-done"><Icon name="check"/>{uploadReport.recorded ? 'Recorded sample import' : 'Import complete'}</span></div><div className="report-metrics"><div><span>Total rows</span><strong>{formatCount(uploadReport.result.total_rows)}</strong></div><div><span>Inserted</span><strong className="green">{formatCount(uploadReport.result.inserted)}</strong></div><div><span>Duplicates ignored</span><strong>{formatCount(uploadReport.result.duplicates)}</strong></div><div><span>Rejected</span><strong className={uploadReport.result.errors.length ? 'red' : ''}>{formatCount(uploadReport.result.errors.length)}</strong></div></div>{uploadReport.result.errors.length > 0 ? <div className="rejections"><h3>Rows that need your attention</h3><p>CSV row numbers include the header. Correct these rows and upload again; existing shipments won’t be counted twice.</p><div className="rejection-scroll"><table><thead><tr><th scope="col">CSV row</th><th scope="col">Reason</th></tr></thead><tbody>{uploadReport.result.errors.map((error, index) => <tr key={`${error.row}-${index}`}><td><span className="row-number">{error.row}</span></td><td>{error.reason}</td></tr>)}</tbody></table></div></div> : <div className="clean-import"><Icon name="check"/>No rejected rows. You’re ready to calculate payouts.</div>}</section>}

      <footer className="page-footer"><span>ClearLedger <span>·</span> Vendor payout workspace</span><span>Amounts in INR <span>·</span> ISO weeks, Monday–Sunday</span></footer>
    </main>
    {sendPayout && <ConfirmSend payout={sendPayout} busy={pending === sendPayout.id} onCancel={closeSend} onConfirm={confirmSend}/>}
  </>;
}
