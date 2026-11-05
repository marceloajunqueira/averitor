package offsite

import (
	"context"
	"strings"
	"testing"
)

func TestTmpSameAppBothSections(t *testing.T) {
	ctx := context.Background()
	f := newFakeDrive(t)
	base := f.drive(t, oauthCreds, "pasta-compartilhada")
	legacy := base
	// legado: pasta do app na raiz
	if err := legacy.Put(WithLabel(ctx, "Orc"), "app1", bkName, 1, strings.NewReader("w")); err != nil {
		t.Fatal(err)
	}
	apps := Section(base, SectionApps)
	ws := Section(base, SectionWorkspaces)
	if err := apps.Put(WithLabel(ctx, "Orc"), "app1", "20261104T030000Z-auto.avpub", 1, strings.NewReader("p")); err != nil {
		t.Fatal(err)
	}
	res, err := MigrateLayout(ctx, legacy, ws)
	t.Log(res, err)
	byID := map[string]*fakeFile{}
	for _, fl := range f.files {
		byID[fl.ID] = fl
	}
	for _, fl := range f.files {
		p := ""
		if x := byID[fl.Parent]; x != nil {
			p = x.Name
		}
		t.Logf("%s id=%s pai=%s(%s) props=%v", fl.Name, fl.ID, p, fl.Parent, fl.Props)
	}
}
