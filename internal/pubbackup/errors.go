package pubbackup

import (
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
)

type codedError struct {
	status int
	code   string
	msg    string
}

func (e *codedError) Error() string           { return e.msg }
func (e *codedError) APIError() *apierr.Error { return apierr.New(e.status, e.code, nil) }

// Erros de negócio com código de API estável (contracts/api.md).
var (
	ErrNotFound    = &codedError{http.StatusNotFound, apierr.CodeNotFound, "app ou backup não encontrado"}
	ErrBusy        = &codedError{http.StatusConflict, "backup.busy", "já há um backup ou restauração em andamento neste app"}
	ErrDisabled    = &codedError{http.StatusConflict, "published_backup.disabled", "o backup deste app está desligado"}
	ErrUnmanaged   = &codedError{http.StatusUnprocessableEntity, "published_backup.unsupported", "a publicação deste app não é gerenciada pelo Averitor"}
	ErrNoSpace     = &codedError{http.StatusUnprocessableEntity, "published_backup.no_space", "não há espaço livre suficiente no servidor para o backup"}
	ErrConfirm     = &codedError{http.StatusBadRequest, "confirm_required", "a restauração precisa de confirmação explícita"}
	ErrMountsMiss  = &codedError{http.StatusUnprocessableEntity, "restore.mounts_missing", "o app não tem todas as pastas de dados do backup"}
	ErrRestoreOver = &codedError{http.StatusUnprocessableEntity, "restore.volume_limit_exceeded", "os dados do backup passam do limite de volumes do app"}
)
