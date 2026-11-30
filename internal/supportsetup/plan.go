package supportsetup

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/bropines/rdpanel/internal/auth"
	"github.com/bropines/rdpanel/internal/store"
)

// RevokeReason is stored on the tokens revoked for the retired user.
const RevokeReason = "central-support: técnico desligado"

// DeviceGroupRef is a device group named in the spec and found in the database.
type DeviceGroupRef struct {
	Name string // as written in the spec (used in rule names)
	ID   int64
}

// Plan is what Apply would do. Nothing in it is a secret.
type Plan struct {
	Spec Spec

	RoleID       int64
	RoleName     string
	DeviceGroups []DeviceGroupRef

	// GroupID is 0 when the group is still to be created.
	GroupID     int64
	CreateGroup bool

	CreateUsers []Technician
	KeepUsers   []string

	CreateRules []DeviceGroupRef
	KeepRules   []DeviceGroupRef
	// Priority given to every created rule.
	Priority int

	// RetiredID is 0 when the retired user does not exist.
	RetiredID      int64
	RetiredDisable bool

	// Errors are unmet preconditions; Apply refuses to run while any exists.
	Errors []string

	existing []*store.ConnectionACL
	techIDs  map[int64]bool
	lines    []string
}

// OK reports whether the plan has no unmet precondition.
func (p *Plan) OK() bool { return len(p.Errors) == 0 }

// Changes reports whether applying the plan writes anything.
func (p *Plan) Changes() bool {
	return p.CreateGroup || len(p.CreateUsers) > 0 || len(p.CreateRules) > 0 || p.RetiredID != 0
}

// NewUsernames lists the users Apply would create (they need passwords).
func (p *Plan) NewUsernames() []string {
	out := make([]string, 0, len(p.CreateUsers))
	for _, t := range p.CreateUsers {
		out = append(out, t.Username)
	}
	return out
}

// Lines is the human-readable plan (no secrets).
func (p *Plan) Lines() []string { return append([]string(nil), p.lines...) }

func (p *Plan) note(format string, args ...any) {
	p.lines = append(p.lines, fmt.Sprintf(format, args...))
}

func (p *Plan) fail(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	p.Errors = append(p.Errors, msg)
	p.lines = append(p.lines, "ERRO: "+msg)
}

