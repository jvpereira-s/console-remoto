package adminapi

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	"github.com/bropines/rdpanel/internal/httpx"
	"github.com/bropines/rdpanel/internal/store"
)

// supportDeviceDTO is components.schemas.SupportDevice: the minimum a
// technician needs to pick a computer and connect (no IP, note, owner,
// passwords or audit data).
type supportDeviceDTO struct {
	RustdeskID  string       `json:"rustdesk_id"`
	Alias       string       `json:"alias"`
	Hostname    string       `json:"hostname"`
	DeviceGroup *groupRefDTO `json:"device_group"`
	Online      bool         `json:"online"`
}

// supportGroupDTO is components.schemas.SupportGroup: a device group with
// the number of devices of it the caller may reach.
type supportGroupDTO struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// supportPageDTO is components.schemas.SupportDevicePage.
type supportPageDTO struct {
	listPage[supportDeviceDTO]
	// Groups and Ungrouped describe every device the caller may reach,
	// whatever the q/online/device_group filters (the filter options).
	Groups    []supportGroupDTO `json:"groups"`
	Ungrouped int               `json:"ungrouped"`
}

// supportDevice is an authorized device with its presence resolved once.
type supportDevice struct {
	d      *store.Device
	online bool
}

func (s supportDevice) name() string {
	if s.d.Alias != "" {
		return s.d.Alias
	}
	return s.d.Hostname
}

// supportAllowed reports whether a support listing may show a device under
// decision dec: only an explicit allow rule or owner/shared-group access.
// ACLDecisionNoRules (no rule enabled at all) does not expose the global
// inventory here, even though such connections are allowed.
func supportAllowed(dec store.ACLDecision) bool {
	return dec == store.ACLDecisionAllow || dec == store.ACLDecisionOwner
}

// supportDevices lists every device the caller may connect to (admins: all),
// reading the whole table in batches through SearchEach (no 1000 cap) and
// deciding each device with the caller's rules, loaded once. Unauthorized
// devices never leave this function, so counts, groups and pages built from
// its result cannot reveal them.
func (a *resources) supportDevices(r *http.Request, user *store.User) ([]supportDevice, error) {
	ctx := r.Context()
	var uacl *store.UserACL
	if !user.IsAdmin() {
		if !user.IsActive() {
			return nil, nil
		}
		var err error
		if uacl, err = a.d.Store.ConnectionACLs.ForUser(ctx, user.ID); err != nil {
			return nil, err
		}
	}
	now := a.d.Store.Now()
	var out []supportDevice
	err := a.d.Store.Devices.SearchEach(ctx, store.DeviceSearch{Sort: "rustdesk_id"}, func(d *store.Device) error {
		if uacl != nil {
			if dec, _ := uacl.Decide(d); !supportAllowed(dec) {
				return nil
			}
		}
		online, _ := a.presenceOf(d, now)
		out = append(out, supportDevice{d: d, online: online})
		return nil
	})
	return out, err
}

// handleSupportDevices is GET /support/devices: the read-only "Attend
// computers" list of the devices the caller may connect to.
func (a *resources) handleSupportDevices(w http.ResponseWriter, r *http.Request) {
	q := newQuery(r)
	pg := q.paging()
	search := strings.ToLower(q.search())
	online := q.boolean("online")
	var (
		groupID   *int64
		groupNone bool
	)
	switch g := q.str("device_group"); g {
	case "":
	case "none":
		groupNone = true
	default:
		if id, ok := idParam(g); ok {
			groupID = &id
		} else {
			q.fail("device_group", "must be a device group id or none")
		}
	}
	if !q.ok(w) {
		return
	}
	all, err := a.supportDevices(r, CurrentUser(r.Context()))
	if err != nil {
		a.fail500(w, r, "support devices", err)
		return
	}

	// Filter options from the authorized set only.
	groups := map[int64]*supportGroupDTO{}
	ungrouped := 0
	for _, s := range all {
		if s.d.DeviceGroupID == nil {
			ungrouped++
			continue
		}
		g := groups[*s.d.DeviceGroupID]
		if g == nil {
			g = &supportGroupDTO{ID: *s.d.DeviceGroupID, Name: s.d.DeviceGroupName}
			groups[g.ID] = g
		}
		g.Count++
	}
	groupList := make([]supportGroupDTO, 0, len(groups))
	for _, g := range groups {
		groupList = append(groupList, *g)
	}
	slices.SortFunc(groupList, func(x, y supportGroupDTO) int {
		return cmp.Or(cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), cmp.Compare(x.ID, y.ID))
	})

	// Filters (ID or name only: note and OS user are not searchable here).
	matched := make([]supportDevice, 0, len(all))
	for _, s := range all {
		d := s.d
		switch {
		case online != nil && s.online != *online:
			continue
		case groupNone && d.DeviceGroupID != nil:
			continue
		case groupID != nil && (d.DeviceGroupID == nil || *d.DeviceGroupID != *groupID):
			continue
		case search != "" && !strings.Contains(strings.ToLower(d.RustdeskID), search) &&
			!strings.Contains(strings.ToLower(d.Alias), search) && !strings.Contains(strings.ToLower(d.Hostname), search):
			continue
		}
		matched = append(matched, s)
	}
	// Online first, then by name, RustDesk ID and row id (deterministic).
	slices.SortFunc(matched, func(x, y supportDevice) int {
		if x.online != y.online {
			if x.online {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(strings.ToLower(x.name()), strings.ToLower(y.name())),
			cmp.Compare(x.d.RustdeskID, y.d.RustdeskID), cmp.Compare(x.d.ID, y.d.ID))
	})

	total := len(matched)
	start := min(pg.offset(), total)
	end := min(start+pg.Size, total)
	page := make([]supportDeviceDTO, 0, end-start)
	for _, s := range matched[start:end] {
		o := supportDeviceDTO{RustdeskID: s.d.RustdeskID, Alias: s.d.Alias, Hostname: s.d.Hostname, Online: s.online}
		if s.d.DeviceGroupID != nil {
			o.DeviceGroup = &groupRefDTO{ID: *s.d.DeviceGroupID, Name: s.d.DeviceGroupName}
		}
		page = append(page, o)
	}
	httpx.WriteJSON(w, http.StatusOK, supportPageDTO{listPage: newListPage(page, total, pg), Groups: groupList,
		Ungrouped: ungrouped})
}
