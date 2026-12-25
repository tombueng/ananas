package sftp

import (
	"fmt"
	"sort"
	"strings"
)

// mountSpec is one folder in the chroot of an account.
type mountSpec struct {
	Account string
	Name    string
	Source  string
	Write   bool
}

func (m mountSpec) target() string { return "/" + chrootBase + "/" + m.Account + "/" + m.Name }

// renderParams is everything the three generated files need.
type renderParams struct {
	Port      int
	Accounts  []Account // only the accounts that may log in, sorted
	Passwords bool
	Mounts    []mountSpec
}

// sshdConfig is the configuration of the second sshd. The whole instance can do nothing but internal-sftp in a
// chroot, so there is no Match block that could be missed: everything is global. Passwords are switched on per
// account (a Match block at the end) and only when [sftp] passwords = true.
func renderSSHD(p renderParams) string {
	var users, pw []string
	for _, a := range p.Accounts {
		users = append(users, a.Name)
		if p.Passwords && a.Password {
			pw = append(pw, a.Name)
		}
	}
	sort.Strings(users)
	sort.Strings(pw)
	var b strings.Builder
	fmt.Fprintf(&b, `# Written by nasportal (SFTP access). Do not edit: the next change overwrites this file.
# A second sshd; the administrator's sshd (port 22) is not touched.
Port %d
HostKey /%s
PidFile /run/ananas-sftp/sshd.pid
LogLevel VERBOSE
PermitRootLogin no
StrictModes yes
PubkeyAuthentication yes
AuthorizedKeysFile /%s/%%u
HostbasedAuthentication no
GSSAPIAuthentication no
KerberosAuthentication no
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitEmptyPasswords no
UsePAM no
AllowUsers %s
MaxAuthTries 3
LoginGraceTime 20
MaxStartups 6:50:20
MaxSessions 4
ClientAliveInterval 60
ClientAliveCountMax 5
DisableForwarding yes
AllowTcpForwarding no
AllowStreamLocalForwarding no
AllowAgentForwarding no
X11Forwarding no
PermitTunnel no
PermitTTY no
PermitUserEnvironment no
PermitUserRC no
GatewayPorts no
PrintMotd no
PrintLastLog no
Subsystem sftp internal-sftp
ChrootDirectory /%s/%%u
ForceCommand internal-sftp -u 0007 -P symlink,hardlink@openssh.com
`, p.Port, hostKey, keysDir, strings.Join(users, " "), chrootBase)
	if len(pw) > 0 {
		fmt.Fprintf(&b, "Match User %s\n    PasswordAuthentication yes\n", strings.Join(pw, ","))
	}
	return b.String()
}

// authorizedKeys is the key file of one account: only the key, with "restrict" and, when the account expires, the
// expiry time. A comment or any other option is never copied.
func (s *Service) authorizedKeys(a Account) string {
	var b strings.Builder
	opt := "restrict"
	if a.Expires != "" {
		if t, err := expiryOf(a.Expires); err == nil {
			opt += fmt.Sprintf(`,expiry-time="%s"`, t.AddDate(0, 0, 1).Format("200601021504"))
		}
	}
	for _, k := range a.Keys {
		b.WriteString(opt + " " + k.Line + "\n")
	}
	return b.String()
}

// unitPathOK allows only paths made of the characters the folder rules already restrict to (no space, no
// colon), so nothing needs to be escaped; anything else is refused instead of guessed.
func unitPathOK(p string) bool {
	return p != "" && !strings.ContainsAny(p, " \t\n\r:\"'\\%$;") && strings.HasPrefix(p, "/")
}

// renderUnit is the systemd unit of the second sshd. Folders are bind-mounted in the unit's private mount
// namespace (BindPaths=, BindReadOnlyPaths=). A leading "-" skips a missing source: the client sees an
// empty folder, never the host's content.
func renderUnit(p renderParams) (string, error) {
	var rw, ro []string
	ms := append([]mountSpec(nil), p.Mounts...)
	sort.Slice(ms, func(i, j int) bool { return ms[i].target() < ms[j].target() })
	for _, m := range ms {
		if !unitPathOK(m.Source) || !unitPathOK(m.target()) {
			return "", fmt.Errorf("the path %q or %q cannot be written to a unit file", m.Source, m.target())
		}
		e := "-" + m.Source + ":" + m.target()
		if m.Write {
			rw = append(rw, e)
		} else {
			ro = append(ro, e)
		}
	}
	var b strings.Builder
	b.WriteString(`# Written by nasportal (SFTP access). Do not edit: the next change overwrites this file.
[Unit]
Description=Ananas SFTP access (second sshd: internal-sftp only, chrooted accounts)
Documentation=file:///usr/share/doc/nasportal/admin/sftp.md
After=network-online.target local-fs.target
Wants=network-online.target
RequiresMountsFor=/volume1

[Service]
Type=notify
ExecStartPre=` + selfBin + ` sftp verify /` + mountsFile + `
ExecStartPre=/bin/mkdir -p -m 0755 /run/sshd
ExecStartPre=/usr/sbin/sshd -t -f /` + confFile + `
ExecStart=/usr/sbin/sshd -D -e -f /` + confFile + `
ExecReload=/usr/sbin/sshd -t -f /` + confFile + `
ExecReload=/bin/kill -HUP $MAINPID
RuntimeDirectory=ananas-sftp
RuntimeDirectoryMode=0755
Restart=on-failure
RestartSec=5
RestartPreventExitStatus=255
PrivateMounts=yes
`)
	// the namespace entries are one per line: a long list stays readable and diffable
	for _, e := range rw {
		b.WriteString("BindPaths=" + e + "\n")
	}
	for _, e := range ro {
		b.WriteString("BindReadOnlyPaths=" + e + "\n")
	}
	b.WriteString(`
[Install]
WantedBy=multi-user.target
`)
	return b.String(), nil
}
