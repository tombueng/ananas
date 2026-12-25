package hosting

// SFTP access to the files of a site (docs/admin/hosting.md, "File access"). One small
// container for the whole device runs OpenSSH with internal-sftp only: every account
// is chrooted to /sftp/<login>, where just www and data (writable, as the uid/gid of
// the site) and logs (read only) of ONE site are mounted. The generated configuration
// is mounted read-only, so nothing inside can change who may log in; the host's own
// sshd is not touched. The container exists while at least one account exists.
//
// Logins use an SSH key (ed25519, or RSA with at least 3072 bits). Passwords only
// when [hosting] sftp_passwords is set; stored as SHA-512 crypt hashes in the secret store.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/bits"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"nasportal/internal/auth"
	"nasportal/internal/model"
)

// Names and limits of the SFTP feature.
const (
	SFTPContainer = "ws-sftp"
	SFTPNetwork   = "ws-sftp"
	// SFTPInnerPort is the port of sshd inside the container (not below 1024, so no capability is needed).
	SFTPInnerPort = 2022
	// DefaultSFTPPort is the port on the host. 22 is the host's sshd, 2200 the rescue SSH, 2222 the unlock of the encrypted disk.
	DefaultSFTPPort = 2022

	MaxSFTPAccounts       = 5  // per site
	MaxSFTPAccountsTotal  = 50 // per device
	MaxSFTPKeys           = 10 // per account
	MinRSABits            = 3072
	maxRSABits            = 16384
	minSFTPPassword       = 12
	maxSFTPPassword       = 128
	sftpLoginMax          = 48
	SFTPLogKept           = 50
	sftpLogScan           = 2000
	ActSFTPCreate         = "sftp.account_create"
	ActSFTPUpdate         = "sftp.account_update"
	ActSFTPDelete         = "sftp.account_delete"
	sftpLock              = "hosting-sftp"
	sftpExposureCacheSecs = 60
)

// SFTPKey is a validated public key. Line is the normalised "type base64" form that goes into the
// authorized-keys file (never options, never a comment).
type SFTPKey struct {
	Line        string `json:"key"`
	Type        string `json:"type"`
	Bits        int    `json:"bits"`
	Fingerprint string `json:"fingerprint"`
	Comment     string `json:"comment,omitempty"`
}

// SFTPAccount is one login of a site. It holds no secret (the password hash is in the secret store).
type SFTPAccount struct {
	// Label is the part chosen by the user; Login is what the SFTP client uses: <site>.<label>.
	Label    string    `json:"label"`
	Login    string    `json:"login"`
	Keys     []SFTPKey `json:"keys"`
	Password bool      `json:"password"`
	Created  string    `json:"created"`
}

func cloneAccounts(in []SFTPAccount) []SFTPAccount {
	out := make([]SFTPAccount, 0, len(in))
	for _, a := range in {
		a.Keys = append([]SFTPKey{}, a.Keys...)
		out = append(out, a)
	}
	return out
}

var sftpLabelRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,23}$`)

// ValidSFTPLabel checks the account label.
func ValidSFTPLabel(l string) error {
	if !sftpLabelRe.MatchString(l) || strings.HasSuffix(l, "-") {
		return model.Errorf(model.KindInvalid, "account name must start with a lowercase letter and contain only a-z, 0-9 and - (1 to 24 characters, no trailing -)")
	}
	return nil
}

// SFTPLogin is the login name of an account: the site ID and the label, joined by a dot (neither may contain one,
// so two accounts can never share a name).
func (s Site) SFTPLogin(label string) string { return s.ID + "." + label }

func (s Site) sftpByLabel(label string) (SFTPAccount, bool) {
	for _, a := range s.SFTP {
		if a.Label == label {
			return a, true
		}
	}
	return SFTPAccount{}, false
}

// ---------------- keys ----------------

func wireString(b []byte) (val, rest []byte, ok bool) {
	if len(b) < 4 {
		return nil, nil, false
	}
	n := binary.BigEndian.Uint32(b)
	if uint64(n) > uint64(len(b)-4) {
		return nil, nil, false
	}
	return b[4 : 4+n], b[4+n:], true
}

// ParseSFTPKey validates one line of the authorized-keys format: exactly "ssh-ed25519 <base64>" or
// "ssh-rsa <base64>" with an optional comment. Options in front of the key (command=, from=, ...) are refused,
// so a key line can never change what the login does; an RSA key needs at least 3072 bits.
func ParseSFTPKey(line string) (SFTPKey, error) {
	bad := func(format string, a ...any) (SFTPKey, error) {
		return SFTPKey{}, model.Errorf(model.KindInvalid, format, a...)
	}
	if strings.ContainsAny(line, "\r\n\x00") {
		return bad("a key must be a single line")
	}
	line = strings.TrimSpace(line)
	if line == "" || len(line) > 8192 {
		return bad("a key must have 1 to 8192 characters")
	}
	f := strings.Fields(line)
	typ := f[0]
	if typ != "ssh-ed25519" && typ != "ssh-rsa" {
		if strings.ContainsAny(typ, `="`) || strings.Contains(typ, ",") {
			return bad("options in front of a key are not allowed: paste only the line from the .pub file (ssh-ed25519 AAAA… or ssh-rsa AAAA…)")
		}
		return bad("only ssh-ed25519 keys and ssh-rsa keys with %d bits or more are accepted", MinRSABits)
	}
	if len(f) < 2 {
		return bad("the key is missing after %s", typ)
	}
	blob, err := base64.StdEncoding.DecodeString(f[1])
	if err != nil {
		return bad("the key is not valid base64")
	}
	t, rest, ok := wireString(blob)
	if !ok || string(t) != typ {
		return bad("the key data does not match the type %s", typ)
	}
	k := SFTPKey{Type: typ}
	switch typ {
	case "ssh-ed25519":
		pub, rest, ok := wireString(rest)
		if !ok || len(pub) != 32 || len(rest) != 0 {
			return bad("not a valid ssh-ed25519 key")
		}
		k.Bits = 256
	case "ssh-rsa":
		e, rest, ok := wireString(rest)
		if !ok {
			return bad("not a valid ssh-rsa key")
		}
		n, rest, ok := wireString(rest)
		if !ok || len(rest) != 0 {
			return bad("not a valid ssh-rsa key")
		}
		for len(n) > 0 && n[0] == 0 {
			n = n[1:]
		}
		for len(e) > 0 && e[0] == 0 {
			e = e[1:]
		}
		if len(n) == 0 || len(e) == 0 || e[len(e)-1]&1 == 0 {
			return bad("not a valid ssh-rsa key")
		}
		k.Bits = (len(n)-1)*8 + bits.Len8(n[0])
		if k.Bits < MinRSABits {
			return bad("this RSA key has only %d bits: %d or more are required (or use ed25519)", k.Bits, MinRSABits)
		}
		if k.Bits > maxRSABits {
			return bad("RSA keys over %d bits are not accepted", maxRSABits)
		}
	}
	sum := sha256.Sum256(blob)
	k.Fingerprint = "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
	k.Line = typ + " " + f[1]
	if len(f) > 2 {
		c := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, strings.Join(f[2:], " "))
		if utf8.RuneCountInString(c) > 64 {
			c = string([]rune(c)[:64])
		}
		k.Comment = c
	}
	return k, nil
}

// ParseSFTPKeys validates a list (at most MaxSFTPKeys, duplicates removed).
func ParseSFTPKeys(lines []string) ([]SFTPKey, error) {
	out := []SFTPKey{}
	seen := map[string]bool{}
	for i, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		k, err := ParseSFTPKey(l)
		if err != nil {
			return nil, model.Errorf(model.KindInvalid, "key %d: %v", i+1, err)
		}
		if !seen[k.Line] {
			seen[k.Line] = true
			out = append(out, k)
		}
	}
	if len(out) > MaxSFTPKeys {
		return nil, model.Errorf(model.KindInvalid, "at most %d keys per account", MaxSFTPKeys)
	}
	return out, nil
}

func checkSFTPPassword(p string) error {
	if utf8.RuneCountInString(p) < minSFTPPassword || len(p) > maxSFTPPassword {
		return model.Errorf(model.KindInvalid, "the password needs %d to %d characters", minSFTPPassword, maxSFTPPassword)
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return model.Errorf(model.KindInvalid, "the password must not contain control characters")
		}
	}
	return nil
}

func hashSFTPPassword(p string) (string, error) {
	const alphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	salt := make([]byte, 16)
	for i, c := range []byte(newPassword(16)) {
		salt[i] = alphabet[int(c)%len(alphabet)]
	}
	return auth.HashSHA512(p, string(salt))
}

// ---------------- rendering ----------------

// SFTPAccountSpec is one login as the container needs it.
type SFTPAccountSpec struct {
	Login    string
	UID, GID int
	// Dir is the site folder (www, data, logs below it).
	Dir  string
	Keys []SFTPKey
	// Hash is a crypt hash; empty = no password login for this account.
	Hash string
}

