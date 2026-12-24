//go:build integration

package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
)

func allowRemovedMember(map[string]models.OrganizationRole, models.OrganizationRole) error {
	return nil
}

func (f *removalFixture) restore(t *testing.T) (*models.RestoredOrganizationMember, error) {
	t.Helper()
	return f.orgs.RestoreMember(context.Background(), repositories.OrganizationMemberRestore{
		OrganizationID: f.orgID, ActorID: f.inviter, UserID: f.member,
		Workspace: models.Team{Name: "Private Workspace", Slug: models.PersonalTeamSlug, Description: "fresh"},
	}, allowRemovedMember)
}

// transferEvent is the audit event of a transfer as the recorder prepares it.
func (f *removalFixture) transferEvent() *models.AuditEvent {
	return &models.AuditEvent{
		ActorType: models.AuditActorUser, ActorUserID: &f.inviter, OrganizationID: &f.orgID,
		Operation: models.AuditOpOrganizationWorkspaceTransferred,
		Source:    models.AuditSourceWeb, Outcome: models.AuditOutcomeSuccess,
	}
}

func (f *removalFixture) transfer(t *testing.T, ownerID, slug string) (*models.OrganizationTeam, error) {
	t.Helper()
	return f.transferWith(ownerID, slug, f.transferEvent())
}

func (f *removalFixture) transferWith(
	ownerID, slug string, event *models.AuditEvent,
) (*models.OrganizationTeam, error) {
	return f.orgs.TransferMemberWorkspace(context.Background(), repositories.OrganizationWorkspaceTransfer{
		OrganizationID: f.orgID, ActorID: f.inviter, UserID: f.member, OwnerID: ownerID,
		Name: "Leaver's notes", Slug: slug, Event: event,
	}, allowRemovedMember)
}

// expire moves the member's purge date into the past.
func (f *removalFixture) expire(t *testing.T) {
	t.Helper()
	f.exec(t, `UPDATE organization_members SET purge_after = now() - interval '1 minute'
		WHERE organization_id = $1 AND user_id = $2`, f.orgID, f.member)
}

// addWorkspaceContent gives the workspace an embedding and an attachment, and
// returns the attachment's object key.
func (f *removalFixture) addWorkspaceContent(t *testing.T) string {
	t.Helper()
	key := "attachments/" + uuid.NewString()
	f.exec(t, `INSERT INTO embeddings (entity_type, entity_id, vector_embeddings, model_id, user_id, team_id)
		VALUES ('prompt', $1, array_fill(0.1, ARRAY[1024])::vector, 'm', $2, $3)`,
		f.workspacePromptID, f.member, f.workspace)
	f.exec(t, `INSERT INTO attachments
		(team_id, user_id, owner_type, owner_id, file_name, content_type, size_bytes, gcs_object_key)
		VALUES ($1, $2, 'prompt', $3, 'a.txt', 'text/plain', 1, $4)`, f.workspace, f.member, f.workspacePromptID, key)
	return key
}

func TestIntegrationOrganizationRestore_GivesTheWorkspaceBack(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	shared := f.team(t, "shared", false)
	at := time.Now()
	require.NoError(t, NewTeamMemberRepository(integrationDB).Create(ctx, &models.TeamMember{
		TeamID: shared, UserID: f.member, Role: models.TeamMemberRoleMember, CreatedAt: at, UpdatedAt: at,
	}))
	f.remove(t)

	var seenRole models.OrganizationRole
	var seen map[string]models.OrganizationRole
	restored, err := f.orgs.RestoreMember(ctx, repositories.OrganizationMemberRestore{
		OrganizationID: f.orgID, ActorID: f.inviter, UserID: f.member,
	}, func(current map[string]models.OrganizationRole, removedRole models.OrganizationRole) error {
		seen, seenRole = current, removedRole
		return nil
	})
	require.NoError(t, err)

	assert.Equal(t, map[string]models.OrganizationRole{f.inviter: models.OrganizationRoleOwner}, seen)
	assert.Equal(t, models.OrganizationRoleMember, seenRole)
	assert.Equal(t, f.workspace, restored.WorkspaceID)
	assert.False(t, restored.WorkspaceCreated)
	assert.Equal(t, "leaver@example.com", restored.Email)
	f.requireWorkspaceOpen(t, true)
	member, err := f.orgs.GetMember(ctx, f.orgID, f.member)
	require.NoError(t, err)
	assert.Nil(t, member.PurgeAfter)
	_, err = NewTeamMemberRepository(integrationDB).GetByTeamAndUser(ctx, shared, f.member)
	assert.ErrorIs(t, err, repositories.ErrTeamMemberNotFound, "team memberships are not restored")

	_, err = f.restore(t)
	assert.ErrorIs(t, err, repositories.ErrOrganizationMemberActive, "an active member is not restored")
}

