package api

import (
	"errors"
	"io"
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/branding"
)

// BrandingAPI expõe a marca da empresa: leitura para qualquer pessoa logada e edição só pelo admin.
type BrandingAPI struct {
	Svc   *branding.Service
	Audit *audit.Recorder
}

// Mount registra as rotas.
func (a *BrandingAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/branding", g.Auth(http.HandlerFunc(a.get)))
	mux.Handle("PUT /api/v1/branding", g.Admin(http.HandlerFunc(a.put)))
	mux.Handle("GET /api/v1/branding/logo", g.Auth(http.HandlerFunc(a.logo)))
	mux.Handle("PUT /api/v1/branding/logo", g.Admin(http.HandlerFunc(a.putLogo)))
	mux.Handle("DELETE /api/v1/branding/logo", g.Admin(http.HandlerFunc(a.deleteLogo)))
}

func brandingErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, branding.ErrInvalid):
		apierr.Write(w, apierr.BadRequest("branding.invalid", nil))
	case errors.Is(err, branding.ErrInvalidLogo):
		apierr.Write(w, apierr.BadRequest("branding.invalid_logo", nil))
	default:
		writeErr(w, err)
	}
}

func (a *BrandingAPI) get(w http.ResponseWriter, r *http.Request) {
	v, err := a.Svc.Get(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, v)
}

func (a *BrandingAPI) put(w http.ResponseWriter, r *http.Request) {
	var in branding.Brand
	if !decode(w, r, &in) {
		return
	}
	v, err := a.Svc.Save(r.Context(), orgOf(r), in)
	if err != nil {
		brandingErr(w, err)
		return
	}
	a.record(r, "branding.update")
	apierr.WriteJSON(w, http.StatusOK, v)
}

func (a *BrandingAPI) putLogo(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, branding.MaxLogoBytes+1))
	if err != nil {
		brandingErr(w, branding.ErrInvalidLogo)
		return
	}
	v, err := a.Svc.SetLogo(r.Context(), orgOf(r), data)
	if err != nil {
		brandingErr(w, err)
		return
	}
	a.record(r, "branding.logo")
	apierr.WriteJSON(w, http.StatusOK, v)
}

func (a *BrandingAPI) deleteLogo(w http.ResponseWriter, r *http.Request) {
	if err := a.Svc.RemoveLogo(r.Context(), orgOf(r)); err != nil {
		writeErr(w, err)
		return
	}
	a.record(r, "branding.logo_remove")
	w.WriteHeader(http.StatusNoContent)
}

func (a *BrandingAPI) logo(w http.ResponseWriter, r *http.Request) {
	data, ctype, err := a.Svc.Logo(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	if data == nil {
		apierr.Write(w, apierr.NotFound())
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = w.Write(data)
}

func (a *BrandingAPI) record(r *http.Request, action string) {
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: action, TargetType: "branding"})
	}
}
