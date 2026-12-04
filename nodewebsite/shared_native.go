package nodewebsite

import (
	"fmt"
	"net/netip"

	"github.com/alireza0/s-ui/core/ingressproxy"
)

func (p *Plan) sharedNative(config map[string]any, chain sharedChain, allocate PortAllocator) error {
	stages := chain.realities
	if chain.shadow != nil {
		stages = append([]map[string]any{chain.shadow}, stages...)
	}
	if len(stages) == 0 && chain.trojan == nil {
		p.Groups = append(p.Groups, Group{Listen: "::", Port: p.Settings.PublicPort, TLS: true, HTTP2: true, Sites: p.groupSites()})
		return nil
	}
	terminal, err := p.sharedTerminal(config, chain.trojan, len(stages) > 0, allocate)
	if err != nil {
		return err
	}
	for index := len(stages) - 1; index >= 0; index-- {
		in := stages[index]
		tag, _ := in["tag"].(string)
		port := p.Settings.PublicPort
		if index != 0 {
			port, err = allocate("website-native/" + tag)
			if err != nil {
				return err
			}
		}
		in["listen"], in["listen_port"] = "::", port
		origin := ingressproxy.Origin{Tag: tag, Handshake: []netip.AddrPort{loopback(terminal)}}
		if index != 0 {
			in["listen"] = "127.0.0.1"
			origin.Ingress = loopback(port)
		}
		p.configureNativeStage(config, in, terminal)
		p.Origins = append(p.Origins, origin)
		terminal = port
	}
	return nil
}

func (p *Plan) sharedTerminal(config map[string]any, trojan map[string]any, private bool, allocate PortAllocator) (uint16, error) {
	if trojan != nil {
		return p.sharedTrojan(config, trojan, private, allocate)
	}
	port, err := allocate("website-shared-tls")
	if err != nil {
		return 0, err
	}
	p.Groups = append(p.Groups, Group{Listen: "127.0.0.1", Port: port, TLS: true, HTTP2: true, Proxy: true, Sites: p.groupSites()})
	return port, nil
}

func (p *Plan) configureNativeStage(config map[string]any, in map[string]any, port uint16) {
	tag, _ := in["tag"].(string)
	outboundTag := "website-handshake/" + tag
	p.addProxyOutbound(config, outboundTag, port)
	handshake := target(port)
	handshake["detour"] = outboundTag
	if in["type"] == "shadowtls" {
		in["handshake"] = handshake
		delete(in, "handshake_for_server_name")
		in["wildcard_sni"] = "off"
		return
	}
	tls := in["tls"].(map[string]any)
	tls["server_name"] = p.Settings.Domain
	transport, _ := in["transport"].(map[string]any)
	if transport["type"] == "http" || transport["type"] == "grpc" {
		tls["alpn"] = []string{"h2"}
	} else {
		tls["alpn"] = []string{"h2", "http/1.1"}
	}
	tls["reality"].(map[string]any)["handshake"] = handshake
}

func (p *Plan) sharedTrojan(config map[string]any, in map[string]any, private bool, allocate PortAllocator) (uint16, error) {
	h1, err := allocate("website-shared-http1")
	if err != nil {
		return 0, err
	}
	h2, err := allocate("website-shared-http2")
	if err != nil {
		return 0, err
	}
	sites := p.groupSites()
	p.Groups = append(p.Groups, Group{Listen: "127.0.0.1", Port: h1, Proxy: true, Sites: sites}, Group{Listen: "127.0.0.1", Port: h2, HTTP2: true, Proxy: true, Sites: sites})
	tag, _ := in["tag"].(string)
	origin := ingressproxy.Origin{Tag: tag, Fallback: []netip.AddrPort{loopback(h1), loopback(h2)}}
	port := p.Settings.PublicPort
	if private {
		port, err = allocate("website-shared-trojan")
		if err != nil {
			return 0, err
		}
		in["listen"], in["listen_port"] = "127.0.0.1", port
		origin.Ingress = loopback(port)
	}
	p.Origins = append(p.Origins, origin)
	tls := in["tls"].(map[string]any)
	tls["server_name"], tls["alpn"] = p.Settings.Domain, []string{"h2", "http/1.1"}
	in["fallback"] = target(h1)
	in["fallback_for_alpn"] = map[string]any{"h2": target(h2), "http/1.1": target(h1)}
	for _, targetPort := range []uint16{h1, h2} {
		p.addFallbackRoute(config, tag, targetPort)
	}
	return port, nil
}

func (p *Plan) addFallbackRoute(config map[string]any, tag string, port uint16) {
	outboundTag := fmt.Sprintf("website-fallback/%s/%d", tag, port)
	p.addProxyOutbound(config, outboundTag, port)
	route, _ := config["route"].(map[string]any)
	if route == nil {
		route = map[string]any{}
	}
	rules, _ := route["rules"].([]any)
	rule := map[string]any{"inbound": []string{tag}, "ip_cidr": []string{"127.0.0.1/32"}, "port": []uint16{port}, "action": "route", "outbound": outboundTag}
	route["rules"] = append([]any{rule}, rules...)
	config["route"] = route
}

// Only an authenticated native adapter can issue a source ticket for these
// explicit detours. Ordinary routing metadata cannot claim a private ingress.
func (p *Plan) recordDetourOrigins(inbounds []any) {
	managed := map[string]int{}
	var queue []string
	for index, origin := range p.Origins {
		managed[origin.Tag] = index
		queue = append(queue, origin.Tag)
	}
	parents := map[string][]ingressproxy.Origin{}
	for _, item := range inbounds {
		in, _ := item.(map[string]any)
		if in["type"] != "vless" && in["type"] != "shadowtls" {
			continue
		}
		detour, _ := in["detour"].(string)
		tag, _ := in["tag"].(string)
		if detour != "" && tag != "" {
			parents[detour] = append(parents[detour], ingressproxy.Origin{Tag: tag, Detour: detour})
		}
	}
	for head := 0; head < len(queue); head++ {
		for _, parent := range parents[queue[head]] {
			if index, exists := managed[parent.Tag]; exists {
				p.Origins[index].Detour = parent.Detour
				continue
			}
			managed[parent.Tag] = len(p.Origins)
			p.Origins = append(p.Origins, parent)
			queue = append(queue, parent.Tag)
		}
	}
}