func TestIntegrationOrganizationRestore_Refusals(t *testing.T) {
	t.Run("past the purge date", func(t *testing.T) {
		f := newRemovalFixture(t)
		f.remove(t)
		f.expire(t)
		_, err := f.restore(t)
		assert.ErrorIs(t, err, repositories.ErrOrganizationMemberPurgeDue)
		_, err = f.transfer(t, f.inviter, "notes")
		assert.ErrorIs(t, err, repositories.ErrOrganizationMemberPurgeDue)
		f.requireWorkspaceOpen(t, false)
	})
	t.Run("never a member", func(t *testing.T) {
		f := newRemovalFixture(t)
		_, err := f.orgs.RestoreMember(context.Background(), repositories.OrganizationMemberRestore{
			OrganizationID: f.orgID, ActorID: f.inviter, UserID: uuid.NewString(),
		}, allowRemovedMember)
		assert.ErrorIs(t, err, repositories.ErrOrganizationMemberNotFound)
	})
	t.Run("the check refuses and nothing changes", func(t *testing.T) {
		f := newRemovalFixture(t)
		f.remove(t)
		refused := errors.New("refused")
		_, err := f.orgs.RestoreMember(context.Background(), repositories.OrganizationMemberRestore{
			OrganizationID: f.orgID, ActorID: f.inviter, UserID: f.member,
		}, func(map[string]models.OrganizationRole, models.OrganizationRole) error { return refused })
		assert.ErrorIs(t, err, refused)
		f.requireWorkspaceOpen(t, false)
	})
}

func TestIntegrationOrganizationTransfer_ConvertsTheWorkspaceInPlace(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	key := f.addWorkspaceContent(t)
	heir := createOrgTestUser(t, "heir").ID
	link := uuid.NewString()
	f.exec(t, `INSERT INTO prompt_shares (id, prompt_id, share_token, share_type, created_by)
		VALUES ($1, $2, $3, 'public', $4)`, link, f.workspacePromptID, link, f.member)
	f.remove(t)

	team, err := f.transfer(t, heir, "leavers-notes")
	require.NoError(t, err)

	assert.Equal(t, f.workspace, team.ID)
	assert.Equal(t, "Leaver's notes", team.Name)
	assert.Equal(t, "leavers-notes", team.Slug)
	assert.Equal(t, heir, team.OwnerID)
	assert.Equal(t, "heir@example.com", team.OwnerEmail)
	assert.Equal(t, 1, team.MemberCount)
	assert.Empty(t, team.Description, "the personal-workspace description does not carry over")
	stored, err := NewTeamRepository(integrationDB).GetByID(ctx, f.workspace)
	require.NoError(t, err)
	assert.False(t, stored.IsPersonal)
	_, err = NewPromptRepository(integrationDB).GetByID(ctx, heir, f.workspace, f.workspacePromptID)
	assert.NoError(t, err, "the new owner reads the content")
	inTeam, content, _ := f.opensWorkspace(t)
	assert.False(t, inTeam || content, "the removed user has no access")
	assert.Zero(t, f.count(t, `SELECT count(*) FROM prompt_shares WHERE id = $1`, link),
		"the removed user's links to its prompts end")
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM embeddings WHERE team_id = $1`, f.workspace))
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM attachments WHERE gcs_object_key = $1 AND team_id = $2`,
		key, f.workspace))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM users WHERE id = $1 AND default_team_id = $2`,
		f.member, f.workspace), "it is no longer the removed user's default team")

	_, err = f.transfer(t, heir, "again")
	assert.ErrorIs(t, err, repositories.ErrOrganizationWorkspaceTransferred)

	// Restoring now gives them a new, empty workspace.
	provider := seedOrganizationEmbeddingProvider(t, stored.OrganizationID)
	restored, err := f.restore(t)
	require.NoError(t, err)
	active, err := NewEmbeddingProviderRepository(integrationDB).GetActiveProvider(ctx, restored.WorkspaceID)
	require.NoError(t, err)
	assert.Equal(t, provider.ID, active.ID, "it starts on the organization's embedding provider")
	assert.True(t, restored.WorkspaceCreated)
	assert.NotEqual(t, f.workspace, restored.WorkspaceID)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2`,
		restored.WorkspaceID, f.member))
	assert.Zero(t, f.count(t, `SELECT count(*) FROM prompts WHERE team_id = $1`, restored.WorkspaceID))
}

