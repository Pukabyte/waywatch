package api

import (
	"net/netip"

	"github.com/TaakoOfficial/waywatch/internal/auth"
)

// globalPerms are permissions whose routes act on every server at once, so
// a server scope cannot be enforced inside them: creating accounts (a
// scoped account could create an unscoped one), the audit log, backups
// (a copy of the whole database), privacy, retention and storage settings,
// and the status page. Routes that require one of these refuse accounts
// restricted to specific servers, whatever their role.
var globalPerms = map[auth.Permission]bool{
	auth.PermAccountsManage: true,
	auth.PermAuditView:      true,
	auth.PermSettingsManage: true,
}

func globalOnly(p auth.Permission) bool { return globalPerms[p] }

// limiterKey groups IPv6 clients by their /64 network for rate limiting: a
// single host usually controls a whole /64, so keying by full address would
// let it rotate addresses to escape per-client limits. Other keys (IPv4
// addresses, account or channel ids) are returned unchanged.
func limiterKey(key string) string {
	a, err := netip.ParseAddr(key)
	if err != nil || !a.Is6() || a.Is4In6() {
		return key
	}
	p, err := a.WithZone("").Prefix(64)
	if err != nil {
		return key
	}
	return p.String()
}
