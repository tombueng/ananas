package hosting

import (
	"embed"
	"fmt"
	"regexp"
	"strings"

	"nasportal/internal/model"
)

//go:embed templates
var templateFS embed.FS

// Runtime describes one kind of site.
type Runtime struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Versions []string `json:"versions"`
	Default  string   `json:"default"`
	// Image is the image of the main container with %s for the version.
	Image string `json:"image"`
	// Starter says whether a starter template (welcome page / hello app) exists.
	Starter bool `json:"starter"`
	// EntryHelp: what the "entry" setting means ("" = none).
	EntryHelp string `json:"entry_help,omitempty"`
}

// runtimes is the central table of runtimes and image tags. Every tag is fixed
// here; [hosting.images] overrides single entries.
var runtimes = []Runtime{
	{ID: "static", Name: "Static files (nginx)", Versions: []string{"1.28", "1.27"}, Default: "1.28", Image: "nginx:%s-alpine", Starter: true},
	{ID: "php", Name: "PHP (php-fpm + nginx)", Versions: []string{"8.4", "8.3", "8.2"}, Default: "8.3", Image: "php:%s-fpm-alpine", Starter: true},
	{ID: "python", Name: "Python (gunicorn)", Versions: []string{"3.13", "3.12", "3.11"}, Default: "3.12", Image: "python:%s-slim", Starter: true,
		EntryHelp: "module:app (WSGI) or asgi:module:app"},
	{ID: "node", Name: "Node.js", Versions: []string{"24", "22", "20"}, Default: "22", Image: "node:%s-alpine", Starter: true,
		EntryHelp: "server.js or npm run start"},
	{ID: "java", Name: "Java (JRE, jar/war)", Versions: []string{"25", "21", "17"}, Default: "21", Image: "eclipse-temurin:%s-jre-alpine", Starter: false,
		EntryHelp: "name of the .jar or .war file"},
}

// Runtimes returns the runtime table.
func Runtimes() []Runtime { return append([]Runtime(nil), runtimes...) }

// RuntimeByID finds a runtime.
func RuntimeByID(id string) (Runtime, bool) {
	for _, r := range runtimes {
		if r.ID == id {
			return r, true
		}
	}
	return Runtime{}, false
}

// CheckRuntime validates runtime and version; an empty version means the default.
func CheckRuntime(id, version string) (string, error) {
	r, ok := RuntimeByID(id)
	if !ok {
		return "", model.Errorf(model.KindInvalid, "unknown runtime %q (static, php, python, node or java)", id)
	}
	if version == "" {
		return r.Default, nil
	}
	for _, v := range r.Versions {
		if v == version {
			return version, nil
		}
	}
	return "", model.Errorf(model.KindInvalid, "%s version %q is not offered (%s)", id, version, strings.Join(r.Versions, ", "))
}

var imageRe = regexp.MustCompile(`^[a-z0-9][a-z0-9./_-]{0,100}(:[A-Za-z0-9._-]{1,128})?(@sha256:[a-f0-9]{64})?$`)

// ValidImage checks an image reference given in the configuration.
func ValidImage(ref string) bool { return imageRe.MatchString(ref) }

// ImageFor returns the image of runtime and version. overrides maps
// "<runtime>-<version>" or "<runtime>" to a reference (the configuration).
func ImageFor(runtime, version string, overrides map[string]string) string {
	if o := overrides[runtime+"-"+version]; o != "" {
		return o
	}
	if o := overrides[runtime]; o != "" {
		return o
	}
	r, _ := RuntimeByID(runtime)
	return fmt.Sprintf(r.Image, version)
}

// WebImage is the nginx image in front of php-fpm.
func WebImage(overrides map[string]string) string {
	r, _ := RuntimeByID("static")
	return ImageFor("static", r.Default, overrides)
}

// Images lists the services and images a site uses (service name -> reference).
func Images(s Site, overrides map[string]string) map[string]string {
	m := map[string]string{}
	switch s.Runtime {
	case "php":
		m["php"] = ImageFor("php", s.Version, overrides)
		m["web"] = WebImage(overrides)
	default:
		m["web"] = ImageFor(s.Runtime, s.Version, overrides)
	}
	return m
}

// Starter returns the files of a starter template (relative name -> content).
func Starter(runtime, template string) map[string][]byte {
	out := map[string][]byte{}
	if template == "empty" {
		return out
	}
	add := func(dir, name string) {
		if b, err := templateFS.ReadFile("templates/" + dir + "/" + name); err == nil {
			out[name] = b
		}
	}
	switch runtime {
	case "static":
		add("static", "index.html")
	case "php":
		add("php", "index.php")
	case "python":
		add("python", "app.py")
	case "node":
		add("node", "server.js")
	case "java":
		add("java", "README.txt")
	}
	return out
}

// Templates are the starter templates offered by the wizard.
func Templates() []string { return []string{"welcome", "empty"} }

func tmpl(name string) string {
	b, err := templateFS.ReadFile("templates/" + name)
	if err != nil {
		panic("hosting: missing embedded template " + name)
	}
	return string(b)
}

// ---------------- database servers and SFTP ----------------

// Database engines (shared servers, one container per engine on the device).
const (
	EngineMariaDB  = "mariadb"
	EnginePostgres = "postgres"
)

// DBEngine describes one shared database server.
type DBEngine struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Image is the default image (overridden with [hosting.images] <id>).
	Image string `json:"image"`
	// Port is the port inside the database network.
	Port int `json:"port"`
	// UID is the user and group the server runs as (the numeric IDs of the images).
	UID int `json:"-"`
	// RAMMB is the default memory limit of the container.
	RAMMB int `json:"ram_mb"`
}

// dbEngines is the central table of the database servers and their image tags.
var dbEngines = []DBEngine{
	{ID: EngineMariaDB, Name: "MariaDB", Image: "mariadb:11.4", Port: 3306, UID: 999, RAMMB: 512},
	{ID: EnginePostgres, Name: "PostgreSQL", Image: "postgres:17-alpine", Port: 5432, UID: 70, RAMMB: 384},
}

// SFTPBaseImage is the image the SFTP container is built from (Alpine plus openssh-server);
// [hosting.images] sftp overrides it.
const SFTPBaseImage = "alpine:3.22"

// DBEngines returns the table of database servers.
func DBEngines() []DBEngine { return append([]DBEngine(nil), dbEngines...) }

// DBEngineByID finds an engine.
func DBEngineByID(id string) (DBEngine, bool) {
	for _, e := range dbEngines {
		if e.ID == id {
			return e, true
		}
	}
	return DBEngine{}, false
}

// DBImage is the image of an engine with the overrides of the configuration applied.
func DBImage(engine string, overrides map[string]string) string {
	if o := overrides[engine]; o != "" {
		return o
	}
	e, _ := DBEngineByID(engine)
	return e.Image
}

// SFTPImage is the base image of the SFTP container.
func SFTPImage(overrides map[string]string) string {
	if o := overrides["sftp"]; o != "" {
		return o
	}
	return SFTPBaseImage
}
