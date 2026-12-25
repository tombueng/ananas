package hosting

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"nasportal/internal/assistants"
	"nasportal/internal/audit"
	"nasportal/internal/model"
)

// ---------------- helpers ----------------

func (r *rig) enable() {
	r.svc.Databases, r.svc.SFTP, r.svc.SFTPPort = true, true, 2022
}

func (r *rig) composeOf(project string) map[string]any {
	r.t.Helper()
	src := r.eng.composeOf[project]
	i := strings.Index(src, "{")
	if i < 0 {
		r.t.Fatalf("no compose for %s", project)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(src[i:]), &doc); err != nil {
		r.t.Fatal(err)
	}
	return doc
}

func (r *rig) service(project, name string) map[string]any {
	r.t.Helper()
	return r.composeOf(project)["services"].(map[string]any)[name].(map[string]any)
}

func strList(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func (r *rig) cfgFile(id, name string) string {
	b, err := os.ReadFile(filepath.Join(r.svc.StateDir, id, name))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

// secretsOf returns every secret the helper knows (root passwords, database passwords).
func (r *rig) secretsOf() map[string]string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.svc.StateDir, "secrets.json"))
	if err != nil {
		r.t.Fatal(err)
	}
	m := map[string]string{}
	if err := json.Unmarshal(b, &m); err != nil {
		r.t.Fatal(err)
	}
	return m
}

func (r *rig) execsOn(container string) []FakeExec {
	r.eng.mu.Lock()
	defer r.eng.mu.Unlock()
	var out []FakeExec
	for _, e := range r.eng.Execs {
		if e.Container == container {
			out = append(out, e)
		}
	}
	return out
}

func dbReq(action, id, name string) Request {
	return Request{Action: action, ID: id, DB: name}
}

func createDB(id, name, engine string) Request {
	return Request{Action: ActDBCreate, ID: id, DB: name, Engine: engine}
}

// reveal returns the password of a database (once).
func (r *rig) reveal(a model.Actor, id, name string) (DBCredentials, error) {
	return r.svc.Reveal(context.Background(), a, id, name)
}

// ---------------- names and SQL ----------------

func TestDBNameValidation(t *testing.T) {
	for _, ok := range []string{"main", "a", "wp_2024", "x9", "a_b_c"} {
		if err := ValidDBName(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Main", "1abc", "_x", "a-b", "a b", "a;drop", "a`b", "a'b", `a"b`, "ä", strings.Repeat("a", 32), "a.b", "../x"} {
		if err := ValidDBName(bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
	site := Site{ID: "my-blog"}
	if got := site.DBFullName("main"); got != "my_blog_main" {
		t.Errorf("full name %q", got)
	}
}

func TestSQLBuildersRefuseUnsafeInput(t *testing.T) {
	if _, err := sqlCreate(EngineMariaDB, "a`; DROP DATABASE mysql; --", newPassword(32)); err == nil {
		t.Error("an unsafe name must not reach SQL")
	}
	if _, err := sqlCreate(EngineMariaDB, "blog_main", "x' OR '1'='1xxxxxxxxxxxxxx"); err == nil {
		t.Error("an unsafe password must not reach SQL")
	}
	if _, err := sqlCreate("oracle", "blog_main", newPassword(32)); err == nil {
		t.Error("unknown engine")
	}
	sql, err := sqlCreate(EngineMariaDB, "my_blog_main", newPassword(32))
	if err != nil {
		t.Fatal(err)
	}
	// the underscore is a wildcard in GRANT: it must be escaped, or "my_blog_main" would also cover "myXblogXmain"
	if !strings.Contains(sql, "ON `my\\_blog\\_main`.*") {
		t.Errorf("GRANT must escape underscores:\n%s", sql)
	}
	for _, bad := range []string{"GRANT OPTION", "*.*", "SUPER", "FILE", "PROCESS", "SHUTDOWN"} {
		if strings.Contains(sql, bad) {
			t.Errorf("MariaDB SQL contains %q:\n%s", bad, sql)
		}
	}
	pg, _ := sqlCreate(EnginePostgres, "my_blog_main", newPassword(32))
	for _, want := range []string{"NOSUPERUSER", "NOCREATEDB", "NOCREATEROLE", "NOREPLICATION", "CONNECTION LIMIT", `REVOKE ALL ON DATABASE "my_blog_main" FROM PUBLIC`} {
		if !strings.Contains(pg, want) {
			t.Errorf("PostgreSQL SQL lacks %q:\n%s", want, pg)
		}
	}
}

// ---------------- databases: flow ----------------

func TestDBCreateFlowKeepsPasswordsOutOfEverything(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	out := r.must(anna, createDB("blog", "main", EngineMariaDB))

	// the server: own internal network, a container, started because the first database was created
	if !r.eng.Networks["ws-db"] || !r.eng.Internal["ws-db"] {
		t.Errorf("ws-db must exist and be internal: %v %v", r.eng.Networks, r.eng.Internal)
	}
	ctrs, _ := r.eng.Containers(context.Background())
	var haveEngine bool
	for _, c := range ctrs {
		if c.Name == "ws-db-mariadb" && c.State == "running" {
			haveEngine = true
		}
	}
	if !haveEngine {
		t.Fatalf("database server not running: %v", ctrs)
	}
	site := r.site("blog")
	if len(site.Databases) != 1 || site.Databases[0].State != DBReady || site.Databases[0].Engine != EngineMariaDB {
		t.Fatalf("records: %+v", site.Databases)
	}

	// the password: file 0600, env file 0600, never in sites.json, compose, job output
	envText := r.cfgFile("blog", "dbenv-"+site.Slot+".env")
	m := regexp.MustCompile(`(?m)^DB_PASSWORD=(\S+)$`).FindStringSubmatch(envText)
	if m == nil {
		t.Fatalf("env file lacks DB_PASSWORD:\n%s", envText)
	}
	pw := m[1]
	if len(pw) != 32 {
		t.Errorf("password length %d", len(pw))
	}
	for _, want := range []string{"DB_ENGINE=mariadb", "DB_HOST=ws-db-mariadb", "DB_PORT=3306", "DB_NAME=blog_main", "DB_USER=blog_main", "DB_MAIN_PASSWORD=" + pw} {
		if !strings.Contains(envText, want) {
			t.Errorf("env file lacks %s:\n%s", want, strings.ReplaceAll(envText, pw, "***"))
		}
	}
	fi, _ := os.Stat(filepath.Join(r.svc.StateDir, "blog", "dbenv-"+site.Slot+".env"))
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("env file mode %v", fi.Mode().Perm())
	}
	fi, _ = os.Stat(filepath.Join(r.svc.StateDir, "secrets.json"))
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("secret store mode %v", fi.Mode().Perm())
	}
	fi, _ = os.Stat(filepath.Join(r.svc.StateDir, "db", "mariadb.env"))
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("root password file mode %v", fi.Mode().Perm())
	}
	sec := r.secretsOf()
	root := sec["db/mariadb/root"]
	if len(root) != 32 || sec["db/blog_main/pw"] != pw {
		t.Fatalf("secret store: %v", sec)
	}
	if !strings.Contains(r.cfgFile("db", "mariadb.env"), root) {
		t.Error("the root password belongs in the engine's env file")
	}
	sitesJSON, _ := os.ReadFile(r.svc.Store.Path)
	compose := r.eng.composeOf[site.Project(site.Slot)]
	for what, text := range map[string]string{"sites.json": string(sitesJSON), "site compose": compose, "job output": out,
		"engine compose": r.eng.composeOf["ws-db-mariadb"], "engine list": mustJSON(t, r.svc)} {
		for _, secret := range []string{pw, root} {
			if strings.Contains(text, secret) {
				t.Errorf("%s contains a password", what)
			}
		}
	}
	// no API answer carries a password
	list, _ := r.svc.List(context.Background(), anna)
	st, err := r.svc.DBStatus(context.Background(), anna, "blog")
	if err != nil {
		t.Fatal(err)
	}
	get, _ := r.svc.Get(context.Background(), anna, "blog")
	for what, v := range map[string]any{"list": list, "status": st, "get": get} {
		b, _ := json.Marshal(v)
		if strings.Contains(string(b), pw) || strings.Contains(string(b), root) {
			t.Errorf("%s answer contains a password", what)
		}
	}
	if !st.Databases[0].Revealable || st.Databases[0].User != "blog_main" || st.Databases[0].Host != "ws-db-mariadb" {
		t.Errorf("status: %+v", st.Databases[0])
	}

	// the SQL travels through standard input, the root password through the environment, nothing in argv
	execs := r.execsOn("ws-db-mariadb")
	if len(execs) == 0 {
		t.Fatal("no exec in the database container")
	}
	for _, e := range execs {
		argv := strings.Join(e.Argv, " ")
		if strings.Contains(argv, pw) || strings.Contains(argv, root) || strings.Contains(argv, "blog_main") {
			t.Errorf("secret or SQL in the argument list: %s", argv)
		}
		if e.Env["MYSQL_PWD"] != root {
			t.Errorf("root password must travel in MYSQL_PWD: %v", e.Env)
		}
	}
	create := execs[0].Stdin
	for _, want := range []string{"CREATE DATABASE", "CREATE USER 'blog_main'@'%' IDENTIFIED BY '" + pw + "'", "GRANT ALL PRIVILEGES ON `blog\\_main`.* TO 'blog_main'@'%'"} {
		if !strings.Contains(create, want) {
			t.Errorf("stdin lacks %q:\n%s", want, strings.ReplaceAll(create, pw, "***"))
		}
	}

	// the reveal shows the password once
	c, err := r.reveal(anna, "blog", "main")
	if err != nil || c.Password != pw || c.Host != "ws-db-mariadb" || c.Port != 3306 || c.User != "blog_main" {
		t.Fatalf("reveal: %+v %v", c, err)
	}
	if _, err := r.reveal(anna, "blog", "main"); err == nil || model.KindOf(err) != model.KindNotFound {
		t.Errorf("the second reveal must fail: %v", err)
	}
	st, _ = r.svc.DBStatus(context.Background(), anna, "blog")
	if st.Databases[0].Revealable {
		t.Error("revealable after the reveal")
	}
}