// BuildPlan reads the current state through st and computes the plan. It
// never writes. Unmet preconditions go to Plan.Errors; only database
// failures and an invalid spec return an error.
func BuildPlan(ctx context.Context, st *store.Store, spec Spec) (*Plan, error) {
	if err := spec.validate(); err != nil {
		return nil, err
	}
	p := &Plan{Spec: spec, techIDs: map[int64]bool{}}

	// Control role: reused, never created or changed.
	roles, err := st.ControlRoles.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listar papéis de controle: %w", err)
	}
	var roleMatch []*store.ControlRole
	for _, r := range roles {
		if strings.EqualFold(strings.TrimSpace(r.Name), strings.TrimSpace(spec.RoleName)) {
			roleMatch = append(roleMatch, r)
		}
	}
	switch len(roleMatch) {
	case 0:
		p.fail("papel de controle %q não existe (esta ferramenta não cria papéis)", spec.RoleName)
	case 1:
		p.RoleID, p.RoleName = roleMatch[0].ID, roleMatch[0].Name
		p.note("papel de controle: %q (id %d), reutilizado sem alteração", p.RoleName, p.RoleID)
	default:
		p.fail("há %d papéis de controle chamados %q; ambíguo", len(roleMatch), spec.RoleName)
	}

	// Device groups: must exist.
	for _, name := range spec.DeviceGroups {
		g, err := st.DeviceGroups.GetByName(ctx, name)
		switch {
		case errors.Is(err, store.ErrNotFound):
			p.fail("grupo de dispositivos %q não existe", name)
		case err != nil:
			return nil, fmt.Errorf("ler grupo de dispositivos %q: %w", name, err)
		default:
			p.DeviceGroups = append(p.DeviceGroups, DeviceGroupRef{Name: name, ID: g.ID})
			p.note("grupo de dispositivos: %q (id %d)", g.Name, g.ID)
		}
	}

	// User group: created as self/no share links, or must already be so.
	g, err := st.UserGroups.GetByName(ctx, spec.GroupName)
	switch {
	case errors.Is(err, store.ErrNotFound):
		p.CreateGroup = true
		p.note("grupo de usuários %q: criar (visibilidade self, sem links públicos)", spec.GroupName)
	case err != nil:
		return nil, fmt.Errorf("ler grupo de usuários: %w", err)
	default:
		p.GroupID = g.ID
		var bad []string
		if g.Name != spec.GroupName {
			bad = append(bad, fmt.Sprintf("gravado como %q", g.Name))
		}
		if g.Visibility != store.VisibilitySelf {
			bad = append(bad, fmt.Sprintf("visibilidade %q (esperado self)", g.Visibility))
		}
		if g.CanShareLinks {
			bad = append(bad, "pode criar links públicos")
		}
		if len(bad) > 0 {
			p.fail("grupo de usuários %q (id %d) já existe e diverge: %s; não é alterado",
				spec.GroupName, g.ID, strings.Join(bad, ", "))
		} else {
			p.note("grupo de usuários %q: já existe (id %d), conforme", g.Name, g.ID)
		}
	}

	// Technicians: created when missing; existing ones must already match.
	for _, t := range spec.Technicians {
		u, err := st.Users.GetByUsername(ctx, t.Username)
		switch {
		case errors.Is(err, store.ErrNotFound):
			p.CreateUsers = append(p.CreateUsers, t)
			p.note("usuário %q: criar (papel user, grupo %q, senha aleatória só no arquivo de credenciais)",
				t.Username, spec.GroupName)
		case err != nil:
			return nil, fmt.Errorf("ler usuário %q: %w", t.Username, err)
		default:
			var bad []string
			if u.Username != t.Username {
				bad = append(bad, fmt.Sprintf("grafado como %q", u.Username))
			}
			if u.Role != store.RoleUser {
				bad = append(bad, fmt.Sprintf("papel %q", u.Role))
			}
			if u.Status != store.UserActive {
				bad = append(bad, fmt.Sprintf("status %q", u.Status))
			}
			if u.UserGroupID == nil || p.GroupID == 0 || *u.UserGroupID != p.GroupID {
				bad = append(bad, fmt.Sprintf("fora do grupo %q", spec.GroupName))
			}
			if len(bad) > 0 {
				p.fail("usuário %q (id %d) já existe e diverge: %s; não é alterado",
					t.Username, u.ID, strings.Join(bad, ", "))
				continue
			}
			p.techIDs[u.ID] = true
			p.KeepUsers = append(p.KeepUsers, t.Username)
			p.note("usuário %q: já existe (id %d), conforme; senha preservada", t.Username, u.ID)
		}
	}

	// Rules: only additions; every existing rule is kept as is.
	acls, err := st.ConnectionACLs.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listar regras de acesso: %w", err)
	}
	p.existing = acls
	dgIDs := map[int64]bool{}
	for _, dg := range p.DeviceGroups {
		dgIDs[dg.ID] = true
	}
	p.Priority = spec.MinPriority
	for _, a := range acls {
		if a.Action == store.ACLActionDeny && p.denyCouldMatch(a, dgIDs) && a.Priority >= p.Priority {
			p.Priority = a.Priority + 1
		}
	}
	for _, dg := range p.DeviceGroups {
		name := spec.RuleName(dg.Name)
		var same, clash []*store.ConnectionACL
		for _, a := range acls {
			if p.GroupID != 0 && a.Action == store.ACLActionAllow && a.UserID == nil && a.DeviceID == nil &&
				a.UserGroupID != nil && *a.UserGroupID == p.GroupID &&
				a.DeviceGroupID != nil && *a.DeviceGroupID == dg.ID {
				same = append(same, a)
			} else if strings.EqualFold(strings.TrimSpace(a.Name), name) {
				clash = append(clash, a)
			}
		}
		switch {
		case len(clash) > 0:
			p.fail("já existe regra %q (id %d) com outro alvo; não é alterada", name, clash[0].ID)
		case len(same) == 0:
			p.CreateRules = append(p.CreateRules, dg)
			p.note("regra %q: criar (allow, grupo %q → grupo de dispositivos %q, papel %q, prioridade %d)",
				name, spec.GroupName, dg.Name, p.RoleName, p.Priority)
		default:
			var keep *store.ConnectionACL
			for _, a := range same {
				if a.Enabled && a.ControlRoleID != nil && *a.ControlRoleID == p.RoleID {
					keep = a
					break
				}
			}
			if keep == nil {
				p.fail("já há regra do grupo %q para %q (id %d) desativada ou com outro papel; não é alterada",
					spec.GroupName, dg.Name, same[0].ID)
			} else {
				p.KeepRules = append(p.KeepRules, dg)
				p.note("regra para %q: já existe (id %d, prioridade %d), conforme", dg.Name, keep.ID, keep.Priority)
			}
		}
	}
	p.note("regras existentes: %d, nenhuma é alterada ou removida (deny com prioridade menor continuam valendo antes)", len(acls))

	// Retired user: exact username only.
	if spec.RetiredUsername != "" {
		u, err := st.Users.GetByUsername(ctx, spec.RetiredUsername)
		switch {
		case errors.Is(err, store.ErrNotFound):
			p.note("usuário a retirar %q: ausente, nada a fazer", spec.RetiredUsername)
		case err != nil:
			return nil, fmt.Errorf("ler usuário %q: %w", spec.RetiredUsername, err)
		case u.Username != spec.RetiredUsername:
			p.fail("usuário a retirar %q encontrado como %q; só o nome exato é retirado", spec.RetiredUsername, u.Username)
		case u.Role == store.RoleAdmin:
			p.fail("usuário a retirar %q (id %d) é administrador; não é desativado por esta ferramenta", u.Username, u.ID)
		default:
			p.RetiredID = u.ID
			p.RetiredDisable = u.Status != store.UserDisabled
			if p.RetiredDisable {
				p.note("usuário %q (id %d): desativar e revogar todos os tokens", u.Username, u.ID)
			} else {
				p.note("usuário %q (id %d): já desativado; revogar tokens ainda ativos", u.Username, u.ID)
			}
		}
	}
	if p.OK() && !p.Changes() {
		p.note("nenhuma alteração necessária")
	}
	return p, nil
}

