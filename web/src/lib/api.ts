import type { CalculateResult, Payout, PayoutPage, UploadResult } from '../types';

export class ApiError extends Error {
  constructor(public readonly status: number, public readonly code: string, message: string) {
    super(message);
    this.name = 'ApiError';
  }
}

async function request<T>(path: string, options: RequestInit = {}): Promise<T> {
  let response: Response;
  try {
    response = await fetch(`/api${path}`, { ...options, headers: { Accept: 'application/json', ...options.headers } });
  } catch (error) {
    if (error instanceof DOMException && error.name === 'AbortError') throw error;
    throw new ApiError(0, 'network_error', 'Could not reach the server. Check your connection and try again.');
  }
  const body = await response.json().catch(() => null) as { error?: { code?: string; message?: string } } | null;
  if (!response.ok) {
    throw new ApiError(response.status, body?.error?.code || 'request_failed', body?.error?.message || `Request failed (${response.status}). Please try again.`);
  }
  if (body === null) throw new ApiError(response.status, 'invalid_response', 'The server returned an unreadable response. Please try again.');
  return body as T;
}

export const api = {
  list: (week: string, page: number, pageSize: number, signal?: AbortSignal) =>
    request<PayoutPage>(`/payouts?${new URLSearchParams({ week, page: String(page), page_size: String(pageSize) })}`, { signal }),
  upload: (file: File) => {
    const body = new FormData();
    body.append('file', file);
    return request<UploadResult>('/shipments/upload', { method: 'POST', body });
  },
  calculate: (week: string) => request<CalculateResult>(`/payouts/calculate?${new URLSearchParams({ week })}`, { method: 'POST' }),
  approve: (id: string) => request<Payout>(`/payouts/${encodeURIComponent(id)}/approve`, { method: 'POST' }),
  send: (id: string, key: string) => request<Payout>(`/payouts/${encodeURIComponent(id)}/send`, { method: 'POST', headers: { 'Idempotency-Key': key } }),
};