// SFTPRenderParams is everything RenderSFTP needs.
type SFTPRenderParams struct {
	Accounts  []SFTPAccountSpec
	Port      int
	Passwords bool
	BaseImage string
	// Bind is the host address the port is published on (empty = 127.0.0.1).
	Bind string
	// CfgDir holds the generated files, BuildDir the Dockerfile, HostKeyDir the persistent host key.
	CfgDir, BuildDir, HostKeyDir string
}

// RenderSFTP produces the compose file, the configuration and the Dockerfile of the SFTP container.
func RenderSFTP(p SFTPRenderParams) (Rendered, error) {
	if len(p.Accounts) == 0 {
		return Rendered{}, fmt.Errorf("no accounts")
	}
	if p.Port < 1024 || p.Port > 65535 {
		return Rendered{}, fmt.Errorf("invalid port %d", p.Port)
	}
	if p.Bind != "" {
		if ip, err := netip.ParseAddr(p.Bind); err != nil || !ip.Is4() {
			return Rendered{}, fmt.Errorf("invalid bind address %q (an IPv4 address)", p.Bind)
		}
	}
	if !ValidImage(p.BaseImage) {
		return Rendered{}, fmt.Errorf("invalid image %q", p.BaseImage)
	}
	accts := append([]SFTPAccountSpec(nil), p.Accounts...)
	sort.Slice(accts, func(i, j int) bool { return accts[i].Login < accts[j].Login })
	out := Rendered{Project: SFTPContainer, ComposeFile: "compose.yaml", Files: map[string]string{}, Build: map[string]string{}}
	cfg := func(n string) string { return p.CfgDir + "/" + n }

	var passwd, group, shadow, allow strings.Builder
	passwd.WriteString("root:x:0:0:root:/root:/sbin/nologin\nsshd:x:74:74:sshd:/var/empty:/sbin/nologin\n")
	group.WriteString("root:x:0:\nsshd:x:74:\n")
	shadow.WriteString("root:*:19000:0:99999:7:::\nsshd:*:19000:0:99999:7:::\n")
	gids := map[int]bool{}
	var logins []string
	for _, a := range accts {
		if a.UID < 1000 || a.GID < 100 {
			return Rendered{}, fmt.Errorf("refusing account %s with uid %d gid %d", a.Login, a.UID, a.GID)
		}
		if strings.ContainsAny(a.Login, ":\n /") {
			return Rendered{}, fmt.Errorf("invalid login %q", a.Login)
		}
		fmt.Fprintf(&passwd, "%s:x:%d:%d:SFTP account:/:/sbin/nologin\n", a.Login, a.UID, a.GID)
		if !gids[a.GID] {
			gids[a.GID] = true
			fmt.Fprintf(&group, "g%d:x:%d:\n", a.GID, a.GID)
		}
		h := "*"
		if p.Passwords && a.Hash != "" {
			if strings.ContainsAny(a.Hash, ":\n") {
				return Rendered{}, fmt.Errorf("invalid password hash")
			}
			h = a.Hash
		}
		fmt.Fprintf(&shadow, "%s:%s:19000:0:99999:7:::\n", a.Login, h)
		var ks strings.Builder
		for _, k := range a.Keys {
			ks.WriteString(k.Line + "\n")
		}
		out.Files["keys-"+a.Login] = ks.String()
		logins = append(logins, a.Login)
		allow.WriteString(" " + a.Login)
	}
	pwAuth := "no"
	if p.Passwords {
		pwAuth = "yes"
	}
	out.Files["passwd"], out.Files["group"], out.Files["secret-shadow"] = passwd.String(), group.String(), shadow.String()
	out.Files["sshd_config"] = fmt.Sprintf(`# Written by nasportal (hosting). Do not edit.
Port %d
HostKey /hostkeys/ssh_host_ed25519_key
PidFile none
LogLevel VERBOSE
PermitRootLogin no
StrictModes yes
PubkeyAuthentication yes
AuthorizedKeysFile /etc/hosting/keys/%%u
PasswordAuthentication %s
KbdInteractiveAuthentication no
PermitEmptyPasswords no
UsePAM no
AllowUsers%s
MaxAuthTries 3
LoginGraceTime 20
MaxStartups 6:50:20
ClientAliveInterval 60
ClientAliveCountMax 5
DisableForwarding yes
AllowTcpForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTunnel no
PermitTTY no
PermitUserEnvironment no
PermitUserRC no
GatewayPorts no
PrintMotd no
Subsystem sftp internal-sftp
ChrootDirectory /sftp/%%u
ForceCommand internal-sftp -u 0007
`, SFTPInnerPort, pwAuth, allow.String())

	dockerfile := "FROM " + p.BaseImage + "\n" +
		"RUN apk add --no-cache openssh-server && mkdir -p /var/empty /sftp /hostkeys && chmod 755 /var/empty /sftp && rm -f /etc/ssh/ssh_host_*\n"
	out.Build["Dockerfile"] = dockerfile
	dsum := sha256.Sum256([]byte(dockerfile))
	image := "nasportal-sftp:" + hex.EncodeToString(dsum[:4])

	// a change of any file must replace the container: compose notices the changed label
	h := sha256.New()
	names := make([]string, 0, len(out.Files))
	for n := range out.Files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		h.Write([]byte(n + "\x00" + out.Files[n] + "\x00"))
	}
	fmt.Fprintf(h, "port=%d bind=%s", p.Port, bindOrLoopback(p.Bind))
	rev := hex.EncodeToString(h.Sum(nil))[:16]

	vols := []m{bind(cfg("sshd_config"), "/etc/hosting/sshd_config", true),
		bind(cfg("passwd"), "/etc/passwd", true), bind(cfg("group"), "/etc/group", true), bind(cfg("secret-shadow"), "/etc/shadow", true),
		bind(p.HostKeyDir, "/hostkeys", false)}
	for _, a := range accts {
		vols = append(vols, bind(cfg("keys-"+a.Login), "/etc/hosting/keys/"+a.Login, true),
			bind(a.Dir+"/www", "/sftp/"+a.Login+"/www", false),
			bind(a.Dir+"/data", "/sftp/"+a.Login+"/data", false),
			bind(a.Dir+"/logs", "/sftp/"+a.Login+"/logs", true))
	}
	svc := m{
		"image":          image,
		"build":          m{"context": p.BuildDir, "dockerfile": "Dockerfile"},
		"container_name": SFTPContainer,
		"read_only":      true,
		"tmpfs":          []string{"/tmp:rw,noexec,nosuid,nodev,size=16m,mode=1777", "/run:rw,noexec,nosuid,nodev,size=8m,mode=0755"},
		// root inside the container, but only what sshd needs: chroot into the account folder and drop to the account
		"cap_drop":      []string{"ALL"},
		"cap_add":       []string{"SYS_CHROOT", "SETUID", "SETGID"},
		"security_opt":  []string{"no-new-privileges:true"},
		"pids_limit":    128,
		"mem_limit":     "64m",
		"memswap_limit": "64m",
		"cpus":          0.5,
		"init":          true,
		"restart":       "unless-stopped",
		"ports":         []string{fmt.Sprintf("%s:%d:%d", bindOrLoopback(p.Bind), p.Port, SFTPInnerPort)},
		"networks":      []string{"sftp"},
		"labels":        m{"nasportal.hosting": "1", "nasportal.hosting.sftp": "1", "nasportal.sftp.rev": rev},
		"logging":       m{"driver": "json-file", "options": m{"max-size": "10m", "max-file": "3"}},
		"ulimits":       m{"nofile": m{"soft": 1024, "hard": 2048}},
		"environment":   m{"TZ": "UTC"},
		"volumes":       vols,
		"command": []string{"sh", "-c", "[ -s /hostkeys/ssh_host_ed25519_key ] || ssh-keygen -q -t ed25519 -N '' -C ws-sftp -f /hostkeys/ssh_host_ed25519_key; " +
			"exec /usr/sbin/sshd -D -e -f /etc/hosting/sshd_config"},
		"healthcheck": m{"test": []string{"CMD-SHELL", fmt.Sprintf("nc -z 127.0.0.1 %d || exit 1", SFTPInnerPort)}, "interval": "15s", "timeout": "3s", "retries": 3, "start_period": "30s"},
	}
	doc := m{
		"name":     SFTPContainer,
		"services": m{"sftp": svc},
		"networks": m{"sftp": m{"name": SFTPNetwork, "external": true}},
	}
	b, err := jsonIndent(doc)
	if err != nil {
		return Rendered{}, err
	}
	out.Compose = "# Written by nasportal (hosting). Do not edit: the next change overwrites this file.\n" + b + "\n"
	return out, nil
}

