/**
 * The organization slug rule, shared by the create and edit dialogs so both
 * check a slug exactly as the server does (`AdminOrganizationCreateRequest`
 * and `AdminOrganizationUpdateRequest` carry the same pattern).
 */
export const ORGANIZATION_SLUG_PATTERN = /^[a-z0-9]+(-[a-z0-9]+)*$/

export const ORGANIZATION_SLUG_RULE =
  'Slug must contain lowercase letters, digits and single hyphens between them.'

/** Returns the validation message for an invalid slug, or null when it is valid. */
export function organizationSlugError(slug: string): string | null {
  return ORGANIZATION_SLUG_PATTERN.test(slug) ? null : ORGANIZATION_SLUG_RULE
}