func mustJSON(t *testing.T, svc *Service) string {
	t.Helper()
	ov, err := svc.List(context.Background(), model.Actor{User: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(ov)
	return string(b)
}

func TestDatabaseNetworkOnlyForSitesWithDatabase(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "php"))
	r.must(anna, create("shop", "node"))
	r.must(sys, Request{Action: ActCreate, ID: "page", Runtime: "static"})
	r.must(anna, createDB("blog", "main", EngineMariaDB))

	has := func(project string, svcName string) []string {
		return strList(r.service(project, svcName)["networks"])
	}
	blog := r.site("blog")
	// php: only the php-fpm container (the one that runs the code) joins; the nginx in front does not
	if got := has(blog.Project(blog.Slot), "php"); strings.Join(got, ",") != "site,db" {
		t.Errorf("php networks %v", got)
	}
	if got := has(blog.Project(blog.Slot), "web"); strings.Join(got, ",") != "site" {
		t.Errorf("web networks %v", got)
	}
	doc := r.composeOf(blog.Project(blog.Slot))
	if n := doc["networks"].(map[string]any)["db"].(map[string]any); n["name"] != "ws_blog_db" || n["external"] != true {
		t.Errorf("db network %v", n)
	}
	shop := r.site("shop")
	if got := has(shop.Project(shop.Slot), "web"); strings.Join(got, ",") != "site" {
		t.Errorf("a site without a database must not join ws-db: %v", got)
	}
	if _, ok := r.composeOf(shop.Project(shop.Slot))["networks"].(map[string]any)["db"]; ok {
		t.Error("db network declared for a site without a database")
	}
	if _, ok := r.service(shop.Project(shop.Slot), "web")["env_file"]; ok {
		t.Error("env_file for a site without a database")
	}
	// a static site has no code that could use one
	if _, err := r.do(sys, createDB("page", "x", EngineMariaDB)); err == nil || !strings.Contains(err.Error(), "static") {
		t.Errorf("static site: %v", err)
	}
	// the server is only on ws-db, with nothing published
	srv := r.service("ws-db-mariadb", "db")
	if strings.Join(strList(srv["networks"]), ",") != "db" {
		t.Errorf("server networks %v", srv["networks"])
	}
	if _, ok := srv["ports"]; ok {
		t.Error("the database server must not publish a port")
	}
	// a user variable of the same name does not override the generated one
	r.must(anna, Request{Action: ActSettings, ID: "shop", Env: &map[string]string{"DB_HOST": "evil.example.org", "KEEP": "1"}})
	r.must(anna, createDB("shop", "main", EnginePostgres))
	shop = r.site("shop")
	env := r.cfgFile("shop", "dbenv-"+shop.Slot+".env")
	if !strings.Contains(env, "DB_HOST=ws-db-postgres") {
		t.Errorf("env:\n%s", env)
	}
	svc := r.service(shop.Project(shop.Slot), "web")["environment"].(map[string]any)
	if _, ok := svc["DB_HOST"]; ok || svc["KEEP"] != "1" {
		t.Errorf("a user variable DB_HOST must be dropped, others kept: %v", svc)
	}
}

func TestEngineContainersAreHardened(t *testing.T) {
	for _, e := range DBEngines() {
		pw := newPassword(32)
		rd, err := RenderDB(DBRenderParams{Engine: e.ID, Image: e.Image, RAMMB: 384, DataDir: "/srv/hosting/.db/" + e.ID, CfgDir: "/var/lib/h/db", Password: pw})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(rd.Compose, pw) {
			t.Errorf("%s: the root password is in the compose file", e.ID)
		}
		if !strings.Contains(rd.Files[e.ID+".env"], pw) {
			t.Errorf("%s: root password missing in the env file", e.ID)
		}
		var doc composeFile
		if err := json.Unmarshal([]byte(rd.Compose[strings.Index(rd.Compose, "{"):]), &doc); err != nil {
			t.Fatal(err)
		}
		sv := doc.Services["db"]
		if sv["read_only"] != true || sv["init"] != true || sv["image"] != e.Image || sv["container_name"] != "ws-db-"+e.ID {
			t.Errorf("%s: %v", e.ID, sv)
		}
		if cd := strList(sv["cap_drop"]); len(cd) != 1 || cd[0] != "ALL" {
			t.Errorf("%s: cap_drop %v", e.ID, cd)
		}
		if _, ok := sv["cap_add"]; ok {
			t.Errorf("%s: no capability is needed back", e.ID)
		}
		if so := strList(sv["security_opt"]); len(so) != 1 || so[0] != "no-new-privileges:true" {
			t.Errorf("%s: security_opt %v", e.ID, so)
		}
		wantUser := map[string]string{EngineMariaDB: "999:999", EnginePostgres: "70:70"}[e.ID]
		if sv["user"] != wantUser {
			t.Errorf("%s: user %v", e.ID, sv["user"])
		}
		for _, k := range []string{"healthcheck", "mem_limit", "memswap_limit", "pids_limit", "env_file", "tmpfs"} {
			if sv[k] == nil {
				t.Errorf("%s: %s missing", e.ID, k)
			}
		}
		if sv["mem_limit"] != "384m" || sv["memswap_limit"] != "384m" {
			t.Errorf("%s: memory %v", e.ID, sv["mem_limit"])
		}
		if _, ok := sv["ports"]; ok {
			t.Errorf("%s: ports", e.ID)
		}
		if _, ok := sv["privileged"]; ok {
			t.Errorf("%s: privileged", e.ID)
		}
		if strings.Join(strList(sv["networks"]), ",") != "db" {
			t.Errorf("%s: networks %v", e.ID, sv["networks"])
		}
		for _, v := range sv["volumes"].([]any) {
			vm := v.(map[string]any)
			src := vm["source"].(string)
			if src != "/srv/hosting/.db/"+e.ID && src != "/var/lib/h/db/pg_hba.conf" {
				t.Errorf("%s: mount of %s", e.ID, src)
			}
			if src == "/var/lib/h/db/pg_hba.conf" && vm["read_only"] != true {
				t.Errorf("%s: pg_hba.conf must be read only", e.ID)
			}
		}
	}
	rd, _ := RenderDB(DBRenderParams{Engine: EnginePostgres, Image: "postgres:17-alpine", RAMMB: 384, DataDir: "/d", CfgDir: "/c", Password: newPassword(32)})
	hba := rd.Files["pg_hba.conf"]
	if !strings.Contains(hba, "host all postgres all reject") || strings.Contains(hba, "trust") {
		t.Errorf("pg_hba.conf:\n%s", hba)
	}
	if _, err := RenderDB(DBRenderParams{Engine: EngineMariaDB, Image: "x", RAMMB: 512, DataDir: "/d", CfgDir: "/c", Password: "short"}); err == nil {
		t.Error("a weak root password must be refused")
	}
	if _, err := RenderDB(DBRenderParams{Engine: "mysql", Image: "x", RAMMB: 512, DataDir: "/d", CfgDir: "/c", Password: newPassword(32)}); err == nil {
		t.Error("unknown engine")
	}
}

func TestEngineImagesAreConfigurable(t *testing.T) {
	if DBImage(EngineMariaDB, nil) != "mariadb:11.4" || DBImage(EnginePostgres, nil) != "postgres:17-alpine" {
		t.Error("default images")
	}
	if DBImage(EngineMariaDB, map[string]string{"mariadb": "registry.example/mariadb:11.8"}) != "registry.example/mariadb:11.8" {
		t.Error("override")
	}
	r := newRig(t)
	r.enable()
	r.svc.Images = map[string]string{"postgres": "postgres:16-alpine"}
	r.svc.DBRAMMB = map[string]int{EnginePostgres: 640}
	r.must(anna, create("blog", "python"))
	r.must(anna, createDB("blog", "main", EnginePostgres))
	sv := r.service("ws-db-postgres", "db")
	if sv["image"] != "postgres:16-alpine" || sv["mem_limit"] != "640m" {
		t.Errorf("%v %v", sv["image"], sv["mem_limit"])
	}
}

