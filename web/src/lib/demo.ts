import recordedImport from '../data/demo-import.json';
import type { UploadResult } from '../types';

export interface DemoImportPreview {
  week: string;
  name: string;
  result: UploadResult;
}

const preview: DemoImportPreview = recordedImport;

/** A recorded API result for the hosted sample, never a visitor's new upload. */
export function getDemoImportPreview(): DemoImportPreview | null {
  return import.meta.env.VITE_DEMO_PREVIEW === 'true' ? preview : null;
}
