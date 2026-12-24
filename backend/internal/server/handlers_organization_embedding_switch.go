package server

import (
	"context"
	stderrors "errors"

	"github.com/google/uuid"

	apierrors "github.com/vibexp/vibexp/internal/errors"
	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	organizationsgen "github.com/vibexp/vibexp/internal/server/gen/organizations"
)

// Moving an organization's teams onto its embedding provider (#1756).

const organizationEmbeddingSwitchPathSuffix = organizationEmbeddingProviderPathSuffix + "/switch-over"

const fieldTeamIDs = "team_ids"

// startEmbeddingSwitchBody is the body of its POST. team_ids must be sent,
// even as null: a misspelled field would otherwise switch every team.
var startEmbeddingSwitchBody = completeBody{required: []string{fieldTeamIDs}, nullable: []string{fieldTeamIDs}}

// GetOrganizationEmbeddingSwitchOver handles
// GET /api/v1/organizations/{organization_id}/settings/embedding-provider/switch-over
func (o *organizationsStrictServer) GetOrganizationEmbeddingSwitchOver(
	ctx context.Context, request organizationsgen.GetOrganizationEmbeddingSwitchOverRequestObject,
) (organizationsgen.GetOrganizationEmbeddingSwitchOverResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	over, err := o.s.container.OrganizationEmbeddingProviderService().
		GetSwitchOver(ctx, userID, request.OrganizationId.String())
	if err != nil {
		return nil, organizationEmbeddingProviderError(err)
	}
	out, err := toGenEmbeddingSwitchOver(over)
	if err != nil {
		return nil, err
	}
	return organizationsgen.GetOrganizationEmbeddingSwitchOver200JSONResponse(out), nil
}

// StartOrganizationEmbeddingSwitchOver handles
// POST /api/v1/organizations/{organization_id}/settings/embedding-provider/switch-over
func (o *organizationsStrictServer) StartOrganizationEmbeddingSwitchOver(
	ctx context.Context, request organizationsgen.StartOrganizationEmbeddingSwitchOverRequestObject,
) (organizationsgen.StartOrganizationEmbeddingSwitchOverResponseObject, error) {
	userID, err := authedUserID(ctx)
	if err != nil {
		return nil, err
	}
	if request.Body == nil {
		return nil, apierrors.NewBadRequestError(completeBodyMsgRequired)
	}
	var teamIDs []string
	if request.Body.TeamIds != nil {
		if len(*request.Body.TeamIds) == 0 {
			return nil, apierrors.NewBadRequestError("team_ids must name at least one team, or be null for all")
		}
		for _, id := range *request.Body.TeamIds {
			teamIDs = append(teamIDs, id.String())
		}
	}
	over, err := o.s.container.OrganizationEmbeddingProviderService().
		StartSwitchOver(ctx, userID, request.OrganizationId.String(), teamIDs)
	if stderrors.Is(err, repositories.ErrTeamNotFound) {
		return nil, apierrors.NewResourceNotFoundError("team", "A team in team_ids is not a team of this organization")
	}
	if err != nil {
		return nil, organizationEmbeddingProviderError(err)
	}
	out, err := toGenEmbeddingSwitchOver(over)
	if err != nil {
		return nil, err
	}
	return organizationsgen.StartOrganizationEmbeddingSwitchOver202JSONResponse(out), nil
}

func toGenEmbeddingSwitchOver(over *models.EmbeddingSwitchOver) (organizationsgen.EmbeddingSwitchOver, error) {
	providerID, err := uuid.Parse(over.ProviderID)
	if err != nil {
		return organizationsgen.EmbeddingSwitchOver{}, err
	}
	teams := make([]organizationsgen.EmbeddingSwitchTeam, len(over.Teams))
	for i := range over.Teams {
		if teams[i], err = toGenEmbeddingSwitchTeam(&over.Teams[i]); err != nil {
			return organizationsgen.EmbeddingSwitchOver{}, err
		}
	}
	workspaces := over.PrivateWorkspaces
	return organizationsgen.EmbeddingSwitchOver{
		ProviderId: providerID, Model: over.ModelID, Teams: teams,
		PrivateWorkspaces: organizationsgen.EmbeddingSwitchWorkspaces{
			TotalCount: workspaces.Total, SwitchedCount: workspaces.Switched, InProgressCount: workspaces.InProgress,
			FailedCount: workspaces.Failed, CanStartCount: workspaces.Startable,
			DocumentCount: workspaces.Documents, MissingCount: workspaces.Missing,
		},
	}, nil
}

func toGenEmbeddingSwitchTeam(team *models.EmbeddingSwitchTeam) (organizationsgen.EmbeddingSwitchTeam, error) {
	teamID, err := uuid.Parse(team.TeamID)
	if err != nil {
		return organizationsgen.EmbeddingSwitchTeam{}, err
	}
	out := organizationsgen.EmbeddingSwitchTeam{
		TeamId: teamID, Name: team.Name, IsSwitched: team.Switched, PreviousModel: team.LegacyModel,
		Status:   organizationsgen.EmbeddingSwitchTeamStatus("not_started"),
		CanStart: team.StartableByName(), DocumentCount: team.Documents, MissingCount: team.Missing,
		EmbeddedCount: team.Counts.Embedded, SkippedCount: team.Counts.Skipped,
	}
	if team.Status != nil {
		out.Status = organizationsgen.EmbeddingSwitchTeamStatus(*team.Status)
	}
	if team.FailureReason != nil {
		reason := organizationsgen.EmbeddingSwitchTeamFailureReason(*team.FailureReason)
		out.FailureReason = &reason
	}
	return out, nil
}
