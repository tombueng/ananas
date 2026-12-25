package hosting

// Databases of a site (docs/admin/hosting.md, "Databases"). One shared, hardened
// container per engine (MariaDB, PostgreSQL) serves all sites; each site gets its
// own database and user with rights on that database only. Servers live on the
// internal network ws-db and are attached to a per-site network ws_<id>_db with
// "docker network connect", so sites never share a network. Nothing is published.
//
// Secrets: root and user passwords are random, kept in secrets.json (0600) and
// root-only env files, and never appear in answers, audit, logs or job output;
// only Reveal shows a user password, once. SQL goes through stdin of "docker
// exec", passwords through the environment, never through arguments.

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"math/big"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/model"
)

// DBNetwork is the home network of the database servers (no site is attached to it).
const DBNetwork = "ws-db"

// Limits of the database feature.
const (
	MaxDatabases = 5  // per site
	DumpsKept    = 10 // newest dumps kept per database
	maxDBFull    = 63 // PostgreSQL identifier limit
	revealTTL    = 15 * time.Minute
)

// Actions of Request for databases.
const (
	ActDBCreate   = "db.create"
	ActDBDelete   = "db.delete"
	ActDBPassword = "db.password_reset"
	ActDBDump     = "db.dump"
)

// Database states.
const (
	DBCreating = "creating"
	DBReady    = "ready"
)

// Database is the record of one database of a site; it holds no secret.
type Database struct {
	// Name is the short name chosen by the user; the database and its user are called <site>_<name>.
	Name    string `json:"name"`
	Engine  string `json:"engine"`
	State   string `json:"state"`
	Created string `json:"created"`
	// LastDump is when the last dump file was written (RFC 3339).
	LastDump string `json:"last_dump,omitempty"`
}

