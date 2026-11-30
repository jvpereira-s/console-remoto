package adminapi

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/bropines/rdpanel/internal/store"
)

// supportEnv seeds three companies (device groups) with their computers and
// the user groups of their technicians.
type supportEnv struct {
	*renv
	cibox, medal, cross       *store.DeviceGroup
	techCibox, techCentral    *store.UserGroup
	devC1, devC2, devM1, devX1 *store.Device
}

func newSupportEnv(t *testing.T) *supportEnv {
	t.Helper()
	e := &supportEnv{renv: newREnv(t, true)}
	ctx := context.Background()
	e.cibox, e.medal, e.cross = &store.DeviceGroup{Name: "Cibox"}, &store.DeviceGroup{Name: "MEDAL"}, &store.DeviceGroup{Name: "Cross"}
	for _, g := range []*store.DeviceGroup{e.cibox, e.medal, e.cross} {
		if err := e.st.DeviceGroups.Create(ctx, g); err != nil {
			t.Fatal(err)
		}
	}
	e.techCibox, e.techCentral = &store.UserGroup{Name: "Técnicos Cibox"}, &store.UserGroup{Name: "Suporte central"}
	for _, g := range []*store.UserGroup{e.techCibox, e.techCentral} {
		if err := e.st.UserGroups.Create(ctx, g); err != nil {
			t.Fatal(err)
		}
	}
	inGroup := func(g *store.DeviceGroup, alias string) func(d *store.Device) {
		return func(d *store.Device) {
			d.DeviceGroupID, d.Alias, d.Note, d.LastSeenIP = &g.ID, alias, "secret note "+alias, "203.0.113.7"
		}
	}
	e.devC1 = e.device("111111111", inGroup(e.cibox, "Cibox Caixa 1"))
	e.devC2 = e.device("111111112", inGroup(e.cibox, "Cibox Caixa 2"))
	e.devM1 = e.device("222222221", inGroup(e.medal, "MEDAL Recepção"))
	e.devX1 = e.device("333333331", inGroup(e.cross, "Cross Balcão"))
	e.device("444444441", func(d *store.Device) { d.Alias = "Sem grupo" })
	e.presence.set(e.devC2.RustdeskID, e.clk.now())
	return e
}

// member logs in a user of user group g (nil: no group).
func (e *supportEnv) member(name string, g *store.UserGroup) (*client, *store.User) {
	e.t.Helper()
	u := &store.User{Username: name, Role: store.RoleUser}
	if g != nil {
		u.UserGroupID = &g.ID
	}
	h, algo, err := cheapHasher.Hash(name + " password")
	if err != nil {
		e.t.Fatal(err)
	}
	u.PasswordHash, u.PasswordAlgo = h, string(algo)
	if err := e.st.Users.Create(context.Background(), u); err != nil {
		e.t.Fatal(err)
	}
	c := e.client()
	if code, m := c.login(name, name+" password"); code != 200 {
		e.t.Fatalf("login %s: %d %v", name, code, m)
	}
	return c, u
}

func (e *supportEnv) rule(a *store.ConnectionACL) {
	e.t.Helper()
	a.Enabled = true
	if a.Name == "" {
		a.Name = fmt.Sprintf("rule-%d", a.Priority)
	}
	if err := e.st.ConnectionACLs.Create(context.Background(), a); err != nil {
		e.t.Fatal(err)
	}
}

// support calls GET /support/devices and returns the page.
func support(t *testing.T, c *client, query string) map[string]any {
	t.Helper()
	code, m, _ := c.do("GET", "/support/devices"+query, nil)
	if code != 200 {
		t.Fatalf("GET /support/devices%s: %d %v", query, code, m)
	}
	return m
}

func supportGroups(m map[string]any) []string {
	raw, _ := m["groups"].([]any)
	var out []string
	for _, g := range raw {
		gm := g.(map[string]any)
		out = append(out, fmt.Sprintf("%v:%d", gm["name"], num(gm["count"])))
	}
	return out
}

