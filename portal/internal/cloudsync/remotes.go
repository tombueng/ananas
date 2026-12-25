package cloudsync

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Kinds of a form field.
const (
	kText     = "text"
	kChoice   = "choice"
	kInt      = "int"
	kURL      = "url"
	kHost     = "host"
	kPEM      = "pem"
	kToken    = "token"
	kPassword = "password"
	kKey      = "key" // an access key or similar: one token without spaces
	kHostKey  = "hostkey"
)

// FieldSpec describes one field of a connection form. The page builds its forms from it.
type FieldSpec struct {
	Key      string   `json:"key"`
	Kind     string   `json:"kind"`
	Secret   bool     `json:"secret,omitempty"`
	Required bool     `json:"required,omitempty"`
	Choices  []string `json:"choices,omitempty"`
	Default  string   `json:"default,omitempty"`
	// conf is the key in rclone.conf (default: Key); "" with meta set = not written to rclone.conf.
	conf string
	// obscure: stored with `rclone obscure`.
	obscure bool
	// meta: kept in remotes.json, not in rclone.conf (bucket) or in the hosts file (host_key).
	meta bool
}

// TypeSpec is one kind of connection.
type TypeSpec struct {
	Type   string      `json:"type"`
	OAuth  bool        `json:"oauth,omitempty"`
	Fields []FieldSpec `json:"fields"`
}

func (f FieldSpec) confKey() string {
	if f.conf != "" {
		return f.conf
	}
	return f.Key
}

var s3Providers = []string{"AWS", "Wasabi", "Minio", "Ceph", "DigitalOcean", "Scaleway", "Other"}

// typeSpecs is the single source of truth for forms and validation.
var typeSpecs = []TypeSpec{
	{Type: "s3", Fields: []FieldSpec{
		{Key: "provider", Kind: kChoice, Required: true, Choices: s3Providers, Default: "AWS"},
		{Key: "endpoint", Kind: kHost},
		{Key: "region", Kind: kText},
		{Key: "bucket", Kind: kText, meta: true},
		{Key: "access_key_id", Kind: kKey, Secret: true, Required: true},
		{Key: "secret_access_key", Kind: kKey, Secret: true, Required: true},
	}},
	{Type: "b2", Fields: []FieldSpec{
		{Key: "bucket", Kind: kText, meta: true},
		{Key: "account", Kind: kKey, Secret: true, Required: true},
		{Key: "key", Kind: kKey, Secret: true, Required: true},
	}},
	{Type: "webdav", Fields: []FieldSpec{
		{Key: "url", Kind: kURL, Required: true},
		{Key: "vendor", Kind: kChoice, Required: true, Choices: []string{"nextcloud", "owncloud", "sharepoint", "sharepoint-ntlm", "fastmail", "other"}, Default: "other"},
		{Key: "user", Kind: kText, Required: true},
		{Key: "pass", Kind: kPassword, Secret: true, Required: true, obscure: true},
	}},
	{Type: "sftp", Fields: []FieldSpec{
		{Key: "host", Kind: kHost, Required: true},
		{Key: "port", Kind: kInt, Default: "22"},
		{Key: "user", Kind: kText, Required: true},
		{Key: "key_pem", Kind: kPEM, Secret: true},
		{Key: "key_passphrase", Kind: kPassword, Secret: true, obscure: true, conf: "key_file_pass"},
		{Key: "pass", Kind: kPassword, Secret: true, obscure: true},
		{Key: "host_key", Kind: kHostKey, meta: true},
	}},
	{Type: "drive", OAuth: true, Fields: []FieldSpec{
		{Key: "token", Kind: kToken, Secret: true, Required: true},
		{Key: "client_id", Kind: kKey},
		{Key: "client_secret", Kind: kKey, Secret: true},
		{Key: "scope", Kind: kChoice, Choices: []string{"drive", "drive.readonly", "drive.file"}, Default: "drive"},
		{Key: "team_drive", Kind: kKey},
		{Key: "root_folder_id", Kind: kKey},
	}},
	{Type: "onedrive", OAuth: true, Fields: []FieldSpec{
		{Key: "token", Kind: kToken, Secret: true, Required: true},
		{Key: "client_id", Kind: kKey},
		{Key: "client_secret", Kind: kKey, Secret: true},
		{Key: "drive_id", Kind: kKey},
		{Key: "drive_type", Kind: kChoice, Choices: []string{"personal", "business", "documentLibrary"}},
	}},
	{Type: "dropbox", OAuth: true, Fields: []FieldSpec{
		{Key: "token", Kind: kToken, Secret: true, Required: true},
		{Key: "client_id", Kind: kKey},
		{Key: "client_secret", Kind: kKey, Secret: true},
	}},
}

