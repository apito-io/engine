package controller

import (
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/apito-io/engine/services/plugin/registry"
	"github.com/labstack/echo/v4"
)

// officialRepository is the default signed catalog, always first and never removable.
type officialRepository struct {
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
	Error   string `json:"error,omitempty"`
}

var (
	repoCatalogOnce sync.Once
	repoCatalog     *registry.RepositoryCatalog
)

// repositoryCatalog returns the plugin repositories saved in the plugin folder.
func (pc *PluginV2Controller) repositoryCatalog() *registry.RepositoryCatalog {
	repoCatalogOnce.Do(func() {
		cfg := pc.Server.Cfg
		repoCatalog = &registry.RepositoryCatalog{
			Store: &registry.RepositoryStore{
				Path: registry.RepositoriesPath(cfg.PluginPath),
				Key:  registry.RepositoryKey(cfg.BrankaKey),
			},
		}
	})
	return repoCatalog
}

type pluginRepositoriesResponse struct {
	Success      bool                      `json:"success"`
	Official     officialRepository        `json:"official"`
	Repositories []registry.RepositoryView `json:"repositories"`
}

// ListPluginRepositories returns the default signed repository and the added ones.
func (pc *PluginV2Controller) ListPluginRepositories(c echo.Context) error {
	if err := pc.requirePluginDeploy(c); err != nil {
		return err
	}
	force := c.QueryParam("refresh") == "1" || c.QueryParam("refresh") == "true"
	_, views, err := pc.repositoryCatalog().Read(c.Request().Context(), force)
	if err != nil {
		return writeRegistryErr(c, err)
	}
	if views == nil {
		views = []registry.RepositoryView{}
	}
	cfg := pc.Server.Cfg
	return c.JSON(http.StatusOK, pluginRepositoriesResponse{
		Success:      true,
		Official:     officialRepository{URL: cfg.PluginRegistryURL, Enabled: cfg.PluginRemoteRegistryEnabled},
		Repositories: views,
	})
}

// CreatePluginRepository adds a GitHub repository and checks it at once.
func (pc *PluginV2Controller) CreatePluginRepository(c echo.Context) error {
	if err := pc.requirePluginDeploy(c); err != nil {
		return err
	}
	var in registry.RepositoryInput
	if err := c.Bind(&in); err != nil {
		return c.JSON(http.StatusBadRequest, pluginErrorResponse{Success: false, Code: registry.CodeRepoInvalid, Message: "invalid body"})
	}
	rc := pc.repositoryCatalog()
	r, err := rc.Store.Create(in, actorFromEcho(c), time.Now())
	if err != nil {
		return writeRegistryErr(c, err)
	}
	view, _ := rc.Check(c.Request().Context(), r.ID)
	fmt.Printf("[plugin-registry] repository added %s (%s) actor=%s\n", r.ID, r.Kind, actorFromEcho(c))
	return c.JSON(http.StatusOK, map[string]interface{}{"success": true, "repository": view})
}

// UpdatePluginRepository changes a repository's name, kind, switches or token.
func (pc *PluginV2Controller) UpdatePluginRepository(c echo.Context) error {
	if err := pc.requirePluginDeploy(c); err != nil {
		return err
	}
	var in registry.RepositoryInput
	if err := c.Bind(&in); err != nil {
		return c.JSON(http.StatusBadRequest, pluginErrorResponse{Success: false, Code: registry.CodeRepoInvalid, Message: "invalid body"})
	}
	rc := pc.repositoryCatalog()
	r, err := rc.Store.Update(c.Param("id"), in, time.Now())
	if err != nil {
		return writeRegistryErr(c, err)
	}
	rc.Forget(r.ID)
	view, _ := rc.Check(c.Request().Context(), r.ID)
	fmt.Printf("[plugin-registry] repository changed %s actor=%s\n", r.ID, actorFromEcho(c))
	return c.JSON(http.StatusOK, map[string]interface{}{"success": true, "repository": view})
}

// DeletePluginRepository removes a repository. Plugins installed from it stay installed.
func (pc *PluginV2Controller) DeletePluginRepository(c echo.Context) error {
	if err := pc.requirePluginDeploy(c); err != nil {
		return err
	}
	rc := pc.repositoryCatalog()
	id := c.Param("id")
	if err := rc.Store.Delete(id); err != nil {
		return writeRegistryErr(c, err)
	}
	rc.Forget(id)
	fmt.Printf("[plugin-registry] repository removed %s actor=%s\n", id, actorFromEcho(c))
	return c.JSON(http.StatusOK, map[string]interface{}{"success": true})
}

// CheckPluginRepository reads a repository now (Test connection).
func (pc *PluginV2Controller) CheckPluginRepository(c echo.Context) error {
	if err := pc.requirePluginDeploy(c); err != nil {
		return err
	}
	view, err := pc.repositoryCatalog().Check(c.Request().Context(), c.Param("id"))
	if err != nil {
		return writeRegistryErr(c, err)
	}
	return c.JSON(http.StatusOK, map[string]interface{}{"success": view.Error == "", "repository": view})
}
