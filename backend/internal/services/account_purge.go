package services

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/vibexp/vibexp/internal/models"
	"github.com/vibexp/vibexp/internal/repositories"
	"github.com/vibexp/vibexp/internal/services/audit"
)

// AccountPurgeBatchSize is how many due accounts one purge reads at a time.
const AccountPurgeBatchSize = 100

// AccountPurger retires the accounts that have had no organization membership
// for 30 days (#1748).
type AccountPurger interface {
	// Purge retires every due account that is not an instance admin. An account
	// that fails is left for the next run and the others are still retired;
	// failed counts them. skipped is true, with nothing done, when another
	// replica holds the purge lock.
	Purge(ctx context.Context) (retired, failed int, skipped bool, err error)
}

// AccountPurgeService implements AccountPurger.
type AccountPurgeService struct {
	accounts repositories.AccountPurgeRepository
	admins   InstanceAdminResolver
	audit    audit.Recorder
	logger   *slog.Logger
}

var _ AccountPurger = (*AccountPurgeService)(nil)

// NewAccountPurgeService creates the purge; a nil recorder audits nothing.
func NewAccountPurgeService(
	accounts repositories.AccountPurgeRepository, admins InstanceAdminResolver, recorder audit.Recorder,
	logger *slog.Logger,
) *AccountPurgeService {
	return &AccountPurgeService{accounts: accounts, admins: admins, audit: recorder, logger: logger}
}

// Purge implements AccountPurger.
func (s *AccountPurgeService) Purge(ctx context.Context) (retired, failed int, skipped bool, err error) {
	acquired, release, err := s.accounts.TryAccountPurgeLock(ctx)
	if err != nil {
		return 0, 0, false, fmt.Errorf("AccountPurgeService.Purge: %w", err)
	}
	if !acquired {
		return 0, 0, true, nil
	}
	defer func() {
		if releaseErr := release(); releaseErr != nil {
			s.logger.With("error", releaseErr.Error()).Warn("failed to release the account purge lock")
		}
	}()

	s.reportAccountsWithoutMembership(ctx)

	// An account passed over (an instance admin, or one that failed) goes back
	// as an exception, so the next batch moves on instead of reading it again.
	var passed []string
	for {
		due, err := s.accounts.ListAccountsDueForPurge(ctx, passed, AccountPurgeBatchSize)
		if err != nil {
			return retired, failed, false, fmt.Errorf("AccountPurgeService.Purge: %w", err)
		}
		if len(due) == 0 {
			return retired, failed, false, nil
		}
		n, f, err := s.retireBatch(ctx, due, &passed)
		retired += n
		failed += f
		if err != nil {
			return retired, failed, false, fmt.Errorf("AccountPurgeService.Purge: %w", err)
		}
	}
}

// retireBatch retires the accounts of one batch and appends those it passed
// over to passed. It stops only when ctx ends.
func (s *AccountPurgeService) retireBatch(
	ctx context.Context, due []models.PurgeDueAccount, passed *[]string,
) (retired, failed int, err error) {
	for _, account := range due {
		if err := ctx.Err(); err != nil {
			return retired, failed, err
		}
		done, err := s.retire(ctx, account)
		switch {
		case err != nil:
			s.logger.With("error", err.Error(), "user_id", account.UserID).Warn("Failed to retire an account")
			failed++
		case done:
			retired++
		}
		if !done {
			*passed = append(*passed, account.UserID)
		}
	}
	return retired, failed, nil
}

// retire retires one account unless it is an instance admin, and records it.
func (s *AccountPurgeService) retire(ctx context.Context, account models.PurgeDueAccount) (bool, error) {
	admin, err := s.isInstanceAdmin(ctx, account)
	if err != nil || admin {
		return false, err
	}
	done, err := s.accounts.RetireAccount(ctx, account.UserID)
	if err != nil || !done {
		return false, err
	}
	// No actor (the system retires it) and no organization: it has none left.
	audit.SafeRecord(ctx, s.audit, audit.Event{
		Operation:    models.AuditOpInstanceUserPurged,
		ResourceType: models.AuditResourceTypeUser, ResourceID: account.UserID, ResourceName: account.Email,
		Metadata: map[string]any{"purge_after": account.PurgeAfter.UTC().Format(time.RFC3339)},
	})
	return true, nil
}

// isInstanceAdmin reports whether the account must never be retired this way:
// its email is in the root admin list, verified or not, or it is an instance
// admin through a grant or a provider. An error is returned so the account is
// skipped: the check fails closed.
func (s *AccountPurgeService) isInstanceAdmin(ctx context.Context, account models.PurgeDueAccount) (bool, error) {
	if s.admins == nil {
		return false, fmt.Errorf("no instance admin resolver to check user %s", account.UserID)
	}
	if s.admins.IsRootAdmin(account.Email) {
		return true, nil
	}
	admin, err := s.admins.IsInstanceAdmin(ctx, account.User())
	if err != nil {
		return false, fmt.Errorf("check instance admin: %w", err)
	}
	return admin, nil
}

// reportAccountsWithoutMembership logs how many accounts have no membership at
// all. They should not exist, and they are not retired.
func (s *AccountPurgeService) reportAccountsWithoutMembership(ctx context.Context) {
	n, err := s.accounts.CountAccountsWithoutMembership(ctx)
	switch {
	case err != nil:
		s.logger.With("error", err.Error()).Warn("Failed to count accounts without an organization membership")
	case n > 0:
		s.logger.With("accounts", n).
			Warn("Accounts without any organization membership found; the account purge leaves them alone")
	}
}
