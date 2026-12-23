export const NAME_MAX = 100
export const DESCRIPTION_MAX = 500

export interface TeamFormErrors {
  name?: string
  description?: string
}

/** The create-team form's checks, which mirror the server's limits. */
export function validateTeamForm(
  name: string,
  description: string
): TeamFormErrors {
  const errors: TeamFormErrors = {}
  if (!name.trim()) {
    errors.name = 'Team name is required'
  } else if (name.length > NAME_MAX) {
    errors.name = `Team name must not exceed ${String(NAME_MAX)} characters`
  }
  if (description.length > DESCRIPTION_MAX) {
    errors.description = `Description must not exceed ${String(DESCRIPTION_MAX)} characters`
  }
  return errors
}
