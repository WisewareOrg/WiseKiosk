import validate from 'virtual:config-validator';

import type { WiseKioskDisplayConfiguration } from './types';

/** The shortest rotation interval, in seconds, a camping turn needs (SRS092). */
const CAMPING_MINIMUM_INTERVAL = 12.21;
/** Seconds a camping photo needs, so an interval's floor is this times the photo count (SRS092). */
const CAMPING_SECONDS_PER_PHOTO = 6;
/** The camping interval used when a placement names none and the floor is lower (SRS092). */
const CAMPING_DEFAULT_INTERVAL = 45;

/** One thing wrong with a configuration, in the terms an operator edits it in. */
export interface ConfigurationFault {
  /** A JSON Pointer to the offending value; the empty string names the document itself. */
  readonly where: string;
  readonly what: string;
}

export type ValidationResult =
  | { readonly valid: true; readonly configuration: WiseKioskDisplayConfiguration }
  | { readonly valid: false; readonly faults: readonly ConfigurationFault[] };

/**
 * Runs the one validator the schema's rules are enforced by
 * ([ADR 0007 rev 2](../../../docs/decisions/0007-config-validation-allocation.md)) over a parsed
 * configuration, reporting every fault rather than the first. The validator writes the schema's
 * defaults into `value` in place as it runs, so a caller keeps the returned `configuration` and
 * lets the argument go; the fill lands on the rejection path too, where the mutated value is
 * discarded with the rest.
 */
export function validateConfiguration(value: unknown): ValidationResult {
  const accepted = validate(value);
  const faults = accepted
    ? []
    : (validate.errors ?? []).map(
        (error): ConfigurationFault => ({
          where: error.instancePath,
          what: describe(error),
        }),
      );
  checkCampingInterval(value, faults);

  if (accepted && faults.length === 0) {
    return { valid: true, configuration: value as WiseKioskDisplayConfiguration };
  }

  // A validator that rejects a value and reports nothing would otherwise render an empty report,
  // which reads as a page that decided nothing rather than one that rejected the configuration.
  return {
    valid: false,
    faults: faults.length > 0 ? faults : [{ where: '', what: 'is not a valid configuration' }],
  };
}

/** The validator's own message, widened with the parameters an operator needs to act on it. */
function describe(error: { keyword: string; message?: string; params: Record<string, unknown> }) {
  const message = error.message ?? 'is not valid';
  if (error.keyword === 'additionalProperties') {
    return `${message}: ${String(error.params.additionalProperty)}`;
  }
  if (error.keyword === 'enum' && Array.isArray(error.params.allowedValues)) {
    return `${message}: ${error.params.allowedValues.join(', ')}`;
  }
  if (error.keyword === 'required') {
    return `${message}: ${String(error.params.missingProperty)}`;
  }
  return message;
}

/**
 * Applies the camping interval's rule, which depends on the photo count and so is not the
 * schema's to state (SRS092): an omitted interval takes the longer of the default and the floor,
 * and an interval below the floor is a fault. Runs on a value the validator may have rejected, so
 * the report stays every fault.
 */
function checkCampingInterval(value: unknown, faults: ConfigurationFault[]): void {
  const modules = (value as { modules?: unknown } | null)?.modules;
  if (!Array.isArray(modules)) return;
  modules.forEach((placement: unknown, index) => {
    const entry = placement as { module?: unknown; options?: unknown } | null;
    if (entry?.module !== 'camping') return;
    const options = entry.options as Record<string, unknown> | null;
    if (typeof options !== 'object' || options === null) return;
    const photos = options.photos_per_campground;
    if (typeof photos !== 'number') return;
    const floor = Math.max(CAMPING_MINIMUM_INTERVAL, CAMPING_SECONDS_PER_PHOTO * photos);
    const interval = options.rotation_interval_seconds;
    if (interval === undefined) {
      options.rotation_interval_seconds = Math.max(CAMPING_DEFAULT_INTERVAL, floor);
    } else if (typeof interval === 'number' && interval < floor) {
      faults.push({
        where: `/modules/${index}/options/rotation_interval_seconds`,
        what: `must be >= ${floor}`,
      });
    }
  });
}
