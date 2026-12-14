package controller

import (
	"testing"

	"github.com/apito-io/engine/models"
)

func TestRestActionAllowed(t *testing.T) {
	reader := &models.Role{
		ID: "reader",
		APIPermissions: map[string]*models.APIPermission{
			"item":   {Read: "all", Create: "none", Update: "none", Delete: "none"},
			"secret": {Read: "none", Create: "none", Update: "none", Delete: "none"},
		},
	}
	if !restActionAllowed(reader, "item", "read") {
		t.Fatal("reader should read item")
	}
	for _, action := range []string{"create", "update", "delete"} {
		if restActionAllowed(reader, "item", action) {
			t.Fatalf("reader must be denied %s on item", action)
		}
	}
	if restActionAllowed(reader, "secret", "read") {
		t.Fatal("reader must be denied read on secret")
	}

	admin := &models.Role{ID: "admin", IsAdmin: true}
	for _, action := range []string{"read", "create", "update", "delete"} {
		if !restActionAllowed(admin, "secret", action) {
			t.Fatalf("admin should be allowed %s", action)
		}
	}
}