// ---------------- service ----------------

type sftpState struct {
	mu       sync.Mutex // serialises the generation of the container
	expMu    sync.Mutex
	exposure SFTPExposure
	expAt    time.Time
}

func (s *Service) sftpOff() error {
	if !s.SFTP {
		return model.Errorf(model.KindUnavailable, "SFTP is switched off ([hosting] sftp)")
	}
	return nil
}

func bindOrLoopback(b string) string {
	if b == "" {
		return "127.0.0.1"
	}
	return b
}

func (s *Service) sftpPort() int {
	if s.SFTPPort > 0 {
		return s.SFTPPort
	}
	return DefaultSFTPPort
}

func (s *Service) sftpCfgDir() string   { return filepath.Join(s.StateDir, "sftp") }
func (s *Service) sftpBuildDir() string { return filepath.Join(s.StateDir, "sftp-build") }
func (s *Service) sftpKeyDir() string   { return filepath.Join(s.StateDir, "sftp", "hostkeys") }

func (s *Service) sftpUnit(r *Rendered) Unit {
	u := Unit{Project: SFTPContainer, Dir: s.sftpCfgDir(), File: "compose.yaml"}
	if r != nil {
		u.Compose = r.Compose
	}
	return u
}

// syncSFTP makes the container match the accounts of all sites: it starts (or replaces) the container
// when at least one account exists and removes it when none is left. removed lists logins whose key files go away.
func (s *Service) syncSFTP(ctx context.Context, emit func(string), removed ...string) error {
	s.sftp.mu.Lock()
	defer s.sftp.mu.Unlock()
	st, err := s.Store.Load()
	if err != nil {
		return err
	}
	var specs []SFTPAccountSpec
	for _, x := range st.Sites {
		for _, ac := range x.SFTP {
			dir := s.siteDir(x)
			uid, gid, err := s.Host.Identity(x.Tenant, x.Owner)
			if err != nil {
				emit("warning: " + ac.Login + " skipped: " + err.Error())
				continue
			}
			if err := s.Host.CheckFolder(dir); err != nil {
				emit("warning: " + ac.Login + " skipped: " + err.Error())
				continue
			}
			sp := SFTPAccountSpec{Login: ac.Login, UID: uid, GID: gid, Dir: dir, Keys: ac.Keys}
			if ac.Password && s.SFTPPasswords {
				if h, ok, err := s.secGet("sftp/" + ac.Login + "/hash"); err == nil && ok {
					sp.Hash = h
				}
			}
			specs = append(specs, sp)
		}
	}
	for _, l := range removed {
		if strings.ContainsAny(l, "/\\") || strings.HasPrefix(l, ".") {
			continue
		}
		_ = s.Host.Remove(filepath.Join(s.sftpCfgDir(), "keys-"+l))
		_ = s.secDel("sftp/" + l + "/hash")
	}
	if len(specs) == 0 {
		emit("no SFTP account left: removing the SFTP container")
		return s.Engine.Down(ctx, s.sftpUnit(nil))
	}
	rd, err := RenderSFTP(SFTPRenderParams{Accounts: specs, Port: s.sftpPort(), Passwords: s.SFTPPasswords, BaseImage: SFTPImage(s.Images), Bind: s.SFTPBind,
		CfgDir: s.sftpCfgDir(), BuildDir: s.sftpBuildDir(), HostKeyDir: s.sftpKeyDir()})
	if err != nil {
		return err
	}
	if err := s.Host.PrepareDir(s.sftpKeyDir(), 0, 0, 0o700); err != nil {
		return err
	}
	files := rd.Files
	files[rd.ComposeFile] = rd.Compose
	if err := s.Host.WriteConfig(s.sftpCfgDir(), files); err != nil {
		return err
	}
	if err := s.Host.WriteConfig(s.sftpBuildDir(), rd.Build); err != nil {
		return err
	}
	if err := s.Engine.EnsureNetwork(ctx, SFTPNetwork); err != nil {
		return err
	}
	emit(fmt.Sprintf("starting the SFTP container with %d account(s) on port %d (first start builds a small image)", len(specs), s.sftpPort()))
	if err := s.Engine.Up(ctx, s.sftpUnit(&rd)); err != nil {
		return err
	}
	return s.waitNames(ctx, emit, []string{SFTPContainer})
}