var (
	dbNameRe  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,30}$`)
	dbIdentRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	dbPassRe  = regexp.MustCompile(`^[A-Za-z0-9]{16,128}$`)
)

// ValidDBName checks the short name of a database.
func ValidDBName(n string) error {
	if !dbNameRe.MatchString(n) {
		return model.Errorf(model.KindInvalid, "database name must start with a lowercase letter and contain only a-z, 0-9 and _ (1 to 31 characters)")
	}
	return nil
}

// reservedDBNames are the system databases of the engines; no site database may get one of these names.
var reservedDBNames = map[string]bool{"information_schema": true, "performance_schema": true, "mysql": true, "sys": true,
	"postgres": true, "template0": true, "template1": true}

// DBFullName is the name of the database and of its user: the site ID (with - turned into _) and the short name.
func (s Site) DBFullName(short string) string {
	return strings.ReplaceAll(s.ID, "-", "_") + "_" + short
}

func (s Site) dbByName(short string) (Database, bool) {
	for _, d := range s.Databases {
		if d.Name == short {
			return d, true
		}
	}
	return Database{}, false
}

func dbContainer(engine string) string { return "ws-db-" + engine }

// ---------------- secrets ----------------

// newPassword returns n random letters and digits (no look-alikes). The alphabet is safe inside SQL
// strings, env files and URLs, so no quoting rule can ever matter.
func newPassword(n int) string {
	const alphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, n)
	max := big.NewInt(int64(len(alphabet)))
	for i := range b {
		x, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic("hosting: no randomness: " + err.Error())
		}
		b[i] = alphabet[x.Int64()]
	}
	return string(b)
}

// scrub removes every secret from text that may be shown (psql echoes statements in some errors).
func scrub(text string, secrets ...string) string {
	for _, s := range secrets {
		if len(s) >= 8 {
			text = strings.ReplaceAll(text, s, "***")
		}
	}
	return text
}

// ---------------- SQL ----------------

// grantName escapes the wildcard of a database name in GRANT (an underscore matches any character there).
func grantName(full string) string { return strings.ReplaceAll(full, "_", `\_`) }

func checkSQLArgs(full, pw string) error {
	if !dbIdentRe.MatchString(full) {
		return fmt.Errorf("refusing to build SQL for the name %q", full)
	}
	if pw != "" && !dbPassRe.MatchString(pw) {
		return fmt.Errorf("refusing to build SQL with a password that is not plain letters and digits")
	}
	return nil
}

// sqlCreate creates the database and its user. The user may use this database only: no GRANT OPTION, no
// global privilege, at most 20 connections.
func sqlCreate(engine, full, pw string) (string, error) {
	if err := checkSQLArgs(full, pw); err != nil {
		return "", err
	}
	switch engine {
	case EngineMariaDB:
		return "CREATE DATABASE IF NOT EXISTS `" + full + "` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;\n" +
			"CREATE USER '" + full + "'@'%' IDENTIFIED BY '" + pw + "' WITH MAX_USER_CONNECTIONS 20;\n" +
			"GRANT ALL PRIVILEGES ON `" + grantName(full) + "`.* TO '" + full + "'@'%';\n", nil
	case EnginePostgres:
		return `CREATE ROLE "` + full + `" LOGIN PASSWORD '` + pw + `' NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOINHERIT CONNECTION LIMIT 20;` + "\n" +
			`CREATE DATABASE "` + full + `" OWNER "` + full + `" ENCODING 'UTF8' TEMPLATE template0;` + "\n" +
			`REVOKE ALL ON DATABASE "` + full + `" FROM PUBLIC;` + "\n" +
			// the maintenance databases are open to PUBLIC by default: no site role may connect to them (idempotent)
			`REVOKE CONNECT ON DATABASE postgres, template1 FROM PUBLIC;` + "\n", nil
	}
	return "", fmt.Errorf("unknown engine %q", engine)
}

func sqlPassword(engine, full, pw string) (string, error) {
	if err := checkSQLArgs(full, pw); err != nil {
		return "", err
	}
	switch engine {
	case EngineMariaDB:
		return "ALTER USER '" + full + "'@'%' IDENTIFIED BY '" + pw + "';\n", nil
	case EnginePostgres:
		return `ALTER ROLE "` + full + `" PASSWORD '` + pw + `';` + "\n", nil
	}
	return "", fmt.Errorf("unknown engine %q", engine)
}

func sqlDrop(engine, full string) (string, error) {
	if err := checkSQLArgs(full, ""); err != nil {
		return "", err
	}
	switch engine {
	case EngineMariaDB:
		return "DROP DATABASE IF EXISTS `" + full + "`;\nDROP USER IF EXISTS '" + full + "'@'%';\n", nil
	case EnginePostgres:
		return `DROP DATABASE IF EXISTS "` + full + `" WITH (FORCE);` + "\n" + `DROP ROLE IF EXISTS "` + full + `";` + "\n", nil
	}
	return "", fmt.Errorf("unknown engine %q", engine)
}

func sqlSizes(engine string, fulls []string) (string, error) {
	q := make([]string, 0, len(fulls))
	for _, f := range fulls {
		if err := checkSQLArgs(f, ""); err != nil {
			return "", err
		}
		q = append(q, "'"+f+"'")
	}
	list := strings.Join(q, ",")
	switch engine {
	case EngineMariaDB:
		return "SELECT table_schema, COALESCE(SUM(data_length+index_length),0) FROM information_schema.tables WHERE table_schema IN (" + list + ") GROUP BY table_schema;\n", nil
	case EnginePostgres:
		return "SELECT datname, pg_database_size(datname) FROM pg_database WHERE datname IN (" + list + ");\n", nil
	}
	return "", fmt.Errorf("unknown engine %q", engine)
}

// clientArgv is the SQL client inside the container and the name of the variable that carries the root password.
func clientArgv(engine string) (argv []string, pwEnv string) {
	switch engine {
	case EnginePostgres:
		return []string{"psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "-h", "/var/run/postgresql", "-U", "postgres", "-d", "postgres", "-At", "-F", "|"}, "PGPASSWORD"
	}
	return []string{"mariadb", "-uroot", "--batch", "--skip-column-names"}, "MYSQL_PWD"
}

func dumpArgv(engine, full string) (argv []string, pwEnv string) {
	switch engine {
	case EnginePostgres:
		return []string{"pg_dump", "-h", "/var/run/postgresql", "-U", "postgres", "--no-owner", "--no-acl", "-d", full}, "PGPASSWORD"
	}
	return []string{"mariadb-dump", "-uroot", "--single-transaction", "--routines", "--events", "--triggers", "--default-character-set=utf8mb4", full}, "MYSQL_PWD"
}

// ---------------- server container ----------------

// DBRenderParams is what RenderDB needs.
type DBRenderParams struct {
	Engine string
	Image  string
	RAMMB  int
	// DataDir is the data folder on the host (<base>/.db/<engine>), CfgDir the root-owned folder with the generated files.
	DataDir, CfgDir string
	// Password is the root password of the server; it only goes into the root-only env file.
	Password string
}

// RenderDB produces the compose file and the files of one database server.
func RenderDB(p DBRenderParams) (Rendered, error) {
	e, ok := DBEngineByID(p.Engine)
	if !ok {
		return Rendered{}, fmt.Errorf("unknown engine %q", p.Engine)
	}
	if !dbPassRe.MatchString(p.Password) {
		return Rendered{}, fmt.Errorf("invalid root password")
	}
	if p.RAMMB < 64 {
		return Rendered{}, fmt.Errorf("invalid memory limit %d", p.RAMMB)
	}
	name := dbContainer(p.Engine)
	out := Rendered{Project: name, ComposeFile: "compose-" + p.Engine + ".yaml", Files: map[string]string{}}
	cfg := func(n string) string { return p.CfgDir + "/" + n }
	svc := m{
		"image":             p.Image,
		"container_name":    name,
		"user":              strconv.Itoa(e.UID) + ":" + strconv.Itoa(e.UID),
		"read_only":         true,
		"cap_drop":          []string{"ALL"},
		"security_opt":      []string{"no-new-privileges:true"},
		"pids_limit":        512,
		"mem_limit":         fmt.Sprintf("%dm", p.RAMMB),
		"memswap_limit":     fmt.Sprintf("%dm", p.RAMMB),
		"cpus":              1.0,
		"init":              true,
		"restart":           "unless-stopped",
		"stop_grace_period": "60s",
		"networks":          []string{"db"},
		"labels":            m{"nasportal.hosting": "1", "nasportal.hosting.db": p.Engine},
		"logging":           m{"driver": "json-file", "options": m{"max-size": "10m", "max-file": "3"}},
		"ulimits":           m{"nofile": m{"soft": 8192, "hard": 16384}},
		"environment":       m{"TZ": "UTC"},
	}
	switch p.Engine {
	case EngineMariaDB:
		out.Files["mariadb.env"] = "MARIADB_ROOT_PASSWORD=" + p.Password + "\n"
		svc["env_file"] = []string{cfg("mariadb.env")}
		svc["environment"] = m{"TZ": "UTC", "MARIADB_ROOT_HOST": "localhost"}
		svc["tmpfs"] = []string{"/tmp:rw,noexec,nosuid,nodev,size=64m,mode=1777",
			"/run/mysqld:rw,noexec,nosuid,nodev,size=8m,uid=999,gid=999,mode=0755"}
		svc["volumes"] = []m{bind(p.DataDir, "/var/lib/mysql", false)}
		svc["command"] = []string{"--skip-name-resolve", "--skip-symbolic-links", "--local-infile=0", "--performance-schema=OFF",
			"--max-connections=60", "--innodb-buffer-pool-size=" + strconv.Itoa(max(32, p.RAMMB/4)) + "M",
			"--character-set-server=utf8mb4", "--collation-server=utf8mb4_unicode_ci"}
		svc["healthcheck"] = m{"test": []string{"CMD", "healthcheck.sh", "--connect", "--innodb_initialized"},
			"interval": "15s", "timeout": "5s", "retries": 5, "start_period": "180s"}
	case EnginePostgres:
		out.Files["postgres.env"] = "POSTGRES_PASSWORD=" + p.Password + "\n"
		// the superuser cannot log in over the network; every other role uses scram
		out.Files["pg_hba.conf"] = "local all all scram-sha-256\nhost all postgres all reject\nhost all all all scram-sha-256\n"
		svc["env_file"] = []string{cfg("postgres.env")}
		svc["environment"] = m{"TZ": "UTC", "POSTGRES_INITDB_ARGS": "--auth-local=scram-sha-256 --auth-host=scram-sha-256 --encoding=UTF8"}
		svc["tmpfs"] = []string{"/tmp:rw,noexec,nosuid,nodev,size=64m,mode=1777",
			"/var/run/postgresql:rw,noexec,nosuid,nodev,size=8m,uid=70,gid=70,mode=0755"}
		svc["volumes"] = []m{bind(p.DataDir, "/var/lib/postgresql/data", false), bind(cfg("pg_hba.conf"), "/etc/hosting/pg_hba.conf", true)}
		svc["command"] = []string{"postgres", "-c", "hba_file=/etc/hosting/pg_hba.conf", "-c", "listen_addresses=*", "-c", "max_connections=40",
			"-c", "shared_buffers=" + strconv.Itoa(max(16, p.RAMMB/6)) + "MB", "-c", "password_encryption=scram-sha-256"}
		svc["healthcheck"] = m{"test": []string{"CMD-SHELL", "pg_isready -q -h /var/run/postgresql -U postgres"},
			"interval": "15s", "timeout": "5s", "retries": 5, "start_period": "60s"}
	}
	doc := m{
		"name":     name,
		"services": m{"db": svc},
		"networks": m{"db": m{"name": DBNetwork, "external": true}},
	}
	b, err := jsonIndent(doc)
	if err != nil {
		return Rendered{}, err
	}
	out.Compose = "# Written by nasportal (hosting). Do not edit: the next change overwrites this file.\n" + b + "\n"
	return out, nil
}

// ---------------- service plumbing ----------------

type revealEntry struct {
	pw string
	at time.Time
}

type revealState struct {
	mu sync.Mutex
	m  map[string]revealEntry
}

func (s *Service) putReveal(site, db, pw string) {
	s.rev.mu.Lock()
	defer s.rev.mu.Unlock()
	if s.rev.m == nil {
		s.rev.m = map[string]revealEntry{}
	}
	for k, v := range s.rev.m {
		if time.Since(v.at) > revealTTL {
			delete(s.rev.m, k)
		}
	}
	s.rev.m[site+"/"+db] = revealEntry{pw: pw, at: time.Now()}
}

func (s *Service) takeReveal(site, db string) (string, bool) {
	s.rev.mu.Lock()
	defer s.rev.mu.Unlock()
	e, ok := s.rev.m[site+"/"+db]
	delete(s.rev.m, site+"/"+db)
	if !ok || time.Since(e.at) > revealTTL {
		return "", false
	}
	return e.pw, true
}

func (s *Service) dbCfgDir() string { return filepath.Join(s.StateDir, "db") }

func (s *Service) dbDataDir(engine string) string {
	return filepath.Join(s.SysBase, ".db", engine)
}

func (s *Service) dbUnit(engine string, r *Rendered) Unit {
	u := Unit{Project: dbContainer(engine), Dir: s.dbCfgDir(), File: "compose-" + engine + ".yaml"}
	if r != nil {
		u.Compose = r.Compose
	}
	return u
}

func (s *Service) dbRAM(engine string) int {
	if v := s.DBRAMMB[engine]; v > 0 {
		return v
	}
	e, _ := DBEngineByID(engine)
	return e.RAMMB
}

func (s *Service) dbOff() error {
	if !s.Databases {
		return model.Errorf(model.KindUnavailable, "databases are switched off ([hosting] databases)")
	}
	return nil
}

func (s *Service) rootPassword(engine string) (string, error) {
	pw, ok, err := s.secGet("db/" + engine + "/root")
	if err != nil {
		return "", err
	}
	if ok {
		return pw, nil
	}
	pw = newPassword(32)
	if err := s.secPut("db/"+engine+"/root", pw); err != nil {
		return "", err
	}
	return pw, nil
}

// ensureEngine makes sure the database server of the engine runs and is healthy: folder, generated
// files, network, container. It is safe to call often (compose does nothing when nothing changed).
func (s *Service) ensureEngine(ctx context.Context, emit func(string), engine string) error {
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	e, ok := DBEngineByID(engine)
	if !ok {
		return model.Errorf(model.KindInvalid, "unknown database engine %q", engine)
	}
	pw, err := s.rootPassword(engine)
	if err != nil {
		return err
	}
	rd, err := RenderDB(DBRenderParams{Engine: engine, Image: DBImage(engine, s.Images), RAMMB: s.dbRAM(engine),
		DataDir: s.dbDataDir(engine), CfgDir: s.dbCfgDir(), Password: pw})
	if err != nil {
		return err
	}
	if err := s.Host.PrepareDir(s.dbDataDir(engine), e.UID, e.UID, 0o700); err != nil {
		return err
	}
	files := rd.Files
	files[rd.ComposeFile] = rd.Compose
	if err := s.Host.WriteConfig(s.dbCfgDir(), files); err != nil {
		return err
	}
	if err := s.Engine.EnsureInternalNetwork(ctx, DBNetwork); err != nil {
		return err
	}
	emit("starting the " + e.Name + " server (" + dbContainer(engine) + ")")
	if err := s.Engine.Up(ctx, s.dbUnit(engine, &rd)); err != nil {
		return err
	}
	if err := s.waitNames(ctx, emit, []string{dbContainer(engine)}); err != nil {
		return err
	}
	// a recreated container lost its extra networks: attach it to the network of every site that uses it
	if st, err := s.Store.Load(); err == nil {
		for _, x := range st.Sites {
			for _, d := range x.Databases {
				if d.Engine == engine {
					if err := s.Engine.EnsureInternalNetwork(ctx, x.DBNet()); err != nil {
						return err
					}
					if err := s.Engine.ConnectNetwork(ctx, dbContainer(engine), x.DBNet()); err != nil {
						return err
					}
					break
				}
			}
		}
	}
	return nil
}

// attachDBNet gives the site its private database network and attaches the servers of its databases to it
// (only those); with prune, servers of engines the site no longer uses are detached. With no database left the network
// is removed (call it after the containers of the site left it). dbs are the ready databases of the site.
func (s *Service) attachDBNet(ctx context.Context, emit func(string), site Site, dbs []DBBinding, prune bool) error {
	want := map[string]bool{}
	for _, e := range enginesOf(dbs) {
		want[e] = true
	}
	if prune && len(want) == 0 && !s.Engine.NetworkExists(ctx, site.DBNet()) {
		return nil // never had a database: nothing to detach
	}
	for _, e := range DBEngines() {
		if prune && !want[e.ID] {
			if err := s.Engine.DisconnectNetwork(ctx, dbContainer(e.ID), site.DBNet()); err != nil {
				emit("warning: " + err.Error())
			}
		}
	}
	if len(want) == 0 {
		if !prune {
			return nil
		}
		if err := s.Engine.RemoveNetwork(ctx, site.DBNet()); err != nil {
			emit("warning: network " + site.DBNet() + ": " + err.Error())
		}
		return nil
	}
	if err := s.Engine.EnsureInternalNetwork(ctx, site.DBNet()); err != nil {
		return err
	}
	for e := range want {
		if err := s.Engine.ConnectNetwork(ctx, dbContainer(e), site.DBNet()); err != nil {
			return err
		}
	}
	return nil
}

// dropDBNet removes the database network of a site that is deleted (the servers are detached first).
func (s *Service) dropDBNet(ctx context.Context, emit func(string), site Site) {
	_ = s.attachDBNet(ctx, emit, site, nil, true)
}

// maybeStopEngine stops the server when no site has a database on it (the data stays).
func (s *Service) maybeStopEngine(ctx context.Context, emit func(string), engine string) {
	s.dbMu.Lock()
	defer s.dbMu.Unlock()
	st, err := s.Store.Load()
	if err != nil {
		return
	}
	for _, x := range st.Sites {
		for _, d := range x.Databases {
			if d.Engine == engine {
				return
			}
		}
	}
	emit("no database left on " + engine + ": stopping the server (its data stays)")
	if err := s.Engine.Stop(ctx, s.dbUnit(engine, nil)); err != nil {
		emit("warning: " + err.Error())
	}
}

// DBBinding is what a site needs to reach one of its databases.
type DBBinding struct {
	Name, Full, Engine, Host string
	Port                     int
	Password                 string
}

func (s *Service) bindings(site Site) ([]DBBinding, error) {
	var out []DBBinding
	for _, d := range site.Databases {
		if d.State != DBReady {
			continue
		}
		e, _ := DBEngineByID(d.Engine)
		full := site.DBFullName(d.Name)
		pw, ok, err := s.secGet("db/" + full + "/pw")
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, model.Errorf(model.KindUnavailable, "the password of database %s is missing: reset it", full)
		}
		out = append(out, DBBinding{Name: d.Name, Full: full, Engine: d.Engine, Host: dbContainer(d.Engine), Port: e.Port, Password: pw})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// dbEnv is the content of the env file of a site: the first database (by name) gets DB_*, every
// database also DB_<NAME>_*.
func dbEnv(dbs []DBBinding) (content string, names map[string]bool) {
	names = map[string]bool{}
	var b strings.Builder
	put := func(prefix string, d DBBinding) {
		for _, kv := range [][2]string{{"ENGINE", d.Engine}, {"HOST", d.Host}, {"PORT", strconv.Itoa(d.Port)}, {"NAME", d.Full}, {"USER", d.Full}, {"PASSWORD", d.Password}} {
			k := prefix + kv[0]
			names[k] = true
			b.WriteString(k + "=" + kv[1] + "\n")
		}
	}
	for i, d := range dbs {
		if i == 0 {
			put("DB_", d)
		}
		put("DB_"+strings.ToUpper(d.Name)+"_", d)
	}
	return b.String(), names
}

// dbExec runs SQL as the root user of the engine; the SQL goes through standard input.
func (s *Service) dbExec(ctx context.Context, engine, sql string, secrets ...string) (string, error) {
	root, err := s.rootPassword(engine)
	if err != nil {
		return "", err
	}
	argv, pwEnv := clientArgv(engine)
	res, err := s.Engine.ExecWith(ctx, dbContainer(engine), argv, ExecOpts{Env: map[string]string{pwEnv: root}, Stdin: sql})
	out := scrub(strings.TrimSpace(res.Output), append(secrets, root)...)
	if err != nil {
		return out, model.Errorf(model.KindUnavailable, "%s", scrub(err.Error(), append(secrets, root)...))
	}
	if res.ExitCode != 0 {
		return out, model.Errorf(model.KindUnavailable, "the database command failed (exit %d): %s", res.ExitCode, lastLines(out, 4))
	}
	return out, nil
}

// ---------------- requests ----------------

func (s *Service) prepareDB(a access, r Request) (Plan, error) {
	if err := s.dbOff(); err != nil {
		return Plan{}, err
	}
	cur, st, err := s.siteFor(a, r.ID)
	if err != nil {
		return Plan{}, err
	}
	if cur.State != StateRunning && cur.State != StateStopped {
		return Plan{}, model.Errorf(model.KindBusy, "the site is not ready for database changes (%s)", cur.State)
	}
	id := cur.ID
	lock := "hosting:" + id
	switch r.Action {
	case ActDBCreate:
		if cur.Runtime == "static" {
			return Plan{}, model.Errorf(model.KindInvalid, "a static site runs no code that could use a database")
		}
		if err := ValidDBName(r.DB); err != nil {
			return Plan{}, err
		}
		if _, ok := DBEngineByID(r.Engine); !ok {
			return Plan{}, model.Errorf(model.KindInvalid, "unknown engine %q (mariadb or postgres)", r.Engine)
		}
		full := cur.DBFullName(r.DB)
		if reservedDBNames[full] {
			return Plan{}, model.Errorf(model.KindInvalid, "the database name %s is a system database: choose another name", full)
		}
		if len(full) > maxDBFull {
			return Plan{}, model.Errorf(model.KindInvalid, "the database name %s would be longer than %d characters: use a shorter name", full, maxDBFull)
		}
		if len(cur.Databases) >= MaxDatabases {
			return Plan{}, model.Errorf(model.KindInvalid, "at most %d databases per site", MaxDatabases)
		}
		// the full names must be unique on the whole device ("a-b"+"c" and "a"+"b_c" would collide)
		for _, o := range st.Sites {
			for _, d := range o.Databases {
				if o.DBFullName(d.Name) == full {
					return Plan{}, model.Errorf(model.KindConflict, "the database name %s is already in use", full)
				}
			}
		}
		rec := Database{Name: r.DB, Engine: r.Engine, State: DBCreating, Created: nowRFC(s.now())}
		if err := s.Store.Update(func(st *State) error {
			x, ok := st.Find(id)
			if !ok {
				return model.Errorf(model.KindNotFound, "no site %q", id)
			}
			x.Databases = append(x.Databases, rec)
			st.put(x)
			return nil
		}); err != nil {
			return Plan{}, err
		}
		name := r.DB
		return Plan{Title: "Website " + id + ": create database " + full, Lock: lock, Target: id,
			Run: func(ctx context.Context, emit func(string)) error { return s.runDBCreate(ctx, emit, id, name) }}, nil
	}
	db, ok := cur.dbByName(r.DB)
	if !ok || db.State != DBReady {
		return Plan{}, model.Errorf(model.KindNotFound, "no database %q on site %s", r.DB, id)
	}
	full := cur.DBFullName(db.Name)
	name := db.Name
	switch r.Action {
	case ActDBPassword:
		return Plan{Title: "Website " + id + ": new password for database " + full, Lock: lock, Target: id,
			Run: func(ctx context.Context, emit func(string)) error { return s.runDBPassword(ctx, emit, id, name) }}, nil
	case ActDBDump:
		return Plan{Title: "Website " + id + ": dump database " + full, Lock: "hosting-dump:" + full, Target: id,
			Run: func(ctx context.Context, emit func(string)) error { return s.runDBDump(ctx, emit, id, name) }}, nil
	case ActDBDelete:
		if r.Confirm != full {
			return Plan{}, model.Errorf(model.KindInvalid, "type the name of the database (%s) to confirm", full)
		}
		dump := r.DumpFirst
		return Plan{Title: "Website " + id + ": delete database " + full, Lock: lock, Target: id,
			Run: func(ctx context.Context, emit func(string)) error { return s.runDBDelete(ctx, emit, id, name, dump) }}, nil
	}
	return Plan{}, model.Errorf(model.KindInvalid, "unknown action %q", r.Action)
}

// rollSite puts the new environment and network into the containers of the site.
func (s *Service) rollSite(ctx context.Context, emit func(string), id string, mutate func(*Site)) error {
	cur, err := s.get(id)
	if err != nil {
		return err
	}
	if cur.Slot == "" {
		if mutate != nil {
			s.set(id, mutate)
		}
		emit("the site has no running version yet: the database access is set up when it starts")
		return nil
	}
	return s.roll(ctx, emit, id, rollOpts{mutate: mutate, keepStopped: cur.State == StateStopped})
}

func (s *Service) dropRecord(id, short string) {
	_ = s.Store.Update(func(st *State) error {
		x, ok := st.Find(id)
		if !ok {
			return nil
		}
		out := x.Databases[:0:0]
		for _, d := range x.Databases {
			if d.Name != short {
				out = append(out, d)
			}
		}
		x.Databases = out
		st.put(x)
		return nil
	})
}

func (s *Service) runDBCreate(ctx context.Context, emit func(string), id, short string) error {
	site, err := s.get(id)
	if err != nil {
		return err
	}
	db, ok := site.dbByName(short)
	if !ok {
		return model.Errorf(model.KindNotFound, "no database %q", short)
	}
	full := site.DBFullName(short)
	pw := newPassword(32)
	fail := func(e error) error {
		e = model.Errorf(model.KindOf(e), "%s", scrub(e.Error(), pw))
		emit("error: " + e.Error())
		if drop, derr := sqlDrop(db.Engine, full); derr == nil {
			dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			_, _ = s.dbExec(dctx, db.Engine, drop)
			cancel()
		}
		_ = s.secDel("db/" + full + "/pw")
		s.dropRecord(id, short)
		return e
	}
	if err := s.ensureEngine(ctx, emit, db.Engine); err != nil {
		return fail(err)
	}
	sql, err := sqlCreate(db.Engine, full, pw)
	if err != nil {
		return fail(err)
	}
	emit("creating database " + full + " and its user")
	if _, err := s.dbExec(ctx, db.Engine, sql, pw); err != nil {
		return fail(err)
	}
	if err := s.secPut("db/"+full+"/pw", pw); err != nil {
		return fail(err)
	}
	s.set(id, func(x *Site) {
		for i := range x.Databases {
			if x.Databases[i].Name == short {
				x.Databases[i].State = DBReady
			}
		}
	})
	s.putReveal(id, short, pw)
	emit("database " + full + " is ready; its password is shown once in the interface")
	return s.rollSite(ctx, emit, id, nil)
}

func (s *Service) runDBPassword(ctx context.Context, emit func(string), id, short string) error {
	site, err := s.get(id)
	if err != nil {
		return err
	}
	db, ok := site.dbByName(short)
	if !ok {
		return model.Errorf(model.KindNotFound, "no database %q", short)
	}
	full := site.DBFullName(short)
	pw := newPassword(32)
	if err := s.ensureEngine(ctx, emit, db.Engine); err != nil {
		return err
	}
	sql, err := sqlPassword(db.Engine, full, pw)
	if err != nil {
		return err
	}
	if _, err := s.dbExec(ctx, db.Engine, sql, pw); err != nil {
		return err
	}
	if err := s.secPut("db/"+full+"/pw", pw); err != nil {
		return err
	}
	s.putReveal(id, short, pw)
	emit("the password of " + full + " was changed; the new one is shown once in the interface")
	return s.rollSite(ctx, emit, id, nil)
}

func (s *Service) runDBDump(ctx context.Context, emit func(string), id, short string) error {
	site, err := s.get(id)
	if err != nil {
		return err
	}
	db, ok := site.dbByName(short)
	if !ok {
		return model.Errorf(model.KindNotFound, "no database %q", short)
	}
	if err := s.ensureEngine(ctx, emit, db.Engine); err != nil {
		return err
	}
	return s.dumpDB(ctx, emit, site, db)
}

// dumpDB writes <site>/data/dumps/<full>-<time>.sql.gz and keeps the newest DumpsKept of this database.
func (s *Service) dumpDB(ctx context.Context, emit func(string), site Site, db Database) error {
	full := site.DBFullName(db.Name)
	root, err := s.rootPassword(db.Engine)
	if err != nil {
		return err
	}
	uid, gid, err := s.Host.Identity(site.Tenant, site.Owner)
	if err != nil {
		return err
	}
	name := full + "-" + s.now().UTC().Format("20060102T150405Z") + ".sql.gz"
	argv, pwEnv := dumpArgv(db.Engine, full)
	path, err := s.Host.WriteDump(filepath.Join(s.siteDir(site), "data"), uid, gid, full, name, DumpsKept, func(w io.Writer) error {
		gz := gzip.NewWriter(w)
		res, err := s.Engine.ExecWith(ctx, dbContainer(db.Engine), argv, ExecOpts{Env: map[string]string{pwEnv: root}, Stdout: gz})
		if err != nil {
			return model.Errorf(model.KindUnavailable, "%s", scrub(err.Error(), root))
		}
		if res.ExitCode != 0 {
			return model.Errorf(model.KindUnavailable, "the dump failed (exit %d): %s", res.ExitCode, lastLines(scrub(strings.TrimSpace(res.Output), root), 4))
		}
		return gz.Close()
	})
	if err != nil {
		return err
	}
	now := nowRFC(s.now())
	s.set(site.ID, func(x *Site) {
		for i := range x.Databases {
			if x.Databases[i].Name == db.Name {
				x.Databases[i].LastDump = now
			}
		}
	})
	emit("dump written to " + path + " (the newest " + strconv.Itoa(DumpsKept) + " are kept; the folder is part of data/ and so of the site backup)")
	return nil
}

func (s *Service) runDBDelete(ctx context.Context, emit func(string), id, short string, dumpFirst bool) error {
	site, err := s.get(id)
	if err != nil {
		return err
	}
	db, ok := site.dbByName(short)
	if !ok {
		return model.Errorf(model.KindNotFound, "no database %q", short)
	}
	full := site.DBFullName(short)
	if err := s.ensureEngine(ctx, emit, db.Engine); err != nil {
		return err
	}
	if dumpFirst {
		emit("writing a dump first")
		if err := s.dumpDB(ctx, emit, site, db); err != nil {
			return model.Errorf(model.KindOf(err), "no dump, so nothing was deleted: %v", err)
		}
	}
	// first take the access away from the site, then drop the data
	if err := s.rollSite(ctx, emit, id, func(x *Site) {
		out := x.Databases[:0:0]
		for _, d := range x.Databases {
			if d.Name != short {
				out = append(out, d)
			}
		}
		x.Databases = out
	}); err != nil {
		return err
	}
	drop, err := sqlDrop(db.Engine, full)
	if err != nil {
		return err
	}
	emit("dropping database " + full + " and its user")
	if _, err := s.dbExec(ctx, db.Engine, drop); err != nil {
		return model.Errorf(model.KindOf(err), "the site no longer uses %s, but it could not be dropped: %v (drop it by hand in %s)", full, err, dbContainer(db.Engine))
	}
	_ = s.secDel("db/" + full + "/pw")
	s.maybeStopEngine(ctx, emit, db.Engine)
	return nil
}

// ---------------- reading ----------------

// DBInfo is a database as the page shows it. It never contains the password.
type DBInfo struct {
	Name   string `json:"name"`
	Full   string `json:"full"`
	Engine string `json:"engine"`
	State  string `json:"state"`
	// Host and Port are what the site uses inside the database network; User is the database user (same as Full).
	Host      string `json:"host"`
	Port      int    `json:"port"`
	User      string `json:"user"`
	SizeBytes int64  `json:"size_bytes"` // -1 = unknown (server stopped)
	LastDump  string `json:"last_dump,omitempty"`
	Created   string `json:"created"`
	// Revealable: the password of this database can be shown once now (after create or reset).
	Revealable bool `json:"revealable"`
}

// DBEngineState is the database server of one engine.
type DBEngineState struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Image string `json:"image"`
	// State: running, starting, unhealthy, stopped (container exists, switched off), missing (never started or removed).
	State      string  `json:"state"`
	RAMLimitMB int     `json:"ram_limit_mb"`
	MemMB      float64 `json:"mem_mb,omitempty"`
	Databases  int     `json:"databases"`
}

// DBStatus is the answer of the databases tab.
type DBStatus struct {
	Enabled   bool            `json:"enabled"`
	Engines   []DBEngineState `json:"engines"`
	Databases []DBInfo        `json:"databases"`
	// Env lists the environment variables the site finds (names only, never values).
	Env      []string   `json:"env"`
	DumpDir  string     `json:"dump_dir"`
	Dumps    []DumpFile `json:"dumps"`
	MaxCount int        `json:"max_databases"`
	Keep     int        `json:"dumps_kept"`
	Runtime  string     `json:"runtime"`
}

func (s *Service) engineStates(ctx context.Context, visible []Site) []DBEngineState {
	out := []DBEngineState{}
	if !s.Databases {
		return out
	}
	cs, _ := s.Engine.Containers(ctx)
	by := map[string]model.Container{}
	for _, c := range cs {
		by[c.Name] = c
	}
	for _, e := range dbEngines {
		es := DBEngineState{ID: e.ID, Name: e.Name, Image: DBImage(e.ID, s.Images), RAMLimitMB: s.dbRAM(e.ID), State: "missing"}
		if c, ok := by[dbContainer(e.ID)]; ok {
			switch {
			case c.State != "running":
				es.State = "stopped"
			case c.Health == "unhealthy":
				es.State = "unhealthy"
			case c.Health == "starting":
				es.State = "starting"
			default:
				es.State = "running"
			}
			if es.State == "running" {
				cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
				if u, err := s.Engine.Stats(cctx, dbContainer(e.ID)); err == nil {
					es.MemMB = float64(int(u.MemMB*10)) / 10
				}
				cancel()
			}
		}
		for _, x := range visible {
			for _, d := range x.Databases {
				if d.Engine == e.ID {
					es.Databases++
				}
			}
		}
		out = append(out, es)
	}
	return out
}

// DBStatus returns the databases of a site with their sizes.
func (s *Service) DBStatus(ctx context.Context, actor model.Actor, id string) (DBStatus, error) {
	a, err := s.accessOf(actor)
	if err != nil {
		return DBStatus{}, err
	}
	if err := s.dbOff(); err != nil {
		return DBStatus{}, err
	}
	site, _, err := s.siteFor(a, id)
	if err != nil {
		return DBStatus{}, err
	}
	out := DBStatus{Enabled: true, Databases: []DBInfo{}, Env: []string{}, Dumps: []DumpFile{}, MaxCount: MaxDatabases, Keep: DumpsKept,
		Runtime: site.Runtime, DumpDir: filepath.Join(s.siteDir(site), "data", "dumps")}
	out.Engines = s.engineStates(ctx, []Site{site})
	state := map[string]string{}
	for _, e := range out.Engines {
		state[e.ID] = e.State
	}
	sizes := map[string]int64{}
	for _, e := range dbEngines {
		var fulls []string
		for _, d := range site.Databases {
			if d.Engine == e.ID && d.State == DBReady {
				fulls = append(fulls, site.DBFullName(d.Name))
			}
		}
		if len(fulls) == 0 || state[e.ID] != "running" {
			continue
		}
		sql, err := sqlSizes(e.ID, fulls)
		if err != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		res, err := s.dbExec(cctx, e.ID, sql)
		cancel()
		if err != nil {
			continue
		}
		for _, line := range strings.Split(res, "\n") {
			f := strings.FieldsFunc(line, func(r rune) bool { return r == '\t' || r == '|' })
			if len(f) == 2 {
				if n, err := strconv.ParseInt(strings.TrimSpace(f[1]), 10, 64); err == nil {
					sizes[strings.TrimSpace(f[0])] = n
				}
			}
		}
	}
	s.rev.mu.Lock()
	for _, d := range site.Databases {
		e, _ := DBEngineByID(d.Engine)
		full := site.DBFullName(d.Name)
		info := DBInfo{Name: d.Name, Full: full, Engine: d.Engine, State: d.State, Host: dbContainer(d.Engine), Port: e.Port, User: full,
			SizeBytes: -1, LastDump: d.LastDump, Created: d.Created}
		if n, ok := sizes[full]; ok {
			info.SizeBytes = n
		}
		if r, ok := s.rev.m[id+"/"+d.Name]; ok && time.Since(r.at) <= revealTTL {
			info.Revealable = true
		}
		out.Databases = append(out.Databases, info)
	}
	s.rev.mu.Unlock()
	if b, err := s.bindings(site); err == nil && len(b) > 0 {
		_, names := dbEnv(b)
		for k := range names {
			out.Env = append(out.Env, k)
		}
		sort.Strings(out.Env)
	}
	if dumps, err := s.Host.ListDumps(filepath.Join(s.siteDir(site), "data")); err == nil && dumps != nil {
		out.Dumps = dumps
	}
	return out, nil
}

// DBCredentials is what Reveal returns, once.
type DBCredentials struct {
	Name     string `json:"name"`
	Engine   string `json:"engine"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	User     string `json:"user"`
	Password string `json:"password"`
}

// Reveal returns the password of a database that was just created or reset, exactly once. Afterwards
// (or after 15 minutes, or after a restart of the helper) only a new password helps.
func (s *Service) Reveal(ctx context.Context, actor model.Actor, id, short string) (DBCredentials, error) {
	a, err := s.accessOf(actor)
	if err != nil {
		return DBCredentials{}, err
	}
	if err := s.dbOff(); err != nil {
		return DBCredentials{}, err
	}
	site, _, err := s.siteFor(a, id)
	if err != nil {
		return DBCredentials{}, err
	}
	d, ok := site.dbByName(short)
	if !ok || d.State != DBReady {
		return DBCredentials{}, model.Errorf(model.KindNotFound, "no database %q on site %s", short, id)
	}
	pw, ok := s.takeReveal(id, short)
	if !ok {
		return DBCredentials{}, model.Errorf(model.KindNotFound, "the password was already shown (or expired): set a new password")
	}
	e, _ := DBEngineByID(d.Engine)
	full := site.DBFullName(short)
	return DBCredentials{Name: short, Engine: d.Engine, Host: dbContainer(d.Engine), Port: e.Port, Database: full, User: full, Password: pw}, nil
}
