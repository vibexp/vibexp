import { describe, expect, it } from 'vitest'

import { validateTeamForm } from '../createTeamForm'

describe('validateTeamForm', () => {
  it('accepts a name and an empty description', () => {
    expect(validateTeamForm('Platform', '')).toEqual({})
  })

  it('requires a name that is not blank', () => {
    expect(validateTeamForm('   ', '').name).toBe('Team name is required')
  })

  it('caps the name at 100 and the description at 500 characters', () => {
    const errors = validateTeamForm('x'.repeat(101), 'y'.repeat(501))
    expect(errors.name).toBe('Team name must not exceed 100 characters')
    expect(errors.description).toBe(
      'Description must not exceed 500 characters'
    )
    expect(validateTeamForm('x'.repeat(100), 'y'.repeat(500))).toEqual({})
  })
})
