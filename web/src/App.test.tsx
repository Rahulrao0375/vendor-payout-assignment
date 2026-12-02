import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import App from './App';
import { api, ApiError } from './lib/api';
import { isoWeek } from './lib/format';
import recordedDemo from './data/demo-import.json';
import type { Payout, PayoutPage } from './types';

vi.mock('./lib/api', async importOriginal => {
  const original = await importOriginal<typeof import('./lib/api')>();
  return { ...original, api: { list: vi.fn(), upload: vi.fn(), calculate: vi.fn(), approve: vi.fn(), send: vi.fn() } };
});

const payout = (id: string, vendor: string, status: Payout['status'] = 'DRAFT'): Payout => ({ id, vendor_code: vendor, week: '2026-W47', shipment_count: 520, gross: '6220.00', tds: '124.40', net: '6095.60', status });
const paged = (items: Payout[], page = 1, total = items.length): PayoutPage => ({ items, page, page_size: 10, total });
const draft = payout('draft-id', 'V001');
const approved = payout('approved-id', 'V002', 'APPROVED');
const sent = payout('sent-id', 'V003', 'SENT');
const demoWeek = recordedDemo.week;
const otherWeek = demoWeek === '2026-W48' ? '2026-W49' : '2026-W48';

beforeEach(() => {
  vi.resetAllMocks();
  vi.stubEnv('VITE_DEMO_PREVIEW', 'false');
  window.sessionStorage.clear();
  vi.mocked(api.list).mockResolvedValue(paged([draft, approved, sent]));
});

afterEach(() => {
  vi.unstubAllEnvs();
});

