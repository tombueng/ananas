package hosting

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// RenderParams is everything the rendering needs.
type RenderParams struct {
	Site Site
	Slot string
	Port int
	UID  int
	GID  int
	// Dir is the site folder (www, data, logs), CfgDir the root-owned folder with the generated files.
	Dir, CfgDir string
	// Images maps service names to image references (see Images).
	Images map[string]string
	// DBs are the databases of the site: it joins the database network and finds the access data in a
	// root-only env file (dbenv-<slot>.env) that compose reads.
	DBs []DBBinding
}

// Rendered is the result: the compose project and the files that belong to it.
type Rendered struct {
	Project string
	// ComposeFile is the file name in CfgDir (compose-<slot>.yaml).
	ComposeFile string
	Compose     string
	// Files are written to CfgDir (name -> content); scripts are mounted read-only.
	Files map[string]string
	// Build holds the files of a build context (the SFTP container's Dockerfile).
	Build map[string]string
}

func jsonIndent(v any) (string, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	return string(b), err
}

// escapeCompose doubles $ so compose does not interpolate values.
func escapeCompose(s string) string { return strings.ReplaceAll(s, "$", "$$") }

type m = map[string]any

func bind(src, dst string, ro bool) m {
	return m{"type": "bind", "source": src, "target": dst, "read_only": ro, "bind": m{"create_host_path": false}}
}

