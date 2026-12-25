package updater

import (
	"fmt"
	"strconv"
	"strings"

	"ananas-appupdate/internal/registry"
)

var databaseNames = []string{"postgres", "postgis", "pgvector", "timescale", "mariadb", "mysql", "percona",
	"mongo", "influxdb", "elasticsearch", "opensearch", "clickhouse", "couchdb", "redis", "valkey"}

// isDatabase reports images whose major version changes the data format.
func isDatabase(ref string) bool {
	r, err := registry.Parse(ref)
	if err != nil {
		return false
	}
	last := r.Repo[strings.LastIndex(r.Repo, "/")+1:]
	for _, n := range databaseNames {
		if strings.Contains(last, n) {
			return true
		}
	}
	return false
}

// version returns the numbers at the start of a tag: "v3.31.0" → 3,31,0;
// "version-6.7.14" → 6,7,14; "18-alpine" → 18; "latest" → nothing.
func version(tag string) []int {
	tag = strings.TrimPrefix(strings.TrimPrefix(tag, "version-"), "v")
	var out []int
	for {
		i := 0
		for i < len(tag) && tag[i] >= '0' && tag[i] <= '9' {
			i++
		}
		if i == 0 || i > 12 {
			return out
		}
		n, _ := strconv.Atoi(tag[:i])
		out = append(out, n)
		if i >= len(tag) || tag[i] != '.' {
			return out
		}
		tag = tag[i+1:]
	}
}

func tagOf(ref string) string {
	r, err := registry.Parse(ref)
	if err != nil {
		return ""
	}
	return r.Tag
}

func sameRepo(a, b string) bool {
	x, e1 := registry.Parse(a)
	y, e2 := registry.Parse(b)
	return e1 == nil && e2 == nil && x.Host == y.Host && x.Repo == y.Repo
}

// older reports whether tag a is a lower version than tag b.
func older(a, b string) bool {
	x, y := version(a), version(b)
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			return x[i] < y[i]
		}
	}
	return false
}

// forbidden returns why a change from ref old to ref new (equal refs = new
// digest of the same tag) must never happen automatically, or "".
func forbidden(oldRef, newRef string) string {
	a, b := version(tagOf(oldRef)), version(tagOf(newRef))
	if isDatabase(oldRef) || isDatabase(newRef) {
		switch {
		case !sameRepo(oldRef, newRef):
			return "anderes Datenbank-Image"
		case len(a) == 0 || len(b) == 0:
			return "Datenbank ohne feste Hauptversion im Tag: ein neues Image könnte eine neue Hauptversion sein"
		case a[0] != b[0]:
			return fmt.Sprintf("neue Datenbank-Hauptversion (%d → %d)", a[0], b[0])
		}
	}
	// Nextcloud can only upgrade one major version at a time.
	if r, err := registry.Parse(newRef); err == nil && r.Repo == "library/nextcloud" && len(a) > 0 && len(b) > 0 && b[0] > a[0]+1 {
		return fmt.Sprintf("Nextcloud kann keine Hauptversion überspringen (%d → %d)", a[0], b[0])
	}
	return ""
}

var majorVars = []string{"PG_MAJOR", "MARIADB_VERSION", "MARIADB_MAJOR", "MYSQL_MAJOR", "MONGO_MAJOR", "REDIS_VERSION", "VALKEY_VERSION"}

// envMajorChange compares the version variables of two database images.
func envMajorChange(oldImg, newImg Image) string {
	get := func(i Image, k string) string {
		for _, e := range i.Config.Env {
			if v, ok := strings.CutPrefix(e, k+"="); ok {
				if _, rest, epoch := strings.Cut(v, ":"); epoch {
					v = rest // "1:11.8.10+maria"
				}
				return v
			}
		}
		return ""
	}
	for _, k := range majorVars {
		a, b := version(get(oldImg, k)), version(get(newImg, k))
		if len(a) > 0 && len(b) > 0 && a[0] != b[0] {
			return fmt.Sprintf("das neue Image hat eine andere Datenbank-Hauptversion (%s %d → %d)", k, a[0], b[0])
		}
	}
	return ""
}

func short(digest string) string {
	d := strings.TrimPrefix(digest, "sha256:")
	if len(d) > 12 {
		d = d[:12]
	}
	return d
}

func hasDigest(repoDigests []string, digest string) bool {
	for _, d := range repoDigests {
		if strings.HasSuffix(d, "@"+digest) {
			return true
		}
	}
	return false
}
