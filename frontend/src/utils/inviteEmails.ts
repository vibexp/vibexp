/**
 * Parsing and validation of the email list typed into an invite dialog,
 * shared by the team and the organization invite dialogs.
 */

/** Splits on commas, semicolons and new lines, dropping blanks. */
export function parseEmails(text: string): string[] {
  return text
    .split(/[,;\n]/)
    .map(email => email.trim())
    .filter(email => email.length > 0)
}

export function validateEmails(emails: string[]): {
  valid: boolean
  errors: string[]
} {
  const errors: string[] = []
  // The first domain label excludes dots so the regex is unambiguous (no
  // super-linear backtracking on hostile input).
  const emailRegex = /^[^\s@]+@[^\s@.]+\.[^\s@]+$/

  emails.forEach((email, index) => {
    if (!emailRegex.test(email)) {
      errors.push(`Invalid email at position ${String(index + 1)}: ${email}`)
    }
  })

  return { valid: errors.length === 0, errors }
}
