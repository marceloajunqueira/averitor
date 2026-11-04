package coolify

import (
	"context"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/providers"
)

type fakeContainers struct {
	list   []providers.ContainerInfo
	stats  map[string][2]uint64
	failOn map[string]bool
	label  string
	err    error
}

func (f *fakeContainers) Containers(_ context.Context, label string) ([]providers.ContainerInfo, error) {
	f.label = label
	return f.list, f.err
}

func (f *fakeContainers) ContainerStats(_ context.Context, id string) (uint64, uint64, error) {
	if f.failOn[id] {
		return 0, 0, errors.New("sumiu")
	}
	s := f.stats[id]
	return s[0], s[1], nil
}

func adapter(f *fakeContainers) *Adapter { return &Adapter{containers: f} }

const uuid = "wk0ggcsc0o4ocw8gs8g4g4co"

func managed(name string, running bool, mounts ...providers.Mount) providers.ContainerInfo {
	return providers.ContainerInfo{ID: "id-" + name, Name: name, Running: running, Labels: map[string]string{"coolify.managed": "true"}, Mounts: mounts}
}

func vol(name, dest string) providers.Mount {
	return providers.Mount{Type: providers.MountVolume, Name: name, Destination: dest}
}

func TestMountsForADockerfileApp(t *testing.T) {
	f := &fakeContainers{list: []providers.ContainerInfo{
		managed(uuid+"-123456789", true, vol(uuid+"-data", "/app/data"), vol(uuid+"-uploads", "/app/uploads")),
		managed("outroapp-999-111", true, vol("outro", "/x")),
	}}
	got, err := adapter(f).Mounts(context.Background(), providers.RemoteApp{UUID: uuid})
	if err != nil {
		t.Fatal(err)
	}
	if f.label != "coolify.managed=true" {
		t.Errorf("rótulo consultado = %q", f.label)
	}
	if len(got) != 2 || got[0].Destination != "/app/data" || got[1].Destination != "/app/uploads" {
		t.Fatalf("mounts = %+v", got)
	}
}

func TestMountsForAComposeAppMergesContainersByDestination(t *testing.T) {
	shared := vol("shared", "/data")
	f := &fakeContainers{list: []providers.ContainerInfo{
		managed("web-"+uuid+"-111", true, shared, vol("web-cache", "/cache")),
		managed("db-"+uuid+"-111", true, shared, vol("db-data", "/var/lib/db")),
		{ID: "p", Name: "qualquer", Labels: map[string]string{"coolify.managed": "true", "com.docker.compose.project": uuid}, Mounts: []providers.Mount{vol("proj", "/proj")}},
		managed("db-outro-222", true, vol("nao", "/nao")),
	}}
	got, err := adapter(f).Mounts(context.Background(), providers.RemoteApp{UUID: uuid})
	if err != nil {
		t.Fatal(err)
	}
	var dests []string
	for _, m := range got {
		dests = append(dests, m.Destination)
	}
	want := []string{"/cache", "/data", "/proj", "/var/lib/db"}
	if len(dests) != len(want) {
		t.Fatalf("destinos = %v", dests)
	}
	for i := range want {
		if dests[i] != want[i] {
			t.Fatalf("destinos = %v, esperado %v", dests, want)
		}
	}
}

