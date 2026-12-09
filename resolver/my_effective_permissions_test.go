package resolver

import (
	"context"
	"testing"

	"github.com/apito-io/engine/models"
	"github.com/apito-io/engine/utility"
	"github.com/tailor-platform/graphql"
)

func TestMyEffectivePermissionsResolverFn_returnsManagerSnapshot(t *testing.T) {
	s := &GraphQLServer{}
	role := &models.Role{
		ID:            "manager",
		IsProjectUser: true,
		PlanClamped:   true,
		APIPermissions: map[string]*models.APIPermission{
			"student": {Read: "all", Create: "all", Update: "all", Delete: "none"},
			"exam":    {Read: "all", Create: "all", Update: "all", Delete: "none"},
		},
	}
	cache := &models.ApplicationCache{
		Project: &models.Project{
			ID: "protiva_xtg4d",
			Roles: map[string]*models.Role{
				"manager": {
					ID: "manager",
					APIPermissions: map[string]*models.APIPermission{
						"student": {Read: "all", Create: "all", Update: "all", Delete: "none"},
						"exam":    {Read: "all", Create: "all", Update: "all", Delete: "none"},
					},
				},
			},
			Plans: map[string]*models.Plan{
				"free": models.DefaultSeededPlans()["free"],
			},
		},
		Param: &models.CommonSystemParams{
			ProjectID:  "protiva_xtg4d",
			UserID:     "user_1",
			Role:       role,
			Plan:       "free",
			ActivePlan: models.DefaultSeededPlans()["free"],
		},
	}
	ctx := utility.WithApplicationCache(context.Background(), cache)
	out, err := s.MyEffectivePermissionsResolverFn(graphql.ResolveParams{Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	m, ok := out.(map[string]interface{})
	if !ok {
		t.Fatalf("got %T", out)
	}
	if m["role_id"] != "manager" {
		t.Fatalf("role_id=%v", m["role_id"])
	}
	if m["plan_slug"] != "free" {
		t.Fatalf("plan_slug=%v", m["plan_slug"])
	}
	if m["plan_clamped"] != true {
		t.Fatalf("plan_clamped=%v", m["plan_clamped"])
	}
	perms, ok := m["api_permissions"].(map[string]interface{})
	if !ok || len(perms) < 2 {
		t.Fatalf("api_permissions=%#v", m["api_permissions"])
	}
	student, ok := perms["student"].(map[string]interface{})
	if !ok || student["read"] != "all" || student["delete"] != "none" {
		t.Fatalf("student=%#v", student)
	}
}

func TestMyEffectivePermissionsResolverFn_rejectsMissingCache(t *testing.T) {
	s := &GraphQLServer{}
	_, err := s.MyEffectivePermissionsResolverFn(graphql.ResolveParams{
		Context: context.Background(),
	})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestMyEffectivePermissionsResolverFn_clampedAdminWildcardPlanAndQuotedQuota(t *testing.T) {
	if got := normalizePlanMapKey(`"max_records.order"`); got != "max_records.order" {
		t.Fatalf("normalizePlanMapKey = %q", got)
	}
	if got := normalizePlanMapKey(`"*"`); got != "*" {
		t.Fatalf("normalizePlanMapKey(*) = %q", got)
	}

	s := &GraphQLServer{}
	baseAdmin := &models.Role{ID: "admin", IsAdmin: true, IsProjectUser: true}
	plan := &models.Plan{
		ID: "free",
		APIPermissions: map[string]*models.APIPermission{
			"*":        {Read: "all", Create: "all", Update: "all", Delete: "all"},
			"employee": {Read: "all", Create: "none", Update: "none", Delete: "none"},
		},
		Quotas: map[string]models.QuotaValue{
			`"max_records.order"`: "100",
		},
	}
	clamped := utility.IntersectRoleWithPlan(baseAdmin, plan, "supplier", "order", "employee")
	cache := &models.ApplicationCache{
		Project: &models.Project{
			ID: "arot_test",
			Roles: map[string]*models.Role{
				"admin": baseAdmin,
			},
			Plans: map[string]*models.Plan{
				"free": plan,
			},
		},
		Param: &models.CommonSystemParams{
			ProjectID:  "arot_test",
			UserID:     "user_1",
			Role:       clamped,
			Plan:       "free",
			ActivePlan: plan,
		},
	}
	ctx := utility.WithApplicationCache(context.Background(), cache)
	out, err := s.MyEffectivePermissionsResolverFn(graphql.ResolveParams{Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]interface{})
	perms := m["api_permissions"].(map[string]interface{})
	if perms["supplier"] == nil || perms["order"] == nil {
		t.Fatalf("expected supplier and order in api_permissions, got %#v", perms)
	}
	emp := perms["employee"].(map[string]interface{})
	if emp["create"] != "none" || emp["delete"] != "none" {
		t.Fatalf("expected employee clamped, got %#v", emp)
	}
	quotas := m["quotas"].(map[string]interface{})
	if quotas["max_records.order"] != float64(100) && quotas["max_records.order"] != 100 && quotas["max_records.order"] != int64(100) {
		t.Fatalf("expected normalized max_records.order quota, got %#v", quotas)
	}
}
