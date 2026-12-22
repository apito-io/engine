package services

import (
	"net/http/httptest"
	"testing"

	"github.com/apito-io/engine/authz"
	"github.com/apito-io/engine/models"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

func TestPluginSystemFieldCapabilities(t *testing.T) {
	t.Setenv("APITO_ACCESS_POLICY_MODE", AccessPolicyEnforce)
	t.Cleanup(func() {
		ClearPluginSystemFieldCapabilities("p1")
		ClearPluginSystemFieldCapabilities("p2")
	})
	e := echo.New()
	withCaps := func(caps ...string) echo.Context {
		c := e.NewContext(httptest.NewRequest("POST", "/system/graphql", nil), httptest.NewRecorder())
		c.Set("access_principal", &models.AccessPrincipal{TokenID: "t1", IssuerUserID: "u1", Capabilities: caps})
		return c
	}
	q := `query { ext_partnerLeads { id } }`

	// Undeclared plugin field: access tokens are refused.
	require.Error(t, RequireSystemGraphQLCapabilities(withCaps(authz.CapTenantsRead), q))

	SetPluginSystemFieldCapabilities("p1", map[string]string{"ext_partnerLeads": authz.CapTenantsRead})
	require.NoError(t, RequireSystemGraphQLCapabilities(withCaps(authz.CapTenantsRead), q))
	var denied *CapabilityDeniedError
	require.ErrorAs(t, RequireSystemGraphQLCapabilities(withCaps(authz.CapDataRead), q), &denied)

	// First owner wins: another plugin can't rebind the field.
	SetPluginSystemFieldCapabilities("p2", map[string]string{"ext_partnerLeads": authz.CapDataRead})
	require.Error(t, RequireSystemGraphQLCapabilities(withCaps(authz.CapDataRead), q))

	// The binding check for core roots is unaffected by plugin entries.
	require.Error(t, ValidateSystemGraphQLCapabilityBindings([]string{"ext_somethingElse"}))

	ClearPluginSystemFieldCapabilities("p1")
	require.Error(t, RequireSystemGraphQLCapabilities(withCaps(authz.CapTenantsRead), q))
}

func TestRegisterSystemGraphQLCapabilities(t *testing.T) {
	require.Error(t, ValidateSystemGraphQLCapabilityBindings([]string{"zzEditionOnlyField"}))
	RegisterSystemGraphQLCapabilities(map[string]string{"zzEditionOnlyField": authz.CapTenantsWrite})
	require.NoError(t, ValidateSystemGraphQLCapabilityBindings([]string{"zzEditionOnlyField"}))
	cap, ok := systemGraphQLCapabilityForField("zzEditionOnlyField")
	require.True(t, ok)
	require.Equal(t, authz.CapTenantsWrite, cap)
}
