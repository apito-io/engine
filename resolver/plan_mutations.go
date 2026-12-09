package resolver

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/apito-io/engine/models"
	"github.com/apito-io/engine/utility"
	"github.com/labstack/echo/v4"
	"github.com/tailor-platform/graphql"
)

var planSlugRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

func normalizePlanMapKey(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func normalizePlanSlug(raw string) (string, error) {
	slug := strings.ToLower(strings.TrimSpace(raw))
	slug = strings.ReplaceAll(slug, "-", "_")
	slug = strings.ReplaceAll(slug, " ", "_")
	if !planSlugRe.MatchString(slug) {
		return "", fmt.Errorf("invalid plan id %q (use lowercase alphanumeric/underscore, start with a letter)", raw)
	}
	return slug, nil
}

func planToMap(p *models.Plan, commercial func(*models.Plan) map[string]interface{}) map[string]interface{} {
	if p == nil {
		return nil
	}
	m := map[string]interface{}{
		"id":               p.ID,
		"name":             p.Name,
		"description":      p.Description,
		"system_generated": p.SystemGenerated,
	}
	if commercial != nil {
		for k, v := range commercial(p) {
			m[k] = v
		}
	}
	if p.APIPermissions != nil {
		perms := make(map[string]interface{}, len(p.APIPermissions))
		for k, v := range p.APIPermissions {
			if v == nil {
				continue
			}
			perms[k] = map[string]interface{}{
				"read": v.Read, "create": v.Create, "update": v.Update, "delete": v.Delete,
			}
		}
		m["api_permissions"] = perms
	}
	if p.LogicExecutions != nil {
		m["logic_executions"] = p.LogicExecutions
	}
	if p.Quotas != nil {
		quotas := make(map[string]interface{}, len(p.Quotas))
		for k, v := range p.Quotas {
			quotas[k] = v.AsJSON()
		}
		m["quotas"] = quotas
	}
	return m
}

func (s *GraphQLServer) planCommercialFields() func(*models.Plan) map[string]interface{} {
	if s == nil || s.Cfg == nil {
		return nil
	}
	return s.Cfg.PlanCommercialFields
}

func (s *GraphQLServer) GetProjectPlansResolverFn(p graphql.ResolveParams) (interface{}, error) {
	var (
		v      = p.Context.Value
		router = v("router").(echo.Context)
	)
	// CapPlansRead only — login keys must load the permission catalog
	// without a full project-admin token. Upsert/delete still require plans.write + admin.
	if err := requireAccessCapability(router, CapPlansRead); err != nil {
		return nil, err
	}
	cache, err := s.GetApplicationCache(router)
	if err != nil {
		return nil, err
	}
	if models.EnsureProjectPlansSeeds(cache.Project) {
		if err := s.SystemDriver.UpdateProject(cache.Ctx, cache.Project, true); err != nil {
			return nil, err
		}
	}
	out := make([]map[string]interface{}, 0, len(cache.Project.Plans))
	for _, plan := range cache.Project.Plans {
		if plan == nil {
			continue
		}
		out = append(out, planToMap(plan, s.planCommercialFields()))
	}
	return out, nil
}

func (s *GraphQLServer) UpsertPlanToProjectResolverFn(p graphql.ResolveParams) (interface{}, error) {
	var (
		v      = p.Context.Value
		router = v("router").(echo.Context)
	)
	if err := requireAccessCapability(router, CapPlansWrite); err != nil {
		return nil, err
	}
	s.injectMetaData("UpsertPlanToProjectResolverFn", router)
	cache, err := s.GetApplicationCache(router)
	if err != nil {
		return nil, err
	}
	if err := requireProjectAdmin(cache); err != nil {
		return nil, err
	}
	project := cache.Project
	models.EnsureProjectPlansSeeds(project)

	slug, err := normalizePlanSlug(getArgString(p.Args, "id"))
	if err != nil {
		return nil, err
	}

	plan, existing := project.Plans[slug]
	if !existing || plan == nil {
		plan = &models.Plan{ID: slug, SystemGenerated: false}
		project.Plans[slug] = plan
	}
	plan.ID = slug
	// Only free is system-generated; Pro and other paid tiers stay operator-owned.
	if slug == "free" {
		plan.SystemGenerated = true
	} else {
		plan.SystemGenerated = false
	}
	models.ClearPlanSeedOmission(project, slug)

	if name := strings.TrimSpace(getArgString(p.Args, "name")); name != "" {
		plan.Name = name
	} else if plan.Name == "" {
		plan.Name = slug
	}
	if _, ok := p.Args["description"]; ok {
		plan.Description = getArgString(p.Args, "description")
	}

	if _, ok := p.Args["logic_executions"]; ok {
		plan.LogicExecutions = nil
		if logicExecutions, ok := p.Args["logic_executions"].([]interface{}); ok {
			plan.LogicExecutions = make([]string, 0, len(logicExecutions))
			for _, l := range logicExecutions {
				if s, ok := l.(string); ok {
					plan.LogicExecutions = append(plan.LogicExecutions, s)
				}
			}
		}
	}

	if val, ok := p.Args["api_permissions"].(map[string]interface{}); ok {
		permissions := make(map[string]*models.APIPermission)
		for k, vv := range val {
			k = normalizePlanMapKey(k)
			if k == "" {
				return nil, fmt.Errorf("invalid empty api_permissions key")
			}
			pm, ok := vv.(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("invalid api_permissions for %s", k)
			}
			validated, err := utility.ValidatePermissions(pm)
			if err != nil {
				return nil, err
			}
			permissions[k] = validated
		}
		plan.APIPermissions = permissions
	}

	if val, ok := p.Args["quotas"].(map[string]interface{}); ok {
		quotas := make(map[string]models.QuotaValue, len(val))
		for k, vv := range val {
			k = normalizePlanMapKey(k)
			if k == "" {
				return nil, fmt.Errorf("invalid empty quota key")
			}
			allowMonthly := strings.HasPrefix(k, utility.QuotaKeyRecordsPrefix)
			q, err := utility.QuotaFromArg(vv, allowMonthly)
			if err != nil {
				return nil, fmt.Errorf("invalid quota value for %s", k)
			}
			quotas[k] = q
		}
		plan.Quotas = quotas
	}

	if s.Cfg != nil && s.Cfg.ApplyPlanCommercial != nil {
		if err := s.Cfg.ApplyPlanCommercial(plan, p.Args); err != nil {
			return nil, err
		}
	}

	if err := s.SystemDriver.UpdateProject(cache.Ctx, project, true); err != nil {
		return nil, err
	}
	if _, err := s.refreshProjectAndReCache(cache.Ctx, project.ID); err != nil {
		return nil, err
	}
	return planToMap(plan, s.planCommercialFields()), nil
}

func (s *GraphQLServer) DuplicatePlanInProjectResolverFn(p graphql.ResolveParams) (interface{}, error) {
	var (
		v      = p.Context.Value
		router = v("router").(echo.Context)
	)
	if err := requireAccessCapability(router, CapPlansWrite); err != nil {
		return nil, err
	}
	cache, err := s.GetApplicationCache(router)
	if err != nil {
		return nil, err
	}
	if err := requireProjectAdmin(cache); err != nil {
		return nil, err
	}
	project := cache.Project
	models.EnsureProjectPlansSeeds(project)

	sourceKey, err := normalizePlanSlug(getArgString(p.Args, "source_id"))
	if err != nil {
		return nil, err
	}
	newKey, err := normalizePlanSlug(getArgString(p.Args, "new_id"))
	if err != nil {
		return nil, err
	}
	src, ok := project.Plans[sourceKey]
	if !ok || src == nil {
		return nil, errors.New("source plan not found")
	}
	if _, exists := project.Plans[newKey]; exists {
		return nil, errors.New("a plan with that id already exists")
	}
	cp := clonePlan(src)
	cp.ID = newKey
	cp.SystemGenerated = false
	if name := strings.TrimSpace(getArgString(p.Args, "name")); name != "" {
		cp.Name = name
	} else {
		cp.Name = newKey
	}
	project.Plans[newKey] = cp
	if err := s.SystemDriver.UpdateProject(cache.Ctx, project, true); err != nil {
		return nil, err
	}
	if _, err := s.refreshProjectAndReCache(cache.Ctx, project.ID); err != nil {
		return nil, err
	}
	return planToMap(cp, s.planCommercialFields()), nil
}

func (s *GraphQLServer) DeletePlanFromProjectResolverFn(p graphql.ResolveParams) (interface{}, error) {
	var (
		v      = p.Context.Value
		router = v("router").(echo.Context)
	)
	if err := requireAccessCapability(router, CapPlansWrite); err != nil {
		return nil, err
	}
	cache, err := s.GetApplicationCache(router)
	if err != nil {
		return nil, err
	}
	if err := requireProjectAdmin(cache); err != nil {
		return nil, err
	}
	project := cache.Project
	models.EnsureProjectPlansSeeds(project)

	slug, err := normalizePlanSlug(getArgString(p.Args, "id"))
	if err != nil {
		return nil, err
	}
	plan, ok := project.Plans[slug]
	if !ok || plan == nil {
		return nil, errors.New("plan not found")
	}
	if slug == "free" {
		return nil, errors.New("cannot delete the free plan (required default entitlement)")
	}
	if s.Cfg != nil && s.Cfg.PlanDeleteGuardHook != nil {
		if err := s.Cfg.PlanDeleteGuardHook(cache.Ctx, project.ID, slug); err != nil {
			return nil, err
		}
	}
	delete(project.Plans, slug)
	if plan.SystemGenerated {
		models.MarkPlanSeedOmitted(project, slug)
	}
	if err := s.SystemDriver.UpdateProject(cache.Ctx, project, true); err != nil {
		return nil, err
	}
	if _, err := s.refreshProjectAndReCache(cache.Ctx, project.ID); err != nil {
		return nil, err
	}
	out := make([]map[string]interface{}, 0, len(project.Plans))
	for _, pl := range project.Plans {
		out = append(out, planToMap(pl, s.planCommercialFields()))
	}
	return out, nil
}

func clonePlan(src *models.Plan) *models.Plan {
	if src == nil {
		return &models.Plan{}
	}
	dst := &models.Plan{
		ID:              src.ID,
		Name:            src.Name,
		Description:     src.Description,
		SystemGenerated: src.SystemGenerated,
	}
	if len(src.Host) > 0 {
		dst.Host = append(json.RawMessage(nil), src.Host...)
	}
	if len(src.LogicExecutions) > 0 {
		dst.LogicExecutions = append([]string(nil), src.LogicExecutions...)
	}
	if src.APIPermissions != nil {
		dst.APIPermissions = make(map[string]*models.APIPermission, len(src.APIPermissions))
		for k, v := range src.APIPermissions {
			if v == nil {
				continue
			}
			cp := *v
			dst.APIPermissions[k] = &cp
		}
	}
	if src.Quotas != nil {
		dst.Quotas = make(map[string]models.QuotaValue, len(src.Quotas))
		for k, v := range src.Quotas {
			dst.Quotas[k] = v
		}
	}
	return dst
}