func (s *Service) prepareSFTP(a access, r Request) (Plan, error) {
	if err := s.sftpOff(); err != nil {
		return Plan{}, err
	}
	cur, st, err := s.siteFor(a, r.ID)
	if err != nil {
		return Plan{}, err
	}
	if cur.State != StateRunning && cur.State != StateStopped {
		return Plan{}, model.Errorf(model.KindBusy, "the site is not ready for file access changes (%s)", cur.State)
	}
	if err := ValidSFTPLabel(r.Account); err != nil {
		return Plan{}, err
	}
	id, label := cur.ID, r.Account
	login := cur.SFTPLogin(label)
	existing, exists := cur.sftpByLabel(label)
	title := "Website " + id + ": file access " + login
	mkPlan := func(run func(ctx context.Context, emit func(string)) error) Plan {
		return Plan{Title: title, Lock: sftpLock, Target: id, Run: run}
	}
	if r.Action == ActSFTPDelete {
		if !exists {
			return Plan{}, model.Errorf(model.KindNotFound, "no account %q on site %s", label, id)
		}
		return mkPlan(func(ctx context.Context, emit func(string)) error {
			s.set(id, func(x *Site) {
				out := x.SFTP[:0:0]
				for _, ac := range x.SFTP {
					if ac.Label != label {
						out = append(out, ac)
					}
				}
				x.SFTP = out
			})
			return s.syncSFTP(ctx, emit, login)
		}), nil
	}
	create := r.Action == ActSFTPCreate
	if create && exists {
		return Plan{}, model.Errorf(model.KindConflict, "the account %s already exists", login)
	}
	if !create && !exists {
		return Plan{}, model.Errorf(model.KindNotFound, "no account %q on site %s", label, id)
	}
	if create {
		if len(login) > sftpLoginMax {
			return Plan{}, model.Errorf(model.KindInvalid, "the login %s would be longer than %d characters: use a shorter name", login, sftpLoginMax)
		}
		if len(cur.SFTP) >= MaxSFTPAccounts {
			return Plan{}, model.Errorf(model.KindInvalid, "at most %d accounts per site", MaxSFTPAccounts)
		}
		total := 0
		for _, o := range st.Sites {
			total += len(o.SFTP)
		}
		if total >= MaxSFTPAccountsTotal {
			return Plan{}, model.Errorf(model.KindInvalid, "at most %d SFTP accounts on this device", MaxSFTPAccountsTotal)
		}
		if _, _, err := s.Host.Identity(cur.Tenant, cur.Owner); err != nil {
			return Plan{}, err
		}
		if err := s.Host.CheckFolder(s.siteDir(cur)); err != nil {
			return Plan{}, err
		}
	}
	keys := existing.Keys
	if r.Keys != nil {
		if keys, err = ParseSFTPKeys(*r.Keys); err != nil {
			return Plan{}, err
		}
	}
	hasPW := existing.Password
	hash := ""
	switch {
	case r.Password != "":
		if !s.SFTPPasswords {
			return Plan{}, model.Errorf(model.KindInvalid, "passwords are not allowed for SFTP on this device: use an SSH key (the main administrator can allow passwords with [hosting] sftp_passwords)")
		}
		if err := checkSFTPPassword(r.Password); err != nil {
			return Plan{}, err
		}
		if hash, err = hashSFTPPassword(r.Password); err != nil {
			return Plan{}, err
		}
		hasPW = true
	case r.ClearPassword:
		hasPW = false
	}
	if len(keys) == 0 && !hasPW {
		return Plan{}, model.Errorf(model.KindInvalid, "an account needs at least one SSH key (or a password)")
	}
	created := nowRFC(s.now())
	return mkPlan(func(ctx context.Context, emit func(string)) error {
		if hash != "" {
			if err := s.secPut("sftp/"+login+"/hash", hash); err != nil {
				return err
			}
		} else if !hasPW {
			_ = s.secDel("sftp/" + login + "/hash")
		}
		s.set(id, func(x *Site) {
			rec := SFTPAccount{Label: label, Login: login, Keys: keys, Password: hasPW, Created: created}
			for i := range x.SFTP {
				if x.SFTP[i].Label == label {
					rec.Created = x.SFTP[i].Created
					x.SFTP[i] = rec
					return
				}
			}
			x.SFTP = append(x.SFTP, rec)
			sort.Slice(x.SFTP, func(i, j int) bool { return x.SFTP[i].Label < x.SFTP[j].Label })
		})
		return s.syncSFTP(ctx, emit)
	}), nil
}

