const integerFormatter = new Intl.NumberFormat('en-IN', { maximumFractionDigits: 0 });

/** Keep every paise exact, including when totaling multiple API amounts. */
export function amountToPaise(value: string): bigint {
  if (!/^\d+\.\d{2}$/.test(value)) throw new Error(`Invalid monetary amount: ${value}`);
  const [whole, fraction] = value.split('.');
  return BigInt(whole) * 100n + BigInt(fraction);
}

export function formatPaise(paise: bigint): string {
  if (paise < 0n) throw new Error('A payout amount cannot be negative.');
  return `₹${integerFormatter.format(paise / 100n)}.${(paise % 100n).toString().padStart(2, '0')}`;
}

export const formatMoney = (value: string) => formatPaise(amountToPaise(value));
export const formatCount = (value: number) => integerFormatter.format(value);

export function isoWeek(date = new Date()): string {
  const day = new Date(Date.UTC(date.getFullYear(), date.getMonth(), date.getDate()));
  day.setUTCDate(day.getUTCDate() + 4 - (day.getUTCDay() || 7));
  const yearStart = new Date(Date.UTC(day.getUTCFullYear(), 0, 1));
  const week = Math.ceil(((day.getTime() - yearStart.getTime()) / 86400000 + 1) / 7);
  return `${day.getUTCFullYear()}-W${String(week).padStart(2, '0')}`;
}

export function weekStart(week: string): Date | null {
  const match = /^(\d{4})-W(\d{2})$/.exec(week);
  if (!match) return null;
  const year = Number(match[1]);
  const number = Number(match[2]);
  if (year < 1 || number < 1 || number > 53) return null;
  const january4 = new Date(0);
  january4.setUTCFullYear(year, 0, 4);
  january4.setUTCHours(0, 0, 0, 0);
  january4.setUTCDate(january4.getUTCDate() - (january4.getUTCDay() || 7) + 1 + (number - 1) * 7);
  // Thursday is always inside the ISO week-year; this also rejects nonexistent W53.
  const thursday = new Date(january4);
  thursday.setUTCDate(thursday.getUTCDate() + 3);
  if (thursday.getUTCFullYear() !== year) return null;
  return january4;
}

export function weekLabel(week: string): string {
  const start = weekStart(week);
  if (!start) return 'Choose a valid ISO week';
  const end = new Date(start);
  end.setUTCDate(end.getUTCDate() + 6);
  const formatter = new Intl.DateTimeFormat('en-IN', { day: 'numeric', month: 'short', timeZone: 'UTC' });
  return `${formatter.format(start)} – ${formatter.format(end)}, ${end.getUTCFullYear()}`;
}

export function sampleCsv(week: string): string {
  const start = weekStart(week);
  if (!start) throw new Error('Select a valid week first.');
  const date = (offset: number) => {
    const day = new Date(start);
    day.setUTCDate(day.getUTCDate() + offset);
    return day.toISOString().slice(0, 10);
  };
  return `vendor_code,shipment_id,delivered_at,weight_kg\nV001,SAMPLE-${week}-001,${date(0)},2.5\nV001,SAMPLE-${week}-002,${date(1)},6.0\nV002,SAMPLE-${week}-003,${date(2)},1.2\n`;
}
