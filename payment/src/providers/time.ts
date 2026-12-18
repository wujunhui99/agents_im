/** End of a date-only UTC string, e.g. "2026-05-01" -> "2026-05-01T23:59:59.999Z". */
export function endOfDateUTC(date: string): string {
  return new Date(`${date}T23:59:59.999Z`).toISOString();
}
