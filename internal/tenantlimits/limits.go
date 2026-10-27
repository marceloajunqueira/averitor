package tenantlimits

import (
	"errors"
	"fmt"

	"github.com/averitor/averitor/internal/api/apierr"
)

// ErrInvalid indica um limite que não é um inteiro maior ou igual a 1.
var ErrInvalid = errors.New("tenant.limit_invalid")

// Limits são os limites globais de um tenant; um campo nulo é "sem limite". Memória e disco em MB, CPU em milésimos de núcleo.
type Limits struct {
	MemoryMB   *int64 `json:"memoryMb"`
	CPUMillis  *int64 `json:"cpuMillis"`
	DiskMB     *int64 `json:"diskMb"`
	MaxRunning *int64 `json:"maxRunning"`
	MaxCreated *int64 `json:"maxCreated"`
}

// Empty diz que nenhum limite está definido.
func (l Limits) Empty() bool {
	return l.MemoryMB == nil && l.CPUMillis == nil && l.DiskMB == nil && l.MaxRunning == nil && l.MaxCreated == nil
}

// Validate exige inteiros ≥ 1 ou vazios.
func (l Limits) Validate() error {
	for _, v := range []*int64{l.MemoryMB, l.CPUMillis, l.DiskMB, l.MaxRunning, l.MaxCreated} {
		if v != nil && *v < 1 {
			return ErrInvalid
		}
	}
	return nil
}

// Usage é o consumo do tenant que a admissão compara com os limites: memória e CPU reservadas e ambientes ligados (sem o app em
// questão), o disco medido (não é reservado) e os apps criados.
type Usage struct {
	ReservedMemBytes  int64
	ReservedCPUMillis int64
	Running           int64
	DiskBytes         int64
	Created           int64
}

// Kind diz o que está sendo admitido.
type Kind int

const (
	// Start liga um ambiente: vale running, memória, CPU e disco.
	Start Kind = iota
	// Create cria um app: vale o disco e o número de apps criados.
	Create
)

// Request é o pedido a admitir. Os valores são os do ambiente que vai ligar (limite efetivo da receita e do app).
type Request struct {
	Kind      Kind
	AppID     string
	MemBytes  int64
	CPUMillis int64
	DiskBytes int64
}

// LimitError é a recusa por um limite do tenant. Current e Max estão na unidade do limite (bytes, milésimos ou contagem); Needs é o
// que o pedido precisaria, e Needs > Max indica um limite menor que um único ambiente.
type LimitError struct {
	Limit   string
	Current int64
	Max     int64
	Needs   int64
}

func (e *LimitError) Error() string {
	return fmt.Sprintf("tenant.limit.%s: uso %d, máximo %d", e.Limit, e.Current, e.Max)
}

// APIError devolve a recusa como erro de API: 409 tenant.limit.<limite> com o uso, o máximo e o que o pedido precisaria.
func (e *LimitError) APIError() *apierr.Error {
	return apierr.Conflict("tenant.limit."+e.Limit, map[string]any{"limit": e.Limit, "current": e.Current, "max": e.Max, "needs": e.Needs})
}

// LimitExceeded reconhece o erro de cota por interface, sem importar este pacote.
func (e *LimitError) LimitExceeded() bool { return true }

const mib = int64(1) << 20

// Admit decide se o pedido cabe nos limites. A ordem é fixa: running, memory, cpu, disk, created. O disco é medido e não
// reservado: recusa só quando o total medido já atingiu o limite.
func Admit(l Limits, u Usage, r Request) *LimitError {
	if r.Kind == Start {
		if l.MaxRunning != nil && u.Running+1 > *l.MaxRunning {
			return &LimitError{Limit: "running", Current: u.Running, Max: *l.MaxRunning, Needs: u.Running + 1}
		}
		if l.MemoryMB != nil && u.ReservedMemBytes+r.MemBytes > *l.MemoryMB*mib {
			return &LimitError{Limit: "memory", Current: u.ReservedMemBytes, Max: *l.MemoryMB * mib, Needs: r.MemBytes}
		}
		if l.CPUMillis != nil && u.ReservedCPUMillis+r.CPUMillis > *l.CPUMillis {
			return &LimitError{Limit: "cpu", Current: u.ReservedCPUMillis, Max: *l.CPUMillis, Needs: r.CPUMillis}
		}
	}
	if l.DiskMB != nil && u.DiskBytes >= *l.DiskMB*mib {
		return &LimitError{Limit: "disk", Current: u.DiskBytes, Max: *l.DiskMB * mib, Needs: u.DiskBytes}
	}
	if r.Kind == Create && l.MaxCreated != nil && u.Created+1 > *l.MaxCreated {
		return &LimitError{Limit: "created", Current: u.Created, Max: *l.MaxCreated, Needs: u.Created + 1}
	}
	return nil
}

// Band converte uso e máximo na faixa de alerta: 0, 80 (a partir de 80%) ou 100 (a partir de 100%). Sem máximo, 0.
func Band(used, max int64) int {
	if max <= 0 {
		return 0
	}
	switch pct := used * 100 / max; {
	case pct >= 100:
		return 100
	case pct >= 80:
		return 80
	}
	return 0
}