func TestIntegrationOrganizationTransfer_TakenSlug(t *testing.T) {
	f := newRemovalFixture(t)
	f.team(t, "taken", false)
	f.remove(t)

	_, err := f.transfer(t, f.inviter, "taken")
	require.ErrorIs(t, err, repositories.ErrTeamSlugTaken)
	stored, err := NewTeamRepository(integrationDB).GetByID(context.Background(), f.workspace)
	require.NoError(t, err)
	assert.True(t, stored.IsPersonal, "a refused transfer changes nothing")
}

// privateEvent records something done in the workspace now, as the recorder does.
func (f *removalFixture) privateEvent(t *testing.T) string {
	t.Helper()
	return insertAudit(t, NewAuditEventRepository(integrationDB), &models.AuditEvent{
		ActorType: models.AuditActorUser, OrganizationID: &f.orgID, TeamID: &f.workspace,
		Operation: models.AuditOpPromptCreate, Source: models.AuditSourceWeb, Outcome: models.AuditOutcomeSuccess,
	})
}

// workspaceLog is what the organization's audit log shows of the workspace.
func (f *removalFixture) workspaceLog(t *testing.T) []models.AuditEvent {
	t.Helper()
	events, _, err := NewAuditEventRepository(integrationDB).List(context.Background(),
		models.AuditEventFilter{OrganizationID: &f.orgID, TeamID: &f.workspace})
	require.NoError(t, err)
	return events
}

// The transfer stores the event that hides the workspace's private past itself,
// so no recorder has to succeed afterwards (#1875).
func TestIntegrationOrganizationTransfer_HidesThePrivatePast(t *testing.T) {
	f := newRemovalFixture(t)
	f.privateEvent(t)
	f.remove(t)

	team, err := f.transfer(t, f.inviter, "notes")
	require.NoError(t, err)

	events := f.workspaceLog(t)
	require.Len(t, events, 1)
	assert.Equal(t, models.AuditOpOrganizationWorkspaceTransferred, events[0].Operation)
	assert.Equal(t, team.ID, *events[0].ResourceID)
	assert.Equal(t, "Leaver's notes", *events[0].ResourceName)
	assert.Equal(t, "Leaver's notes", *events[0].TeamName)
	since := f.privateEvent(t)
	events = f.workspaceLog(t)
	require.Len(t, events, 2)
	assert.Equal(t, since, events[0].ID, "what happens after the transfer shows")
}