describe('recorded public demo preview', () => {
  it('keeps the normal dashboard on the current week with no recorded upload', async () => {
    render(<App />);
    await screen.findByText('V001');
    expect(screen.getByLabelText('Payout week')).toHaveValue(isoWeek());
    expect(screen.queryByRole('region', { name: 'Recorded demo import' })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Every row, accounted for.' })).not.toBeInTheDocument();
    expect(api.upload).not.toHaveBeenCalled();
  });

  it('opens the configured demo week and accurately labels its recorded import report', async () => {
    vi.stubEnv('VITE_DEMO_PREVIEW', 'true');
    render(<App />);
    await screen.findByText('V001');
    expect(screen.getByLabelText('Payout week')).toHaveValue(demoWeek);
    expect(api.list).toHaveBeenCalledWith(demoWeek, 1, 10, expect.any(AbortSignal));

    const summary = screen.getByRole('region', { name: 'Recorded demo import' });
    expect(summary).toHaveTextContent('10,000 rows');
    expect(summary).toHaveTextContent('9,500 accepted');
    expect(summary).toHaveTextContent('500 rejected');
    const report = screen.getByRole('heading', { name: 'Every row, accounted for.' }).closest('section')!;
    expect(within(report).getByText('Recorded sample import', { exact: true })).toBeInTheDocument();
    expect(report).toHaveTextContent('demo_10000.csv');
    expect(report).toHaveTextContent(demoWeek);
    expect(within(report).getByText('Total rows').parentElement).toHaveTextContent('10,000');
    expect(within(report).getByText('Inserted').parentElement).toHaveTextContent('9,500');
    expect(within(report).getByText('Rejected').parentElement).toHaveTextContent('500');
    expect(within(report).getAllByRole('row')).toHaveLength(501);
    expect(api.upload).not.toHaveBeenCalled();
  });

  it('clears the recorded snapshot when a visitor chooses a file and shows only their actual result', async () => {
    vi.stubEnv('VITE_DEMO_PREVIEW', 'true');
    vi.mocked(api.upload).mockResolvedValue({ total_rows: 3, inserted: 2, duplicates: 0, errors: [{ row: 4, reason: 'weight_kg must be greater than 0' }] });
    render(<App />);
    await screen.findByText('V001');
    expect(screen.getByRole('region', { name: 'Recorded demo import' })).toBeInTheDocument();

    const file = new File(['vendor_code,shipment_id,delivered_at,weight_kg\nV001,NEW-1,2026-11-16,2\nV001,NEW-2,2026-11-16,3\nV001,NEW-3,2026-11-16,0'], 'reviewer.csv', { type: 'text/csv' });
    await userEvent.upload(screen.getByLabelText('Shipment CSV file'), file);
    expect(screen.queryByRole('region', { name: 'Recorded demo import' })).not.toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'Every row, accounted for.' })).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Import shipments' }));

    await waitFor(() => expect(api.upload).toHaveBeenCalledWith(file));
    const report = (await screen.findByRole('heading', { name: 'Every row, accounted for.' })).closest('section')!;
    expect(within(report).getByText('reviewer.csv')).toBeInTheDocument();
    expect(within(report).getByText('Inserted').parentElement).toHaveTextContent('2');
    expect(within(report).getByText('Rejected').parentElement).toHaveTextContent('1');
    expect(within(report).getByText('Import complete')).toBeInTheDocument();
    expect(within(report).queryByText('Recorded sample import', { exact: true })).not.toBeInTheDocument();
    expect(within(report).queryByText('9,500')).not.toBeInTheDocument();
    expect(within(report).getAllByRole('row')).toHaveLength(2);
  });

  it('does not restore the demo week after a visitor chooses another week and refreshes', async () => {
    vi.stubEnv('VITE_DEMO_PREVIEW', 'true');
    render(<App />);
    await screen.findByText('V001');
    fireEvent.change(screen.getByLabelText('Payout week'), { target: { value: otherWeek } });
    await waitFor(() => expect(api.list).toHaveBeenLastCalledWith(otherWeek, 1, 10, expect.any(AbortSignal)));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Refresh payouts' })).toBeEnabled());
    await userEvent.click(screen.getByRole('button', { name: 'Refresh payouts' }));
    await waitFor(() => expect(api.list).toHaveBeenCalledTimes(3));
    expect(screen.getByLabelText('Payout week')).toHaveValue(otherWeek);
    expect(api.list).toHaveBeenLastCalledWith(otherWeek, 1, 10, expect.any(AbortSignal));
  });

  it('downloads the actual large-demo CSV only for the configured demo week', async () => {
    vi.stubEnv('VITE_DEMO_PREVIEW', 'true');
    let download: { path: string; name: string } | undefined;
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      download = { path: new URL(this.href).pathname, name: this.download };
    });
    render(<App />);
    await screen.findByText('V001');
    await userEvent.click(screen.getByRole('button', { name: 'Download 10,000-row demo CSV' }));
    expect(download).toEqual({ path: '/demo_10000.csv', name: 'demo_10000.csv' });
    fireEvent.change(screen.getByLabelText('Payout week'), { target: { value: otherWeek } });
    expect(screen.getByRole('button', { name: 'Download sample CSV' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Download 10,000-row demo CSV' })).not.toBeInTheDocument();
  });
});