func TestDBIsolationBetweenSites(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	r.must(sys, Request{Action: ActCreate, ID: "shop", Runtime: "node", Tenant: "huber"})
	r.must(anna, createDB("blog", "main", EngineMariaDB))
	r.must(hans, createDB("shop", "main", EngineMariaDB))
	r.must(hans, createDB("shop", "extra", EnginePostgres))

	// model the grants of the server from the SQL that was sent
	grantRe := regexp.MustCompile("GRANT (.*) ON `(.*)`\\.\\* TO '(.*)'@'%'")
	grants := map[string]map[string]bool{}
	for _, e := range r.execsOn("ws-db-mariadb") {
		for _, g := range grantRe.FindAllStringSubmatch(e.Stdin, -1) {
			if strings.Contains(g[1], "GRANT OPTION") || g[1] != "ALL PRIVILEGES" {
				t.Errorf("unexpected privileges %q", g[1])
			}
			if grants[g[3]] == nil {
				grants[g[3]] = map[string]bool{}
			}
			grants[g[3]][strings.ReplaceAll(g[2], `\_`, "_")] = true
		}
	}
	if len(grants["blog_main"]) != 1 || !grants["blog_main"]["blog_main"] {
		t.Errorf("blog_main grants: %v", grants["blog_main"])
	}
	if len(grants["shop_main"]) != 1 || !grants["shop_main"]["shop_main"] {
		t.Errorf("shop_main grants: %v", grants["shop_main"])
	}
	if grants["blog_main"]["shop_main"] || grants["shop_main"]["blog_main"] {
		t.Error("a user can reach the database of another site")
	}
	// PostgreSQL: the database is closed to PUBLIC, so only its own role can connect
	var pg string
	for _, e := range r.execsOn("ws-db-postgres") {
		pg += e.Stdin
	}
	if !strings.Contains(pg, `REVOKE ALL ON DATABASE "shop_extra" FROM PUBLIC`) || strings.Contains(pg, "blog_") {
		t.Errorf("postgres SQL:\n%s", pg)
	}
	// the env file of one site holds only its own password
	blog, shop := r.site("blog"), r.site("shop")
	be := r.cfgFile("blog", "dbenv-"+blog.Slot+".env")
	se := r.cfgFile("shop", "dbenv-"+shop.Slot+".env")
	bpw := regexp.MustCompile(`DB_PASSWORD=(\S+)`).FindStringSubmatch(be)[1]
	if strings.Contains(se, bpw) || strings.Contains(se, "blog_main") || strings.Contains(be, "shop_") {
		t.Error("env files leak across sites")
	}
	// a tenant sees and reaches only its own databases
	if _, err := r.svc.DBStatus(context.Background(), hans, "blog"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("foreign site status: %v", err)
	}
	if _, err := r.reveal(hans, "blog", "main"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("foreign reveal: %v", err)
	}
	for _, req := range []Request{createDB("blog", "evil", EngineMariaDB), dbReq(ActDBPassword, "blog", "main"), dbReq(ActDBDump, "blog", "main"),
		{Action: ActDBDelete, ID: "blog", DB: "main", Confirm: "blog_main"}} {
		if _, err := r.do(hans, req); model.KindOf(err) != model.KindNotFound {
			t.Errorf("%s on a foreign site: %v", req.Action, err)
		}
	}
	// a member without the hosting permission does nothing
	if _, err := r.do(cora, createDB("blog", "x", EngineMariaDB)); model.KindOf(err) != model.KindDenied {
		t.Errorf("no permission: %v", err)
	}
	if _, err := r.svc.DBStatus(context.Background(), cora, "blog"); model.KindOf(err) != model.KindDenied {
		t.Errorf("no permission, status: %v", err)
	}
	// the overview counts what the account may see
	ov, _ := r.svc.List(context.Background(), anna)
	for _, e := range ov.Databases.Engines {
		if e.ID == EngineMariaDB && e.Databases != 1 {
			t.Errorf("anna sees %d mariadb databases", e.Databases)
		}
	}
	ov, _ = r.svc.List(context.Background(), sys)
	for _, e := range ov.Databases.Engines {
		if e.ID == EngineMariaDB && e.Databases != 2 {
			t.Errorf("the device admin sees %d mariadb databases", e.Databases)
		}
	}
}

func TestDBNamesAreUniqueOnTheDevice(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(sys, Request{Action: ActCreate, ID: "aa-bb", Runtime: "python"})
	r.must(sys, Request{Action: ActCreate, ID: "aa", Runtime: "python"})
	r.must(sys, createDB("aa-bb", "c", EngineMariaDB)) // aa_bb_c
	if _, err := r.do(sys, createDB("aa", "bb_c", EngineMariaDB)); model.KindOf(err) != model.KindConflict {
		t.Errorf("aa_bb_c twice: %v", err)
	}
	if _, err := r.do(sys, createDB("aa-bb", "c", EngineMariaDB)); err == nil {
		t.Error("the same name twice on one site")
	}
	for _, n := range []string{"d1", "d2", "d3", "d4"} {
		r.must(sys, createDB("aa-bb", n, EngineMariaDB))
	}
	if _, err := r.do(sys, createDB("aa-bb", "d5", EngineMariaDB)); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("limit: %v", err)
	}
	if _, err := r.do(sys, Request{Action: ActCreate, ID: strings.Repeat("x", 32), Runtime: "python"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.do(sys, createDB(strings.Repeat("x", 32), strings.Repeat("n", 31), EnginePostgres)); err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Errorf("identifier length: %v", err)
	}
	if _, err := r.do(sys, createDB("aa", "ok", "oracle")); err == nil {
		t.Error("unknown engine")
	}
	r.svc.Databases = false
	if _, err := r.do(sys, createDB("aa", "ok", EngineMariaDB)); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("switched off: %v", err)
	}
}

func TestFailedCreateLeavesNoRecord(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	r.eng.ExecHook = func(_ context.Context, _ string, argv []string) (ExecResult, error) {
		return ExecResult{Output: "ERROR 1396 (HY000): Operation CREATE USER failed", ExitCode: 1}, nil
	}
	if _, err := r.do(anna, createDB("blog", "main", EngineMariaDB)); err == nil {
		t.Fatal("expected an error")
	}
	if n := len(r.site("blog").Databases); n != 0 {
		t.Errorf("%d records left", n)
	}
	if _, ok := r.secretsOf()["db/blog_main/pw"]; ok {
		t.Error("a password was kept for a database that does not exist")
	}
	r.eng.ExecHook = nil
	r.must(anna, createDB("blog", "main", EngineMariaDB)) // can be retried
}

func TestPsqlErrorEchoNeverShowsPassword(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	// psql repeats the statement in some errors: the password in it must be masked
	r.eng.ExecInHook = func(_ context.Context, _ string, argv []string, o ExecOpts) (ExecResult, error) {
		if argv[0] == "psql" {
			return ExecResult{Output: "ERROR: syntax error\nLINE 1: " + o.Stdin, ExitCode: 3}, nil
		}
		return ExecResult{Output: "ok"}, nil
	}
	out, err := r.do(anna, createDB("blog", "main", EnginePostgres))
	if err == nil {
		t.Fatal("expected an error")
	}
	root := r.secretsOf()["db/postgres/root"]
	if m := regexp.MustCompile(`PASSWORD '([A-Za-z0-9]{32})'`).FindStringSubmatch(out + err.Error()); m != nil {
		t.Errorf("password in the job output or error: %s", m[1])
	}
	if strings.Contains(out+err.Error(), root) {
		t.Error("root password in the output")
	}
}

func TestDBPasswordReset(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	r.must(anna, createDB("blog", "main", EngineMariaDB))
	first, _ := r.reveal(anna, "blog", "main")
	slot1 := r.site("blog").Slot
	out := r.must(anna, dbReq(ActDBPassword, "blog", "main"))
	second, err := r.reveal(anna, "blog", "main")
	if err != nil || second.Password == "" || second.Password == first.Password {
		t.Fatalf("reset: %v %q", err, second.Password)
	}
	if strings.Contains(out, second.Password) {
		t.Error("the new password is in the job output")
	}
	site := r.site("blog")
	if site.Slot == slot1 {
		t.Error("the site must be rolled to get the new password")
	}
	if env := r.cfgFile("blog", "dbenv-"+site.Slot+".env"); !strings.Contains(env, "DB_PASSWORD="+second.Password) || strings.Contains(env, first.Password) {
		t.Error("env file not updated")
	}
	last := r.execsOn("ws-db-mariadb")
	if got := last[len(last)-1].Stdin; !strings.HasPrefix(got, "ALTER USER 'blog_main'@'%' IDENTIFIED BY '") {
		t.Errorf("stdin %q", got)
	}
}