// ---------------- reading ----------------

// SFTPExposure says whether the router forwards the SFTP port to this device. It only reads the forwards
// of the router; the portal never opens anything.
type SFTPExposure struct {
	// State: unknown (router did not answer), forwarded, not_forwarded, other_device.
	State    string `json:"state"`
	External int    `json:"external,omitempty"`
	Target   string `json:"target,omitempty"`
}

// SFTPStatus is the answer of the file access tab.
type SFTPStatus struct {
	Enabled   bool          `json:"enabled"`
	Port      int           `json:"port"`
	Passwords bool          `json:"passwords"`
	State     string        `json:"state"` // running, starting, unhealthy, stopped, missing, none (no account yet)
	HostKey   string        `json:"host_key,omitempty"`
	Accounts  []SFTPAccount `json:"accounts"`
	Exposure  SFTPExposure  `json:"exposure"`
	Max       int           `json:"max_accounts"`
	MaxKeys   int           `json:"max_keys"`
	// Folders are what an account sees: www and data (writable), logs (read only).
	Folders []string `json:"folders"`
}

// SFTPOverview is the line in the list.
type SFTPOverview struct {
	Enabled  bool   `json:"enabled"`
	Port     int    `json:"port"`
	State    string `json:"state"`
	Accounts int    `json:"accounts"`
}

