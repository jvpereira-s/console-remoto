package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bropines/rdpanel/internal/db/dbtest"
	"github.com/bropines/rdpanel/internal/store"
)

func noEnv(string) (string, bool) { return "", false }

func TestRunDryRunApplyRerun(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "rdpanel.db")
	d := dbtest.OpenSQLite(t, dbPath)
	if _, err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	st := store.New(d)
	if err := st.Users.Create(ctx, &store.User{Username: "admin", Role: store.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"Cibox", "MEDAL", "Cross"} {
		if err := st.DeviceGroups.Create(ctx, &store.DeviceGroup{Name: n}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.ControlRoles.Create(ctx, &store.ControlRole{Name: "suporte"}); err != nil {
		t.Fatal(err)
	}

	call := func(args ...string) (int, string) {
		var out, errb bytes.Buffer
		code := run(ctx, args, &out, &errb, noEnv)
		return code, out.String() + errb.String()
	}

	code, out := call("--db", dbPath)
	if code != 0 || !strings.Contains(out, "simulação") {
		t.Fatalf("dry run: %d\n%s", code, out)
	}
	if _, err := st.UserGroups.GetByName(ctx, "Suporte Central"); err == nil {
		t.Fatal("dry run wrote")
	}

	if code, out = call("--db", dbPath, "--apply"); code != 2 {
		t.Fatalf("apply without credentials file: %d\n%s", code, out)
	}
	if _, err := st.UserGroups.GetByName(ctx, "Suporte Central"); err == nil {
		t.Fatal("apply without credentials wrote")
	}

	creds := filepath.Join(dir, "segredos", "tecnicos.txt")
	code, out = call("--db", dbPath, "--apply", "--credentials-file", creds)
	if code != 0 {
		t.Fatalf("apply: %d\n%s", code, out)
	}
	raw, err := os.ReadFile(creds)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if u, pw, ok := strings.Cut(line, "\t"); ok && !strings.HasPrefix(line, "#") {
			if strings.Contains(out, pw) {
				t.Fatalf("password of %s printed", u)
			}
		}
	}
	if _, err := st.Users.GetByUsername(ctx, "matheus"); err != nil {
		t.Fatal(err)
	}

	code, out = call("--db", dbPath, "--apply", "--credentials-file", creds)
	if code != 0 || !strings.Contains(out, "nenhuma alteração necessária") {
		t.Fatalf("re-run: %d\n%s", code, out)
	}
}

func TestRunMissingDB(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run(context.Background(), []string{"--db", filepath.Join(t.TempDir(), "nada.db")}, &out, &errb, noEnv); code != 1 {
		t.Fatalf("code %d", code)
	}
}