func TestMountsDiscardsSocketsPseudoFilesystemsAndReadOnly(t *testing.T) {
	f := &fakeContainers{list: []providers.ContainerInfo{managed(uuid+"-1", false,
		providers.Mount{Type: providers.MountBind, Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock"},
		providers.Mount{Type: providers.MountBind, Source: "/proc/x", Destination: "/p"},
		providers.Mount{Type: providers.MountBind, Source: "/run/user", Destination: "/r"},
		providers.Mount{Type: providers.MountBind, Source: "/data/coolify/app/config", Destination: "/cfg", ReadOnly: true},
		providers.Mount{Type: providers.MountBind, Source: "/data/coolify/app/uploads", Destination: "/uploads"},
		vol("v", "/data"),
	)}}
	got, err := adapter(f).Mounts(context.Background(), providers.RemoteApp{UUID: uuid})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Destination != "/data" || got[1].Destination != "/uploads" {
		t.Fatalf("mounts = %+v", got)
	}
}

func TestMountsWithAStoppedAppStillListsThem(t *testing.T) {
	f := &fakeContainers{list: []providers.ContainerInfo{managed(uuid+"-1", false, vol("v", "/data"))}}
	got, err := adapter(f).Mounts(context.Background(), providers.RemoteApp{UUID: uuid})
	if err != nil || len(got) != 1 {
		t.Fatalf("app parado: %+v, %v", got, err)
	}
}

func TestMountsAndUsageNotLocal(t *testing.T) {
	f := &fakeContainers{list: []providers.ContainerInfo{managed("outro-1", true, vol("v", "/x"))}}
	a := adapter(f)
	if _, err := a.Mounts(context.Background(), providers.RemoteApp{UUID: uuid}); !errors.Is(err, providers.ErrNotLocal) {
		t.Fatalf("Mounts = %v", err)
	}
	if st, _, _, err := a.Usage(context.Background(), providers.RemoteApp{UUID: uuid}); !errors.Is(err, providers.ErrNotLocal) || st != providers.UsageUnknown {
		t.Fatalf("Usage = %s, %v", st, err)
	}
	if _, err := a.Mounts(context.Background(), providers.RemoteApp{}); !errors.Is(err, providers.ErrNotLocal) {
		t.Fatalf("UUID vazio = %v", err)
	}
	if _, err := (&Adapter{}).Mounts(context.Background(), providers.RemoteApp{UUID: uuid}); err == nil || errors.Is(err, providers.ErrNotLocal) {
		t.Fatalf("sem Docker local deveria ser erro próprio: %v", err)
	}
	f.err = errors.New("docker fora do ar")
	if _, err := a.Mounts(context.Background(), providers.RemoteApp{UUID: uuid}); err == nil || errors.Is(err, providers.ErrNotLocal) {
		t.Fatalf("erro do Docker = %v", err)
	}
}

func TestUsageSumsRunningContainers(t *testing.T) {
	f := &fakeContainers{
		list: []providers.ContainerInfo{
			managed("web-"+uuid+"-1", true), managed("db-"+uuid+"-1", true), managed("job-"+uuid+"-1", false),
		},
		stats: map[string][2]uint64{"id-web-" + uuid + "-1": {100, 1000}, "id-db-" + uuid + "-1": {50, 500}},
	}
	st, mem, cpu, err := adapter(f).Usage(context.Background(), providers.RemoteApp{UUID: uuid})
	if err != nil || st != providers.UsageRunning || mem != 150 || cpu != 1500 {
		t.Fatalf("Usage = %s %d %d %v", st, mem, cpu, err)
	}
}

func TestUsageStoppedAndPartialFailures(t *testing.T) {
	a := adapter(&fakeContainers{list: []providers.ContainerInfo{managed(uuid+"-1", false)}})
	if st, mem, cpu, err := a.Usage(context.Background(), providers.RemoteApp{UUID: uuid}); err != nil || st != providers.UsageStopped || mem != 0 || cpu != 0 {
		t.Fatalf("parado = %s %d %d %v", st, mem, cpu, err)
	}
	f := &fakeContainers{
		list:   []providers.ContainerInfo{managed("a-"+uuid+"-1", true), managed("b-"+uuid+"-1", true)},
		stats:  map[string][2]uint64{"id-a-" + uuid + "-1": {10, 20}},
		failOn: map[string]bool{"id-b-" + uuid + "-1": true},
	}
	if st, mem, _, err := adapter(f).Usage(context.Background(), providers.RemoteApp{UUID: uuid}); err != nil || st != providers.UsageRunning || mem != 10 {
		t.Fatalf("um contêiner sumiu: %s %d %v", st, mem, err)
	}
	f.failOn["id-a-"+uuid+"-1"] = true
	if st, _, _, err := adapter(f).Usage(context.Background(), providers.RemoteApp{UUID: uuid}); err == nil || st != providers.UsageUnknown {
		t.Fatalf("nenhum lido = %s %v", st, err)
	}
}

func TestNewPassesTheContainerSource(t *testing.T) {
	f := &fakeContainers{}
	p, err := New(providers.Config{Name: "c", BaseURL: "https://coolify.example", Token: "t", Containers: f})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.(providers.VolumeSource); !ok {
		t.Fatal("o adaptador deveria implementar VolumeSource")
	}
	if _, ok := p.(providers.UsageSource); !ok {
		t.Fatal("o adaptador deveria implementar UsageSource")
	}
	if p.(*Adapter).containers != f {
		t.Fatal("ContainerSource não foi repassado")
	}
}
