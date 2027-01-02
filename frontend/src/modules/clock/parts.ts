/**
 * Reads the named part out of a `formatToParts()` result. The part must be present: it throws when
 * it is not, and `dayPeriod` is absent in 24-hour form.
 */
export function partValue(parts: readonly Intl.DateTimeFormatPart[], type: Intl.DateTimeFormatPartTypes): string {
  return parts.find((part) => part.type === type)!.value;
}
