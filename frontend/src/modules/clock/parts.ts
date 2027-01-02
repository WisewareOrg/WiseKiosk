/** Reads the named part out of a `formatToParts()` result. */
export function partValue(parts: readonly Intl.DateTimeFormatPart[], type: Intl.DateTimeFormatPartTypes): string {
  return parts.find((part) => part.type === type)!.value;
}
