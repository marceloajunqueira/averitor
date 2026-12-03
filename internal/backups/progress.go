package backups

import (
	"context"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/offsite"
)

// Etapas do trabalho em andamento (Listing.Step).
const (
	StepCompress = "compress"
	StepUpload   = "upload"
	StepDownload = "download"
	StepRestore  = "restore"
)

// stallAfter é quanto tempo um envio ou download pode ficar sem andar antes de ser cancelado; depois do último byte lido, o destino
// ganha mais tempo para confirmar o arquivo.
var (
	stallAfter  = 3 * time.Minute
	finishAfter = 10 * time.Minute
)

type step struct {
	name        string
	done, total int64
}

type failure struct {
	msg string
	at  time.Time
}

const maxErrLen = 400

// setStep marca a etapa do app; total é o tamanho a transferir (0 quando não se sabe).
func (s *Service) setStep(appID, name string, total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.steps == nil {
		s.steps = map[string]*step{}
	}
	s.steps[appID] = &step{name: name, total: total}
}

func (s *Service) addDone(appID string, n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.steps[appID]; st != nil {
		st.done += n
	}
}

func (s *Service) stepOf(appID string) (name string, done, total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.steps[appID]; st != nil {
		return st.name, st.done, st.total
	}
	return "", 0, 0
}

// fail guarda o motivo da última falha do app para a tela mostrar (o alerta só diz que falhou).
func (s *Service) fail(appID string, err error) {
	msg := err.Error()
	if r := []rune(msg); len(r) > maxErrLen {
		msg = string(r[:maxErrLen]) + "…"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fails == nil {
		s.fails = map[string]failure{}
	}
	s.fails[appID] = failure{msg: msg, at: s.now()}
}

func (s *Service) clearFail(appID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.fails, appID)
}

func (s *Service) lastFail(appID string) (string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.fails[appID]
	if !ok {
		return "", ""
	}
	return f.msg, f.at.UTC().Format(time.RFC3339)
}

// watched lê de r avisando o andamento ao serviço e cancela a operação quando ela para de andar.
type watched struct {
	r      io.Reader
	s      *Service
	appID  string
	last   atomic.Int64 // unix nano da última leitura
	finish atomic.Bool  // r chegou ao fim: só falta o destino confirmar
}

func (w *watched) Read(p []byte) (int, error) {
	n, err := w.r.Read(p)
	w.last.Store(time.Now().UnixNano())
	if n > 0 {
		w.s.addDone(w.appID, int64(n))
	}
	if err == io.EOF {
		w.finish.Store(true)
	}
	return n, err
}

// transfer roda fn com um vigia: sem leitura por stallAfter (ou finishAfter depois do fim do arquivo), cancela e devolve um erro claro.
func (s *Service) transfer(ctx context.Context, appID, what string, r io.Reader, fn func(ctx context.Context, r io.Reader) error) error {
	tctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := &watched{r: r, s: s, appID: appID}
	w.last.Store(time.Now().UnixNano())
	var stalled atomic.Bool
	go func() {
		tick := time.NewTicker(stallAfter/6 + time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-tctx.Done():
				return
			case <-tick.C:
				limit := stallAfter
				if w.finish.Load() {
					limit = finishAfter
				}
				if time.Since(time.Unix(0, w.last.Load())) > limit {
					stalled.Store(true)
					cancel()
					return
				}
			}
		}
	}()
	err := fn(tctx, w)
	if err != nil && stalled.Load() && ctx.Err() == nil {
		return fmt.Errorf("%s parou de andar (sem progresso por mais de %s)", what, stallAfter.Round(time.Second))
	}
	return err
}

