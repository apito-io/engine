package resolver

import (
	"context"
	"testing"

	"github.com/apito-io/engine/models"
	"github.com/stretchr/testify/require"
)

type legacyUsersSystemDriver struct {
	trackingSystemDriver
	users []*models.User
}

func (d *legacyUsersSystemDriver) SearchProjectUsers(_ context.Context, _ string, _ string, _, _ int) ([]*models.User, int, error) {
	return d.users, len(d.users), nil
}

func (d *legacyUsersSystemDriver) GetUser(_ context.Context, _ string, userID string) (*models.User, error) {
	for _, u := range d.users {
		if u != nil && u.ID == userID {
			return u, nil
		}
	}
	return nil, nil
}

func (d *legacyUsersSystemDriver) ListUsersByEmail(_ context.Context, _ string, email string) ([]*models.User, error) {
	var out []*models.User
	for _, u := range d.users {
		if u != nil && u.Email == email {
			out = append(out, u)
		}
	}
	return out, nil
}

func TestProjectUserService_SearchWithFallback_DoesNotLeakLegacySystemUsersIntoScopedTenant(t *testing.T) {
	svc, store := newMemProjectUserService(t)
	svc.sys = &legacyUsersSystemDriver{
		users: []*models.User{
			{ID: "u-legacy-1", ProjectID: "proj1", Username: "legacy1", Email: "legacy1@example.com", Role: "admin", Status: models.UserStatusActive},
			{ID: "u-legacy-2", ProjectID: "proj1", Username: "legacy2", Email: "legacy2@example.com", Role: "none", Status: models.UserStatusActive},
		},
	}

	// Empty tenant store with tenantID != "" must stay empty and never seed from system.db.
	rows, count, err := svc.SearchWithFallback("ten-anda", "", 20, 0)
	require.NoError(t, err)
	require.Equal(t, 0, count)
	require.Empty(t, rows)

	stored, storedCount, err := store.SearchProjectAuthUsers(svc.ctx, "", "", 20, 0)
	require.NoError(t, err)
	require.Equal(t, 0, storedCount)
	require.Empty(t, stored)

	// Lookup helpers with a tenant scope must also stay isolated from system.db.
	u, err := svc.GetUserWithFallback("u-legacy-1", "ten-anda")
	require.NoError(t, err)
	require.Nil(t, u)

	byEmail, err := svc.ListByEmailWithFallback("ten-anda", "legacy1@example.com")
	require.NoError(t, err)
	require.Empty(t, byEmail)
}

func TestProjectUserService_SearchProjectStoreOnly_DoesNotFallbackOrWriteThrough(t *testing.T) {
	svc, store := newMemProjectUserService(t)
	svc.sys = &legacyUsersSystemDriver{
		users: []*models.User{
			{ID: "u-legacy-1", ProjectID: "proj1", Username: "legacy1", Email: "legacy1@example.com", Role: "admin", Status: models.UserStatusActive},
		},
	}

	rows, count, err := svc.SearchProjectStoreOnly("", "", 20, 0)
	require.NoError(t, err)
	require.Equal(t, 0, count)
	require.Empty(t, rows)

	stored, storedCount, err := store.SearchProjectAuthUsers(svc.ctx, "", "", 20, 0)
	require.NoError(t, err)
	require.Equal(t, 0, storedCount)
	require.Empty(t, stored)
}