// Types returns the connection types with their fields.
func Types() []TypeSpec { return typeSpecs }

// dangerousKey: rclone options that start a program or run a command on this device (the job runs as root).
// The check is by name, case-insensitive: "ssh" (sftp starts the local ssh client with it), anything with
// "command", "cmd", "shell" or "exec", and the options that point at a program.
func dangerousKey(k string) bool {
	k = strings.ToLower(strings.TrimSpace(k))
	if k == "ssh" || k == "password_command" || k == "pass_command" {
		return true
	}
	for _, w := range []string{"command", "cmd", "shell", "exec", "script", "program", "helper"} {
		if strings.Contains(k, w) {
			return true
		}
	}
	return false
}

// unmanaged says why a connection of rclone.conf is not run by the portal: "" = it is a managed one. Only the
// types of typeSpecs are run (a hand-written "local", "alias", "union", "crypt", "combine" or "sftp" with an ssh
// command would reach the files of this device or run programs as root), and none of them may carry an option
// that runs a command.
func unmanaged(sec *confSection) string {
	if sec == nil {
		return "missing"
	}
	t, _ := sec.get("type")
	if _, ok := specOf(t); !ok {
		return "type " + t
	}
	for _, e := range sec.Keys {
		if dangerousKey(e.K) {
			return "option " + e.K
		}
	}
	// an SFTP connection without the key of the server would trust whoever answers
	if t == "sftp" {
		if _, ok := sec.get("known_hosts_file"); !ok {
			return "no host key (sftp_no_hostkey)"
		}
	}
	return ""
}

func specOf(t string) (TypeSpec, bool) {
	for _, s := range typeSpecs {
		if s.Type == t {
			return s, true
		}
	}
	return TypeSpec{}, false
}

var (
	nameRe    = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)
	hostRe    = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?|[0-9A-Fa-f:]{2,45})$`)
	regionRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,60}$`)
	keyRe     = regexp.MustCompile(`^[\x21-\x7e]{1,400}$`)
	hostKeyRe = regexp.MustCompile(`^[A-Za-z0-9.*?,:\[\]!|=/+@_-]+ (ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(256|384|521)|sk-ssh-ed25519@openssh\.com|sk-ecdsa-sha2-nistp256@openssh\.com) [A-Za-z0-9+/=]{20,1000}( [^\x00-\x1f]{0,80})?$`)
)

// ValidName checks the name of a connection or a job.
func ValidName(n string) bool { return nameRe.MatchString(n) }

func fnd(code string, kv ...any) Finding {
	f := Finding{Code: code}
	for i := 0; i+1 < len(kv); i += 2 {
		if f.Args == nil {
			f.Args = map[string]any{}
		}
		f.Args[fmt.Sprint(kv[i])] = kv[i+1]
	}
	return f
}

