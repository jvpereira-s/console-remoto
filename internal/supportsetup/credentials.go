package supportsetup

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const credentialsHeader = "# RD Panel — credenciais do Suporte Central (central-support)\n"

// PrepareCredentials returns one password per username, backed by the file
// at path. It runs before the database transaction so a password is never
// stored in the database without also being on disk.
//
//   - path missing: random passwords are generated and written to a new file
//     (exclusive create, 0600, parent directory 0700); created is true.
//   - path present: it is never modified. Its passwords are reused when it
//     covers every username (re-run after a failed apply); otherwise it fails.
func PrepareCredentials(path string, usernames []string, now time.Time) (passwords map[string]string, created bool, err error) {
	if strings.TrimSpace(path) == "" {
		return nil, false, errors.New("--credentials-file vazio")
	}
	path = filepath.Clean(path)
	if err := ensurePrivateDir(filepath.Dir(path)); err != nil {
		return nil, false, err
	}

	fi, err := os.Lstat(path)
	switch {
	case err == nil:
		all, err := readCredentials(path, fi)
		if err != nil {
			return nil, false, err
		}
		out := map[string]string{}
		var missing []string
		for _, u := range usernames {
			if pw, ok := all[u]; ok {
				out[u] = pw
			} else {
				missing = append(missing, u)
			}
		}
		if len(missing) > 0 {
			return nil, false, fmt.Errorf("o arquivo %s já existe e não tem senha para %s; ele não foi alterado — "+
				"use outro --credentials-file", path, strings.Join(missing, ", "))
		}
		return out, false, nil
	case !errors.Is(err, fs.ErrNotExist):
		return nil, false, fmt.Errorf("verificar %s: %w", path, err)
	}

	out := map[string]string{}
	var b strings.Builder
	b.WriteString(credentialsHeader)
	fmt.Fprintf(&b, "# gerado em %s; entregue cada senha ao técnico e apague este arquivo depois.\n",
		now.UTC().Format(time.RFC3339))
	b.WriteString("# usuario<TAB>senha\n")
	for _, u := range usernames {
		pw := rand.Text() // 26 base32 chars, 130 bits
		out[u] = pw
		fmt.Fprintf(&b, "%s\t%s\n", u, pw)
	}
	if err := writeExclusive(path, []byte(b.String())); err != nil {
		return nil, false, err
	}
	return out, true, nil
}

func ensurePrivateDir(dir string) error {
	fi, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("criar diretório %s: %w", dir, err)
		}
		fi, err = os.Stat(dir)
	}
	if err != nil {
		return fmt.Errorf("verificar diretório %s: %w", dir, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s não é um diretório", dir)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("o diretório %s tem permissão %#o; use um diretório só do dono (chmod 700)", dir, fi.Mode().Perm())
	}
	return nil
}

func readCredentials(path string, fi fs.FileInfo) (map[string]string, error) {
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s existe e não é um arquivo comum; recusado", path)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s tem permissão %#o; esperado 0600 (chmod 600)", path, fi.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("ler %s: %w", path, err)
	}
	out := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		user, pw, ok := strings.Cut(line, "\t")
		if !ok || user == "" || pw == "" || strings.Contains(pw, "\t") {
			return nil, fmt.Errorf("%s: linha %d mal formada (esperado usuario<TAB>senha)", path, n)
		}
		if _, dup := out[user]; dup {
			return nil, fmt.Errorf("%s: usuário %q repetido", path, user)
		}
		out[user] = pw
	}
	return out, sc.Err()
}

func writeExclusive(path string, data []byte) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("criar %s: %w", path, err)
	}
	done := false
	defer func() {
		if !done {
			_ = f.Close()
			_ = os.Remove(path)
		}
	}()
	if err := f.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		return fmt.Errorf("chmod %s: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("gravar %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sincronizar %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("fechar %s: %w", path, err)
	}
	done = true
	if d, err := os.Open(filepath.Dir(path)); err == nil { // best effort: persist the directory entry
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
