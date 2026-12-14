package resolver

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/apito-io/engine/authz"
	"github.com/apito-io/engine/interfaces"
	"github.com/apito-io/engine/models"
	"github.com/apito-io/engine/services"
	"github.com/labstack/echo/v4"
)

func authorizeProjectSQLQuery(c echo.Context, gs *GraphQLServer) (*models.ApplicationCache, int, string) {
	if plane, _ := c.Get("auth_plane").(string); plane == "project_api_key" {
		return nil, http.StatusForbidden, "project API keys cannot run SQL queries"
	}
	if err := services.RequireCapability(c, authz.CapDatabaseRead); err != nil {
		return nil, http.StatusForbidden, err.Error()
	}
	cache, err := gs.GetApplicationCache(c)
	if err != nil {
		return nil, http.StatusForbidden, err.Error()
	}
	if err := requireProjectAdmin(cache); err != nil {
		return nil, http.StatusForbidden, err.Error()
	}
	return cache, 0, ""
}

// HandleProjectSQLQuery runs one read-only statement on the current project database.
func HandleProjectSQLQuery(c echo.Context, server interface{}) error {
	gs, ok := server.(*GraphQLServer)
	if !ok || gs == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "project sql is unavailable"})
	}
	cache, status, msg := authorizeProjectSQLQuery(c, gs)
	if status != 0 {
		return c.JSON(status, map[string]string{"error": msg})
	}
	if gs.GraphQLExecutor == nil {
		return c.JSON(http.StatusServiceUnavailable, map[string]string{"error": "project database is not ready"})
	}
	driver, err := gs.GraphQLExecutor.GetProjectDriver(cache.Ctx)
	if err != nil {
		return err
	}
	runner, ok := driver.(interfaces.ProjectReadOnlySQL)
	if !ok {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "this project database does not support SQL exploration"})
	}
	body, err := io.ReadAll(io.LimitReader(c.Request().Body, 1<<20))
	if err != nil {
		return err
	}
	var payload struct {
		SQL string `json:"sql"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || strings.TrimSpace(payload.SQL) == "" {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "sql is required"})
	}
	cols, rows, err := runner.QueryReadOnly(c.Request().Context(), payload.SQL, 200)
	if err != nil {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]interface{}{
		"columns": cols,
		"rows":    rows,
	})
}