describe('vendor payout dashboard', () => {
  it('renders exact amounts and exposes only legal next-step actions', async () => {
    render(<App />);
    expect(await screen.findByText('V001')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Approve payout for V001' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Send payout for V002' })).toBeEnabled();
    expect(screen.queryByRole('button', { name: /Send payout for V001/ })).not.toBeInTheDocument();
    const sentRow = screen.getByText('V003').closest('tr')!;
    expect(within(sentRow).getByText('Completed')).toBeInTheDocument();
    expect(within(sentRow).queryByRole('button')).not.toBeInTheDocument();
    expect(within(sentRow).getByText('₹6,095.60')).toBeInTheDocument();
    expect(screen.getByText('₹18,286.80')).toBeInTheDocument();
  });

  it('approves a draft and refreshes its status', async () => {
    let current = paged([draft]);
    vi.mocked(api.list).mockImplementation(async () => current);
    vi.mocked(api.approve).mockImplementation(async () => { current = paged([{ ...draft, status: 'APPROVED' }]); return current.items[0]; });
    render(<App />);
    await userEvent.click(await screen.findByRole('button', { name: 'Approve payout for V001' }));
    expect(api.approve).toHaveBeenCalledWith('draft-id');
    expect(await screen.findByRole('button', { name: 'Send payout for V001' })).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent('V001 approved');
  });

  it('separates page total, sent amount and remaining payable', async () => {
    render(<App />);
    await screen.findByText('V001');
    const card = (label: string) => within(screen.getByText(label).closest('article')!);
    expect(card('Total net payout').getByText('₹18,286.80')).toBeInTheDocument();
    expect(card('Sent amount').getByText('₹6,095.60')).toBeInTheDocument();
    expect(card('Remaining payable').getByText('₹12,191.20')).toBeInTheDocument();
    expect(card('Remaining payable').getByText('Draft + approved on this page')).toBeInTheDocument();
  });

  it('keeps approved amounts payable, deducts only a successful send and refreshes accurately', async () => {
    const first = { ...draft, net: '5246.92' };
    const second = { ...approved, status: 'DRAFT' as const, net: '5246.92' };
    let current = paged([first, second]);
    vi.mocked(api.list).mockImplementation(async () => current);
    vi.mocked(api.approve).mockImplementation(async id => {
      current = paged(current.items.map(item => item.id === id ? { ...item, status: 'APPROVED' } : item));
      return current.items.find(item => item.id === id)!;
    });
    vi.mocked(api.send).mockRejectedValueOnce(new ApiError(0, 'network_error', 'Send failed. Retry safely.'))
      .mockImplementationOnce(async id => {
        current = paged(current.items.map(item => item.id === id ? { ...item, status: 'SENT' } : item));
        return current.items.find(item => item.id === id)!;
      });
    render(<App />);
    await screen.findByText('V001');
    const value = (label: string) => screen.getByText(label).closest('article')!.querySelector('strong');
    expect(value('Remaining payable')).toHaveTextContent('₹10,493.84');
    await userEvent.click(screen.getByRole('button', { name: 'Approve payout for V001' }));
    await screen.findByRole('button', { name: 'Send payout for V001' });
    expect(value('Remaining payable')).toHaveTextContent('₹10,493.84');
    expect(value('Sent amount')).toHaveTextContent('₹0.00');
    await userEvent.click(screen.getByRole('button', { name: 'Send payout for V001' }));
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Confirm send' }));
    await screen.findByRole('alert');
    expect(value('Remaining payable')).toHaveTextContent('₹10,493.84');
    await userEvent.click(screen.getByRole('button', { name: 'Send payout for V001' }));
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Confirm send' }));
    await waitFor(() => expect(value('Remaining payable')).toHaveTextContent('₹5,246.92'));
    expect(value('Total net payout')).toHaveTextContent('₹10,493.84');
    expect(value('Sent amount')).toHaveTextContent('₹5,246.92');
    await userEvent.click(screen.getByRole('button', { name: 'Refresh payouts' }));
    await waitFor(() => expect(api.list).toHaveBeenCalledTimes(4));
    expect(value('Remaining payable')).toHaveTextContent('₹5,246.92');
  });

  it('shows zero remaining when the page is all sent, and zero totals for an empty page', async () => {
    vi.mocked(api.list).mockResolvedValueOnce(paged([sent])).mockResolvedValueOnce(paged([]));
    render(<App />);
    await screen.findByText('V003');
    const value = (label: string) => screen.getByText(label).closest('article')!.querySelector('strong');
    expect(value('Remaining payable')).toHaveTextContent('₹0.00');
    expect(value('Sent amount')).toHaveTextContent('₹6,095.60');
    await userEvent.click(screen.getByRole('button', { name: 'Refresh payouts' }));
    await screen.findByText('A fresh week, a clean slate');
    for (const label of ['Total net payout', 'Sent amount', 'Remaining payable']) {
      expect(value(label)).toHaveTextContent('₹0.00');
    }
  });

  it('requires send confirmation and reuses an idempotency key after a network failure', async () => {
    vi.mocked(api.send).mockRejectedValueOnce(new ApiError(0, 'network_error', 'Connection interrupted. Retry safely.')).mockResolvedValueOnce({ ...approved, status: 'SENT' });
    render(<App />);
    await userEvent.click(await screen.findByRole('button', { name: 'Send payout for V002' }));
    expect(api.send).not.toHaveBeenCalled();
    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByRole('button', { name: 'Cancel' })).toHaveFocus();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Confirm send' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Connection interrupted');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Send payout for V002' }));
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Confirm send' }));
    await waitFor(() => expect(api.send).toHaveBeenCalledTimes(2));
    const firstKey = vi.mocked(api.send).mock.calls[0][1];
    expect(firstKey).toMatch(/^[\da-f-]{36}$/i);
    expect(vi.mocked(api.send).mock.calls[1][1]).toBe(firstKey);
  });

  it('lets a user cancel a send without mutating anything', async () => {
    render(<App />);
    await userEvent.click(await screen.findByRole('button', { name: 'Send payout for V002' }));
    await userEvent.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(api.send).not.toHaveBeenCalled();
  });

  it('keeps the send key across a reload after the response is lost', async () => {
    vi.mocked(api.send).mockRejectedValueOnce(new ApiError(0, 'network_error', 'Response lost.')).mockResolvedValueOnce({ ...approved, status: 'SENT' });
    const first = render(<App />);
    await userEvent.click(await screen.findByRole('button', { name: 'Send payout for V002' }));
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Confirm send' }));
    await screen.findByRole('alert');
    const initialKey = vi.mocked(api.send).mock.calls[0][1];
    first.unmount();
    render(<App />);
    await userEvent.click(await screen.findByRole('button', { name: 'Send payout for V002' }));
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Confirm send' }));
    await waitFor(() => expect(api.send).toHaveBeenCalledTimes(2));
    expect(vi.mocked(api.send).mock.calls[1][1]).toBe(initialKey);
  });

  it('keeps keyboard focus inside a busy send dialog', async () => {
    let finish!: (payout: Payout) => void;
    vi.mocked(api.send).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
    render(<App />);
    await userEvent.click(await screen.findByRole('button', { name: 'Send payout for V002' }));
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Confirm send' }));
    const dialog = screen.getByRole('dialog');
    expect(dialog).toHaveFocus();
    await userEvent.tab();
    expect(dialog).toHaveFocus();
    await userEvent.keyboard('{Escape}');
    expect(screen.getByRole('dialog')).toBeInTheDocument();
    await act(async () => { finish({ ...approved, status: 'SENT' }); });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('uploads CSV and displays each rejected row without treating valid rows as failed', async () => {
    vi.mocked(api.upload).mockResolvedValue({ total_rows: 4, inserted: 2, duplicates: 1, errors: [{ row: 5, reason: 'invalid delivered_at' }] });
    render(<App />);
    await screen.findByText('V001');
    const file = new File(['vendor_code,shipment_id,delivered_at,weight_kg\nV001,S1,2026-13-01,3'], 'shipments.csv', { type: 'text/csv' });
    await userEvent.upload(screen.getByLabelText('Shipment CSV file'), file);
    await userEvent.click(screen.getByRole('button', { name: 'Import shipments' }));
    expect(api.upload).toHaveBeenCalledWith(file);
    expect(await screen.findByRole('heading', { name: 'Every row, accounted for.' })).toBeInTheDocument();
    expect(screen.getByText('invalid delivered_at')).toBeInTheDocument();
    expect(screen.getByRole('cell', { name: '5' })).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent('2 shipments added; 1 duplicates ignored');
  });

  it('rejects non-CSV files locally', async () => {
    render(<App />);
    fireEvent.change(screen.getByLabelText('Shipment CSV file'), { target: { files: [new File(['bad'], 'data.exe')] } });
    expect(screen.getByRole('alert')).toHaveTextContent('Choose a CSV file');
    expect(screen.getByRole('button', { name: 'Import shipments' })).toBeDisabled();
    expect(api.upload).not.toHaveBeenCalled();
  });

  it('calculates for the selected ISO week and explains an empty result', async () => {
    vi.mocked(api.calculate).mockResolvedValue({ week: '2026-W47', payout_count: 0, payouts: [] });
    render(<App />);
    await screen.findByText('V001');
    fireEvent.change(screen.getByLabelText('Payout week'), { target: { value: '2026-W47' } });
    await waitFor(() => expect(screen.getByRole('button', { name: 'Calculate payouts' })).toBeEnabled());
    await userEvent.click(screen.getByRole('button', { name: 'Calculate payouts' }));
    expect(api.calculate).toHaveBeenCalledWith('2026-W47');
    expect(await screen.findByRole('status')).toHaveTextContent('No shipments found for 2026-W47');
  });

  it('shows a useful retry state for server failures', async () => {
    vi.mocked(api.list).mockRejectedValue(new ApiError(500, 'internal_error', 'Unable to load payouts. Please retry.'));
    render(<App />);
    expect(await screen.findByRole('alert')).toHaveTextContent('Unable to load payouts');
    vi.mocked(api.list).mockResolvedValue(paged([]));
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('A fresh week, a clean slate')).toBeInTheDocument();
  });

  it('loads the next server page instead of slicing a partial local result', async () => {
    vi.mocked(api.list).mockImplementation(async (_week, page) => page === 1 ? paged([draft], 1, 11) : paged([approved], 2, 11));
    render(<App />);
    await screen.findByText('V001');
    await userEvent.click(screen.getByRole('button', { name: 'Next page' }));
    expect(await screen.findByText('V002')).toBeInTheDocument();
    expect(api.list).toHaveBeenLastCalledWith(expect.any(String), 2, 10, expect.any(AbortSignal));
    expect(screen.getByRole('button', { name: 'Next page' })).toBeDisabled();
    expect(screen.getByText('Remaining payable').closest('article')!.querySelector('strong')).toHaveTextContent('₹6,095.60');
  });

  it('does not render a stale response after the week changes', async () => {
    const resolvers: Array<(page: PayoutPage) => void> = [];
    vi.mocked(api.list).mockImplementation(() => new Promise(resolve => { resolvers.push(resolve); }));
    render(<App />);
    const initialWeek = (screen.getByLabelText('Payout week') as HTMLInputElement).value;
    fireEvent.change(screen.getByLabelText('Payout week'), { target: { value: initialWeek === '2026-W48' ? '2026-W47' : '2026-W48' } });
    expect(resolvers).toHaveLength(2);
    await act(async () => { resolvers[1](paged([approved])); });
    expect(screen.getByText('V002')).toBeInTheDocument();
    await act(async () => { resolvers[0](paged([draft])); });
    expect(screen.queryByText('V001')).not.toBeInTheDocument();
    expect(screen.getByText('V002')).toBeInTheDocument();
  });

  it('displays state conflicts and refreshes instead of pretending a transition succeeded', async () => {
    vi.mocked(api.approve).mockRejectedValue(new ApiError(409, 'invalid_transition', 'This payout has already been approved.'));
    render(<App />);
    await userEvent.click(await screen.findByRole('button', { name: 'Approve payout for V001' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('already been approved');
    expect(screen.queryByText('V001 approved. The payout is ready to send.')).not.toBeInTheDocument();
    await waitFor(() => expect(api.list).toHaveBeenCalledTimes(2));
  });
});