// denyCouldMatch reports whether deny rule a could apply to a technician
// reaching one of the target device groups. It errs on the side of yes.
func (p *Plan) denyCouldMatch(a *store.ConnectionACL, dgIDs map[int64]bool) bool {
	user := (a.UserID == nil && a.UserGroupID == nil) ||
		(a.UserGroupID != nil && p.GroupID != 0 && *a.UserGroupID == p.GroupID) ||
		(a.UserID != nil && p.techIDs[*a.UserID])
	device := a.DeviceGroupID == nil || dgIDs[*a.DeviceGroupID] // device-specific rules count too
	return user && device
}

// Result is what Apply did. Nothing in it is a secret.
type Result struct {
	Plan    *Plan
	Revoked int64
	Lines   []string
}

func (r *Result) add(format string, args ...any) {
	r.Lines = append(r.Lines, fmt.Sprintf(format, args...))
}

type userHash struct{ hash, algo string }

// Apply re-plans and executes in a single transaction. passwords must hold
// one password per user to create (keyed by username); they are only
// hashed, never returned or logged. On any error nothing is written.
func Apply(ctx context.Context, st *store.Store, spec Spec, passwords map[string]string) (*Result, error) {
	pre, err := BuildPlan(ctx, st, spec)
	if err != nil {
		return nil, err
	}
	if !pre.OK() {
		return nil, fmt.Errorf("precondições não atendidas: %s", strings.Join(pre.Errors, "; "))
	}
	// Hash outside the transaction (argon2id is slow).
	hasher := auth.NewHasher()
	hashes := map[string]userHash{}
	for _, t := range pre.CreateUsers {
		pw := passwords[t.Username]
		if pw == "" {
			return nil, fmt.Errorf("sem senha preparada para o novo usuário %q", t.Username)
		}
		h, algo, err := hasher.Hash(pw)
		if err != nil {
			return nil, fmt.Errorf("gerar hash para %q: %w", t.Username, err)
		}
		hashes[t.Username] = userHash{hash: h, algo: string(algo)}
	}

	res := &Result{}
	err = st.Tx(ctx, func(tx *store.Store) error {
		p, err := BuildPlan(ctx, tx, spec)
		if err != nil {
			return err
		}
		if !p.OK() {
			return fmt.Errorf("precondições mudaram durante a aplicação: %s", strings.Join(p.Errors, "; "))
		}
		res.Plan = p
		return execute(ctx, tx, p, hashes, res)
	})
	if err != nil {
		return nil, err
	}
	if len(res.Lines) == 0 {
		res.add("nenhuma alteração necessária")
	}
	return res, nil
}