func TestDBDumpAndRotation(t *testing.T) {
	r := newRig(t)
	r.enable()
	n := 0
	base := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	r.svc.Now = func() time.Time { n++; return base.Add(time.Duration(n) * time.Second) }
	r.must(anna, create("blog", "python"))
	r.must(anna, createDB("blog", "main", EngineMariaDB))
	r.eng.ExecHook = func(_ context.Context, _ string, argv []string) (ExecResult, error) {
		if argv[0] == "mariadb-dump" {
			return ExecResult{Output: "-- dump of " + argv[len(argv)-1] + "\nCREATE TABLE t (id int);\n"}, nil
		}
		return ExecResult{Output: "ok"}, nil
	}
	for i := 0; i < 13; i++ {
		r.must(anna, dbReq(ActDBDump, "blog", "main"))
	}
	dir := filepath.Join(r.svc.TenantBase, "meier", "sites", "blog", "data", "dumps")
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != DumpsKept {
		t.Errorf("%d dumps kept, want %d", len(ents), DumpsKept)
	}
	// the newest ones stay
	last := ents[len(ents)-1].Name()
	f, err := os.Open(filepath.Join(dir, last))
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(gz)
	f.Close()
	if !strings.Contains(string(b), "CREATE TABLE t") || !strings.Contains(string(b), "blog_main") {
		t.Errorf("dump content %q", b)
	}
	if !regexp.MustCompile(`^blog_main-\d{8}T\d{6}Z\.sql\.gz$`).MatchString(last) {
		t.Errorf("name %q", last)
	}
	fi, _ := os.Stat(filepath.Join(dir, last))
	if fi.Mode().Perm() != 0o640 {
		t.Errorf("dump mode %v", fi.Mode().Perm())
	}
	// the dump argument list has no password
	for _, e := range r.execsOn("ws-db-mariadb") {
		if e.Argv[0] == "mariadb-dump" && (strings.Contains(strings.Join(e.Argv, " "), r.secretsOf()["db/mariadb/root"]) || e.Env["MYSQL_PWD"] == "") {
			t.Errorf("dump call: %v", e)
		}
	}
	st, _ := r.svc.DBStatus(context.Background(), anna, "blog")
	if len(st.Dumps) != DumpsKept || st.Databases[0].LastDump == "" || !strings.HasSuffix(st.DumpDir, "/data/dumps") {
		t.Errorf("status: %d dumps, last %q, dir %q", len(st.Dumps), st.Databases[0].LastDump, st.DumpDir)
	}
	// a failing dump leaves no half file behind
	r.eng.ExecHook = func(context.Context, string, []string) (ExecResult, error) {
		return ExecResult{Output: "mariadb-dump: Got error: 1044", ExitCode: 2}, nil
	}
	if _, err := r.do(anna, dbReq(ActDBDump, "blog", "main")); err == nil {
		t.Error("a failed dump must fail the job")
	}
	ents, _ = os.ReadDir(dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".tmp") {
			t.Errorf("temporary file %s left", e.Name())
		}
	}
	if len(ents) != DumpsKept {
		t.Errorf("a failed dump removed %d files", DumpsKept-len(ents))
	}
}

func TestDumpFolderCannotRedirectTheHelper(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	r.must(anna, createDB("blog", "main", EngineMariaDB))
	data := filepath.Join(r.svc.TenantBase, "meier", "sites", "blog", "data")
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(data, "dumps")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.do(anna, dbReq(ActDBDump, "blog", "main")); err == nil {
		t.Fatal("a dump folder that is a link must be refused")
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Errorf("the helper wrote outside the site: %v", ents)
	}
	// a link planted under the temporary name is not followed out of the data folder either
	os.Remove(filepath.Join(data, "dumps"))
	os.Mkdir(filepath.Join(data, "dumps"), 0o770)
	h := OSHost{}
	name := "blog_main-20261203T100000Z.sql.gz"
	if err := os.Symlink(filepath.Join(outside, "victim"), filepath.Join(data, "dumps", ".tmp-"+name)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.WriteDump(data, os.Getuid(), os.Getgid(), "blog_main", name, 10, func(w io.Writer) error { _, err := w.Write([]byte("x")); return err }); err == nil {
		t.Error("a planted link must make the dump fail")
	}
	if _, err := os.Stat(filepath.Join(outside, "victim")); err == nil {
		t.Error("followed a planted link out of the data folder")
	}
	if _, err := h.WriteDump(data, 0, 0, "blog_main", "../evil.sql.gz", 1, func(io.Writer) error { return nil }); err == nil {
		t.Error("a path in the dump name")
	}
}

func TestDBDeleteNeedsConfirmationAndCleansUp(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	r.must(anna, createDB("blog", "main", EngineMariaDB))
	r.must(anna, createDB("blog", "second", EngineMariaDB))
	slot := r.site("blog").Slot

	for _, bad := range []string{"", "main", "blog", "BLOG_MAIN", "blog_second"} {
		if _, err := r.do(anna, Request{Action: ActDBDelete, ID: "blog", DB: "main", Confirm: bad}); err == nil {
			t.Errorf("confirmation %q accepted", bad)
		}
	}
	if len(r.site("blog").Databases) != 2 {
		t.Fatal("a refused delete changed something")
	}
	// a site with databases cannot be deleted by accident
	if _, err := r.do(anna, Request{Action: ActDelete, ID: "blog", Confirm: "blog"}); err == nil || !strings.Contains(err.Error(), "database") {
		t.Errorf("site delete with databases: %v", err)
	}

	r.must(anna, Request{Action: ActDBDelete, ID: "blog", DB: "main", Confirm: "blog_main", DumpFirst: true})
	site := r.site("blog")
	if len(site.Databases) != 1 || site.Databases[0].Name != "second" {
		t.Fatalf("records: %+v", site.Databases)
	}
	if site.Slot == slot {
		t.Error("the site must be rolled to drop the access")
	}
	if _, ok := r.secretsOf()["db/blog_main/pw"]; ok {
		t.Error("the password of a deleted database stays in the secret store")
	}
	if _, ok := r.secretsOf()["db/blog_second/pw"]; !ok {
		t.Error("the other database lost its password")
	}
	env := r.cfgFile("blog", "dbenv-"+site.Slot+".env")
	if strings.Contains(env, "blog_main") || !strings.Contains(env, "DB_NAME=blog_second") {
		t.Errorf("env:\n%s", env)
	}
	// dropped, and the dump came first
	var dropAt, dumpAt = -1, -1
	for i, e := range r.execsOn("ws-db-mariadb") {
		if strings.Contains(e.Stdin, "DROP DATABASE IF EXISTS `blog_main`") && strings.Contains(e.Stdin, "DROP USER IF EXISTS 'blog_main'@'%'") {
			dropAt = i
		}
		if e.Argv[0] == "mariadb-dump" {
			dumpAt = i
		}
	}
	if dropAt < 0 || dumpAt < 0 || dumpAt > dropAt {
		t.Errorf("dump at %d, drop at %d", dumpAt, dropAt)
	}
	dir := filepath.Join(r.svc.TenantBase, "meier", "sites", "blog", "data", "dumps")
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Errorf("the dump before the delete is missing: %v", ents)
	}

	// the last database: the site leaves ws-db, the server stops but keeps its data
	r.must(anna, Request{Action: ActDBDelete, ID: "blog", DB: "second", Confirm: "blog_second"})
	site = r.site("blog")
	if got := strList(r.service(site.Project(site.Slot), "web")["networks"]); strings.Join(got, ",") != "site" {
		t.Errorf("networks after the last delete: %v", got)
	}
	ctrs, _ := r.eng.Containers(context.Background())
	for _, c := range ctrs {
		if c.Name == "ws-db-mariadb" && c.State == "running" {
			t.Error("the server still runs without a database")
		}
	}
	calls := strings.Join(r.eng.CallLog(), "\n")
	if strings.Contains(calls, "down ws-db-mariadb") {
		t.Error("the server must only be stopped, not removed")
	}
	if !strings.Contains(calls, "stop ws-db-mariadb") {
		t.Error("the server was not stopped")
	}
	if _, err := os.Stat(filepath.Join(r.svc.StateDir, "db", "mariadb.env")); err != nil {
		t.Error("the server's files must stay")
	}
	// now the site can go
	r.must(anna, Request{Action: ActDelete, ID: "blog", Confirm: "blog"})
}

func TestFailedDropExplainsWhatRemains(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	r.must(anna, createDB("blog", "main", EngineMariaDB))
	r.eng.ExecHook = func(context.Context, string, []string) (ExecResult, error) {
		return ExecResult{Output: "ERROR 1217", ExitCode: 1}, nil
	}
	_, err := r.do(anna, Request{Action: ActDBDelete, ID: "blog", DB: "main", Confirm: "blog_main"})
	if err == nil || !strings.Contains(err.Error(), "blog_main") {
		t.Errorf("%v", err)
	}
	if len(r.site("blog").Databases) != 0 {
		t.Error("the site must no longer reach the database")
	}
}

func TestEngineStartsOnDemandAndAfterStop(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	if ov, _ := r.svc.List(context.Background(), anna); ov.Databases.Engines[0].State != "missing" || !ov.Databases.Enabled {
		t.Errorf("before the first database: %+v", ov.Databases)
	}
	if calls := strings.Join(r.eng.CallLog(), "\n"); strings.Contains(calls, "ws-db-") {
		t.Error("a database server was started without a database")
	}
	r.must(anna, createDB("blog", "main", EngineMariaDB))
	ov, _ := r.svc.List(context.Background(), anna)
	if e := ov.Databases.Engines[0]; e.State != "running" || e.RAMLimitMB != 512 || e.Databases != 1 || e.ID != EngineMariaDB {
		t.Errorf("engine %+v", e)
	}
	if e := ov.Databases.Engines[1]; e.ID != EnginePostgres || e.State != "missing" || e.RAMLimitMB != 384 {
		t.Errorf("engine %+v", e)
	}
	// stopped server (reboot, manual stop): starting the site brings it back
	r.eng.Stop(context.Background(), Unit{Project: "ws-db-mariadb"})
	r.must(anna, Request{Action: ActStop, ID: "blog"})
	r.must(anna, Request{Action: ActStart, ID: "blog"})
	ctrs, _ := r.eng.Containers(context.Background())
	for _, c := range ctrs {
		if c.Name == "ws-db-mariadb" && c.State != "running" {
			t.Error("the site started without its database server")
		}
	}
}

