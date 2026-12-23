/**
 * The teams an organization invitation assigns, as shown before accepting.
 * With none, the person lands in their private workspace.
 */
export function InvitationTeams({ teams }: Readonly<{ teams: string[] }>) {
  if (teams.length === 0) {
    return (
      <span className="text-muted-foreground" data-testid="invitation-teams">
        None yet, you start in your private workspace
      </span>
    )
  }
  return (
    <ul className="space-y-0.5 font-medium" data-testid="invitation-teams">
      {teams.map((team, index) => (
        // Two teams may share a name; the preview carries no ids.
        <li key={`${String(index)}-${team}`}>{team}</li>
      ))}
    </ul>
  )
}
