package services

import (
	"strings"

	"github.com/labstack/echo/v4"
)

// ProjectRequestGate lets the host refuse a project request after it is
// authenticated and before it runs, to apply a policy of its own. To refuse,
// it writes the response (c.JSON) or returns an error; either stops the
// request. Returning nil without writing lets the request through. Unset
// means every request goes through.
var ProjectRequestGate func(c echo.Context, projectID string) error

// runProjectRequestGate reports whether the request must stop, and the error
// to return when it does.
func runProjectRequestGate(c echo.Context, projectID string) (stop bool, err error) {
	gate := ProjectRequestGate
	projectID = strings.TrimSpace(projectID)
	if gate == nil || projectID == "" {
		return false, nil
	}
	if err := gate(c, projectID); err != nil {
		return true, err
	}
	return c.Response().Committed, nil
}
