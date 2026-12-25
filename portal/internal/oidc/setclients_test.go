package oidc

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"nasportal/internal/config"
)

// SetClients swaps the clients of a running provider (admin page): new
// clients work at once, removed ones and those with a new secret lose
// their open codes and tokens, the others keep them.
func TestSetClients(t *testing.T) {
	dir := t.TempDir()
	write := func(name, secret string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(secret+"\n"), 0o640); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := config.OIDCClient{ID: "a", SecretFile: write("a.secret", "geheimnis-a-0123456789"), RedirectURIs: []string{"https://a.example.org/cb"}}
	b := config.OIDCClient{ID: "b", SecretFile: write("b.secret", "geheimnis-b-0123456789"), RedirectURIs: []string{"https://b.example.org/cb"}}
	p, _, err := New(config.OIDC{Issuer: "https://nas.example.org", Clients: []config.OIDCClient{a, b}}, filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	id := Identity{Login: "anna", Groups: []string{"users"}, AuthTime: time.Now()}
	token := func(client string) string {
		code, err := p.IssueCode(Request{ClientID: client, RedirectURI: "https://" + client + ".example.org/cb", Scopes: []string{"openid"}}, id)
		if err != nil {
			t.Fatal(err)
		}
		tr, _, err := p.Redeem(client, code, "https://"+client+".example.org/cb", "")
		if err != nil {
			t.Fatal(err)
		}
		return tr.AccessToken
	}
	ta, tb := token("a"), token("b")
	openCode, _ := p.IssueCode(Request{ClientID: "b", RedirectURI: "https://b.example.org/cb", Scopes: []string{"openid"}}, id)

	// b gets a new secret, c is new, a stays
	write("b.secret", "neues-geheimnis-b-0123")
	c := config.OIDCClient{ID: "c", Public: true, RedirectURIs: []string{"http://localhost/*"}}
	if w := p.SetClients([]config.OIDCClient{a, b, c}); len(w) != 0 {
		t.Fatalf("warnings: %v", w)
	}
	if _, _, ok := p.UserInfo(ta); !ok {
		t.Fatal("token of the unchanged client revoked")
	}
	if _, _, ok := p.UserInfo(tb); ok {
		t.Fatal("token of the client with a new secret still valid")
	}
	if _, _, err := p.Redeem("b", openCode, "https://b.example.org/cb", ""); err == nil {
		t.Fatal("open code of the client with a new secret still valid")
	}
	if p.Authenticate("b", "geheimnis-b-0123456789") != nil || p.Authenticate("b", "neues-geheimnis-b-0123") == nil {
		t.Fatal("secret of b not reloaded")
	}
	if cl := p.AuthenticatePublic("c"); cl == nil || !cl.HasRedirectURI("http://localhost:8080/x") {
		t.Fatal("new public client not usable")
	}

	// a removed: its token goes, the client is unknown
	p.SetClients([]config.OIDCClient{b, c})
	if _, _, ok := p.UserInfo(ta); ok || p.Client("a") != nil || len(p.Clients()) != 2 {
		t.Fatal("removed client still there")
	}
	// a client whose secret file is missing stays registered but unusable
	d := config.OIDCClient{ID: "d", SecretFile: filepath.Join(dir, "fehlt.secret"), RedirectURIs: []string{"https://d.example.org/cb"}}
	if w := p.SetClients([]config.OIDCClient{b, c, d}); len(w) != 1 || p.Client("d") == nil || p.Client("d").Usable() {
		t.Fatalf("missing secret: %v", w)
	}
}

// Requests may run while the clients are swapped (go test -race).
func TestSetClientsConcurrent(t *testing.T) {
	dir := t.TempDir()
	cl := config.OIDCClient{ID: "x", Public: true, RedirectURIs: []string{"https://x.example.org/cb"}}
	p, _, err := New(config.OIDC{Issuer: "https://nas.example.org", Clients: []config.OIDCClient{cl}}, filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if c := p.Client("x"); c != nil {
					_ = c.HasRedirectURI("https://x.example.org/cb")
				}
				_ = p.Discovery()
				_ = p.Authenticate("x", "irgendwas-0123456789")
			}
		}()
	}
	for i := 0; i < 200; i++ {
		p.SetClients([]config.OIDCClient{cl})
	}
	close(stop)
	wg.Wait()
}

// A changed access policy (allowed_*, mfa) drops the open codes and tokens of
// that client; the same policy in another order does not.
func TestSetClientsPolicyRevokes(t *testing.T) {
	dir := t.TempDir()
	sec := filepath.Join(dir, "a.secret")
	if err := os.WriteFile(sec, []byte("geheimnis-a-0123456789\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	a := config.OIDCClient{ID: "a", SecretFile: sec, RedirectURIs: []string{"https://a.example.org/cb"},
		AllowedGroups: []string{"users", "admins"}, MFA: "from_origins", MFAOrigins: []string{"internet", "tunnel"}}
	p, _, err := New(config.OIDC{Issuer: "https://nas.example.org", Clients: []config.OIDCClient{a}}, filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	id := Identity{Login: "anna", Groups: []string{"users"}, AuthTime: time.Now()}
	token := func() string {
		code, _ := p.IssueCode(Request{ClientID: "a", RedirectURI: "https://a.example.org/cb", Scopes: []string{"openid"}}, id)
		tr, _, err := p.Redeem("a", code, "https://a.example.org/cb", "")
		if err != nil {
			t.Fatal(err)
		}
		return tr.AccessToken
	}
	tok := token()
	same := a
	same.AllowedGroups, same.MFAOrigins = []string{"admins", "users"}, []string{"tunnel", "internet"}
	p.SetClients([]config.OIDCClient{same})
	if _, _, ok := p.UserInfo(tok); !ok {
		t.Fatal("same policy in another order revoked the token")
	}
	for name, mod := range map[string]func(c *config.OIDCClient){
		"groups":  func(c *config.OIDCClient) { c.AllowedGroups = []string{"admins"} },
		"users":   func(c *config.OIDCClient) { c.AllowedUsers = []string{"bob"} },
		"mfa":     func(c *config.OIDCClient) { c.MFA = "always" },
		"origins": func(c *config.OIDCClient) { c.MFAOrigins = []string{"internet"} },
	} {
		tok = token()
		n := a
		mod(&n)
		p.SetClients([]config.OIDCClient{n})
		if _, _, ok := p.UserInfo(tok); ok {
			t.Errorf("%s: token survived the policy change", name)
		}
		p.SetClients([]config.OIDCClient{a})
	}
}
