// Package apierr define o formato de erro da API: {"error":{"code":"...","params":{...}}}.
// O servidor nunca envia texto para o usuário: o cliente traduz `code` pelo catálogo i18n.
package apierr

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
)

// Códigos estáveis (contracts/rest-api.md).
const (
	CodeDomainNotAllowed = "auth.domain_not_allowed"
	CodeNotRegistered    = "auth.not_registered"
	CodeSetupInvalid     = "auth.setup_invalid"
	CodeRateLimited      = "rate_limited"
	CodeAppNameTaken     = "app.name_taken"
	CodeAppNameInvalid   = "app.name_invalid"
	CodeAreaHasApps      = "area.has_apps"
	CodeRecipeInUse      = "recipe.in_use"
	CodeUserLastAdmin    = "user.last_admin"
	CodeUserEmailTaken   = "user.email_taken"
	CodeUserBadEmail     = "user.bad_email"
	CodeWorkspaceInUse   = "workspace.in_use"
	CodeCapacityFull     = "capacity.full"
	CodeProviderDown     = "provider.unreachable"
	CodeProviderCreds    = "provider.credentials_invalid"
	CodeStepFailed       = "provisioning.step_failed"
	CodeForbidden        = "forbidden"
	CodeUnauthorized     = "unauthorized"
	CodeNotFound         = "not_found"
	CodeBadRequest       = "bad_request"
	CodeInternal         = "internal"

	CodeRecipeNameTaken       = "recipe.name_taken"
	CodeRecipeInvalid         = "recipe.invalid"
	CodeRecipeNeedsFiles      = "recipe.initial_files_required"
	CodeConnectionNameTaken   = "connection.name_taken"
	CodeConnectionInUse       = "connection.in_use"
	CodeConnectionBackupInUse = "connection.backup_in_use"
	CodeConnectionInvalid     = "connection.invalid"
	CodeConnectionLastLogin   = "connection.last_login"
	CodeSettingsInvalid       = "settings.invalid"
	CodeAIKeyInvalid          = "settings.ai_key_invalid"
	CodeAIUnreachable         = "settings.ai_unreachable"
	CodeAIKeyNameTaken        = "ai_key.name_taken"
	CodeAIKeyInUse            = "ai_key.in_use"
	CodeAIKeyBad              = "ai_key.invalid"
	CodeAreaNameTaken         = "area.name_taken"
	CodeRecipeUnavailable     = "app.recipe_unavailable"
	CodeRecipeIncompatible    = "app.recipe_incompatible"
	CodeFolderNameTaken       = "folder.name_taken"

	// Gestão da publicação (spec 002).
	CodePublicationInProgress      = "publication.in_progress"
	CodePublicationPinned          = "publication.pinned"
	CodePublicationNotRollbackable = "publication.not_rollbackable"
	CodePublicationNoCapability    = "publication.capability_missing"
	CodeEnvInvalidName             = "env.invalid_name"
	CodeEnvExists                  = "env.exists"
	CodeEnvDeclaredInUse           = "env.declared_in_use"
	CodeEnvMissingRequired         = "env.missing_required"
	CodeAccessPublicNeedsConfirm   = "access.public_requires_confirm"
	CodeAccessEmailInvalid         = "access.email_invalid"
	CodeAccessDomainNotAllowed     = "access.domain_not_allowed"
	CodeAccessExternal             = "access.external"
	CodeAppResourcesInvalid        = "app.resources_invalid"
	CodeAppResourcesExceedHost     = "app.resources_exceed_host"
	CodeAccessPublicAdminOnly      = "access.public_admin_only"
	CodeAccessNoDomains            = "access.no_domains"
	CodeAccessAreaInvalid          = "access.area_invalid"
	CodeAccessAreaNotAllowed       = "access.area_not_allowed"
	CodeAccessNoAreas              = "access.no_areas"
	CodeAccessTooManyEmails        = "access.too_many_emails"
	CodeSettingsAppLoginInvalid    = "settings.app_login_invalid"
	CodeAppLoginNotConfigured      = "app.login_not_configured"
	CodePublicationNotCreated      = "publication.not_created"
)

// Error é um erro de API com status HTTP e parâmetros para a tradução.
type Error struct {
	Status int
	Code   string
	Params map[string]any
}

func (e *Error) Error() string { return e.Code }

// New cria um erro com status, código e parâmetros opcionais.
func New(status int, code string, params map[string]any) *Error {
	return &Error{Status: status, Code: code, Params: params}
}

func NotFound() *Error     { return New(http.StatusNotFound, CodeNotFound, nil) }
func Forbidden() *Error    { return New(http.StatusForbidden, CodeForbidden, nil) }
func Unauthorized() *Error { return New(http.StatusUnauthorized, CodeUnauthorized, nil) }

func BadRequest(code string, params map[string]any) *Error {
	if code == "" {
		code = CodeBadRequest
	}
	return New(http.StatusBadRequest, code, params)
}

func Conflict(code string, params map[string]any) *Error {
	return New(http.StatusConflict, code, params)
}

type body struct {
	Error struct {
		Code   string         `json:"code"`
		Params map[string]any `json:"params,omitempty"`
	} `json:"error"`
}

// Coded permite que erros de outros pacotes (por exemplo, dos adaptadores) escolham o próprio código de API.
type Coded interface{ APIError() *Error }

// Write envia err como JSON. Erros que não são *Error viram 500 sem detalhes.
func Write(w http.ResponseWriter, err error) {
	var ae *Error
	var coded Coded
	if errors.As(err, &coded) {
		ae = coded.APIError()
	} else if !errors.As(err, &ae) {
		slog.Error("erro interno na API", "err", err)
		ae = New(http.StatusInternalServerError, CodeInternal, nil)
	}
	var b body
	b.Error.Code = ae.Code
	b.Error.Params = ae.Params
	WriteJSON(w, ae.Status, b)
}

// WriteJSON serializa v com o status indicado.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
