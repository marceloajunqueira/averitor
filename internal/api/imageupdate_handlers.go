package api

import (
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/imageupdate"
)

// ImageUpdateAPI expõe a verificação de versão nova das imagens dos ambientes (admin).
type ImageUpdateAPI struct {
	Svc *imageupdate.Service
}

// Mount registra as rotas.
func (a *ImageUpdateAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/system/images", g.Admin(http.HandlerFunc(a.status)))
	mux.Handle("POST /api/v1/system/images/check", g.Admin(http.HandlerFunc(a.check)))
}

func (a *ImageUpdateAPI) status(w http.ResponseWriter, r *http.Request) {
	st, err := a.Svc.Status(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, st)
}

// check começa a verificação em segundo plano (baixar uma imagem leva minutos); a tela acompanha pelo status.
func (a *ImageUpdateAPI) check(w http.ResponseWriter, r *http.Request) {
	if !a.Svc.Trigger(orgOf(r)) {
		apierr.Write(w, apierr.Conflict("image.check_busy", nil))
		return
	}
	st, err := a.Svc.Status(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusAccepted, st)
}