// uploadWatched envia o backup ao destino externo, com andamento visível e sem poder travar para sempre.
func (s *Service) uploadWatched(ctx context.Context, store offsite.Store, appID string, b *Info) error {
	rc, err := s.Runtime.OpenBackup(ctx, appID, b.Name)
	if err != nil {
		return err
	}
	defer rc.Close()
	s.setStep(appID, StepUpload, b.SizeBytes)
	start := time.Now()
	s.log().Info("enviando o backup ao destino externo", "app", appID, "name", b.Name, "bytes", b.SizeBytes)
	err = s.transfer(ctx, appID, "o envio ao destino externo", rc, func(ctx context.Context, r io.Reader) error {
		return store.Put(ctx, appID, b.Name, b.SizeBytes, r)
	})
	if err != nil {
		return fmt.Errorf("envio ao destino externo: %w", err)
	}
	s.log().Info("backup enviado ao destino externo", "app", appID, "name", b.Name, "bytes", b.SizeBytes, "duração", time.Since(start).Round(time.Millisecond))
	return nil
}

// BackupAllResult diz quantos apps entraram na fila do backup geral e quantos foram pulados (já ocupados ou ainda em preparo).
type BackupAllResult struct {
	Started int `json:"started"`
	Skipped int `json:"skipped"`
}

// StartBackupAll faz o backup manual de todos os apps, um de cada vez, em segundo plano. Os apps ocupados ou em preparo ficam de fora.
func (s *Service) StartBackupAll(ctx context.Context, orgID, actorID string) (*BackupAllResult, error) {
	list, err := s.Apps.List(ctx, orgID)
	if err != nil {
		return nil, err
	}
	dest, err := s.destination(ctx, orgID)
	if err != nil {
		return nil, err
	}
	res := &BackupAllResult{}
	var queue []*apps.App
	for i := range list {
		app := &list[i]
		ws, err := s.Apps.WorkspaceByApp(ctx, app.ID)
		if err != nil || ws.State == apps.StatePreparing || !s.begin(app.ID, OpBackup) {
			res.Skipped++
			continue
		}
		queue = append(queue, app)
	}
	res.Started = len(queue)
	bg := s.baseCtx(orgID)
	if email, ok := audit.SupportFrom(ctx); ok {
		bg = audit.WithSupport(bg, email)
	}
	go func() {
		for _, app := range queue {
			s.backupOne(bg, orgID, actorID, app, dest)
			if bg.Err() != nil {
				for _, rest := range queue {
					s.end(rest.ID) // o servidor está parando: libera quem não chegou a rodar (end é idempotente)
				}
				return
			}
		}
	}()
	return res, nil
}

// backupOne é o backup manual de um app dentro do backup geral; libera o app no fim.
func (s *Service) backupOne(ctx context.Context, orgID, actorID string, app *apps.App, dest *destination) {
	defer s.end(app.ID)
	b, err := s.createStored(offsite.WithLabel(ctx, app.Name), dest, app.ID, KindManual)
	if b != nil {
		s.record(ctx, orgID, actorID, "backup.create", app.ID, map[string]any{"name": b.Name, "sizeBytes": b.SizeBytes, "storage": dest.storage})
	}
	if err != nil && ctx.Err() == nil {
		s.log().Error("backup falhou", "app", app.Name, "op", OpBackup, "err", err)
		s.fail(app.ID, err)
		s.alertFailed(ctx, app)
		return
	}
	if err == nil {
		s.clearFail(app.ID)
	}
}

// StartRetention aplica agora a política de retenção (a configurada) aos backups dos ambientes da organização, sem criar backups
// novos: serve para o que já passou do prazo sair na hora, por exemplo depois de reduzir os dias. Volta logo; a poda corre em
// segundo plano. ErrBusy se já houver uma em andamento.
func (s *Service) StartRetention(orgID string) error {
	if _, running := s.retention.LoadOrStore(orgID, true); running {
		return ErrBusy
	}
	go func() {
		defer s.retention.Delete(orgID)
		ctx, cancel := context.WithTimeout(s.baseCtx(orgID), 6*time.Hour)
		defer cancel()
		if err := s.runOrgMode(ctx, orgID, true); err != nil {
			s.log().Error("retenção manual dos backups falhou", "err", err)
		}
	}()
	return nil
}
