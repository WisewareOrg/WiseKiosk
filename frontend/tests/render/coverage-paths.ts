import { fileURLToPath } from 'node:url';

/**
 * Where each coverage-project worker writes its accumulated coverage, one file per worker
 * (`coverageMap`'s teardown in `harness.ts`); `coverage-teardown.ts` merges every file here once all
 * workers have exited.
 */
export const RENDER_RAW_DIR: string = fileURLToPath(new URL('../../coverage/render/raw', import.meta.url));
