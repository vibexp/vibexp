/**
 * A bare RFC 5322 dot-atom address: the shape the server's check
 * (`mail.ParseAddress` round-tripping to the same string) accepts. Anything else
 * — `boss`, `john..doe@corp.com`, `<a@b.co>`, `"a"@b.co` — is answered with a
 * 400, so it must never leave the browser. Non-ASCII is allowed, as Go's parser
 * allows UTF-8 atoms (RFC 6532); quoted local parts and domain literals are
 * refused, being valid but vanishingly rare.
 */
const ATOM = "[\\w!#$%&'*+/=?^`{|}~\\u0080-\\uffff-]+"
const DOT_ATOM = `${ATOM}(?:\\.${ATOM})*`
const EMAIL = new RegExp(`^${DOT_ATOM}@${DOT_ATOM}$`, 'u')

/** The trimmed address, or `undefined` when blank or not an address. */
export function emailParam(value: string | undefined): string | undefined {
  const trimmed = value?.trim() ?? ''
  return EMAIL.test(trimmed) ? trimmed : undefined
}
