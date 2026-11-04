package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/instancebackup"
	"github.com/averitor/averitor/internal/secrets"
)

const restoreUsage = `uso:
  averitor restore <arquivo.tar.gz.enc> [--data-dir <pasta>] [--force]

Restaura um backup do próprio Averitor (platform.db e os tenant.db) com o servidor parado. A SECRET_KEY precisa ser a mesma da instalação que
gerou o backup (variável SECRET_KEY). Sem --data-dir, usa DATA_DIR ou /data. Se já existem bancos na pasta, o comando recusa; com --force
cada banco atual é guardado como "<nome>.pre-restore-<data>", sem apagar nada. Os dados dos apps (workspaces) não fazem parte desse backup.`

// runRestore executa "averitor restore ...".
func runRestore(_ context.Context, args []string, out io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dataDir := fs.String("data-dir", "", "")
	force := fs.Bool("force", false, "")
	// aceita a ordem "arquivo --flag" e "--flag arquivo"
	var file string
	rest := args
	for len(rest) > 0 {
		if err := fs.Parse(rest); err != nil {
			return errors.New(restoreUsage)
		}
		rest = fs.Args()
		if len(rest) > 0 {
			if file != "" {
				return errors.New(restoreUsage)
			}
			file, rest = rest[0], rest[1:]
		}
	}
	if file == "" {
		return errors.New(restoreUsage)
	}
	if *dataDir == "" {
		if *dataDir = getenv("DATA_DIR"); *dataDir == "" {
			*dataDir = "/data"
		}
	}
	raw := getenv("SECRET_KEY")
	if raw == "" {
		return errors.New("defina a SECRET_KEY da instalação que gerou o backup")
	}
	master, err := config.DecodeKey(raw)
	if err != nil {
		return fmt.Errorf("SECRET_KEY: %w", err)
	}
	kr, err := secrets.NewKeyring(master)
	if err != nil {
		return err
	}
	man, err := instancebackup.Restore(file, *dataDir, kr.PlatformKey(), *force, time.Now())
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Backup de %s restaurado em %s (%d bancos, modo %s). Suba o Averitor para migrar e conferir.\n", man.CreatedAt, *dataDir, len(man.Files), man.Mode)
	return nil
}
