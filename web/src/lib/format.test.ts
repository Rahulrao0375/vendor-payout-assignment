import { describe, expect, it } from 'vitest';
import { amountToPaise, formatMoney, formatPaise, isoWeek, sampleCsv, weekStart } from './format';

describe('exact money display', () => {
  it('formats the assignment worked example without changing any paise', () => {
    expect(formatMoney('6220.00')).toBe('₹6,220.00');
    expect(formatMoney('124.40')).toBe('₹124.40');
    expect(formatMoney('6095.60')).toBe('₹6,095.60');
  });
  it('totals decimals exactly and supports values beyond JS safe integers', () => {
    expect(formatPaise(amountToPaise('0.10') + amountToPaise('0.20'))).toBe('₹0.30');
    expect(amountToPaise('9007199254740993.99')).toBe(900719925474099399n);
    expect(formatMoney('9007199254740993.99')).toMatch(/\.99$/);
  });
  it('rejects malformed amounts instead of silently displaying zero', () => {
    for (const input of ['NaN', '1.1', '-1.00', '1.001', '']) expect(() => amountToPaise(input)).toThrow();
    expect(() => formatPaise(-1n)).toThrow();
  });
});

describe('ISO week handling', () => {
  it('resolves Monday and validates a week at year boundaries', () => {
    expect(weekStart('2026-W47')?.toISOString().slice(0, 10)).toBe('2026-11-16');
    expect(weekStart('2020-W53')?.toISOString().slice(0, 10)).toBe('2020-12-28');
    expect(weekStart('2021-W01')?.toISOString().slice(0, 10)).toBe('2021-01-04');
    expect(isoWeek(new Date(2021, 0, 1))).toBe('2020-W53');
    expect(isoWeek(new Date(2024, 11, 30))).toBe('2025-W01');
  });
  it('rejects malformed or nonexistent ISO weeks', () => {
    for (const value of ['', '2026-W00', '2026-W54', '2021-W53', '2026-W1', '2026-47', '0000-W01']) expect(weekStart(value)).toBeNull();
  });
  it('creates sample shipments inside the currently selected week', () => {
    const rows = sampleCsv('2026-W47').trim().split('\n');
    expect(rows).toHaveLength(4);
    expect(rows[0]).toBe('vendor_code,shipment_id,delivered_at,weight_kg');
    expect(rows[1]).toContain('2026-11-16');
    expect(rows[3]).toContain('2026-11-18');
  });
});