// A transfer whose event cannot be stored does not happen, and one that does
// not happen leaves no event.
func TestIntegrationOrganizationTransfer_EventAndTransferGoTogether(t *testing.T) {
	tests := map[string]struct {
		slug  string
		event func(*removalFixture) *models.AuditEvent
	}{
		"the event is refused": {"notes", func(f *removalFixture) *models.AuditEvent {
			event := f.transferEvent()
			event.Outcome = "unknown" // violates a CHECK
			return event
		}},
		"there is no event":       {"notes", func(*removalFixture) *models.AuditEvent { return nil }},
		"the transfer is refused": {"taken", (*removalFixture).transferEvent},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newRemovalFixture(t)
			f.team(t, "taken", false)
			f.privateEvent(t)
			f.remove(t)

			_, err := f.transferWith(f.inviter, tt.slug, tt.event(f))

			require.Error(t, err)
			stored, err := NewTeamRepository(integrationDB).GetByID(context.Background(), f.workspace)
			require.NoError(t, err)
			assert.True(t, stored.IsPersonal)
			assert.Zero(t, f.count(t, `SELECT count(*) FROM audit_events WHERE team_id = $1 AND operation = $2`,
				f.workspace, string(models.AuditOpOrganizationWorkspaceTransferred)))
			assert.Empty(t, f.workspaceLog(t))
		})
	}
}

// A transfer that fails after its event was written, here at the commit, takes
// the event with it.
func TestIntegrationOrganizationTransfer_RollbackTakesTheEvent(t *testing.T) {
	f := newRemovalFixture(t)
	f.remove(t)
	f.exec(t, `CREATE FUNCTION refuse_commit() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN RAISE EXCEPTION 'refused at commit'; END $$`)
	t.Cleanup(func() { f.exec(t, `DROP FUNCTION refuse_commit() CASCADE`) })
	f.exec(t, `CREATE CONSTRAINT TRIGGER refuse_commit AFTER UPDATE ON teams
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_commit()`)

	_, err := f.transfer(t, f.inviter, "notes")

	require.ErrorContains(t, err, "refused at commit")
	assert.Zero(t, f.count(t, `SELECT count(*) FROM audit_events WHERE team_id = $1`, f.workspace))
}