func TestAuditNeverKeepsSecrets(t *testing.T) {
	pw := "correct horse battery staple 42"
	keys := []string{"ssh-ed25519 AAAA test"}
	req := Request{Action: ActSFTPCreate, ID: "blog", Account: "anna", Keys: &keys, Password: pw}
	b, _ := json.Marshal(map[string]any{"hosting": req})
	var params map[string]any
	_ = json.Unmarshal(b, &params)
	clean, _ := json.Marshal(audit.Clean(params))
	if strings.Contains(string(clean), pw) || !strings.Contains(string(clean), "***") {
		t.Errorf("audit entry: %s", clean)
	}
	// the answer of a reveal is a different type than anything the audit sees
	var c DBCredentials
	cb, _ := json.Marshal(audit.Clean(map[string]any{"credentials": c, "db_password": "x", "root_password": "y"}))
	if strings.Contains(string(cb), `"x"`) || strings.Contains(string(cb), `"y"`) {
		t.Errorf("%s", cb)
	}
}

// ---------------- SFTP: keys ----------------

func wire(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = binary.BigEndian.AppendUint32(out, uint32(len(p)))
		out = append(out, p...)
	}
	return out
}

func edLine(t *testing.T, comment string) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(wire([]byte("ssh-ed25519"), pub)) + " " + comment
}

// rsaLine builds the wire format of an RSA key with a modulus of exactly `bits` bits (the parser only looks at its size).
func rsaLine(bits int) string {
	n := make([]byte, (bits+7)/8)
	_, _ = rand.Read(n)
	top := bits % 8
	if top == 0 {
		top = 8
	}
	n[0] = n[0]&(byte(1<<top)-1) | byte(1<<(top-1))
	n[len(n)-1] |= 1
	nm := n
	if n[0]&0x80 != 0 {
		nm = append([]byte{0}, n...)
	}
	return "ssh-rsa " + base64.StdEncoding.EncodeToString(wire([]byte("ssh-rsa"), []byte{1, 0, 1}, nm)) + " me@host"
}