func (s *Service) sftpState(by map[string]model.Container, accounts int) string {
	c, ok := by[SFTPContainer]
	switch {
	case !ok && accounts == 0:
		return "none"
	case !ok:
		return "missing"
	case c.State != "running":
		return "stopped"
	case c.Health == "unhealthy":
		return "unhealthy"
	case c.Health == "starting":
		return "starting"
	}
	return "running"
}

func (s *Service) sftpOverview(ctx context.Context, visible []Site) SFTPOverview {
	o := SFTPOverview{Enabled: s.SFTP, Port: s.sftpPort(), State: "none"}
	if !s.SFTP {
		return o
	}
	for _, x := range visible {
		o.Accounts += len(x.SFTP)
	}
	cs, _ := s.Engine.Containers(ctx)
	by := map[string]model.Container{}
	for _, c := range cs {
		by[c.Name] = c
	}
	total := o.Accounts
	if st, err := s.Store.Load(); err == nil {
		total = 0
		for _, x := range st.Sites {
			total += len(x.SFTP)
		}
	}
	o.State = s.sftpState(by, total)
	return o
}

func checkSFTPExposure(ri RouterInfo, port int) SFTPExposure {
	if !ri.Reachable {
		return SFTPExposure{State: "unknown"}
	}
	for _, sh := range ri.Shares {
		if strings.EqualFold(sh.Protocol, "TCP") && sh.Intern == port && sh.Active {
			for _, o := range ri.OwnIPv4 {
				if o == sh.Target {
					return SFTPExposure{State: "forwarded", External: sh.External, Target: sh.Target}
				}
			}
			return SFTPExposure{State: "other_device", External: sh.External, Target: sh.Target}
		}
	}
	return SFTPExposure{State: "not_forwarded"}
}

func (s *Service) exposure(ctx context.Context) SFTPExposure {
	if s.Net == nil {
		return SFTPExposure{State: "unknown"}
	}
	s.sftp.expMu.Lock()
	defer s.sftp.expMu.Unlock()
	if s.sftp.exposure.State != "" && time.Since(s.sftp.expAt) < sftpExposureCacheSecs*time.Second {
		return s.sftp.exposure
	}
	cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	s.sftp.exposure = checkSFTPExposure(s.Net.Router(cctx), s.sftpPort())
	s.sftp.expAt = time.Now()
	return s.sftp.exposure
}

func (s *Service) hostKeyFingerprint() string {
	b, err := os.ReadFile(filepath.Join(s.sftpKeyDir(), "ssh_host_ed25519_key.pub"))
	if err != nil {
		return ""
	}
	k, err := ParseSFTPKey(string(b))
	if err != nil {
		return ""
	}
	return k.Fingerprint
}

// SFTPStatus returns the accounts of a site and the state of the SFTP container.
func (s *Service) SFTPStatus(ctx context.Context, actor model.Actor, id string) (SFTPStatus, error) {
	a, err := s.accessOf(actor)
	if err != nil {
		return SFTPStatus{}, err
	}
	if err := s.sftpOff(); err != nil {
		return SFTPStatus{}, err
	}
	site, _, err := s.siteFor(a, id)
	if err != nil {
		return SFTPStatus{}, err
	}
	ov := s.sftpOverview(ctx, []Site{site})
	out := SFTPStatus{Enabled: true, Port: s.sftpPort(), Passwords: s.SFTPPasswords, State: ov.State, Accounts: cloneAccounts(site.SFTP),
		Max: MaxSFTPAccounts, MaxKeys: MaxSFTPKeys, Folders: []string{"www", "data", "logs (read only)"}, HostKey: s.hostKeyFingerprint()}
	out.Exposure = s.exposure(ctx)
	return out, nil
}