func plainText(v string, max int) bool {
	if v == "" || utf8.RuneCountInString(v) > max || !utf8.ValidString(v) || v != strings.TrimSpace(v) {
		return false
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// ValidateToken checks the JSON token that `rclone authorize` prints: access_token and refresh_token as strings,
// expiry (if present) as an RFC 3339 time. It accepts the whole text that was copied (the lines around the JSON are
// ignored) and returns the token as one compact line. needRefresh: Google Drive and OneDrive need a refresh token.
func ValidateToken(text string, needRefresh bool) (string, error) {
	text = strings.TrimSpace(text)
	i, j := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if i < 0 || j <= i {
		return "", fmt.Errorf("not a JSON object")
	}
	raw := text[i : j+1]
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return "", fmt.Errorf("not valid JSON")
	}
	str := func(k string) string { s, _ := m[k].(string); return s }
	if str("access_token") == "" {
		return "", fmt.Errorf("access_token missing")
	}
	if needRefresh && str("refresh_token") == "" {
		return "", fmt.Errorf("refresh_token missing")
	}
	if e := str("expiry"); e != "" {
		if _, err := time.Parse(time.RFC3339Nano, e); err != nil {
			return "", fmt.Errorf("expiry is not a time")
		}
	} else if _, has := m["expiry"]; has {
		return "", fmt.Errorf("expiry is not a time")
	}
	for k, v := range m {
		if _, ok := v.(string); !ok {
			if k == "expires_in" {
				continue
			}
			if _, isNum := v.(float64); !isNum {
				return "", fmt.Errorf("unexpected value for %s", k)
			}
		}
	}
	var out bytes.Buffer
	if err := json.Compact(&out, []byte(raw)); err != nil {
		return "", fmt.Errorf("not valid JSON")
	}
	if strings.ContainsAny(out.String(), "\r\n") {
		return "", fmt.Errorf("not valid JSON")
	}
	return out.String(), nil
}

// checkValue validates one value of a field and returns the form in which it is stored (before obscuring).
func checkValue(f FieldSpec, v string, needRefresh bool) (string, *Finding) {
	bad := func(reason string) (string, *Finding) {
		x := fnd("field_invalid", "field", f.Key, "reason", reason)
		return "", &x
	}
	switch f.Kind {
	case kText:
		if !plainText(v, 200) || strings.ContainsAny(v, "\\") {
			return bad("text")
		}
		if f.Key == "region" && !regionRe.MatchString(v) {
			return bad("region")
		}
		if f.Key == "bucket" && !bucketRe.MatchString(v) {
			return bad("bucket")
		}
	case kKey:
		if !keyRe.MatchString(v) {
			return bad("key")
		}
	case kHost:
		if strings.HasPrefix(v, "http://") {
			return bad("https")
		}
		h := strings.TrimSuffix(strings.TrimPrefix(v, "https://"), "/")
		host := h
		if f.Key == "endpoint" && strings.Count(h, ":") == 1 {
			i := strings.LastIndex(h, ":")
			if _, ok := atoiRange(h[i+1:], 1, 65535); !ok {
				return bad("port")
			}
			host = h[:i]
		}
		if !hostRe.MatchString(host) {
			return bad("host")
		}
		if f.Key == "endpoint" {
			return "https://" + h, nil
		}
		return h, nil
	case kURL:
		u, err := url.Parse(v)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(v) > 300 || !plainText(v, 300) || strings.ContainsAny(v, " \\") {
			return bad("url")
		}
		if !hostRe.MatchString(u.Hostname()) {
			return bad("url")
		}
		return v, nil
	case kInt:
		n, ok := atoiRange(v, 1, 65535)
		if !ok {
			return bad("range")
		}
		return fmt.Sprint(n), nil
	case kChoice:
		for _, c := range f.Choices {
			if c == v {
				return v, nil
			}
		}
		return bad("choice")
	case kPassword:
		if v == "" || len(v) > 256 || strings.ContainsAny(v, "\x00\r\n") || !utf8.ValidString(v) {
			return bad("password")
		}
	case kPEM:
		p := strings.TrimSpace(strings.ReplaceAll(v, "\r\n", "\n"))
		if len(p) > 12000 || !strings.HasPrefix(p, "-----BEGIN ") || !strings.Contains(p, "PRIVATE KEY-----") || !strings.Contains(p, "-----END ") || strings.ContainsRune(p, 0) {
			return bad("pem")
		}
		return strings.ReplaceAll(p, "\n", `\n`), nil
	case kToken:
		t, err := ValidateToken(v, needRefresh)
		if err != nil {
			return bad("token: " + err.Error())
		}
		return t, nil
	case kHostKey:
		var lines []string
		for _, l := range strings.Split(strings.ReplaceAll(v, "\r\n", "\n"), "\n") {
			l = strings.TrimSpace(l)
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			if !hostKeyRe.MatchString(l) {
				return bad("hostkey")
			}
			lines = append(lines, l)
		}
		if len(lines) == 0 || len(lines) > 10 {
			return bad("hostkey")
		}
		return strings.Join(lines, "\n"), nil
	}
	if f.Kind == kText || f.Kind == kKey {
		return v, nil
	}
	return v, nil
}

var bucketRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,62}$`)

func atoiRange(s string, lo, hi int) (int, bool) {
	n := 0
	if s == "" || len(s) > 9 {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + int(r-'0')
	}
	return n, n >= lo && n <= hi
}

// remoteChange is the computed result of a remote_save: what goes into rclone.conf.
type remoteChange struct {
	spec     TypeSpec
	existing *confSection
	// set holds values that are final (non-secret and new secrets that need no obscuring)
	set map[string]string
	// obscure holds clear values that must pass `rclone obscure` first (conf key -> clear value)
	obscure     map[string]string
	del         []string
	meta        RemoteMeta
	hostKey     string // known_hosts text for sftp ("" = none stored)
	keepHostKey bool
	newCreds    []string
}

// planRemote validates a RemoteInput against the stored state.
func (s *Service) planRemote(in RemoteInput, c *confFile) (*remoteChange, []Finding, []Finding) {
	var blockers, warnings []Finding
	b := func(code string, kv ...any) { blockers = append(blockers, fnd(code, kv...)) }
	if !nameRe.MatchString(in.Name) {
		b("name_invalid")
		return nil, blockers, warnings
	}
	spec, ok := specOf(in.Type)
	if !ok {
		b("type_unknown", "type", in.Type)
		return nil, blockers, warnings
	}
	ex := c.find(in.Name)
	if in.Create && ex != nil {
		b("remote_exists", "name", in.Name)
		return nil, blockers, warnings
	}
	if !in.Create && ex == nil {
		b("remote_missing", "name", in.Name)
		return nil, blockers, warnings
	}
	if ex != nil {
		if t, _ := ex.get("type"); t != in.Type {
			b("type_change", "name", in.Name)
			return nil, blockers, warnings
		}
	}
	if in.Create && len(c.Sections) >= MaxRemotes {
		b("too_many_remotes", "max", MaxRemotes)
		return nil, blockers, warnings
	}
	known := map[string]FieldSpec{}
	for _, f := range spec.Fields {
		known[f.Key] = f
	}
	for k := range in.Options {
		if f, ok := known[k]; !ok || f.Secret {
			b("field_unknown", "field", k)
		}
	}
	for k := range in.Credentials {
		if f, ok := known[k]; !ok || !f.Secret {
			b("field_unknown", "field", k)
		}
	}
	if len(blockers) > 0 {
		return nil, blockers, warnings
	}
	ch := &remoteChange{spec: spec, existing: ex, set: map[string]string{}, obscure: map[string]string{}}
	var oldMeta RemoteMeta
	oldMeta = s.loadMeta()[in.Name]
	ch.meta = RemoteMeta{Created: oldMeta.Created, LastTest: oldMeta.LastTest}
	ch.meta.Bucket = oldMeta.Bucket
	if ch.meta.Created == 0 {
		ch.meta.Created = s.now().Unix()
	}
	needRefresh := in.Type == "drive" || in.Type == "onedrive"
	has := func(f FieldSpec) bool {
		if ex == nil {
			return false
		}
		_, ok := ex.get(f.confKey())
		return ok
	}
	for _, f := range spec.Fields {
		if f.Secret {
			v := in.Credentials[f.Key]
			if v == "" {
				if f.Required && !has(f) {
					b("field_required", "field", f.Key)
				}
				continue
			}
			val, bad := checkValue(f, v, needRefresh)
			if bad != nil {
				blockers = append(blockers, *bad)
				continue
			}
			if f.obscure {
				ch.obscure[f.confKey()] = val
			} else {
				ch.set[f.confKey()] = val
			}
			ch.newCreds = append(ch.newCreds, f.Key)
			continue
		}
		v := strings.TrimSpace(in.Options[f.Key])
		if v == "" && f.Default != "" && f.Required && in.Create {
			v = f.Default
		}
		if v == "" {
			if f.Required {
				b("field_required", "field", f.Key)
			}
			if f.meta && f.Key == "bucket" {
				ch.meta.Bucket = ""
			}
			if f.Kind == kHostKey {
				ch.hostKey, ch.keepHostKey = "", false
			}
			if !f.meta {
				ch.del = append(ch.del, f.confKey())
			}
			continue
		}
		val, bad := checkValue(f, v, needRefresh)
		if bad != nil {
			blockers = append(blockers, *bad)
			continue
		}
		switch {
		case f.Kind == kHostKey:
			ch.hostKey = val
		case f.meta:
			ch.meta.Bucket = val
		default:
			ch.set[f.confKey()] = val
		}
	}
	get := func(k string) string { return in.Options[k] }
	switch in.Type {
	case "s3":
		if p := get("provider"); p != "" && p != "AWS" && strings.TrimSpace(get("endpoint")) == "" {
			b("endpoint_needed", "provider", p)
		}
	case "sftp":
		hasKey := in.Credentials["key_pem"] != "" || (ex != nil && func() bool { _, ok := ex.get("key_pem"); return ok }())
		hasPass := in.Credentials["pass"] != "" || (ex != nil && func() bool { _, ok := ex.get("pass"); return ok }())
		if !hasKey && !hasPass {
			b("sftp_auth_needed")
		}
		if ch.hostKey == "" {
			// without the key of the server anybody on the way could pose as the server and take the files
			b("sftp_no_hostkey")
		}
	case "drive", "onedrive", "dropbox":
		if in.Type == "onedrive" && strings.TrimSpace(get("drive_id")) == "" {
			warnings = append(warnings, fnd("onedrive_no_drive"))
		}
		if in.Type == "dropbox" && in.Credentials["token"] != "" {
			if _, err := ValidateToken(in.Credentials["token"], true); err != nil {
				warnings = append(warnings, fnd("dropbox_no_refresh"))
			}
		}
	}
	if (get("client_id") != "") != (in.Credentials["client_secret"] != "" || (ex != nil && func() bool { _, ok := ex.get("client_secret"); return ok }())) && spec.OAuth {
		warnings = append(warnings, fnd("client_pair"))
	}
	if len(blockers) > 0 {
		return nil, blockers, warnings
	}
	return ch, nil, warnings
}

// applyRemote writes the connection. obscured maps conf keys to the output of `rclone obscure`.
func (s *Service) applyRemote(name string, ch *remoteChange, c *confFile, obscured map[string]string) error {
	sec := c.find(name)
	if sec == nil {
		sec = &confSection{Name: name}
		c.Sections = append(c.Sections, sec)
	}
	sec.Dirty = true
	sec.set("type", ch.spec.Type)
	if ch.spec.Type == "s3" {
		sec.set("env_auth", "false")
	}
	for _, f := range ch.spec.Fields {
		k := f.confKey()
		if f.meta {
			continue
		}
		if v, ok := ch.set[k]; ok {
			sec.set(k, v)
		} else if v, ok := obscured[k]; ok {
			sec.set(k, v)
		}
	}
	for _, k := range ch.del {
		sec.del(k)
	}
	if ch.spec.Type == "sftp" {
		hostFile := HostsDir + "/" + name
		if ch.hostKey != "" {
			if err := writeAtomic(s.p(hostFile), []byte(ch.hostKey+"\n"), 0o600); err != nil {
				return err
			}
			sec.set("known_hosts_file", hostFile)
		} else {
			sec.del("known_hosts_file")
			_ = removeFile(s.p(hostFile))
		}
	}
	if err := s.saveConf(c); err != nil {
		return err
	}
	meta := s.loadMeta()
	meta[name] = ch.meta
	return s.saveMeta(meta)
}

// obscureAll runs `rclone obscure -` for each value (the clear value goes through stdin, never the command line).
func (s *Service) obscureAll(ctx context.Context, vals map[string]string) (map[string]string, error) {
	out := map[string]string{}
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if s.Run == nil {
			return nil, fmt.Errorf("no way to run rclone")
		}
		o, err := s.Run(ctx, vals[k], s.rclone(), "obscure", "-")
		o = strings.TrimSpace(o)
		if err != nil || o == "" || strings.ContainsAny(o, " \n\t") {
			return nil, fmt.Errorf("rclone obscure failed")
		}
		out[k] = o
	}
	return out, nil
}

// ---------------------------------------------------------------- view

// secretKeysOf returns the conf keys of the secret fields of a type.
func secretKeysOf(t string) map[string]bool {
	out := map[string]bool{}
	if sp, ok := specOf(t); ok {
		for _, f := range sp.Fields {
			if f.Secret {
				out[f.confKey()] = true
			}
		}
	}
	return out
}

// viewRemote builds the page's view of a section: never a secret.
func (s *Service) viewRemote(sec *confSection, meta RemoteMeta, usedBy []string) RemoteView {
	t, _ := sec.get("type")
	v := RemoteView{Name: sec.Name, Type: t, Options: map[string]string{}, Has: map[string]bool{}, UsedBy: usedBy,
		Bucket: meta.Bucket, Created: meta.Created, LastTest: meta.LastTest}
	if v.UsedBy == nil {
		v.UsedBy = []string{}
	}
	spec, ok := specOf(t)
	v.Managed = ok && unmanaged(sec) == ""
	if !ok {
		return v
	}
	for _, f := range spec.Fields {
		if f.Secret {
			if _, has := sec.get(f.confKey()); has {
				v.Has[f.Key] = true
			}
			continue
		}
		if f.meta {
			continue
		}
		if val, has := sec.get(f.confKey()); has {
			v.Options[f.Key] = val
		}
	}
	if t == "s3" || t == "b2" {
		v.Options["bucket"] = meta.Bucket
	}
	if t == "sftp" {
		if b, err := readFile(s.p(HostsDir + "/" + sec.Name)); err == nil {
			v.Options["host_key"] = strings.TrimSpace(string(b))
		}
	}
	return v
}

// secretValues returns every secret value stored for a connection (and the parts of a token), for masking.
func secretValues(sec *confSection) []string {
	if sec == nil {
		return nil
	}
	t, _ := sec.get("type")
	keys := secretKeysOf(t)
	if t == "" {
		keys = map[string]bool{"token": true, "pass": true, "key": true, "secret_access_key": true, "access_key_id": true, "client_secret": true, "key_pem": true, "account": true}
	}
	var out []string
	for k := range keys {
		v, ok := sec.get(k)
		if !ok || len(v) < 4 {
			continue
		}
		out = append(out, v)
		if k == "token" {
			var m map[string]any
			if json.Unmarshal([]byte(v), &m) == nil {
				for _, x := range m {
					if str, ok := x.(string); ok && len(str) >= 8 {
						out = append(out, str)
					}
				}
			}
		}
		if k == "key_pem" {
			out = append(out, strings.ReplaceAll(v, `\n`, "\n"))
		}
	}
	return out
}
