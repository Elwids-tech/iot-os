/** A number written as text: a spreadsheet reads it as that number, so it stays as it is. */
const PLAIN_NUMBER = /^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?$/

/**
 * One CSV cell. Text a spreadsheet would run as a formula (=, +, -, @, tab or
 * CR first) gets a leading quote; numbers stay numeric, negatives included.
 */
export function csvCell(value: unknown) {
  let text = value === null || value === undefined ? "" : String(value)
  if (typeof value === "string" && /^[=+\-@\t\r]/.test(value) && !PLAIN_NUMBER.test(value)) text = "'" + text
  return /[",\r\n]/.test(text) ? `"${text.replaceAll('"', '""')}"` : text
}
