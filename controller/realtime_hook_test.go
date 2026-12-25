package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/apito-io/engine/resolver"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

func TestOnRealtimeConnectWrapsSocketOnly(t *testing.T) {
	prev := OnRealtimeConnect
	t.Cleanup(func() { OnRealtimeConnect = prev })
	opened, closed := 0, 0
	OnRealtimeConnect = func(echo.Context) func() {
		opened++
		return func() { closed++ }
	}
	g := &GraphCtrl{gqlServer: &resolver.GraphQLServer{}}
	e := echo.New()

	req := httptest.NewRequest(http.MethodGet, "/secured/graphql/subscription", nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	rec := httptest.NewRecorder()
	// No project on the context: the socket is refused at once, and the
	// hook's release still runs.
	require.NoError(t, g.PublicSubscriptionWrapHandler(e.NewContext(req, rec)))
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, 1, opened)
	require.Equal(t, 1, closed)

	OnRealtimeConnect = nil
	rec = httptest.NewRecorder()
	require.NoError(t, g.PublicSubscriptionWrapHandler(e.NewContext(req, rec)))
	require.Equal(t, http.StatusBadRequest, rec.Code, "no hook works as before")
}