// SFTPLogEntry is one sign-in event of the SFTP server.
type SFTPLogEntry struct {
	Time string `json:"time"`
	// Result: accepted, failed, unknown_user.
	Result      string `json:"result"`
	Account     string `json:"account"`
	IP          string `json:"ip"`
	Method      string `json:"method,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

var (
	// Anchored at the start of the message and limited to the characters of a login name: a user name that
	// contains the text of a log line cannot produce an event for another account.
	sshAcceptedRe = regexp.MustCompile(`^Accepted (\S+) for ([a-z0-9._-]+) from ([0-9A-Fa-f:.]+) port \d+ ssh2(?:: \S+ (\S+))?$`)
	sshFailedRe   = regexp.MustCompile(`^Failed (\S+) for (?:invalid user )?([a-z0-9._-]+) from ([0-9A-Fa-f:.]+) port \d+(?: ssh2)?$`)
	sshInvalidRe  = regexp.MustCompile(`^Invalid user ([a-z0-9._-]*) from ([0-9A-Fa-f:.]+) port \d+$`)
)

// ParseSSHLog turns sshd log lines (with the time stamp Docker puts in front) into events, oldest first.
func ParseSSHLog(lines []string) []SFTPLogEntry {
	var out []SFTPLogEntry
	for _, l := range lines {
		ts, rest, _ := strings.Cut(l, " ")
		if _, err := time.Parse(time.RFC3339Nano, ts); err != nil {
			rest, ts = l, ""
		}
		switch {
		case sshAcceptedRe.MatchString(rest):
			g := sshAcceptedRe.FindStringSubmatch(rest)
			out = append(out, SFTPLogEntry{Time: ts, Result: "accepted", Method: g[1], Account: g[2], IP: g[3], Fingerprint: g[4]})
		case sshFailedRe.MatchString(rest):
			g := sshFailedRe.FindStringSubmatch(rest)
			res := "failed"
			if strings.Contains(rest, " for invalid user ") {
				res = "unknown_user"
			}
			out = append(out, SFTPLogEntry{Time: ts, Result: res, Method: g[1], Account: g[2], IP: g[3]})
		case sshInvalidRe.MatchString(rest):
			g := sshInvalidRe.FindStringSubmatch(rest)
			out = append(out, SFTPLogEntry{Time: ts, Result: "unknown_user", Account: g[1], IP: g[2]})
		}
	}
	return out
}

// SFTPLog returns the last sign-ins (accepted and failed) of the accounts of a site, newest first. Attempts
// with names that belong to no site are only shown to the device administrator.
func (s *Service) SFTPLog(ctx context.Context, actor model.Actor, id string) ([]SFTPLogEntry, error) {
	a, err := s.accessOf(actor)
	if err != nil {
		return nil, err
	}
	if err := s.sftpOff(); err != nil {
		return nil, err
	}
	site, st, err := s.siteFor(a, id)
	if err != nil {
		return nil, err
	}
	lines, err := s.Engine.Logs(ctx, SFTPContainer, sftpLogScan)
	if err != nil {
		if model.KindOf(err) == model.KindNotFound {
			return []SFTPLogEntry{}, nil
		}
		return nil, err
	}
	known := map[string]bool{}
	for _, x := range st.Sites {
		for _, ac := range x.SFTP {
			known[ac.Login] = true
		}
	}
	mine := map[string]bool{}
	for _, ac := range site.SFTP {
		mine[ac.Login] = true
	}
	out := []SFTPLogEntry{}
	ev := ParseSSHLog(lines)
	for i := len(ev) - 1; i >= 0 && len(out) < SFTPLogKept; i-- {
		e := ev[i]
		switch {
		case mine[e.Account]:
		case a.all && !known[e.Account] && e.Result != "accepted":
			e.Result = "unknown_user"
		default:
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// CheckExposure reads whether the router forwards a TCP port to this device (used by the SFTP access of the device,
// internal/sftp: the same read-only probe as for the website SFTP).
func CheckExposure(ri RouterInfo, port int) SFTPExposure { return checkSFTPExposure(ri, port) }
