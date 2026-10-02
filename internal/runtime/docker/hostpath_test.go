package docker

import (
	"testing"

	"github.com/moby/moby/api/types/container"
)

func TestHostPathFromMounts(t *testing.T) {
	vol := container.MountPoint{Type: "volume", Source: "/var/lib/docker/volumes/craftero_data/_data", Destination: "/data"}
	bind := container.MountPoint{Type: "bind", Source: "/srv/craftero", Destination: "/srv"}
	other := container.MountPoint{Type: "bind", Source: "/etc/x", Destination: "/etc/x"}

	if got, ok := hostPathFromMounts([]container.MountPoint{other, vol}, "/data"); !ok || got != "/var/lib/docker/volumes/craftero_data/_data" {
		t.Fatalf("volume nomeado = %q %v", got, ok)
	}
	if got, ok := hostPathFromMounts([]container.MountPoint{bind}, "/srv/dados"); !ok || got != "/srv/craftero/dados" {
		t.Fatalf("subpasta de uma pasta montada = %q %v", got, ok)
	}
	if _, ok := hostPathFromMounts([]container.MountPoint{other}, "/data"); ok {
		t.Fatal("sem montagem do diretório de dados não há o que descobrir")
	}
}
