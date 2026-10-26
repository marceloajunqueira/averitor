package main

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/averitor/averitor/internal/connections"
)

func conn(domains ...string) *connections.Connection {
	raw, _ := json.Marshal(map[string]any{"allowedEmailDomains": domains})
	return &connections.Connection{Config: raw}
}

func TestDomainsComeFromTheCloudflareIntegrationWhenThereIsOneAndFromTheAppLoginOtherwise(t *testing.T) {
	ctx := context.Background()
	none := func(context.Context, string) *connections.Connection { return nil }
	with := func(c *connections.Connection) func(context.Context, string) *connections.Connection {
		return func(context.Context, string) *connections.Connection { return c }
	}
	cases := map[string]struct {
		access, login *connections.Connection
		want          []string
	}{
		"só o Cloudflare":                         {conn("acme.com"), nil, []string{"acme.com"}},
		"só o login dos apps (gateway)":           {nil, conn("filial.com"), []string{"filial.com"}},
		"os dois: manda o Cloudflare":             {conn("acme.com"), conn("filial.com"), []string{"acme.com"}},
		"Cloudflare sem domínios não usa o login": {conn(), conn("filial.com"), []string{}},
		"nenhum dos dois":                         {nil, nil, nil},
	}
	for name, c := range cases {
		access, login := none, none
		if c.access != nil {
			access = with(c.access)
		}
		if c.login != nil {
			login = with(c.login)
		}
		got, err := accessDomains(access, login)(ctx, "org")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) == 0 && len(c.want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s = %v, esperava %v", name, got, c.want)
		}
	}
}