func TestSFTPKeyValidation(t *testing.T) {
	ed := edLine(t, "anna@laptop")
	k, err := ParseSFTPKey(ed)
	if err != nil || k.Type != "ssh-ed25519" || !strings.HasPrefix(k.Fingerprint, "SHA256:") || k.Comment != "anna@laptop" || k.Bits != 256 {
		t.Fatalf("ed25519: %+v %v", k, err)
	}
	if strings.Contains(k.Line, "anna@laptop") || strings.Count(k.Line, " ") != 1 {
		t.Errorf("the stored line must be only type and key: %q", k.Line)
	}
	if k2, err := ParseSFTPKey("  " + ed + "  \t"); err != nil || k2.Fingerprint != k.Fingerprint {
		t.Errorf("whitespace: %v", err)
	}
	for _, bits := range []int{3072, 4096} {
		if k, err := ParseSFTPKey(rsaLine(bits)); err != nil || k.Bits != bits || k.Type != "ssh-rsa" {
			t.Errorf("rsa %d: %+v %v", bits, k, err)
		}
	}
	// too short
	for _, bits := range []int{1024, 2048, 3071} {
		if _, err := ParseSFTPKey(rsaLine(bits)); err == nil || !strings.Contains(err.Error(), "3072") {
			t.Errorf("rsa %d must be refused: %v", bits, err)
		}
	}
	if _, err := ParseSFTPKey(rsaLine(20000)); err == nil {
		t.Error("an oversized rsa key")
	}
	blob := strings.Fields(ed)[1]
	bad := map[string]string{
		"empty":          "",
		"blanks":         "   ",
		"command option": `command="/bin/sh" ` + ed,
		"from option":    `from="10.0.0.1" ` + ed,
		"no-pty":         "no-pty,no-port-forwarding " + ed,
		"environment":    `environment="LD_PRELOAD=/x" ` + ed,
		"principals":     `restrict,command="x" ` + ed,
		"two lines":      ed + "\n" + ed,
		"line break":     "ssh-ed25519 " + blob + "\ncommand=\"x\"",
		"carriage":       ed + "\r",
		"nul":            ed + "\x00",
		"ecdsa":          "ecdsa-sha2-nistp256 " + blob,
		"dsa":            "ssh-dss " + blob,
		"sk":             "sk-ssh-ed25519@openssh.com " + blob,
		"cert":           "ssh-ed25519-cert-v01@openssh.com " + blob,
		"no key":         "ssh-ed25519",
		"not base64":     "ssh-ed25519 !!!notbase64!!!",
		"truncated":      "ssh-ed25519 " + blob[:20],
		"type mismatch":  "ssh-rsa " + blob,
		"short ed25519":  "ssh-ed25519 " + base64.StdEncoding.EncodeToString(wire([]byte("ssh-ed25519"), []byte("short"))),
		"trailing data":  "ssh-ed25519 " + base64.StdEncoding.EncodeToString(append(wire([]byte("ssh-ed25519"), make([]byte, 32)), 1, 2, 3)),
		"private key":    "-----BEGIN OPENSSH PRIVATE KEY-----",
		"huge":           "ssh-ed25519 " + strings.Repeat("A", 9000),
	}
	for name, line := range bad {
		if _, err := ParseSFTPKey(line); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := ParseSFTPKey(`command="x" ` + ed); err == nil || !strings.Contains(err.Error(), "options") {
		t.Errorf("options must be named in the error: %v", err)
	}
	// lists: duplicates fold, blank lines are skipped, the count is limited
	ks, err := ParseSFTPKeys([]string{ed, "", ed + " other-comment", edLine(t, "b")})
	if err != nil || len(ks) != 2 {
		t.Errorf("list: %d %v", len(ks), err)
	}
	var many []string
	for i := 0; i <= MaxSFTPKeys; i++ {
		many = append(many, edLine(t, "k"))
	}
	if _, err := ParseSFTPKeys(many); err == nil {
		t.Error("too many keys")
	}
	if _, err := ParseSFTPKeys([]string{ed, "junk"}); err == nil || !strings.Contains(err.Error(), "key 2") {
		t.Errorf("the error names the key: %v", err)
	}
	// a comment never carries control characters into a file or the interface
	if k, err := ParseSFTPKey(ed + " a\x1b[31mred\x07"); err != nil || strings.ContainsAny(k.Comment, "\x1b\x07") {
		t.Errorf("comment %q %v", k.Comment, err)
	}
}

func TestSFTPLabelValidation(t *testing.T) {
	for _, ok := range []string{"anna", "a", "web-dev", "u1"} {
		if ValidSFTPLabel(ok) != nil {
			t.Errorf("%q", ok)
		}
	}
	for _, bad := range []string{"", "Anna", "1a", "a.b", "a_b", "a b", "-a", "a-", "../x", "a:b", strings.Repeat("a", 25), "root"[:0] + "ä"} {
		if ValidSFTPLabel(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if (Site{ID: "blog"}).SFTPLogin("anna") != "blog.anna" {
		t.Error("login format")
	}
}

// ---------------- SFTP: container ----------------

func sftpCreate(id, label string, keys ...string) Request {
	return Request{Action: ActSFTPCreate, ID: id, Account: label, Keys: &keys}
}

func volumesOf(sv map[string]any) []map[string]any {
	var out []map[string]any
	for _, v := range sv["volumes"].([]any) {
		out = append(out, v.(map[string]any))
	}
	return out
}

func TestSFTPContainerIsConfinedAndHardened(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	r.must(sys, Request{Action: ActCreate, ID: "shop", Runtime: "node", Tenant: "huber"})
	if calls := strings.Join(r.eng.CallLog(), "\n"); strings.Contains(calls, "ws-sftp") {
		t.Fatal("the SFTP container exists before the first account")
	}
	k1, k2 := edLine(t, "anna"), edLine(t, "ben")
	r.must(anna, sftpCreate("blog", "anna", k1))
	r.must(hans, sftpCreate("shop", "hans", k2))
	if !r.eng.Networks["ws-sftp"] {
		t.Error("network ws-sftp")
	}
	ctrs, _ := r.eng.Containers(context.Background())
	up := false
	for _, c := range ctrs {
		up = up || (c.Name == "ws-sftp" && c.State == "running")
	}
	if !up {
		t.Fatal("the SFTP container is not running")
	}
	sv := r.service("ws-sftp", "sftp")
	if sv["read_only"] != true || sv["init"] != true {
		t.Errorf("%v", sv)
	}
	if cd := strList(sv["cap_drop"]); len(cd) != 1 || cd[0] != "ALL" {
		t.Errorf("cap_drop %v", cd)
	}
	if ca := strings.Join(strList(sv["cap_add"]), ","); ca != "SYS_CHROOT,SETUID,SETGID" {
		t.Errorf("cap_add %s (only what sshd needs to chroot and drop privileges)", ca)
	}
	if so := strList(sv["security_opt"]); len(so) != 1 || so[0] != "no-new-privileges:true" {
		t.Errorf("security_opt %v", so)
	}
	if _, ok := sv["privileged"]; ok {
		t.Error("privileged")
	}
	if _, ok := sv["network_mode"]; ok {
		t.Error("network_mode")
	}
	if p := strList(sv["ports"]); len(p) != 1 || p[0] != "127.0.0.1:2022:2022" {
		t.Errorf("ports %v", p)
	}
	if strings.Join(strList(sv["networks"]), ",") != "sftp" {
		t.Errorf("networks %v", sv["networks"])
	}
	for _, k := range []string{"mem_limit", "pids_limit", "healthcheck", "cpus"} {
		if sv[k] == nil {
			t.Errorf("%s missing", k)
		}
	}
	// every mount: generated config read-only, host key dir, and per account only the folders of its own site
	blog, shop := r.site("blog"), r.site("shop")
	blogDir, shopDir := r.svc.siteDir(blog), r.svc.siteDir(shop)
	want := map[string]struct {
		src string
		ro  bool
	}{
		"/sftp/blog.anna/www":         {blogDir + "/www", false},
		"/sftp/blog.anna/data":        {blogDir + "/data", false},
		"/sftp/blog.anna/logs":        {blogDir + "/logs", true},
		"/sftp/shop.hans/www":         {shopDir + "/www", false},
		"/sftp/shop.hans/data":        {shopDir + "/data", false},
		"/sftp/shop.hans/logs":        {shopDir + "/logs", true},
		"/etc/hosting/keys/blog.anna": {r.svc.sftpCfgDir() + "/keys-blog.anna", true},
		"/etc/hosting/keys/shop.hans": {r.svc.sftpCfgDir() + "/keys-shop.hans", true},
		"/etc/hosting/sshd_config":    {r.svc.sftpCfgDir() + "/sshd_config", true},
		"/etc/passwd":                 {r.svc.sftpCfgDir() + "/passwd", true},
		"/etc/group":                  {r.svc.sftpCfgDir() + "/group", true},
		"/etc/shadow":                 {r.svc.sftpCfgDir() + "/secret-shadow", true},
		"/hostkeys":                   {r.svc.sftpKeyDir(), false},
	}
	got := map[string]bool{}
	for _, v := range volumesOf(sv) {
		tgt := v["target"].(string)
		w, ok := want[tgt]
		if !ok {
			t.Errorf("unexpected mount %v", v)
			continue
		}
		got[tgt] = true
		if v["source"] != w.src || (v["read_only"] == true) != w.ro {
			t.Errorf("mount %s: %v, want %s ro=%v", tgt, v, w.src, w.ro)
		}
		if b := v["bind"].(map[string]any); b["create_host_path"] != false {
			t.Errorf("%s may be created on the host", tgt)
		}
	}
	if len(got) != len(want) {
		t.Errorf("mounts %v", got)
	}
	// nothing of one site below the chroot of an account of the other
	for _, v := range volumesOf(sv) {
		tgt, src := v["target"].(string), v["source"].(string)
		if strings.HasPrefix(tgt, "/sftp/blog.anna/") && strings.HasPrefix(src, shopDir) || strings.HasPrefix(tgt, "/sftp/shop.hans/") && strings.HasPrefix(src, blogDir) {
			t.Errorf("accounts are not isolated: %s <- %s", tgt, src)
		}
	}
	// the accounts and what they may do
	passwd := r.cfgFile("sftp", "passwd")
	if !strings.Contains(passwd, "blog.anna:x:") || !strings.Contains(passwd, "shop.hans:x:") || strings.Contains(passwd, "/bin/sh") || strings.Contains(passwd, "/bin/bash") {
		t.Errorf("passwd:\n%s", passwd)
	}
	cfg := r.cfgFile("sftp", "sshd_config")
	for _, want := range []string{"MaxAuthTries 3", "PasswordAuthentication no", "KbdInteractiveAuthentication no", "PermitRootLogin no", "ForceCommand internal-sftp", "ChrootDirectory /sftp/%u",
		"AllowUsers blog.anna shop.hans", "DisableForwarding yes", "AllowTcpForwarding no", "PermitTTY no", "UsePAM no", "Subsystem sftp internal-sftp", "PubkeyAuthentication yes"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("sshd_config lacks %q", want)
		}
	}
	keys := r.cfgFile("sftp", "keys-blog.anna")
	if keys != strings.Fields(k1)[0]+" "+strings.Fields(k1)[1]+"\n" {
		t.Errorf("authorized keys %q", keys)
	}
	shadow := r.cfgFile("sftp", "secret-shadow")
	if strings.Contains(shadow, "$6$") || !strings.Contains(shadow, "blog.anna:*:") {
		t.Errorf("shadow without passwords:\n%s", shadow)
	}
	fi, _ := os.Stat(filepath.Join(r.svc.sftpCfgDir(), "secret-shadow"))
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("shadow mode %v", fi.Mode().Perm())
	}
	// the account's uid and gid are those of the site's container
	uid, gid, _ := r.svc.Host.Identity(blog.Tenant, blog.Owner)
	if !strings.Contains(passwd, "blog.anna:x:"+itoaT(uid)+":"+itoaT(gid)+":") {
		t.Errorf("uid/gid of the account differ from the site's: %s", passwd)
	}
	// the build context has only the Dockerfile, not the host key or the shadow file
	bd, _ := os.ReadDir(r.svc.sftpBuildDir())
	if len(bd) != 1 || bd[0].Name() != "Dockerfile" {
		t.Errorf("build context: %v", bd)
	}
	df, _ := os.ReadFile(filepath.Join(r.svc.sftpBuildDir(), "Dockerfile"))
	if !strings.HasPrefix(string(df), "FROM alpine:3.22\n") || !strings.Contains(string(df), "openssh-server") {
		t.Errorf("Dockerfile:\n%s", df)
	}
	if b := sv["build"].(map[string]any); b["context"] != r.svc.sftpBuildDir() {
		t.Errorf("build %v", b)
	}
}

func itoaT(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestSFTPPasswordsOnlyWhenAllowed(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	pw := "Sehr-geheimes-Passwort-9"
	if _, err := r.do(anna, Request{Action: ActSFTPCreate, ID: "blog", Account: "anna", Password: pw}); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("passwords are off by default: %v", err)
	}
	if _, err := r.do(anna, sftpCreate("blog", "anna")); err == nil || !strings.Contains(err.Error(), "at least one") {
		t.Errorf("an account needs a credential: %v", err)
	}
	r.svc.SFTPPasswords = true
	if _, err := r.do(anna, Request{Action: ActSFTPCreate, ID: "blog", Account: "anna", Password: "short"}); err == nil {
		t.Error("a short password")
	}
	out := r.must(anna, Request{Action: ActSFTPCreate, ID: "blog", Account: "anna", Password: pw})
	if strings.Contains(out, pw) {
		t.Error("the password is in the job output")
	}
	shadow := r.cfgFile("sftp", "secret-shadow")
	m := regexp.MustCompile(`(?m)^blog\.anna:(\$6\$[^:]+):`).FindStringSubmatch(shadow)
	if m == nil {
		t.Fatalf("no sha512 hash in:\n%s", shadow)
	}
	for what, text := range map[string]string{"shadow": shadow, "compose": r.eng.composeOf["ws-sftp"], "sites.json": readFile(t, r.svc.Store.Path), "secrets.json": readFile(t, filepath.Join(r.svc.StateDir, "secrets.json"))} {
		if strings.Contains(text, pw) {
			t.Errorf("%s contains the clear password", what)
		}
	}
	if !strings.Contains(r.cfgFile("sftp", "sshd_config"), "PasswordAuthentication yes") {
		t.Error("PasswordAuthentication must be on")
	}
	if !r.site("blog").SFTP[0].Password {
		t.Error("the record must say there is a password")
	}
	// switching the device-wide permission off disables the stored hashes at the next change
	r.svc.SFTPPasswords = false
	r.must(anna, Request{Action: ActSFTPUpdate, ID: "blog", Account: "anna", Keys: &[]string{edLine(t, "a")}})
	if s := r.cfgFile("sftp", "secret-shadow"); strings.Contains(s, "$6$") {
		t.Errorf("hash still active:\n%s", s)
	}
	if !strings.Contains(r.cfgFile("sftp", "sshd_config"), "PasswordAuthentication no") {
		t.Error("PasswordAuthentication must be off")
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSFTPAccountLifecycle(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	k1, k2 := edLine(t, "one"), edLine(t, "two")
	r.must(anna, sftpCreate("blog", "anna", k1))
	rev1 := labelOf(t, r.service("ws-sftp", "sftp"), "nasportal.sftp.rev")
	if _, err := r.do(anna, sftpCreate("blog", "anna", k2)); model.KindOf(err) != model.KindConflict {
		t.Errorf("duplicate: %v", err)
	}
	r.must(anna, sftpCreate("blog", "ben", k2))
	if rev2 := labelOf(t, r.service("ws-sftp", "sftp"), "nasportal.sftp.rev"); rev2 == rev1 {
		t.Error("a new account must change the revision label (compose then replaces the container)")
	}
	// replace the keys
	rev := labelOf(t, r.service("ws-sftp", "sftp"), "nasportal.sftp.rev")
	r.must(anna, Request{Action: ActSFTPUpdate, ID: "blog", Account: "anna", Keys: &[]string{k2}})
	if labelOf(t, r.service("ws-sftp", "sftp"), "nasportal.sftp.rev") == rev {
		t.Error("changed keys must change the revision")
	}
	if got := r.cfgFile("sftp", "keys-blog.anna"); !strings.Contains(got, strings.Fields(k2)[1]) || strings.Contains(got, strings.Fields(k1)[1]) {
		t.Errorf("keys not replaced: %q", got)
	}
	// the last credential cannot be removed
	if _, err := r.do(anna, Request{Action: ActSFTPUpdate, ID: "blog", Account: "anna", Keys: &[]string{}}); err == nil {
		t.Error("an account without a key or password")
	}
	if _, err := r.do(anna, Request{Action: ActSFTPUpdate, ID: "blog", Account: "ghost", Keys: &[]string{k1}}); model.KindOf(err) != model.KindNotFound {
		t.Errorf("unknown account: %v", err)
	}
	// limits
	for _, l := range []string{"c", "d", "e"} {
		r.must(anna, sftpCreate("blog", l, k1))
	}
	if _, err := r.do(anna, sftpCreate("blog", "f", k1)); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("limit: %v", err)
	}
	// delete
	r.must(anna, Request{Action: ActSFTPDelete, ID: "blog", Account: "ben"})
	if _, err := os.Stat(filepath.Join(r.svc.sftpCfgDir(), "keys-blog.ben")); err == nil {
		t.Error("the key file of a deleted account stays")
	}
	if strings.Contains(r.cfgFile("sftp", "passwd"), "blog.ben") || strings.Contains(r.cfgFile("sftp", "sshd_config"), "blog.ben") {
		t.Error("deleted account still in the configuration")
	}
	for _, l := range []string{"anna", "c", "d", "e"} {
		r.must(anna, Request{Action: ActSFTPDelete, ID: "blog", Account: l})
	}
	// no account left: the container is removed
	calls := r.eng.CallLog()
	if calls[len(calls)-1] != "down ws-sftp" {
		t.Errorf("last call %q", calls[len(calls)-1])
	}
	ctrs, _ := r.eng.Containers(context.Background())
	for _, c := range ctrs {
		if c.Name == "ws-sftp" {
			t.Error("the SFTP container still exists")
		}
	}
	if _, err := r.do(anna, Request{Action: ActSFTPDelete, ID: "blog", Account: "anna"}); model.KindOf(err) != model.KindNotFound {
		t.Errorf("delete twice: %v", err)
	}
}

func labelOf(t *testing.T, sv map[string]any, key string) string {
	t.Helper()
	l, _ := sv["labels"].(map[string]any)
	s, _ := l[key].(string)
	if s == "" {
		t.Fatalf("label %s missing", key)
	}
	return s
}

func TestSFTPIsolationBetweenTenants(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	k := edLine(t, "x")
	r.must(anna, sftpCreate("blog", "anna", k))
	st := func(a model.Actor) error { _, err := r.svc.SFTPStatus(context.Background(), a, "blog"); return err }
	if err := st(anna); err != nil {
		t.Fatal(err)
	}
	if err := st(ben); err != nil {
		t.Errorf("a member with the permission sees the accounts of the own tenant: %v", err)
	}
	if err := st(hans); model.KindOf(err) != model.KindNotFound {
		t.Errorf("foreign status: %v", err)
	}
	if err := st(cora); model.KindOf(err) != model.KindDenied {
		t.Errorf("no permission: %v", err)
	}
	if _, err := r.svc.SFTPLog(context.Background(), hans, "blog"); model.KindOf(err) != model.KindNotFound {
		t.Errorf("foreign log: %v", err)
	}
	for _, req := range []Request{sftpCreate("blog", "evil", k), {Action: ActSFTPDelete, ID: "blog", Account: "anna"},
		{Action: ActSFTPUpdate, ID: "blog", Account: "anna", Keys: &[]string{k}}} {
		if _, err := r.do(hans, req); model.KindOf(err) != model.KindNotFound {
			t.Errorf("%s on a foreign site: %v", req.Action, err)
		}
		if _, err := r.do(cora, req); model.KindOf(err) != model.KindDenied {
			t.Errorf("%s without permission: %v", req.Action, err)
		}
	}
	if n := len(r.site("blog").SFTP); n != 1 {
		t.Errorf("%d accounts", n)
	}
	// the tenant's list shows its own accounts only
	r.must(sys, Request{Action: ActCreate, ID: "shop", Runtime: "node", Tenant: "huber"})
	r.must(hans, sftpCreate("shop", "hans", k))
	ov, _ := r.svc.List(context.Background(), anna)
	if ov.SFTP.Accounts != 1 || !ov.SFTP.Enabled || ov.SFTP.Port != 2022 {
		t.Errorf("anna's overview %+v", ov.SFTP)
	}
	ov, _ = r.svc.List(context.Background(), sys)
	if ov.SFTP.Accounts != 2 {
		t.Errorf("the device admin's overview %+v", ov.SFTP)
	}
	// switched off
	r.svc.SFTP = false
	if _, err := r.do(anna, sftpCreate("blog", "x", k)); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("switched off: %v", err)
	}
	if _, err := r.svc.SFTPStatus(context.Background(), anna, "blog"); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("switched off status: %v", err)
	}
}

