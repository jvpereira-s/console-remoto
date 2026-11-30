// Command central-support provisions the "Suporte Central" technicians in an
// RD Panel SQLite database (see docs/central-support.md). It is a dry run by
// default; --apply writes, in one transaction. Passwords of new users only go
// to --credentials-file; nothing secret is printed.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/bropines/rdpanel/internal/config"
	"github.com/bropines/rdpanel/internal/db"
	"github.com/bropines/rdpanel/internal/store"
	"github.com/bropines/rdpanel/internal/supportsetup"
)

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr, os.LookupEnv))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, env config.LookupFunc) int {
	fs := flag.NewFlagSet("central-support", flag.ContinueOnError)
	fs.SetOutput(stderr)
	apply := fs.Bool("apply", false, "grava as alterações (sem isso é só simulação)")
	credsPath := fs.String("credentials-file", "", "arquivo novo (0600, diretório 0700) para as senhas dos usuários criados; obrigatório com --apply quando há usuário novo")
	dbPath := fs.String("db", "", "caminho do banco SQLite (padrão: RDPANEL_* / configuração do painel)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "uso: central-support [--db CAMINHO] [--apply --credentials-file ARQUIVO]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return 2
	}

	path := *dbPath
	if path == "" {
		cfg, err := config.Load(env)
		if err != nil {
			fmt.Fprintf(stderr, "erro: configuração: %v\n", err)
			return 1
		}
		if cfg.DBType == "postgres" {
			fmt.Fprintln(stderr, "erro: esta ferramenta opera só com SQLite")
			return 1
		}
		path = cfg.DBPath
	}
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
		fmt.Fprintf(stderr, "erro: banco SQLite não encontrado em %q\n", path)
		return 1
	}
	d, err := db.Open(ctx, path, db.Options{})
	if err != nil {
		fmt.Fprintf(stderr, "erro: abrir banco: %v\n", err)
		return 1
	}
	defer func() { _ = d.Close() }()
	st := store.New(d)
	spec := supportsetup.DefaultSpec()

	fmt.Fprintf(stdout, "banco: %s\n", path)
	plan, err := supportsetup.BuildPlan(ctx, st, spec)
	if err != nil {
		fmt.Fprintf(stderr, "erro: %v\n", err)
		return 1
	}
	for _, l := range plan.Lines() {
		fmt.Fprintln(stdout, "  "+l)
	}
	if !plan.OK() {
		fmt.Fprintln(stderr, "erro: precondições não atendidas; nada foi alterado")
		return 1
	}
	newUsers := plan.NewUsernames()
	if !*apply {
		fmt.Fprintln(stdout, "simulação (dry-run): nada foi alterado.")
		if plan.Changes() {
			if len(newUsers) > 0 {
				fmt.Fprintln(stdout, "para aplicar: --apply --credentials-file /caminho/privado/arquivo")
			} else {
				fmt.Fprintln(stdout, "para aplicar: --apply")
			}
		}
		return 0
	}

	var passwords map[string]string
	if len(newUsers) > 0 {
		if *credsPath == "" {
			fmt.Fprintln(stderr, "erro: há usuário novo; --credentials-file é obrigatório com --apply. Nada foi alterado.")
			return 2
		}
		var created bool
		passwords, created, err = supportsetup.PrepareCredentials(*credsPath, newUsers, time.Now())
		if err != nil {
			fmt.Fprintf(stderr, "erro: credenciais: %v. Nada foi alterado.\n", err)
			return 1
		}
		if created {
			fmt.Fprintf(stdout, "senhas novas gravadas em %s (0600), antes de alterar o banco\n", *credsPath)
		} else {
			fmt.Fprintf(stdout, "senhas reutilizadas de %s (arquivo existente, não alterado)\n", *credsPath)
		}
	} else if *credsPath != "" {
		fmt.Fprintln(stdout, "nenhum usuário novo; arquivo de credenciais não usado")
	}

	res, err := supportsetup.Apply(ctx, st, spec, passwords)
	if err != nil {
		fmt.Fprintf(stderr, "erro: %v\nnada foi alterado (transação desfeita).", err)
		if len(passwords) > 0 {
			fmt.Fprintf(stderr, " As senhas continuam em %s; repita com o mesmo --credentials-file.", *credsPath)
		}
		fmt.Fprintln(stderr)
		return 1
	}
	fmt.Fprintln(stdout, "aplicado:")
	for _, l := range res.Lines {
		fmt.Fprintln(stdout, "  "+l)
	}
	if len(passwords) > 0 {
		fmt.Fprintf(stdout, "entregue as senhas de %s a cada técnico e apague o arquivo depois.\n", *credsPath)
	}
	return 0
}
