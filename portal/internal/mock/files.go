package mock

// Login data of the mock: admin/admin and gast/gast plus every user created on the
// users page. Guarded by a mutex: logins and user administration run in parallel.

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/totp"
)

type mockLogin struct {
	hash    string
	uid     int
	groups  []string
	locked  bool
	expired bool
	gid     int // primary group; 0 = users (100)
}

type mockFiles struct {
	mu    sync.Mutex
	base  auth.MapFiles
	extra map[string]*mockLogin
}

func (f *mockFiles) ReadFile(name string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.base[name]
	if !ok {
		return nil, os.ErrNotExist
	}
	out := string(b)
	names := make([]string, 0, len(f.extra))
	for n := range f.extra {
		names = append(names, n)
	}
	sort.Strings(names)
	switch name {
	case "shadow":
		for _, n := range names {
			e := f.extra[n]
			h, exp := e.hash, ""
			if e.locked {
				h = "!" + h
			}
			if e.expired {
				exp = "1"
			}
			out += fmt.Sprintf("%s:%s:20400:0:99999:7::%s:\n", n, h, exp)
		}
	case "passwd":
		for _, n := range names {
			gid := f.extra[n].gid
			if gid == 0 {
				gid = 100
			}
			out += fmt.Sprintf("%s:x:%d:%d::/volume1/homes/%s:/bin/bash\n", n, f.extra[n].uid, gid, n)
		}
	case "group":
		var lines []string
		for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
			g := strings.SplitN(l, ":", 2)[0]
			for _, n := range names {
				for _, eg := range f.extra[n].groups {
					if eg == g {
						if strings.HasSuffix(l, ":") {
							l += n
						} else {
							l += "," + n
						}
					}
				}
			}
			lines = append(lines, l)
		}
		out = strings.Join(lines, "\n") + "\n"
	}
	return []byte(out), nil
}

func (f *mockFiles) set(name string, fn func(e *mockLogin)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e := f.extra[name]; e != nil {
		fn(e)
	}
}

func (f *mockFiles) add(name string, uid int, password string, groups []string) {
	h, _ := auth.HashSHA512(password, auth.RandomToken(9)[:12])
	f.mu.Lock()
	f.extra[name] = &mockLogin{hash: h, uid: uid, groups: append([]string{}, groups...)}
	f.mu.Unlock()
}

func (f *mockFiles) remove(name string) {
	f.mu.Lock()
	delete(f.extra, name)
	f.mu.Unlock()
}

// TestExpire marks an account as expired behind the portal's back (like
// `usermod -e 1` on the console) – for tests of the session check.
func (s *Source) TestExpire(user string) {
	s.files.set(user, func(e *mockLogin) { e.expired = true })
}

// addGroup adds a group line (tenant groups); it returns the GID.
func (f *mockFiles) addGroup(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	gid := 2000
	for _, l := range strings.Split(string(f.base["group"]), "\n") {
		p := strings.Split(l, ":")
		if len(p) >= 3 {
			var g int
			if _, err := fmt.Sscanf(p[2], "%d", &g); err == nil && g >= gid {
				gid = g + 1
			}
		}
	}
	f.base["group"] = append(f.base["group"], []byte(fmt.Sprintf("%s:x:%d:\n", name, gid))...)
	return gid
}

func (f *mockFiles) removeGroup(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var keep []string
	for _, l := range strings.Split(strings.TrimRight(string(f.base["group"]), "\n"), "\n") {
		if !strings.HasPrefix(l, name+":") {
			keep = append(keep, l)
		}
	}
	f.base["group"] = []byte(strings.Join(keep, "\n") + "\n")
}

func (f *mockFiles) groupID(name string) (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range strings.Split(string(f.base["group"]), "\n") {
		p := strings.Split(l, ":")
		if len(p) >= 3 && p[0] == name {
			var g int
			if _, err := fmt.Sscanf(p[2], "%d", &g); err == nil {
				return g, true
			}
		}
	}
	return 0, false
}

// TestAddLogin adds a login account with any UID and groups behind the portal's back (tests of the
// standard-user rules: system UIDs, ids at the edge of the regular range).
func (s *Source) TestAddLogin(name string, uid int, password string, groups []string) {
	s.files.add(name, uid, password, groups)
}

// TestSetGroups replaces the supplementary groups of an account created with TestAddLogin or on the
// users page (like `usermod -G` on the console).
func (s *Source) TestSetGroups(name string, groups []string) {
	s.files.set(name, func(e *mockLogin) { e.groups = append([]string{}, groups...) })
}

// TestSetLocked locks or unlocks an account behind the portal's back (like `usermod -L`).
func (s *Source) TestSetLocked(name string, locked bool) {
	s.files.set(name, func(e *mockLogin) { e.locked = locked })
}

// TestEnableTOTP sets up a second factor for user as the user would (start, confirm with a valid
// code) and returns the base32 secret, so tests can compute codes with totp.Code.
func (s *Source) TestEnableTOTP(user string) string {
	st := s.totpStore()
	res, err := st.Start(user, "test")
	if err != nil {
		return ""
	}
	secret, err := totp.DecodeSecret(res.Secret)
	if err != nil {
		return ""
	}
	if _, err := st.Confirm(user, totp.Code(secret, totp.Step(time.Now().Unix()))); err != nil {
		return ""
	}
	return res.Secret
}

// TestAddGroup adds a group line (tests: families, groups shaped like tenant groups).
func (s *Source) TestAddGroup(name string) { s.files.addGroup(name) }