func TestSFTPAccountsGoWithTheSite(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	r.must(anna, sftpCreate("blog", "anna", edLine(t, "x")))
	r.must(anna, Request{Action: ActDelete, ID: "blog", Confirm: "blog"})
	calls := r.eng.CallLog()
	if calls[len(calls)-1] != "down ws-sftp" {
		t.Errorf("the SFTP container must go with its last account: %v", calls[len(calls)-3:])
	}
}

func TestSFTPLogAndExposure(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	r.must(sys, Request{Action: ActCreate, ID: "shop", Runtime: "node", Tenant: "huber"})
	k := edLine(t, "x")
	r.must(anna, sftpCreate("blog", "anna", k))
	r.must(hans, sftpCreate("shop", "hans", k))
	r.eng.LogLines = map[string][]string{"ws-sftp": {
		"2026-12-03T09:00:00.000000000Z Server listening on 0.0.0.0 port 2022.",
		"2026-12-03T09:01:00.000000000Z Accepted publickey for blog.anna from 192.168.1.20 port 50000 ssh2: ED25519 SHA256:abc",
		"2026-12-03T09:02:00.000000000Z Failed password for blog.anna from 203.0.113.9 port 50001 ssh2",
		"2026-12-03T09:03:00.000000000Z Accepted publickey for shop.hans from 192.168.1.21 port 50002 ssh2: ED25519 SHA256:def",
		"2026-12-03T09:04:00.000000000Z Invalid user admin from 203.0.113.9 port 50003",
		"2026-12-03T09:05:00.000000000Z Failed password for invalid user root from 203.0.113.9 port 50004 ssh2",
		"2026-12-03T09:06:00.000000000Z Connection closed by authenticating user blog.anna 203.0.113.9 port 50005 [preauth]",
	}}
	l, err := r.svc.SFTPLog(context.Background(), anna, "blog")
	if err != nil {
		t.Fatal(err)
	}
	if len(l) != 2 || l[0].Result != "failed" || l[0].Account != "blog.anna" || l[0].IP != "203.0.113.9" || l[1].Result != "accepted" || l[1].Fingerprint != "SHA256:abc" {
		t.Errorf("log of the tenant: %+v", l)
	}
	for _, e := range l {
		if e.Account == "shop.hans" {
			t.Error("the log shows an account of another tenant")
		}
	}
	// the device administrator also sees attempts with names that belong to nobody
	l, _ = r.svc.SFTPLog(context.Background(), sys, "blog")
	var unknown int
	for _, e := range l {
		if e.Result == "unknown_user" {
			unknown++
		}
	}
	if unknown != 2 {
		t.Errorf("admin sees %d unknown-user events: %+v", unknown, l)
	}
	// at most 50, newest first
	var many []string
	for i := 0; i < 80; i++ {
		many = append(many, "2026-12-03T10:"+twoDigits(i%60)+":00.000000000Z Accepted publickey for blog.anna from 192.168.1.20 port 1 ssh2")
	}
	r.eng.LogLines["ws-sftp"] = many
	if l, _ := r.svc.SFTPLog(context.Background(), anna, "blog"); len(l) != SFTPLogKept || l[0].Time < l[1].Time {
		t.Errorf("%d entries, first %v", len(l), l[0].Time)
	}
	// exposure: read only, from the router's forwards
	net := NewFakeNet()
	r.svc.Net = net
	st, _ := r.svc.SFTPStatus(context.Background(), anna, "blog")
	if st.Exposure.State != "not_forwarded" || st.Port != 2022 || st.Passwords {
		t.Errorf("status %+v", st)
	}
	if got := checkSFTPExposure(RouterInfo{Reachable: true, OwnIPv4: []string{"192.168.1.52"},
		Shares: []assistants.Share{{Protocol: "TCP", External: 2022, Intern: 2022, Target: "192.168.1.52", Active: true}}}, 2022); got.State != "forwarded" {
		t.Errorf("forwarded: %+v", got)
	}
	if got := checkSFTPExposure(RouterInfo{Reachable: true, OwnIPv4: []string{"192.168.1.52"},
		Shares: []assistants.Share{{Protocol: "TCP", External: 2022, Intern: 2022, Target: "192.168.1.99", Active: true}}}, 2022); got.State != "other_device" {
		t.Errorf("other device: %+v", got)
	}
	if got := checkSFTPExposure(RouterInfo{}, 2022); got.State != "unknown" {
		t.Errorf("unknown: %+v", got)
	}
}