func execute(ctx context.Context, tx *store.Store, p *Plan, hashes map[string]userHash, res *Result) error {
	spec := p.Spec
	gid := p.GroupID
	if p.CreateGroup {
		g := &store.UserGroup{Name: spec.GroupName, Visibility: store.VisibilitySelf, Note: spec.GroupNote}
		if err := tx.UserGroups.Create(ctx, g); err != nil {
			return fmt.Errorf("criar grupo %q: %w", spec.GroupName, err)
		}
		gid = g.ID
		res.add("grupo de usuários %q criado (id %d, self, sem links públicos)", g.Name, g.ID)
	}

	now := tx.Now()
	for _, t := range p.CreateUsers {
		h, ok := hashes[t.Username]
		if !ok {
			return fmt.Errorf("usuário %q passou a faltar durante a aplicação e não tem senha preparada; rode de novo", t.Username)
		}
		groupID := gid
		changed := now
		u := &store.User{
			Username:          t.Username,
			DisplayName:       t.DisplayName,
			PasswordHash:      h.hash,
			PasswordAlgo:      h.algo,
			Role:              store.RoleUser,
			Status:            store.UserActive,
			UserGroupID:       &groupID,
			PasswordChangedAt: &changed,
		}
		if err := tx.Users.Create(ctx, u); err != nil {
			return fmt.Errorf("criar usuário %q: %w", t.Username, err)
		}
		res.add("usuário %q criado (id %d)", u.Username, u.ID)
	}

	for _, dg := range p.CreateRules {
		groupID, dgID, roleID := gid, dg.ID, p.RoleID
		a := &store.ConnectionACL{
			Name:          spec.RuleName(dg.Name),
			Note:          spec.RuleNote,
			UserGroupID:   &groupID,
			DeviceGroupID: &dgID,
			ControlRoleID: &roleID,
			Action:        store.ACLActionAllow,
			Priority:      p.Priority,
			Enabled:       true,
		}
		if err := tx.ConnectionACLs.Create(ctx, a); err != nil {
			return fmt.Errorf("criar regra %q: %w", a.Name, err)
		}
		res.add("regra %q criada (id %d, prioridade %d)", a.Name, a.ID, a.Priority)
	}

	if p.RetiredID != 0 {
		u, err := tx.Users.GetByUsername(ctx, spec.RetiredUsername)
		if err != nil {
			return fmt.Errorf("reler %q: %w", spec.RetiredUsername, err)
		}
		if u.ID != p.RetiredID {
			return fmt.Errorf("usuário %q mudou durante a aplicação", spec.RetiredUsername)
		}
		if u.Status != store.UserDisabled {
			u.Status = store.UserDisabled
			if err := tx.Users.Update(ctx, u); err != nil {
				return fmt.Errorf("desativar %q: %w", u.Username, err)
			}
			res.add("usuário %q desativado", u.Username)
		}
		n, err := tx.AuthTokens.RevokeForUser(ctx, u.ID, "", RevokeReason)
		if err != nil {
			return fmt.Errorf("revogar tokens de %q: %w", u.Username, err)
		}
		res.Revoked = n
		res.add("usuário %q: %d token(s) revogado(s)", u.Username, n)
	}

	return verifyRules(ctx, tx, p)
}

// verifyRules checks, inside the transaction, that every pre-existing rule
// is unchanged and that the new ones are not wildcards.
func verifyRules(ctx context.Context, tx *store.Store, p *Plan) error {
	after, err := tx.ConnectionACLs.List(ctx)
	if err != nil {
		return fmt.Errorf("conferir regras: %w", err)
	}
	if len(after) != len(p.existing)+len(p.CreateRules) {
		return fmt.Errorf("conferência: esperadas %d regras, há %d", len(p.existing)+len(p.CreateRules), len(after))
	}
	byID := map[int64]*store.ConnectionACL{}
	for _, a := range after {
		byID[a.ID] = a
	}
	old := map[int64]bool{}
	for _, a := range p.existing {
		old[a.ID] = true
		b := byID[a.ID]
		if b == nil || b.Name != a.Name || b.Action != a.Action || b.Priority != a.Priority || b.Enabled != a.Enabled ||
			!sameID(a.UserID, b.UserID) || !sameID(a.UserGroupID, b.UserGroupID) || !sameID(a.DeviceID, b.DeviceID) ||
			!sameID(a.DeviceGroupID, b.DeviceGroupID) || !sameID(a.ControlRoleID, b.ControlRoleID) {
			return fmt.Errorf("conferência: regra existente id %d foi alterada", a.ID)
		}
	}
	for _, a := range after {
		if !old[a.ID] && (a.UserGroupID == nil || a.DeviceGroupID == nil || a.UserID != nil || a.DeviceID != nil) {
			return fmt.Errorf("conferência: regra nova id %d não tem alvo exato", a.ID)
		}
	}
	return nil
}

func sameID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
