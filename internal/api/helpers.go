package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/i18n"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/settings"
	"github.com/averitor/averitor/internal/users"
)

const maxBody = 1 << 20

// decode lê o corpo JSON (até 1 MiB, sem campos desconhecidos); em caso de erro já responde 400.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		apierr.Write(w, apierr.BadRequest(apierr.CodeBadRequest, nil))
		return false
	}
	return true
}

// orgOf devolve a organização da requisição.
func orgOf(r *http.Request) string {
	id, _ := orgctx.ID(r.Context())
	return id
}

// actorOf devolve o id de quem faz a requisição.
func actorOf(r *http.Request) string {
	if u, ok := auth.FromContext(r.Context()); ok {
		return u.ID
	}
	return ""
}

// languageOf devolve o idioma de quem faz a requisição: o da pessoa ou, sem preferência, o padrão da instalação.
func languageOf(r *http.Request, st *settings.Service) string {
	if u, ok := auth.FromContext(r.Context()); ok && i18n.Valid(u.Language) {
		return u.Language
	}
	if st != nil {
		if s, err := st.Get(r.Context(), orgOf(r)); err == nil && i18n.Valid(s.Language) {
			return s.Language
		}
	}
	return i18n.Default
}

// writeErr traduz erros de domínio para códigos da API.
func writeErr(w http.ResponseWriter, err error) { apierr.Write(w, domainErr(err)) }

func domainErr(err error) error {
	var ae *apierr.Error
	var coded apierr.Coded
	if errors.As(err, &ae) || errors.As(err, &coded) {
		return err
	}
	var inUse *recipes.InUseError
	var fieldErr *settings.FieldError
	var connField *connections.FieldError
	switch {
	case errors.As(err, &inUse):
		return apierr.Conflict(apierr.CodeRecipeInUse, map[string]any{"appIds": inUse.AppIDs})
	case errors.Is(err, recipes.ErrNotFound), errors.Is(err, connections.ErrNotFound), errors.Is(err, apps.ErrNotFound), errors.Is(err, areas.ErrNotFound), errors.Is(err, users.ErrNotFound):
		return apierr.NotFound()
	case errors.Is(err, recipes.ErrNameTaken):
		return apierr.Conflict(apierr.CodeRecipeNameTaken, nil)
	case errors.Is(err, recipes.ErrInitialFilesRequired):
		return apierr.BadRequest(apierr.CodeRecipeNeedsFiles, nil)
	case errors.Is(err, recipes.ErrInvalid):
		return apierr.BadRequest(apierr.CodeRecipeInvalid, nil)
	case errors.Is(err, connections.ErrNameUsed):
		return apierr.Conflict(apierr.CodeConnectionNameTaken, nil)
	case errors.Is(err, connections.ErrInUse):
		return apierr.Conflict(apierr.CodeConnectionInUse, nil)
	case errors.Is(err, connections.ErrLastIdentity):
		return apierr.Conflict(apierr.CodeConnectionLastLogin, nil)
	case errors.As(err, &connField):
		return apierr.BadRequest(apierr.CodeConnectionInvalid, map[string]any{"field": connField.Field})
	case errors.Is(err, connections.ErrInvalid):
		return apierr.BadRequest(apierr.CodeConnectionInvalid, nil)
	case errors.As(err, &fieldErr):
		return apierr.BadRequest(apierr.CodeSettingsInvalid, map[string]any{"field": fieldErr.Field})
	case errors.Is(err, settings.ErrInvalid):
		return apierr.BadRequest(apierr.CodeSettingsInvalid, nil)
	case errors.Is(err, aikeys.ErrKeyRejected):
		return apierr.BadRequest(apierr.CodeAIKeyInvalid, nil)
	case errors.Is(err, aikeys.ErrUnreachable):
		return apierr.New(http.StatusFailedDependency, apierr.CodeAIUnreachable, map[string]any{"detail": unreachableDetail(err)})
	case errors.Is(err, aikeys.ErrNotFound):
		return apierr.NotFound()
	case errors.Is(err, aikeys.ErrNameUsed):
		return apierr.Conflict(apierr.CodeAIKeyNameTaken, nil)
	case errors.Is(err, aikeys.ErrInUse):
		return apierr.Conflict(apierr.CodeAIKeyInUse, nil)
	case errors.Is(err, aikeys.ErrInvalid):
		return apierr.BadRequest(apierr.CodeAIKeyBad, nil)
	case errors.Is(err, areas.ErrFolderNotFound):
		return apierr.NotFound()
	case errors.Is(err, areas.ErrFolderNameTaken):
		return apierr.Conflict("folder.name_taken", nil)
	case errors.Is(err, apps.ErrFolderNotInArea):
		return apierr.BadRequest("app.folder_not_in_area", nil)
	case errors.Is(err, areas.ErrInvalidName):
		return apierr.BadRequest(apierr.CodeBadRequest, nil)
	case errors.Is(err, areas.ErrSlugTaken):
		return apierr.Conflict(apierr.CodeAreaNameTaken, nil)
	case errors.Is(err, apps.ErrNameTaken):
		return apierr.Conflict(apierr.CodeAppNameTaken, nil)
	case errors.Is(err, apps.ErrRecipeUnavailable):
		return apierr.Conflict(apierr.CodeRecipeUnavailable, nil)
	case errors.Is(err, apps.ErrRecipeIncompatible):
		return apierr.Conflict(apierr.CodeRecipeIncompatible, nil)
	case errors.Is(err, users.ErrLastAdmin):
		return apierr.Conflict(apierr.CodeUserLastAdmin, nil)
	case errors.Is(err, users.ErrEmailTaken):
		return apierr.Conflict(apierr.CodeUserEmailTaken, nil)
	case errors.Is(err, users.ErrBadEmail):
		return apierr.BadRequest(apierr.CodeUserBadEmail, nil)
	}
	return err
}

// Falhas de serviços de fora (provedores, modelo de IA) não usam 502/504: o Cloudflare troca essas respostas pela página
// dele e o motivo se perde. 424 chega ao navegador com o código e os detalhes.

// unreachableDetail diz por que o endereço de IA não respondeu (rede, tempo esgotado ou status), sem segredos.
func unreachableDetail(err error) string {
	msg := strings.TrimPrefix(err.Error(), aikeys.ErrUnreachable.Error()+": ")
	msg = providers.Redact(msg)
	if r := []rune(msg); len(r) > 300 {
		msg = string(r[:300]) + "…"
	}
	return msg
}
