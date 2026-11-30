// Package supportsetup provisions the "Suporte Central" technicians: one
// shared user group, its members and allow rules to the customer device
// groups, and retires a former technician. It works through internal/store
// (no ad-hoc SQL), computes a full plan before writing and applies it in one
// transaction. See docs/central-support.md.
package supportsetup

import (
	"fmt"
	"strings"

	"github.com/bropines/rdpanel/internal/store"
)

// Technician is a support account to provision.
type Technician struct {
	Username    string
	DisplayName string
}

// Spec is the desired state. DefaultSpec is what the cmd applies; tests may
// build their own.
type Spec struct {
	// GroupName is the user group shared by every technician.
	GroupName string
	// GroupNote is used only when the group is created.
	GroupNote string
	// RoleName is the existing control role reused by the new rules
	// (matched case-insensitively; it is never created or changed).
	RoleName string
	// DeviceGroups are the existing device groups the technicians may reach.
	DeviceGroups []string
	// Technicians are created when missing (role user, in GroupName).
	Technicians []Technician
	// RetiredUsername, when set and present, is disabled and has every
	// token revoked. Nothing else of that user is touched.
	RetiredUsername string
	// MinPriority is the lowest priority given to new rules; the actual one
	// is also placed after every existing deny rule that could match.
	MinPriority int
	// RuleNote is stored on created rules.
	RuleNote string
}

// DefaultSpec is the provisioning agreed for Cibox, MEDAL and Cross.
func DefaultSpec() Spec {
	return Spec{
		GroupName:    "Suporte Central",
		GroupNote:    "Técnicos que atendem Cibox, MEDAL e Cross (criado por central-support).",
		RoleName:     "suporte",
		DeviceGroups: []string{"Cibox", "MEDAL", "Cross"},
		Technicians: []Technician{
			{Username: "amaury", DisplayName: "Amaury"},
			{Username: "lucas", DisplayName: "Lucas"},
			{Username: "jair", DisplayName: "Jair"},
			{Username: "matheus", DisplayName: "Matheus"},
		},
		RetiredUsername: "david",
		MinPriority:     130,
		RuleNote:        "Suporte Central (criado por central-support).",
	}
}

// RuleName is the name given to the allow rule for device group dg.
func (s Spec) RuleName(dg string) string { return s.GroupName + " → " + dg }

// validate rejects a malformed spec before touching the database.
func (s Spec) validate() error {
	var errs []string
	if strings.TrimSpace(s.GroupName) == "" {
		errs = append(errs, "nome do grupo vazio")
	}
	if strings.TrimSpace(s.RoleName) == "" {
		errs = append(errs, "nome do papel vazio")
	}
	if len(s.DeviceGroups) == 0 {
		errs = append(errs, "nenhum grupo de dispositivos")
	}
	seenDG := map[string]bool{}
	for _, dg := range s.DeviceGroups {
		k := strings.ToLower(strings.TrimSpace(dg))
		if k == "" || seenDG[k] {
			errs = append(errs, fmt.Sprintf("grupo de dispositivos inválido ou repetido: %q", dg))
		}
		seenDG[k] = true
		if n := len(s.RuleName(dg)); n > 128 {
			errs = append(errs, fmt.Sprintf("nome de regra longo demais para %q", dg))
		}
	}
	seen := map[string]bool{}
	for _, t := range s.Technicians {
		k := strings.ToLower(t.Username)
		if !store.ValidUsername(t.Username) || seen[k] {
			errs = append(errs, fmt.Sprintf("usuário técnico inválido ou repetido: %q", t.Username))
		}
		seen[k] = true
	}
	if s.RetiredUsername != "" {
		if !store.ValidUsername(s.RetiredUsername) {
			errs = append(errs, fmt.Sprintf("usuário a retirar inválido: %q", s.RetiredUsername))
		}
		if seen[strings.ToLower(s.RetiredUsername)] {
			errs = append(errs, fmt.Sprintf("%q está ao mesmo tempo na lista de técnicos e a retirar", s.RetiredUsername))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("especificação inválida: %s", strings.Join(errs, "; "))
	}
	return nil
}
