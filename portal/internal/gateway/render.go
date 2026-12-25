package gateway

import (
	"fmt"
	"strings"
)

// cookiePasses is the number of chained cookie maps in a vhost (see Render).
const cookiePasses = 8

// Render writes the nginx configuration of a service (d.Certificate must be a path).
func Render(d Service, def Defaults, e Env) (string, error) {
	if err := d.Validate(); err != nil {
		return "", err
	}
	cidrs, all := d.Allowed(e)
	rate := orInt(d.RateLimit, orInt(def.RateLimit, 30))
	conns := orInt(d.MaxConns, orInt(def.MaxConns, 40))
	to := orInt(d.TimeoutSec, orInt(def.TimeoutSec, 3600))
	up := orStr(d.MaxUpload, orStr(def.MaxUpload, "512m"))
	portal := orInt(d.PortalPort, 5001)
	key := strings.TrimSuffix(d.Certificate, "fullchain.pem") + "privkey.pem"
	if !strings.HasSuffix(d.Certificate, "fullchain.pem") {
		key = strings.TrimSuffix(d.Certificate, ".pem") + ".key"
	}
	id := strings.ReplaceAll(d.ID, "-", "_")
	logDir := orStr(e.LogDir, "/var/log/nginx")
	var b strings.Builder
	w := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	w("# Written by the nasportal app gateway (%s %s). Do not edit: the next run overwrites this file.", d.Kind, d.ID)
	w("map $http_upgrade $gw_conn_%s { default upgrade; '' close; }", id)
	// The portal cookies (session, trusted device, with and without __Host-) must
	// never reach the backend (host-wide, replayable). One map removes one cookie,
	// so the maps are chained (cookiePasses cookies per request).
	in := "$http_cookie"
	for i := 1; i <= cookiePasses; i++ {
		out := fmt.Sprintf("$gw_ck%d_%s", i, id)
		if i == cookiePasses {
			out = "$gw_cookie_" + id
		}
		w("map %s %s {", in, out)
		w("    default %s;", in)
		w(`    "~^(?<gw_a>.*?);\s*(?:__Host-)?nasportal_(?:sid|app|device|geraet)(?:_[a-z0-9-]+)?=[^;]*;\s*(?<gw_b>.*)$" "$gw_a; $gw_b";`)
		w(`    "~^(?<gw_a>.*?);\s*(?:__Host-)?nasportal_(?:sid|app|device|geraet)(?:_[a-z0-9-]+)?=[^;]*$" "$gw_a";`)
		w(`    "~^(?:__Host-)?nasportal_(?:sid|app|device|geraet)(?:_[a-z0-9-]+)?=[^;]*;\s*(?<gw_b>.*)$" "$gw_b";`)
		w(`    "~^(?:__Host-)?nasportal_(?:sid|app|device|geraet)(?:_[a-z0-9-]+)?=[^;]*$" "";`)
		w("}")
		in = out
	}
	w("limit_req_zone $binary_remote_addr zone=gw_rate_%s:2m rate=%dr/s;", id, rate)
	w("limit_conn_zone $binary_remote_addr zone=gw_conn_%s:2m;", id)
	w("server {")
	listen, ext := fmt.Sprintf("%d", d.Port), fmt.Sprintf("$host:%d", d.Port)
	if d.Mode == "host" {
		listen, ext = "443", "$host"
	}
	w("    listen %s ssl;", listen)
	w("    listen [::]:%s ssl;", listen)
	if d.Mode == "host" {
		w("    server_name %s;", strings.Join(append([]string{d.Host}, d.Aliases...), " "))
	} else {
		w("    server_name _;")
	}
	w("    ssl_certificate     %s;", d.Certificate)
	w("    ssl_certificate_key %s;", key)
	w("    error_page 497 =301 https://%s$request_uri;", ext)
	w("    access_log %s/gateway-%s.log;", logDir, d.ID)
	w("    client_max_body_size %s;", up)
	if !all {
		for _, c := range cidrs {
			w("    allow %s;", c)
		}
		w("    deny all;")
	}
	w("    limit_req zone=gw_rate_%s burst=%d nodelay;", id, rate*4)
	w("    limit_req_status 429;")
	w("    limit_conn gw_conn_%s %d;", id, conns)
	w("    error_page 403 =403 /_gw/403.html;")
	w("    error_page 429 =429 /_gw/429.html;")
	w("    error_page 502 =503 /_gw/502.html;")
	w("    error_page 503 =503 /_gw/503.html;")
	w("    error_page 504 =503 /_gw/504.html;")
	w("    location /_gw/ {")
	w("        internal;")
	w("        allow all;")
	w("        limit_req zone=gw_rate_%s burst=1000 nodelay;", id)
	w("        limit_conn gw_conn_%s 1000;", id)
	w("        alias %s/%s/;", strings.TrimRight(e.ErrorDir, "/"), d.ID)
	w("        add_header Cache-Control \"no-store\" always;")
	w("        add_header Retry-After 5 always;")
	w("    }")
	// live state of the service for the error pages (plain file, no portal involved)
	w("    location = /_gw_state.json {")
	w("        alias %s/%s/state.json;", strings.TrimRight(e.ErrorDir, "/"), d.ID)
	w("        default_type application/json;")
	w("        add_header Cache-Control \"no-store\" always;")
	w("    }")
	if d.Auth {
		w("    location = /_gw_auth {")
		w("        internal;")
		w("        proxy_pass %s;", orStr(e.PortalVerify, "https://127.0.0.1:5001/api/auth/verify"))
		w("        proxy_ssl_verify off;")
		w("        proxy_pass_request_body off;")
		w("        proxy_set_header Content-Length \"\";")
		w("        proxy_set_header Cookie $http_cookie;")
		w("        proxy_set_header X-Real-IP $remote_addr;")
		w("    }")
	}
	w("    location / {")
	if d.Auth {
		w("        auth_request /_gw_auth;")
		w("        error_page 401 = @gw_login;")
	}
	w("        proxy_pass %s://%s;", d.Scheme, d.Target)
	if d.Scheme == "https" {
		w("        proxy_ssl_verify off;")
	}
	w("        proxy_http_version 1.1;")
	w("        proxy_set_header Host $http_host;")
	w("        proxy_set_header Upgrade $http_upgrade;")
	w("        proxy_set_header Connection $gw_conn_%s;", id)
	w("        proxy_set_header X-Real-IP $remote_addr;")
	w("        proxy_set_header Cookie $gw_cookie_%s;", id)
	// never let a client choose the identity of header-authenticating backends
	w(`        proxy_set_header Remote-User "";`)
	w(`        proxy_set_header X-Remote-User "";`)
	w("        proxy_set_header X-Forwarded-For $remote_addr;")
	w("        proxy_set_header X-Forwarded-Proto https;")
	w("        proxy_set_header X-Forwarded-Host $http_host;")
	w("        proxy_buffering off;")
	w("        proxy_connect_timeout 5s;")
	w("        proxy_read_timeout %ds;", to)
	w("        proxy_send_timeout %ds;", to)
	w("        proxy_intercept_errors off;")
	// no HSTS on purpose: a browser that learned it would send http://<name>:<port> to https for good
	w("        proxy_hide_header X-Frame-Options;")
	w("        add_header X-Content-Type-Options \"nosniff\" always;")
	w("        add_header Referrer-Policy \"same-origin\" always;")
	w("        add_header Content-Security-Policy \"frame-ancestors 'self' https://$host:%d\" always;", portal)
	w("    }")
	if d.Auth {
		w("    location @gw_login { return 302 https://$host:%d/login?target=https://%s$request_uri; }", portal, ext)
	}
	w("}")
	return b.String(), nil
}