// Render produces the compose file (JSON, which compose reads like YAML: no
// quoting or indentation mistakes are possible) and the configuration files of
// one slot of a site. All hardening is set here for every runtime.
func Render(p RenderParams) (Rendered, error) {
	s := p.Site
	if err := ValidID(s.ID); err != nil {
		return Rendered{}, err
	}
	if p.Slot != "a" && p.Slot != "b" {
		return Rendered{}, fmt.Errorf("invalid slot %q", p.Slot)
	}
	if p.UID < 1 || p.GID < 1 {
		return Rendered{}, fmt.Errorf("refusing to run a container as uid %d gid %d", p.UID, p.GID)
	}
	if p.Port < 1024 || p.Port > 65535 {
		return Rendered{}, fmt.Errorf("invalid host port %d", p.Port)
	}
	if _, err := CheckRuntime(s.Runtime, s.Version); err != nil {
		return Rendered{}, err
	}
	proj := s.Project(p.Slot)
	out := Rendered{Project: proj, ComposeFile: "compose-" + p.Slot + ".yaml", Files: map[string]string{}}
	user := strconv.Itoa(p.UID) + ":" + strconv.Itoa(p.GID)
	www, data, logs := p.Dir+"/www", p.Dir+"/data", p.Dir+"/logs"
	cfg := func(name string) string { return p.CfgDir + "/" + name }
	labels := m{"nasportal.hosting": "1", "nasportal.hosting.site": s.ID, "nasportal.hosting.tenant": s.Tenant, "nasportal.hosting.slot": p.Slot}

	env := m{"PORT": strconv.Itoa(ContainerPort), "TZ": "UTC"}
	for _, k := range sortedKeys(s.Env) {
		env[k] = escapeCompose(s.Env[k])
	}
	dbContent := ""
	if len(p.DBs) > 0 {
		if s.Runtime == "static" {
			return Rendered{}, fmt.Errorf("a static site cannot have a database")
		}
		var dbNames map[string]bool
		dbContent, dbNames = dbEnv(p.DBs)
		for k := range dbNames { // what the databases set wins over a variable of the same name
			delete(env, k)
		}
	}
	// common hardening: the same for every container of every runtime
	base := func(name, image string, ramMB int, cpus float64) m {
		return m{
			"image":          image,
			"container_name": name,
			"user":           user,
			"read_only":      true,
			"tmpfs":          []string{"/tmp:rw,noexec,nosuid,nodev,size=64m,mode=1777"},
			"cap_drop":       []string{"ALL"},
			"security_opt":   []string{"no-new-privileges:true"},
			"pids_limit":     256,
			"mem_limit":      fmt.Sprintf("%dm", ramMB),
			"memswap_limit":  fmt.Sprintf("%dm", ramMB),
			"cpus":           cpus,
			"init":           true,
			"restart":        "unless-stopped",
			"networks":       []string{"site"},
			"labels":         labels,
			"logging":        m{"driver": "json-file", "options": m{"max-size": "10m", "max-file": "3"}},
			"ulimits":        m{"nofile": m{"soft": 4096, "hard": 8192}, "nproc": 1024},
		}
	}
	health := func(test ...string) m {
		return m{"test": append([]string{"CMD-SHELL"}, test...), "interval": "10s", "timeout": "3s", "retries": 3, "start_period": "10s"}
	}
	ncCheck := "nc -z 127.0.0.1 8080 || exit 1"
	services := m{}
	webName := proj

	switch s.Runtime {
	case "static", "php":
		web := base(webName, p.Images["web"], map[bool]int{true: phpWebRAMMB, false: s.Limits.RAMMB}[s.Runtime == "php"],
			map[bool]float64{true: phpWebCPUs, false: s.Limits.CPUs}[s.Runtime == "php"])
		body := tmpl("static.body")
		if s.Runtime == "php" {
			body = strings.ReplaceAll(tmpl("php.body"), "@@PHP@@", proj+"-php")
		}
		out.Files["nginx-"+p.Slot+".conf"] = strings.ReplaceAll(tmpl("nginx.conf.tmpl"), "@@BODY@@", strings.TrimRight(body, "\n"))
		web["ports"] = []string{fmt.Sprintf("127.0.0.1:%d:%d", p.Port, ContainerPort)}
		web["healthcheck"] = health(ncCheck)
		web["volumes"] = []m{bind(cfg("nginx-"+p.Slot+".conf"), "/etc/nginx/nginx.conf", true),
			bind(www, "/www", true), bind(logs, "/logs", false)}
		web["environment"] = m{"TZ": "UTC"}
		web["tmpfs"] = []string{"/tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777"}
		if s.Runtime == "php" {
			children := max(2, min(16, s.Limits.RAMMB/48))
			out.Files["php-fpm-"+p.Slot+".conf"] = strings.ReplaceAll(tmpl("php-fpm.conf.tmpl"), "@@CHILDREN@@", strconv.Itoa(children))
			php := base(proj+"-php", p.Images["php"], s.Limits.RAMMB, s.Limits.CPUs)
			php["command"] = []string{"php-fpm", "-F", "-y", "/usr/local/etc/hosting-fpm.conf"}
			php["environment"] = env
			php["volumes"] = []m{bind(cfg("php-fpm-"+p.Slot+".conf"), "/usr/local/etc/hosting-fpm.conf", true),
				bind(www, "/www", false), bind(data, "/data", false)}
			php["tmpfs"] = []string{"/tmp:rw,noexec,nosuid,nodev,size=128m,mode=1777"}
			php["working_dir"] = "/www"
			php["healthcheck"] = m{"test": []string{"CMD-SHELL", "nc -z 127.0.0.1 9000 || exit 1"}, "interval": "10s", "timeout": "3s", "retries": 3, "start_period": "10s"}
			services["php"] = php
			web["depends_on"] = m{"php": m{"condition": "service_started"}}
		}
		services["web"] = web
	case "python", "node", "java":
		web := base(webName, p.Images["web"], s.Limits.RAMMB, s.Limits.CPUs)
		script := map[string]string{"python": "python.sh", "node": "node.sh", "java": "java.sh"}[s.Runtime]
		out.Files["start.sh"] = tmpl("scripts/" + script)
		web["entrypoint"] = []string{"sh", "/opt/hosting/start.sh"}
		web["ports"] = []string{fmt.Sprintf("127.0.0.1:%d:%d", p.Port, ContainerPort)}
		web["working_dir"] = "/www"
		e := m{}
		for k, v := range env {
			e[k] = v
		}
		if s.Entry != "" {
			e["HOSTING_ENTRY"] = escapeCompose(s.Entry)
		}
		web["environment"] = e
		web["volumes"] = []m{bind(cfg("start.sh"), "/opt/hosting/start.sh", true),
			bind(www, "/www", false), bind(data, "/data", false), bind(logs, "/logs", false)}
		switch s.Runtime {
		case "python":
			web["healthcheck"] = m{"test": []string{"CMD", "python", "-c", "import socket;socket.create_connection(('127.0.0.1',8080),2)"},
				"interval": "10s", "timeout": "4s", "retries": 3, "start_period": "180s"}
		case "node":
			web["healthcheck"] = m{"test": []string{"CMD", "node", "-e", "require('net').connect(8080,'127.0.0.1').on('connect',()=>process.exit(0)).on('error',()=>process.exit(1))"},
				"interval": "10s", "timeout": "4s", "retries": 3, "start_period": "180s"}
		default:
			web["healthcheck"] = health(ncCheck)
			web["healthcheck"].(m)["start_period"] = "60s"
		}
		services["web"] = web
	default:
		return Rendered{}, fmt.Errorf("unknown runtime %q", s.Runtime)
	}
	nets := m{"site": m{"name": s.Network(), "external": true}}
	if dbContent != "" {
		// only the container that runs the code of the site joins the private database network of the site
		target := "web"
		if s.Runtime == "php" {
			target = "php"
		}
		envName := "dbenv-" + p.Slot + ".env"
		out.Files[envName] = dbContent
		sv := services[target].(m)
		sv["networks"] = []string{"site", "db"}
		sv["env_file"] = []string{cfg(envName)}
		nets["db"] = m{"name": s.DBNet(), "external": true}
	}
	doc := m{
		"name":     proj,
		"services": services,
		"networks": nets,
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return Rendered{}, err
	}
	out.Compose = "# Written by nasportal (hosting). Do not edit: the next change of the site overwrites this file.\n" + string(b) + "\n"
	return out, nil
}
