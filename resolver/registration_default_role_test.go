package resolver

import (
	"testing"

	"github.com/apito-io/engine/models"
)

func TestNewProjectDefaultRegistrationRoleAllowsSignup(t *testing.T) {
	project := &models.Project{
		ID:   "proj_new_1",
		Name: "New Project",
		Roles: map[string]*models.Role{
			"admin":  {SystemGenerated: true, IsAdmin: true},
			"api":    {IsAdmin: false},
			"member": {IsAdmin: false},
		},
		Settings: &models.ProjectSettings{
			Locals: []string{"en"},
		},
		AuthenticationSettings: &models.AuthenticationSettings{
			DefaultRegistrationRole: "member",
		},
	}

	if !models.GeneralAuthEffective(project) {
		t.Fatal("expected GeneralAuthEffective true for new project")
	}
	role, err := ResolveForcedRegistrationRole(project)
	if err != nil {
		t.Fatalf("ResolveForcedRegistrationRole unexpected error: %v", err)
	}
	if role != "member" {
		t.Fatalf("got role %q, want %q", role, "member")
	}

	// Unconfigured project still fails closed.
	unconfigured := &models.Project{
		ID:    "proj_unset",
		Roles: project.Roles,
	}
	if _, err := ResolveForcedRegistrationRole(unconfigured); err == nil {
		t.Fatal("expected error when default_registration_role is unset")
	}
}
