package agent

import (
	"net/http"

	"github.com/averitor/averitor/internal/agentwire"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/wshosts"
)

// mountFiles registra a cópia de pastas (export e import), usada para mover um ambiente desligado entre hosts. A central lê o
// fluxo tar de um host e o escreve no outro; o agente nunca guarda o fluxo, só o repassa ao contêiner auxiliar.
func (s *Server) mountFiles(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/apps/{id}/export", s.export)
	mux.HandleFunc("PUT /v1/apps/{id}/import", s.importData)
	mux.HandleFunc("POST /v1/apps/{id}/import/commit", s.commitImport)
	mux.HandleFunc("DELETE /v1/apps/{id}/import", s.discardImport)
}

// copyKind lê ?kind=data|backups (ausente = data); outro valor é 400.
func copyKind(w http.ResponseWriter, r *http.Request) (docker.Kind, bool) {
	k, err := docker.ParseKind(r.URL.Query().Get(agentwire.QueryKind))
	if err != nil {
		writeErr(w, http.StatusBadRequest, agentwire.CodeBadRequest, "tipo de cópia inválido")
		return "", false
	}
	return k, true
}

func (s *Server) mover(w http.ResponseWriter) (wshosts.Mover, bool) {
	m, ok := s.Rt.(wshosts.Mover)
	if !ok {
		writeErr(w, http.StatusNotImplemented, agentwire.CodeInternal, "este host não copia pastas")
	}
	return m, ok
}

func (s *Server) export(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	kind, ok := copyKind(w, r)
	if !ok {
		return
	}
	m, ok := s.mover(w)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/x-tar")
	w.WriteHeader(http.StatusOK)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	if err := m.ExportData(r.Context(), id, kind, w); err != nil {
		// o cabeçalho já saiu: a falha é sinalizada derrubando a conexão, e o cliente trata o fluxo incompleto como erro
		s.log().Warn("falha ao exportar a pasta do ambiente", "err", err)
		panic(http.ErrAbortHandler)
	}
}

func (s *Server) importData(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	kind, ok := copyKind(w, r)
	if !ok {
		return
	}
	m, ok := s.mover(w)
	if !ok {
		return
	}
	got, err := m.ImportData(r.Context(), id, kind, r.Body)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, agentwire.Manifest{Files: got.Files, Bytes: got.Bytes})
}

func (s *Server) commitImport(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	kind, ok := copyKind(w, r)
	if !ok {
		return
	}
	if m, ok := s.mover(w); ok {
		if err := m.CommitImport(r.Context(), id, kind); err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) discardImport(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	kind, ok := copyKind(w, r)
	if !ok {
		return
	}
	if m, ok := s.mover(w); ok {
		if err := m.DiscardImport(r.Context(), id, kind); err != nil {
			s.fail(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