// A transfer that waits for a lock hides what is recorded while it waits: its
// event carries the time it was written, not the time its transaction started.
func TestIntegrationOrganizationTransfer_HidesWhatHappensWhileItWaits(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	f.remove(t)
	holder, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = holder.Rollback() }()
	_, err = holder.ExecContext(ctx, `SELECT 1 FROM organization_members
		WHERE organization_id = $1 AND user_id = $2 FOR UPDATE`, f.orgID, f.member)
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() {
		_, transferErr := f.transferWith(f.inviter, "notes", f.transferEvent())
		done <- transferErr
	}()
	require.Eventually(t, func() bool {
		return f.count(t, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`) > 0
	}, 10*time.Second, 10*time.Millisecond, "the transfer never waited")
	private := f.privateEvent(t)
	require.NoError(t, holder.Rollback())
	require.NoError(t, <-done)

	events := f.workspaceLog(t)
	require.Len(t, events, 1)
	assert.NotEqual(t, private, events[0].ID)
}

// Outside the default organization nobody has a private workspace: a restore
// creates none, and a transfer has nothing to transfer.
func TestIntegrationOrganizationRestore_OutsideTheDefaultOrganization(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	f.exec(t, `DELETE FROM teams WHERE id = $1`, f.workspace)
	f.remove(t)
	f.exec(t, `UPDATE organizations SET is_default = false WHERE id = $1`, f.orgID)
	t.Cleanup(func() { f.exec(t, `UPDATE organizations SET is_default = true WHERE id = $1`, f.orgID) })

	_, err := f.transfer(t, f.inviter, "notes")
	require.ErrorIs(t, err, repositories.ErrOrganizationMemberHasNoWorkspace)

	restored, err := f.restore(t)
	require.NoError(t, err)
	assert.Empty(t, restored.WorkspaceID)
	assert.False(t, restored.WorkspaceCreated)
	assert.Zero(t, f.count(t, `SELECT count(*) FROM teams WHERE owner_id = $1 AND is_personal`, f.member))
	member, err := f.orgs.GetMember(ctx, f.orgID, f.member)
	require.NoError(t, err)
	assert.Nil(t, member.PurgeAfter)
}

func TestIntegrationWorkspacePurge(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	key := f.addWorkspaceContent(t)
	f.remove(t)

	due, err := f.orgs.ListWorkspacesDueForPurge(ctx, nil, 10)
	require.NoError(t, err)
	assert.Empty(t, due, "inside the window nothing is due")

	f.expire(t)
	due, err = f.orgs.ListWorkspacesDueForPurge(ctx, nil, 10)
	require.NoError(t, err)
	require.Equal(t, []models.PurgeDueWorkspace{{
		OrganizationID: f.orgID, UserID: f.member, TeamID: f.workspace, TeamName: "workspace",
	}}, due)
	excepted, err := f.orgs.ListWorkspacesDueForPurge(ctx, []string{f.workspace}, 10)
	require.NoError(t, err)
	assert.Empty(t, excepted)

	failed := errors.New("store down")
	purged, err := f.orgs.PurgeWorkspace(ctx, due[0], func([]string) error { return failed })
	require.ErrorIs(t, err, failed)
	assert.False(t, purged)
	assert.Equal(t, 1, f.count(t, `SELECT count(*) FROM teams WHERE id = $1`, f.workspace), "kept for the next run")

	var deleted []string
	purged, err = f.orgs.PurgeWorkspace(ctx, due[0], func(keys []string) error { deleted = keys; return nil })
	require.NoError(t, err)
	assert.True(t, purged)
	assert.Equal(t, []string{key}, deleted)
	for table, query := range map[string]string{
		"teams":       `SELECT count(*) FROM teams WHERE id = $1`,
		"prompts":     `SELECT count(*) FROM prompts WHERE team_id = $1`,
		"embeddings":  `SELECT count(*) FROM embeddings WHERE team_id = $1`,
		"attachments": `SELECT count(*) FROM attachments WHERE team_id = $1`,
	} {
		assert.Zero(t, f.count(t, query, f.workspace), table)
	}

	_, err = f.restore(t)
	assert.ErrorIs(t, err, repositories.ErrOrganizationMemberPurgeDue, "restore is refused after the purge")
	purged, err = f.orgs.PurgeWorkspace(ctx, due[0], func([]string) error { return nil })
	require.NoError(t, err)
	assert.False(t, purged, "a second purge finds nothing")
}

// A member invited back after the purge date is never purged: the invitation
// cleared removed_at.
func TestIntegrationWorkspacePurge_SkipsAMemberInvitedBack(t *testing.T) {
	f := newRemovalFixture(t)
	ctx := context.Background()
	f.remove(t)
	f.expire(t)
	due, err := f.orgs.ListWorkspacesDueForPurge(ctx, nil, 10)
	require.NoError(t, err)
	require.Len(t, due, 1)

	_, err = f.repo.Accept(ctx, f.offer(t, models.OrganizationRoleMember), f.member, testWorkspace)
	require.NoError(t, err)

	again, err := f.orgs.ListWorkspacesDueForPurge(ctx, nil, 10)
	require.NoError(t, err)
	assert.Empty(t, again)
	purged, err := f.orgs.PurgeWorkspace(ctx, due[0], func([]string) error {
		t.Fatal("no object of a workspace that is not due is deleted")
		return nil
	})
	require.NoError(t, err)
	assert.False(t, purged)
	f.requireWorkspaceOpen(t, true)
}

func TestIntegrationWorkspacePurgeLock(t *testing.T) {
	orgs := NewOrganizationRepository(integrationDB)
	ctx := context.Background()
	acquired, release, err := orgs.TryWorkspacePurgeLock(ctx)
	require.NoError(t, err)
	require.True(t, acquired)

	again, releaseAgain, err := orgs.TryWorkspacePurgeLock(ctx)
	require.NoError(t, err)
	assert.False(t, again, "another session cannot take it")
	require.NoError(t, releaseAgain())

	require.NoError(t, release())
	acquired, release, err = orgs.TryWorkspacePurgeLock(ctx)
	require.NoError(t, err)
	assert.True(t, acquired, "free again after release")
	require.NoError(t, release())
}
