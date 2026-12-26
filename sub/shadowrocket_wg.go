package sub

import (
	"net/url"
	"strconv"

	"github.com/alireza0/s-ui/personalwg"
)

// Keep the operator's working tunnel intact. These options need verification
// on the receiving app and are never copied into the separate rules file.
func srExperimentalWarp(p map[string]any) bool {
	options, _ := p["amnezia-wg-option"].(map[string]any)
	return options["version"] != nil || p["refresh-server-ip-interval"] != nil
}

// Only a client-assigned external peer can supply an ordinary WG profile.
// A server-side endpoint or the panel's own key store is never inspected.
func (l *shadowrocketList) externalWireGuard(u *url.URL, source string) {
	port, _ := strconv.Atoi(u.Port())
	_, hasPassword := u.User.Password()
	if hasPassword || !srValidHost(u.Hostname()) || u.Path != "" || !srPort(port) {
		l.reject(source, "address")
		return
	}
	p, reason := personalwg.FromLink(u, port)
	if reason != "" {
		l.reject(source, reason)
		return
	}
	l.direct(p, source)
}
