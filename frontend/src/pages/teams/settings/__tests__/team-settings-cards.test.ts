import { teamSettingsCardsFor } from '../team-settings-cards'

describe('teamSettingsCardsFor', () => {
  it('lists every team-scoped configuration page (#540, #541, #506, #736, #836, #1269)', () => {
    expect(teamSettingsCardsFor('team-a').map(c => c.title)).toEqual([
      'Search Settings',
      'Resource Freshness',
      'Model Providers',
      'Embedding Providers',
      'Email Provider',
      'GitHub Integration',
      'Artifact Types',
      'Statuses',
      'Audit',
    ])
  })

  it('points each card at its own route segment', () => {
    expect(teamSettingsCardsFor('team-a').map(c => c.href)).toEqual([
      '/teams/team-a/settings/search',
      '/teams/team-a/settings/freshness',
      '/teams/team-a/settings/model-providers',
      '/teams/team-a/settings/embedding-providers',
      '/teams/team-a/settings/email-provider',
      '/teams/team-a/settings/integrations/github',
      '/teams/team-a/settings/customization',
      '/teams/team-a/settings/statuses',
      '/teams/team-a/settings/audit',
    ])
  })

  it('marks the audit card owner/admin-only, and leaves every other card open', () => {
    // The audit log is the compensating control for cross-team copy (#827) and
    // its endpoint is gated on `team.settings.update` (#832). A card without a
    // `permission` is shown to every member — that is the default, so a new
    // gated card must opt in explicitly.
    const cards = teamSettingsCardsFor('team-a')
    const gated = cards.filter(c => c.permission)

    expect(gated.map(c => c.title)).toEqual(['Audit'])
    expect(gated[0].permission).toBe('team.settings.update')
  })

  it('scopes every card href to the given team id', () => {
    // The mistake this guards: an href missing the id would send the user to
    // whichever team happened to be ambient - the exact problem epic #536
    // exists to remove. Stays meaningful as #541 adds more cards.
    for (const card of teamSettingsCardsFor('team-b')) {
      expect(card.href).toMatch(/^\/teams\/team-b\/settings\//)
    }
  })

  it('keeps the "Artifact Types" title for the customization route', () => {
    // `customization` is the route segment only; the user-facing name is
    // Artifact Types, exactly as on the personal hub.
    const card = teamSettingsCardsFor('team-a').find(c =>
      c.href.endsWith('/customization')
    )
    expect(card?.title).toBe('Artifact Types')
  })

  it('gives every card a distinct icon', () => {
    // Cards are visually indistinguishable if two share a glyph.
    const icons = teamSettingsCardsFor('team-a').map(c => c.icon)
    expect(new Set(icons).size).toBe(icons.length)
  })

  it('shows a manager every card: each one is a management surface (#1817)', () => {
    // An organization admin who is not in the team gets the management
    // permissions and no content ones (#1744). Every page behind these cards
    // calls only operations `internal/authz/surface_registry.go` classifies
    // `management` (search, freshness rules, model/embedding/email providers,
    // the GitHub App, artifact types, statuses, settings/audit), so the hub
    // needs no content gate. A new card that reads content must gate itself
    // and update this test.
    const managerPermissions: string[] = [
      'team.update',
      'team.delete',
      'team.settings.update',
      'member.add',
      'member.remove',
      'member.role.update',
    ]
    const cards = teamSettingsCardsFor('team-a')
    const visible = cards.filter(
      c => !c.permission || managerPermissions.includes(c.permission)
    )

    expect(visible).toEqual(cards)
  })
})
