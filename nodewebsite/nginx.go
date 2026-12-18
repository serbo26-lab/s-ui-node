package nodewebsite

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

const ComingSoon = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Coming soon</title>
<style>html{color-scheme:light dark}body{margin:0;min-height:100vh;display:grid;place-items:center;font:18px system-ui,sans-serif;text-align:center}main{padding:2rem}h1{font-size:clamp(2rem,7vw,4rem);font-weight:500;letter-spacing:-.04em}p{opacity:.65}</style></head>
<body><main><h1>Coming soon</h1><p>Our website is on its way.</p></main></body></html>
`

// Render only interpolates validated domain/IP/port/path values. Filenames are
// fixed relative to the private nginx prefix, never administrator directives.
func Render(p Plan) (string, error) {
	return render(p, "")
}

func render(p Plan, challenge string) (string, error) {
	if err := p.Settings.Validate(); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("worker_processes 1;\ndaemon off;\nmaster_process on;\npid nginx.pid;\nerror_log stderr warn;\nevents { worker_connections 1024; }\nhttp {\naccess_log off;\nserver_tokens off;\nclient_body_temp_path body;\nproxy_temp_path proxy;\nfastcgi_temp_path fastcgi;\nuwsgi_temp_path uwsgi;\nscgi_temp_path scgi;\ndefault_type text/html;\nmap $http_upgrade $connection_upgrade { default upgrade; '' close; }\n")
	fmt.Fprintf(&b, "server { listen 127.0.0.1:%d; server_name %s; ", p.HTTP, p.Settings.Domain)
	if challenge != "" {
		// Native fallbacks also reach this listener. Never return the challenge
		// in a header, URL or page, even to a caller that knows it.
		fmt.Fprintf(&b, "if ($http_x_sui_generation = %q) { return 204; } ", challenge)
	}
	b.WriteString("location / { root html; try_files $uri /index.html; } }\n")
	fmt.Fprintf(&b, "server { listen 127.0.0.1:%d ssl http2; server_name %s;\n", p.HTTPS, p.Settings.Domain)
	writeTLS(&b)
	b.WriteString("location / { root html; try_files $uri /index.html; } }\n")
	for _, group := range p.Groups {
		writeSharedGroup(&b, p, group)
	}
	for _, site := range p.Sites {
		if site.Shared {
			continue
		}
		listen := net.JoinHostPort(site.Listen, strconv.Itoa(int(site.Port)))
		dual := ""
		if site.Listen == "::" {
			dual = " ipv6only=off"
		}
		http2 := ""
		if site.Mode == "http" || site.Mode == "grpc" {
			http2 = " http2"
		}
		fmt.Fprintf(&b, "server { listen %s ssl%s%s; server_name %s;\n", listen, dual, http2, p.Settings.Domain)
		writeTLS(&b, site)
		fmt.Fprintf(&b, "location ^~ %s {\n", site.Path)
		writeRootTransportGuard(&b, site)
		if site.Mode == "http" || site.Mode == "grpc" {
			fmt.Fprintf(&b, "grpc_pass grpc://127.0.0.1:%d;\ngrpc_set_header Host $host;\ngrpc_set_header X-Forwarded-For $remote_addr;\ngrpc_set_header X-Real-IP $remote_addr;\ngrpc_set_header Forwarded \"\";\ngrpc_read_timeout 1h;\ngrpc_send_timeout 1h;\n", site.Backend)
		} else {
			fmt.Fprintf(&b, "proxy_pass http://127.0.0.1:%d;\nproxy_http_version 1.1;\nproxy_set_header Host $host;\nproxy_set_header Upgrade $http_upgrade;\nproxy_set_header Connection $connection_upgrade;\nproxy_set_header X-Forwarded-For $remote_addr;\nproxy_set_header X-Real-IP $remote_addr;\nproxy_set_header Forwarded \"\";\nproxy_buffering off;\nproxy_request_buffering off;\nproxy_read_timeout 1h;\nproxy_send_timeout 1h;\n", site.Backend)
		}
		b.WriteString("}\n")
		writeWebsiteLocation(&b, site)
		b.WriteString("}\n")
	}
	b.WriteString("}\n")
	return b.String(), nil
}

func writeSharedGroup(b *strings.Builder, plan Plan, group Group) {
	listen := net.JoinHostPort(group.Listen, strconv.Itoa(int(group.Port)))
	flags := ""
	if group.TLS {
		flags += " ssl"
	}
	if group.HTTP2 {
		flags += " http2"
	}
	if group.Proxy {
		flags += " proxy_protocol"
	}
	if group.Listen == "::" {
		flags += " ipv6only=off"
	}
	fmt.Fprintf(b, "server { listen %s%s; server_name %s;\n", listen, flags, plan.Settings.Domain)
	if group.TLS {
		writeTLS(b)
	}
	address := "$remote_addr"
	if group.Proxy {
		address = "$proxy_protocol_addr"
	}
	for _, index := range group.Sites {
		writeSharedRoute(b, plan.Sites[index], address)
	}
	b.WriteString("location @website { root html; try_files /index.html =404; }\nlocation / { root html; try_files $uri /index.html; }\n}\n")
}

func writeSharedRoute(b *strings.Builder, site Site, address string) {
	fmt.Fprintf(b, "location ^~ %s {\nerror_page 418 = @website;\n", site.Path)
	if site.Mode == "http" || site.Mode == "grpc" {
		fmt.Fprintf(b, "if ($request_method != %s) { return 418; }\ngrpc_pass grpc://127.0.0.1:%d;\ngrpc_set_header Host $host;\ngrpc_set_header X-Forwarded-For %s;\ngrpc_set_header X-Real-IP %s;\ngrpc_set_header Forwarded \"\";\ngrpc_read_timeout 1h;\ngrpc_send_timeout 1h;\n", site.Method, site.Backend, address, address)
	} else {
		fmt.Fprintf(b, "if ($http_upgrade = \"\") { return 418; }\nproxy_pass http://127.0.0.1:%d;\nproxy_http_version 1.1;\nproxy_set_header Host $host;\nproxy_set_header Upgrade $http_upgrade;\nproxy_set_header Connection $connection_upgrade;\nproxy_set_header X-Forwarded-For %s;\nproxy_set_header X-Real-IP %s;\nproxy_set_header Forwarded \"\";\nproxy_buffering off;\nproxy_request_buffering off;\nproxy_read_timeout 1h;\nproxy_send_timeout 1h;\n", site.Backend, address, address)
	}
	b.WriteString("}\n")
}

func writeRootTransportGuard(b *strings.Builder, site Site) {
	if site.Path != "/" {
		return
	}
	b.WriteString("error_page 418 = @website;\n")
	if site.Mode == "http" || site.Mode == "grpc" {
		fmt.Fprintf(b, "if ($request_method != %s) { return 418; }\n", site.Method)
	} else {
		b.WriteString("if ($http_upgrade = \"\") { return 418; }\n")
	}
}

func writeWebsiteLocation(b *strings.Builder, site Site) {
	location := "/"
	files := "$uri /index.html"
	if site.Path == "/" {
		location = "@website"
		files = "/index.html =404"
	}
	fmt.Fprintf(b, "location %s { root html; try_files %s; }\n", location, files)
}

func writeTLS(b *strings.Builder, sites ...Site) {
	versions := "TLSv1.2 TLSv1.3"
	if len(sites) > 0 && sites[0].TLS12 != sites[0].TLS13 {
		if sites[0].TLS13 {
			versions = "TLSv1.3"
		} else {
			versions = "TLSv1.2"
		}
	}
	fmt.Fprintf(b, "ssl_certificate cert.pem;\nssl_certificate_key key.pem;\nssl_protocols %s;\nssl_session_cache shared:node_website:1m;\nssl_session_tickets off;\n", versions)
}
