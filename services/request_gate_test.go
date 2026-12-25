package services

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

func withGate(t *testing.T, gate func(c echo.Context, projectID string) error) {
	t.Helper()
	prev := ProjectRequestGate
	ProjectRequestGate = gate
	t.Cleanup(func() { ProjectRequestGate = prev })
}

func TestRunProjectRequestGate(t *testing.T) {
	c := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil), httptest.NewRecorder())

	run := func(projectID string) (bool, error) { return runProjectRequestGate(c, projectID) }

	withGate(t, nil)
	stop, err := run("proj-1")
	require.False(t, stop, "no gate lets everything through")
	require.NoError(t, err)

	var seen []string
	denied := echo.NewHTTPError(http.StatusTooManyRequests, "refused")
	withGate(t, func(_ echo.Context, projectID string) error {
		seen = append(seen, projectID)
		if projectID == "full" {
			return denied
		}
		return nil
	})
	stop, _ = run("  ")
	require.False(t, stop, "no project is never gated")
	stop, _ = run(" proj-1 ")
	require.False(t, stop)
	stop, err = run("full")
	require.True(t, stop)
	require.Equal(t, denied, err)
	require.Equal(t, []string{"proj-1", "full"}, seen)

	// A gate that writes its own answer also stops the request.
	withGate(t, func(c echo.Context, _ string) error {
		return c.JSON(http.StatusTooManyRequests, map[string]string{"error": "refused"})
	})
	stop, err = run("proj-1")
	require.True(t, stop)
	require.NoError(t, err)
}

func TestPublicFunctionRouteRunsProjectRequestGate(t *testing.T) {
	withGate(t, func(c echo.Context, projectID string) error {
		if projectID == "full" {
			return c.JSON(http.StatusTooManyRequests, map[string]string{"error": "refused_by_host"})
		}
		return nil
	})
	svc := &ApitoTokenService{}
	ran := 0
	h := svc.ApitoPublicFunctionRouteHandler(func(c echo.Context) error {
		ran++
		return c.NoContent(http.StatusOK)
	})
	e := echo.New()
	call := func(projectID string) int {
		req := httptest.NewRequest(http.MethodPost, "/function/"+projectID+"/hello", nil)
		req.Header.Set("X-Fn-Hash", "abc")
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetParamNames("project_id", "fn")
		c.SetParamValues(projectID, "hello")
		require.NoError(t, h(c))
		return rec.Code
	}
	require.Equal(t, http.StatusOK, call("proj-1"))
	require.Equal(t, http.StatusTooManyRequests, call("full"))
	require.Equal(t, 1, ran, "a gated request never reaches the function")
}
