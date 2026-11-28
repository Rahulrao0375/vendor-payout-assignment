export type PayoutStatus = 'DRAFT' | 'APPROVED' | 'SENT';

export interface Payout {
  id: string;
  vendor_code: string;
  week: string;
  shipment_count: number;
  gross: string;
  tds: string;
  net: string;
  status: PayoutStatus;
}

export interface PayoutPage {
  items: Payout[];
  page: number;
  page_size: number;
  total: number;
}

export interface UploadResult {
  total_rows: number;
  inserted: number;
  duplicates: number;
  errors: Array<{ row: number; reason: string }>;
}

export interface CalculateResult {
  week: string;
  payout_count: number;
  payouts: Payout[];
}
