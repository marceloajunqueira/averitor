package coolify

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/averitor/averitor/internal/providers"
)

// Volumes e consumo do app publicado (spec 007). O Coolify roda os apps como contêineres no Docker do servidor onde ele está; quando é o
// mesmo servidor deste Averitor, os contêineres aparecem no Docker local. Os rótulos coolify.managed=true e coolify.applicationId vêm
// da documentação do Coolify; o UUID do app aparece no nome do contêiner ({uuid}-{carimbo}, ou {serviço}-{uuid}-{carimbo} no compose)
// e no projeto do compose.
// Pendente de validação com um Coolify real (research.md R1): nomes exatos para apps de Dockerfile e de compose.

const (
	labelManaged       = "coolify.managed=true"
	labelComposeProjet = "com.docker.compose.project"
)

var (
	_ providers.VolumeSource = (*Adapter)(nil)
	_ providers.UsageSource  = (*Adapter)(nil)
)

// ignoredSources são origens do servidor que nunca são dados do app (soquete do Docker e pseudo-sistemas).
var ignoredSources = []string{"/var/run", "/run", "/proc", "/sys", "/dev"}

// appContainers devolve os contêineres do app no Docker local; ErrNotLocal se não há nenhum.
func (a *Adapter) appContainers(ctx context.Context, app providers.RemoteApp) ([]providers.ContainerInfo, error) {
	if a.containers == nil {
		return nil, errors.New("coolify: acesso ao Docker local não configurado")
	}
	if app.UUID == "" {
		return nil, providers.ErrNotLocal
	}
	all, err := a.containers.Containers(ctx, labelManaged)
	if err != nil {
		return nil, err
	}
	var mine []providers.ContainerInfo
	for _, c := range all {
		if belongsTo(c, app.UUID) {
			mine = append(mine, c)
		}
	}
	if len(mine) == 0 {
		return nil, providers.ErrNotLocal
	}
	return mine, nil
}

func belongsTo(c providers.ContainerInfo, uuid string) bool {
	if c.Labels[labelComposeProjet] == uuid {
		return true
	}
	n := c.Name
	return n == uuid || strings.HasPrefix(n, uuid+"-") || strings.Contains(n, "-"+uuid+"-") || strings.HasSuffix(n, "-"+uuid)
}

func ignoredMount(m providers.Mount) bool {
	if m.ReadOnly {
		return true // montagem somente leitura (configuração do host): o app não grava nela
	}
	if m.Type == providers.MountBind {
		for _, bad := range ignoredSources {
			if m.Source == bad || strings.HasPrefix(m.Source, bad+"/") {
				return true
			}
		}
	}
	return false
}

// Mounts devolve as montagens persistentes graváveis do app, uma por caminho no contêiner, em ordem estável.
func (a *Adapter) Mounts(ctx context.Context, app providers.RemoteApp) ([]providers.Mount, error) {
	cs, err := a.appContainers(ctx, app)
	if err != nil {
		return nil, err
	}
	byDest := map[string]providers.Mount{}
	for _, c := range cs {
		for _, m := range c.Mounts {
			if ignoredMount(m) {
				continue
			}
			if _, dup := byDest[m.Destination]; !dup {
				byDest[m.Destination] = m
			}
		}
	}
	out := make([]providers.Mount, 0, len(byDest))
	for _, m := range byDest {
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Destination < out[j].Destination })
	return out, nil
}

// Usage soma o consumo dos contêineres do app em execução. Um contêiner que some entre a listagem e a leitura é ignorado.
func (a *Adapter) Usage(ctx context.Context, app providers.RemoteApp) (string, uint64, uint64, error) {
	cs, err := a.appContainers(ctx, app)
	if err != nil {
		return providers.UsageUnknown, 0, 0, err
	}
	var mem, cpu uint64
	running, read := 0, 0
	var firstErr error
	for _, c := range cs {
		if !c.Running {
			continue
		}
		running++
		m, n, err := a.containers.ContainerStats(ctx, c.ID)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		read++
		mem += m
		cpu += n
	}
	switch {
	case running == 0:
		return providers.UsageStopped, 0, 0, nil
	case read == 0:
		return providers.UsageUnknown, 0, 0, firstErr
	}
	return providers.UsageRunning, mem, cpu, nil
}