func TestSupportDevicesIsolation(t *testing.T) {
	e := newSupportEnv(t)
	// Cibox technicians: Cibox only.
	e.rule(&store.ConnectionACL{Name: "cibox", UserGroupID: &e.techCibox.ID, DeviceGroupID: &e.cibox.ID,
		Action: store.ACLActionAllow, Priority: 10})
	// Central support: the three companies.
	for i, g := range []*store.DeviceGroup{e.cibox, e.medal, e.cross} {
		e.rule(&store.ConnectionACL{Name: "central-" + g.Name, UserGroupID: &e.techCentral.ID, DeviceGroupID: &g.ID,
			Action: store.ACLActionAllow, Priority: 20 + i})
	}
	cibox, _ := e.member("tec-cibox", e.techCibox)
	central, _ := e.member("central", e.techCentral)
	norule, norUser := e.member("sem-regra", nil)
	owned := e.device("555555551", func(d *store.Device) { d.OwnerUserID, d.Alias = &norUser.ID, "Meu PC" })

	t.Run("cibox technician sees only Cibox", func(t *testing.T) {
		m := support(t, cibox, "")
		if got := ids(m, "rustdesk_id"); !slices.Equal(got, []string{e.devC2.RustdeskID, e.devC1.RustdeskID}) {
			t.Errorf("items = %v (online first, then name)", got)
		}
		if num(m["total"]) != 2 || num(m["ungrouped"]) != 0 {
			t.Errorf("total/ungrouped: %v %v", m["total"], m["ungrouped"])
		}
		if g := supportGroups(m); !slices.Equal(g, []string{"Cibox:2"}) {
			t.Errorf("groups = %v", g)
		}
	})

	t.Run("central sees the three companies", func(t *testing.T) {
		m := support(t, central, "")
		if num(m["total"]) != 4 {
			t.Errorf("total = %v", m["total"])
		}
		if g := supportGroups(m); !slices.Equal(g, []string{"Cibox:2", "Cross:1", "MEDAL:1"}) {
			t.Errorf("groups = %v", g)
		}
		for _, id := range ids(m, "rustdesk_id") {
			if id == "444444441" || id == owned.RustdeskID {
				t.Errorf("central sees %s outside its rules", id)
			}
		}
	})

	t.Run("technician without rules sees only owned devices", func(t *testing.T) {
		m := support(t, norule, "")
		if got := ids(m, "rustdesk_id"); !slices.Equal(got, []string{owned.RustdeskID}) || len(supportGroups(m)) != 0 ||
			num(m["ungrouped"]) != 1 {
			t.Errorf("items = %v groups = %v ungrouped = %v", got, supportGroups(m), m["ungrouped"])
		}
	})

	t.Run("explicit deny wins by priority", func(t *testing.T) {
		dan, danU := e.member("dan", e.techCibox)
		e.rule(&store.ConnectionACL{Name: "dan-no-c1", UserID: &danU.ID, DeviceID: &e.devC1.ID,
			Action: store.ACLActionDeny, Priority: 1})
		m := support(t, dan, "")
		if got := ids(m, "rustdesk_id"); !slices.Equal(got, []string{e.devC2.RustdeskID}) || num(m["total"]) != 1 {
			t.Errorf("items = %v total = %v", got, m["total"])
		}
		if g := supportGroups(m); !slices.Equal(g, []string{"Cibox:1"}) {
			t.Errorf("groups = %v", g)
		}
		// A deny rule also beats owner access.
		e.rule(&store.ConnectionACL{Name: "no-own", UserID: &norUser.ID, DeviceID: &owned.ID,
			Action: store.ACLActionDeny, Priority: 2})
		if m := support(t, norule, ""); num(m["total"]) != 0 || len(items(m)) != 0 || num(m["ungrouped"]) != 0 {
			t.Errorf("denied owner still lists: %v", m)
		}
	})

	t.Run("paging and filters apply after authorization", func(t *testing.T) {
		m := support(t, cibox, "?page_size=1&page=2")
		if got := ids(m, "rustdesk_id"); !slices.Equal(got, []string{e.devC1.RustdeskID}) || num(m["total"]) != 2 ||
			num(m["page"]) != 2 || num(m["page_size"]) != 1 {
			t.Errorf("page 2: %v %v", got, m)
		}
		if m := support(t, cibox, "?page=9"); len(items(m)) != 0 || num(m["total"]) != 2 {
			t.Errorf("page past the end: %v", m)
		}
		// Filtering by a forbidden group, ID or name reveals nothing.
		for _, q := range []string{fmt.Sprintf("?device_group=%d", e.medal.ID), "?q=" + e.devM1.RustdeskID, "?q=MEDAL",
			"?q=secret", "?q=203.0.113", "?device_group=none"} {
			m := support(t, cibox, q)
			if num(m["total"]) != 0 || len(items(m)) != 0 {
				t.Errorf("%s: %v", q, m)
			}
			if g := supportGroups(m); !slices.Equal(g, []string{"Cibox:2"}) {
				t.Errorf("%s groups = %v", q, g)
			}
		}
		if m := support(t, cibox, fmt.Sprintf("?device_group=%d", e.cibox.ID)); num(m["total"]) != 2 {
			t.Errorf("own group: %v", m)
		}
		if m := support(t, cibox, "?q=caixa%201"); !slices.Equal(ids(m, "rustdesk_id"), []string{e.devC1.RustdeskID}) {
			t.Errorf("name search: %v", m)
		}
		if m := support(t, cibox, "?q=1112"); !slices.Equal(ids(m, "rustdesk_id"), []string{e.devC2.RustdeskID}) {
			t.Errorf("id search: %v", m)
		}
		if m := support(t, cibox, "?online=true"); !slices.Equal(ids(m, "rustdesk_id"), []string{e.devC2.RustdeskID}) {
			t.Errorf("online: %v", m)
		}
		if m := support(t, cibox, "?online=false"); !slices.Equal(ids(m, "rustdesk_id"), []string{e.devC1.RustdeskID}) {
			t.Errorf("offline: %v", m)
		}
		for _, q := range []string{"?device_group=abc", "?online=maybe", "?page=0", "?page_size=100000"} {
			if code, m, _ := cibox.do("GET", "/support/devices"+q, nil); code != 400 {
				t.Errorf("%s: %d %v", q, code, m)
			}
		}
	})

	t.Run("minimal DTO", func(t *testing.T) {
		m := support(t, central, "?q=Caixa%201")
		it := items(m)
		if len(it) != 1 {
			t.Fatalf("items: %v", m)
		}
		var keys []string
		for k := range it[0] {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if !slices.Equal(keys, []string{"alias", "device_group", "hostname", "online", "rustdesk_id"}) {
			t.Errorf("keys = %v", keys)
		}
		g, _ := it[0]["device_group"].(map[string]any)
		if g["name"] != "Cibox" || num(g["id"]) != e.cibox.ID {
			t.Errorf("device_group = %v", it[0]["device_group"])
		}
		body := fmt.Sprint(support(t, central, ""))
		for _, leak := range []string{"secret note", "203.0.113", "owner", "note", "last_seen"} {
			if strings.Contains(body, leak) {
				t.Errorf("response leaks %q", leak)
			}
		}
	})

	t.Run("admin sees all", func(t *testing.T) {
		m := support(t, e.admin, "")
		if num(m["total"]) != 6 || num(m["ungrouped"]) != 2 {
			t.Errorf("admin total/ungrouped: %v %v", m["total"], m["ungrouped"])
		}
		if g := supportGroups(m); !slices.Equal(g, []string{"Cibox:2", "Cross:1", "MEDAL:1"}) {
			t.Errorf("groups = %v", g)
		}
	})

	t.Run("no new privileges", func(t *testing.T) {
		anon := e.client()
		if code, _, _ := anon.do("GET", "/support/devices", nil); code != 401 {
			t.Errorf("anonymous: %d", code)
		}
		// /devices keeps its meaning: users see only their own devices.
		if code, m, _ := central.do("GET", "/devices", nil); code != 200 || num(m["total"]) != 0 {
			t.Errorf("central /devices: %d %v", code, m)
		}
		for _, rt := range []struct{ method, path string }{
			{"POST", "/support/devices"}, {"PATCH", "/support/devices"}, {"DELETE", "/support/devices"},
			{"GET", fmt.Sprintf("/support/devices/%d", e.devC1.ID)},
		} {
			if code, _, _ := central.do(rt.method, rt.path, map[string]any{}); code < 400 {
				t.Errorf("%s %s: %d", rt.method, rt.path, code)
			}
		}
		for _, rt := range []struct{ method, path string }{
			{"DELETE", fmt.Sprintf("/devices/%d", e.devC1.ID)}, {"POST", fmt.Sprintf("/devices/%d/kick", e.devC1.ID)},
			{"POST", "/devices/bulk"}, {"GET", "/users"}, {"GET", "/acls"}, {"GET", "/device-groups"},
		} {
			if code, m, _ := central.do(rt.method, rt.path, map[string]any{}); code != 403 || errCode(m) != "forbidden" {
				t.Errorf("%s %s: %d %v", rt.method, rt.path, code, m)
			}
		}
		if code, _, _ := central.do("GET", fmt.Sprintf("/devices/%d", e.devC1.ID), nil); code == 200 {
			t.Errorf("central reads device detail of a device it does not own")
		}
		if code, _, _ := central.do("PATCH", fmt.Sprintf("/devices/%d", e.devC1.ID), map[string]any{"alias": "x"}); code < 400 {
			t.Errorf("central patches a device it does not own: %d", code)
		}
	})
}

// Without any enabled rule every connection is allowed, but the support list
// must not turn that into the global inventory.
func TestSupportDevicesNoRulesNotGlobal(t *testing.T) {
	e := newSupportEnv(t)
	tech, u := e.member("tec", e.techCibox)
	mine := e.device("666666661", func(d *store.Device) { d.OwnerUserID = &u.ID })
	if ok, _ := e.st.ConnectionACLs.HasEnabledRules(context.Background()); ok {
		t.Fatal("fixture has rules")
	}
	m := support(t, tech, "")
	if got := ids(m, "rustdesk_id"); !slices.Equal(got, []string{mine.RustdeskID}) || num(m["total"]) != 1 ||
		len(supportGroups(m)) != 0 {
		t.Errorf("no rules: %v", m)
	}
	// A disabled rule changes nothing.
	if err := e.st.ConnectionACLs.Create(context.Background(), &store.ConnectionACL{Name: "off",
		UserGroupID: &e.techCibox.ID, Action: store.ACLActionAllow}); err != nil {
		t.Fatal(err)
	}
	if m := support(t, tech, ""); num(m["total"]) != 1 {
		t.Errorf("disabled rule: %v", m)
	}
}

// The list reads every authorized device, past the store's 1000-row page cap.
func TestSupportDevicesNoTruncation(t *testing.T) {
	e := newSupportEnv(t)
	big := &store.DeviceGroup{Name: "Big"}
	if err := e.st.DeviceGroups.Create(context.Background(), big); err != nil {
		t.Fatal(err)
	}
	const n = 1105
	for i := range n {
		e.device(fmt.Sprintf("9%08d", i), func(d *store.Device) { d.DeviceGroupID = &big.ID })
	}
	e.rule(&store.ConnectionACL{UserGroupID: &e.techCentral.ID, DeviceGroupID: &big.ID, Action: store.ACLActionAllow,
		Priority: 5})
	c, _ := e.member("central", e.techCentral)
	m := support(t, c, "?page_size=100&page=12")
	if num(m["total"]) != n || len(items(m)) != n-1100 {
		t.Errorf("total = %v items = %d", m["total"], len(items(m)))
	}
	if g := supportGroups(m); !slices.Equal(g, []string{fmt.Sprintf("Big:%d", n)}) {
		t.Errorf("groups = %v", g)
	}
	last := ids(m, "rustdesk_id")
	if len(last) == 0 || last[len(last)-1] != fmt.Sprintf("9%08d", n-1) {
		t.Errorf("last page = %v", last)
	}
}
