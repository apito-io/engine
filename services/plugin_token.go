package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
	"sync"

	"github.com/apito-io/engine/models"
)

// Plugin engine access tokens.
//
// A plugin that declares contributions.engine_access gets a token when it is launched. The
// token has the apt_ access-token shape with the reserved issuer "plugin"
// (apt_plugin_<token id>_<secret>), so every capability check, binding and access policy
// that applies to access tokens applies to it unchanged. It differs from a user's access
// token in three ways: it is only in memory (never stored, replaced on every launch), it
// carries exactly the capabilities the plugin declared, and the projects it may use are
// decided by the host (a system plugin: every project; a project plugin: only projects where
// it is activated) instead of by a user's project roles.

// PluginTokenIssuer is the reserved issuer segment of plugin tokens.
const PluginTokenIssuer = "plugin"

// PluginProjectAllowedFunc says whether a plugin may act in a project.
type PluginProjectAllowedFunc func(ctx context.Context, pluginID, projectID string) bool

type pluginTokenEntry struct {
	pluginID     string
	tokenID      string
	secretHash   [32]byte
	capabilities []string
}

var (
	pluginTokensMu    sync.RWMutex
	pluginTokens      = map[string]*pluginTokenEntry{} // token id → entry
	pluginTokenByID   = map[string]string{}            // plugin id → token id
	pluginProjectAuth PluginProjectAllowedFunc
)

var errPluginTokenInvalid = errors.New("invalid or expired plugin token")

// SetPluginProjectAuthorizer installs the host's project rule for plugin tokens.
func SetPluginProjectAuthorizer(fn PluginProjectAllowedFunc) {
	pluginTokensMu.Lock()
	pluginProjectAuth = fn
	pluginTokensMu.Unlock()
}

// MintPluginToken issues a fresh token for a plugin and revokes its previous one.
func MintPluginToken(pluginID string, capabilities []string) (string, error) {
	pluginID = strings.TrimSpace(pluginID)
	if pluginID == "" {
		return "", errors.New("plugin id is required")
	}
	if len(capabilities) == 0 {
		return "", errors.New("a plugin token needs capabilities")
	}
	tokenID, err := randomHex(12)
	if err != nil {
		return "", err
	}
	secret, err := randomHex(32)
	if err != nil {
		return "", err
	}
	entry := &pluginTokenEntry{
		pluginID:     pluginID,
		tokenID:      tokenID,
		secretHash:   sha256.Sum256([]byte(secret)),
		capabilities: append([]string(nil), capabilities...),
	}
	pluginTokensMu.Lock()
	if old, ok := pluginTokenByID[pluginID]; ok {
		delete(pluginTokens, old)
	}
	pluginTokens[tokenID] = entry
	pluginTokenByID[pluginID] = tokenID
	pluginTokensMu.Unlock()
	return models.AccessTokenPrefix + PluginTokenIssuer + "_" + tokenID + "_" + secret, nil
}

// RevokePluginToken drops a plugin's token (on stop or uninstall).
func RevokePluginToken(pluginID string) {
	pluginTokensMu.Lock()
	if old, ok := pluginTokenByID[strings.TrimSpace(pluginID)]; ok {
		delete(pluginTokens, old)
		delete(pluginTokenByID, strings.TrimSpace(pluginID))
	}
	pluginTokensMu.Unlock()
}

// IsPluginToken reports whether raw is a plugin token (by shape; it may still be invalid).
func IsPluginToken(raw string) bool {
	issuer, _, _, err := ParseRawToken(raw)
	return err == nil && issuer == PluginTokenIssuer
}

// validatePluginToken checks a plugin token and builds its claims and principal.
func validatePluginToken(raw string) (*models.TokenClaims, *models.AccessPrincipal, error) {
	issuer, tokenID, secret, err := ParseRawToken(raw)
	if err != nil || issuer != PluginTokenIssuer {
		return nil, nil, errPluginTokenInvalid
	}
	pluginTokensMu.RLock()
	entry := pluginTokens[tokenID]
	pluginTokensMu.RUnlock()
	if entry == nil {
		return nil, nil, errPluginTokenInvalid
	}
	got := sha256.Sum256([]byte(secret))
	if subtle.ConstantTimeCompare(got[:], entry.secretHash[:]) != 1 {
		return nil, nil, errPluginTokenInvalid
	}
	principal := &models.AccessPrincipal{
		TokenID:          entry.tokenID,
		IssuerUserID:     PluginPrincipalUserID(entry.pluginID),
		ProjectGrantMode: models.AccessTokenProjectGrantAllAdmin,
		TenantGrantMode:  models.AccessTokenTenantGrantAll,
		Capabilities:     append([]string(nil), entry.capabilities...),
		TokenType:        "access_token",
		PluginID:         entry.pluginID,
	}
	claims := &models.TokenClaims{
		UserID: principal.IssuerUserID,
		// The same synthetic role user apt_ tokens carry (see ValidateRaw), so system GraphQL can
		// build its params; what the plugin may do is still decided by its capabilities. Without
		// it every /system/graphql call from a plugin failed with "invalid Role".
		Role:          "admin",
		TokenType:     "access_token",
		TokenUniqueID: entry.tokenID,
		Scopes:        append([]string(nil), entry.capabilities...),
	}
	return claims, principal, nil
}

// PluginPrincipalUserID is the caller id plugin tokens act as ("plugin:<id>").
func PluginPrincipalUserID(pluginID string) string { return "plugin:" + pluginID }

// authorizePluginProject applies the host's project rule to a plugin principal.
func authorizePluginProject(ctx context.Context, principal *models.AccessPrincipal, projectID string) error {
	pluginTokensMu.RLock()
	fn := pluginProjectAuth
	pluginTokensMu.RUnlock()
	if fn == nil || !fn(ctx, principal.PluginID, projectID) {
		return errProjectNotAllowed
	}
	return nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
