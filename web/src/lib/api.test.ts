import { afterEach, describe, expect, it, vi } from 'vitest';
import { api } from './api';

afterEach(() => vi.unstubAllGlobals());

describe('API requests', () => {
  it('passes pagination, week and abort signal to the server', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ items: [], page: 2, page_size: 20, total: 0 })));
    vi.stubGlobal('fetch', fetchMock);
    const controller = new AbortController();
    await api.list('2026-W47', 2, 20, controller.signal);
    expect(fetchMock).toHaveBeenCalledWith('/api/payouts?week=2026-W47&page=2&page_size=20', expect.objectContaining({ signal: controller.signal }));
  });
  it('leaves multipart Content-Type to the browser so the boundary stays correct', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ total_rows: 0, inserted: 0, duplicates: 0, errors: [] })));
    vi.stubGlobal('fetch', fetchMock);
    const file = new File(['vendor_code,shipment_id,delivered_at,weight_kg'], 'shipments.csv', { type: 'text/csv' });
    await api.upload(file);
    const [, options] = fetchMock.mock.calls[0];
    expect(options.body).toBeInstanceOf(FormData);
    expect(options.body.get('file')).toBe(file);
    expect(options.headers).not.toHaveProperty('Content-Type');
  });
  it('sends the provided idempotency key and preserves useful conflict errors', async () => {
    const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ error: { code: 'invalid_transition', message: 'Payout is already SENT.' } }), { status: 409 }));
    vi.stubGlobal('fetch', fetchMock);
    await expect(api.send('public-uuid', 'retry-key')).rejects.toMatchObject({ status: 409, code: 'invalid_transition', message: 'Payout is already SENT.' });
    expect(fetchMock).toHaveBeenCalledWith('/api/payouts/public-uuid/send', expect.objectContaining({ method: 'POST', headers: expect.objectContaining({ 'Idempotency-Key': 'retry-key' }) }));
  });
  it('handles network and non-JSON failures without displaying raw server HTML', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')));
    await expect(api.calculate('2026-W47')).rejects.toMatchObject({ status: 0, code: 'network_error' });
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('<html>internal trace</html>', { status: 500 })));
    await expect(api.calculate('2026-W47')).rejects.toMatchObject({ status: 500, message: 'Request failed (500). Please try again.' });
  });
});