func twoDigits(n int) string { return string([]byte{byte('0' + n/10), byte('0' + n%10)}) }

func TestSFTPConfigRefusesSystemAccounts(t *testing.T) {
	_, err := RenderSFTP(SFTPRenderParams{Accounts: []SFTPAccountSpec{{Login: "x.y", UID: 0, GID: 1000, Dir: "/d"}}, Port: 2022, BaseImage: "alpine:3.22", CfgDir: "/c", BuildDir: "/b", HostKeyDir: "/h"})
	if err == nil {
		t.Error("uid 0")
	}
	_, err = RenderSFTP(SFTPRenderParams{Accounts: []SFTPAccountSpec{{Login: "x:y", UID: 1000, GID: 1000, Dir: "/d"}}, Port: 2022, BaseImage: "alpine:3.22", CfgDir: "/c", BuildDir: "/b", HostKeyDir: "/h"})
	if err == nil {
		t.Error("a colon in the login would forge a passwd line")
	}
	_, err = RenderSFTP(SFTPRenderParams{Accounts: []SFTPAccountSpec{{Login: "x.y", UID: 1000, GID: 1000, Dir: "/d"}}, Port: 22, BaseImage: "alpine:3.22", CfgDir: "/c", BuildDir: "/b", HostKeyDir: "/h"})
	if err == nil {
		t.Error("a privileged port")
	}
}

// ---------------- state ----------------

func TestSecretStoreSurvivesRestartAndNeverOverwritesBrokenFile(t *testing.T) {
	r := newRig(t)
	r.enable()
	if err := r.svc.secPut("a", "1"); err != nil {
		t.Fatal(err)
	}
	other := &Service{Config: Config{StateDir: r.svc.StateDir}}
	if v, ok, _ := other.secGet("a"); !ok || v != "1" {
		t.Error("not persisted")
	}
	p := filepath.Join(r.svc.StateDir, "secrets.json")
	os.WriteFile(p, []byte("{broken"), 0o600)
	broken := &Service{Config: Config{StateDir: r.svc.StateDir}}
	if err := broken.secPut("b", "2"); err == nil {
		t.Error("a broken store must not be overwritten")
	}
	if b, _ := os.ReadFile(p); !bytes.Equal(b, []byte("{broken")) {
		t.Error("the broken file was changed")
	}
}

func TestOldStateFileLoads(t *testing.T) {
	r := newRig(t)
	os.MkdirAll(filepath.Dir(r.svc.Store.Path), 0o750)
	os.WriteFile(r.svc.Store.Path, []byte(`{"version":1,"sites":[{"id":"old","name":"Old","tenant":"system","owner":"x","runtime":"static","version":"1.28","domains":[],"env":{},"limits":{"ram_mb":64,"cpus":0.1,"disk_mb":10},"public":false,"state":"stopped","created":"2026-01-01T00:00:00Z","slot":"","port":0,"update":{},"gateway":{"ok":false},"cron":[]}]}`), 0o640)
	st, err := r.svc.Store.Load()
	if err != nil || len(st.Sites) != 1 || st.Sites[0].Databases == nil || st.Sites[0].SFTP == nil {
		t.Fatalf("%+v %v", st, err)
	}
}

// Every site with a database gets its own internal network; the server is attached to each of them, a site is
// never in the network of another one, and the network goes away with the last database or the site.
func TestEachSiteHasItsOwnDatabaseNetwork(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "php"))
	r.must(anna, create("shop", "node"))
	r.must(anna, createDB("blog", "main", EngineMariaDB))
	r.must(anna, createDB("shop", "main", EngineMariaDB))
	for _, id := range []string{"blog", "shop"} {
		n := "ws_" + id + "_db"
		if !r.eng.Networks[n] || !r.eng.Internal[n] {
			t.Errorf("%s must exist and be internal", n)
		}
		if !r.eng.Attached[n]["ws-db-mariadb"] {
			t.Errorf("the database server is not attached to %s: %v", n, r.eng.Attached)
		}
		if len(r.eng.Attached[n]) != 1 {
			t.Errorf("only the server may be attached with ConnectNetwork: %v", r.eng.Attached[n])
		}
		s := r.site(id)
		svc := "web"
		if s.Runtime == "php" {
			svc = "php"
		}
		doc := r.composeOf(s.Project(s.Slot))
		if got := doc["networks"].(map[string]any)["db"].(map[string]any)["name"]; got != n {
			t.Errorf("%s joins %v, want %s", id, got, n)
		}
		if strings.Contains(r.eng.composeOf[s.Project(s.Slot)], `"ws-db"`) {
			t.Errorf("%s must not join the shared ws-db", id)
		}
		_ = svc
	}
	// the server's home network has no site
	if len(r.eng.Attached["ws-db"]) != 0 {
		t.Errorf("no site or tenant container belongs to ws-db: %v", r.eng.Attached["ws-db"])
	}
	// deleting the last database detaches and removes the network of that site only
	r.must(anna, Request{Action: ActDBDelete, ID: "shop", DB: "main", Confirm: "shop_main"})
	if r.eng.Networks["ws_shop_db"] || !r.eng.Networks["ws_blog_db"] {
		t.Errorf("networks after the delete: %v", r.eng.Networks)
	}
	// deleting the site removes its network
	r.must(anna, Request{Action: ActDBDelete, ID: "blog", DB: "main", Confirm: "blog_main"})
	r.must(anna, Request{Action: ActDelete, ID: "blog", Confirm: "blog"})
	if r.eng.Networks["ws_blog_db"] || len(r.eng.Attached["ws_blog_db"]) != 0 {
		t.Error("the database network of a deleted site must go")
	}
}

// A site on the old shared network is moved to its own network by the next start.
func TestLegacySharedDatabaseNetworkIsMigrated(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("blog", "python"))
	r.must(anna, createDB("blog", "main", EngineMariaDB))
	site := r.site("blog")
	p := filepath.Join(r.svc.StateDir, "blog", "compose-"+site.Slot+".yaml")
	b, _ := os.ReadFile(p)
	old := strings.ReplaceAll(string(b), "ws_blog_db", "ws-db")
	if err := os.WriteFile(p, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if !r.svc.legacyDBNet(site, site.Slot) {
		t.Fatal("the legacy network must be detected")
	}
	r.must(anna, Request{Action: ActRestart, ID: "blog"})
	site = r.site("blog")
	if r.svc.legacyDBNet(site, site.Slot) {
		t.Error("the site still uses ws-db")
	}
}

func TestSystemDatabaseNamesAndReservedIDs(t *testing.T) {
	r := newRig(t)
	r.enable()
	r.must(anna, create("information", "python"))
	if _, err := r.do(anna, createDB("information", "schema", EngineMariaDB)); err == nil || !strings.Contains(err.Error(), "system database") {
		t.Errorf("information_schema must be refused: %v", err)
	}
	r.must(anna, create("performance", "python"))
	if _, err := r.do(anna, createDB("performance", "schema", EnginePostgres)); err == nil {
		t.Error("performance_schema must be refused")
	}
	for _, id := range []string{"db", "sftp", "cron", "sftp-build", "sites", "secrets", "tmp"} {
		if err := ValidID(id); err == nil {
			t.Errorf("site ID %q must be reserved", id)
		}
	}
	pg, _ := sqlCreate(EnginePostgres, "my_blog_main", newPassword(32))
	if !strings.Contains(pg, "REVOKE CONNECT ON DATABASE postgres, template1 FROM PUBLIC") {
		t.Errorf("the maintenance databases must be closed to site roles:\n%s", pg)
	}
}

func TestSFTPBindAddressAndLogForgery(t *testing.T) {
	rp := SFTPRenderParams{Accounts: []SFTPAccountSpec{{Login: "blog.anna", UID: 2000, GID: 2000, Dir: "/x"}}, Port: 2022,
		BaseImage: "alpine:3.22", CfgDir: "/c", BuildDir: "/b", HostKeyDir: "/k", Bind: "192.168.1.52"}
	rd, err := RenderSFTP(rp)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rd.Compose, `"192.168.1.52:2022:2022"`) {
		t.Errorf("bind address missing:\n%s", rd.Compose)
	}
	rp.Bind = "evil;host"
	if _, err := RenderSFTP(rp); err == nil {
		t.Error("an invalid bind address must be refused")
	}
	// a user name that contains the text of a log line must not produce an event for another account
	ev := ParseSSHLog([]string{
		"2026-12-03T09:00:00.000000000Z Invalid user Accepted publickey for blog.anna from 10.0.0.1 port 1 ssh2 from 203.0.113.9 port 5",
		"2026-12-03T09:00:01.000000000Z Failed password for invalid user x from 10.0.0.1 port 1 ssh2 from 203.0.113.9 port 5 ssh2",
		"2026-12-03T09:00:02.000000000Z Accepted publickey for blog.anna from 192.168.1.20 port 50000 ssh2: ED25519 SHA256:abc",
	})
	if len(ev) != 1 || ev[0].Result != "accepted" || ev[0].IP != "192.168.1.20" {
		t.Errorf("forged lines were accepted: %+v", ev)
	}
}
