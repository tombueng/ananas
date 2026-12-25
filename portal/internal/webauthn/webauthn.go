// Package webauthn is a small WebAuthn Level 2 relying party for the portal:
// passkeys as second factor and for login without a password. It is written
// for this one use and keeps the surface small:
//
//   - registration with attestation "none" only (no certificate chains)
//   - algorithms ES256, EdDSA and RS256 (what browsers and Windows Hello offer)
//   - every challenge is random, single use and expires (Config.TTL)
//   - the relying party ID and the allowed origins come from the configuration,
//     never from the request
//   - the signature counter must grow (when the authenticator has one)
//
// All checks run in the root helper (package priv); the web process only
// passes the browser's answers through.
package webauthn

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"nasportal/internal/model"
)

// Config is the relying party.
type Config struct {
	RPID    string   // e.g. "nas.example.org"
	RPName  string   // shown by the authenticator
	Origins []string // exact origins ("https://host[:port]") the browser may report
	// AllowLocalhost accepts http(s)://localhost on any port (mock mode, development).
	AllowLocalhost bool
	// UV is "preferred" (default) or "required".
	UV string
	// TTL of a challenge (default 3 minutes).
	TTL time.Duration
}

func (c Config) uvRequired() bool { return c.UV == "required" }

func (c Config) originOK(o string) bool {
	if slices.Contains(c.Origins, o) {
		return true
	}
	if c.AllowLocalhost {
		u, err := url.Parse(o)
		return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() == "localhost" &&
			u.Path == "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && o == u.Scheme+"://"+u.Host
	}
	return false
}

const (
	maxCeremonies = 512
	maxClientData = 4096
	maxAuthData   = 4096
	maxAttObject  = 16384
	maxSignature  = 1024
)

type ceremony struct {
	kind    string // "create" or "get"
	user    string // registration: the user; login: the user asked for ("" = discoverable)
	handle  string // registration: user handle for a new record
	created time.Time
}

// Service runs the ceremonies. Safe for concurrent use.
type Service struct {
	Cfg   Config
	Store *Store
	Now   func() time.Time

	mu      sync.Mutex
	pending map[string]*ceremony
	fakeKey []byte // makes up credential IDs for unknown users (no user oracle)
}

// New returns a service. The store must not be nil.
func New(cfg Config, st *Store) *Service {
	if cfg.TTL <= 0 {
		cfg.TTL = 3 * time.Minute
	}
	if cfg.UV != "required" {
		cfg.UV = "preferred"
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return &Service{Cfg: cfg, Store: st, pending: map[string]*ceremony{}, fakeKey: k}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ---------------- JSON the browser gets (binary values base64url) ----------------

type RPEntity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type UserEntity struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}
type CredParam struct {
	Type string `json:"type"`
	Alg  int    `json:"alg"`
}
type CredDescriptor struct {
	Type       string   `json:"type"`
	ID         string   `json:"id"`
	Transports []string `json:"transports,omitempty"`
}
type AuthSelection struct {
	ResidentKey      string `json:"residentKey"`
	UserVerification string `json:"userVerification"`
}

// CreationOptions are the options for navigator.credentials.create().
type CreationOptions struct {
	Challenge              string           `json:"challenge"`
	RP                     RPEntity         `json:"rp"`
	User                   UserEntity       `json:"user"`
	PubKeyCredParams       []CredParam      `json:"pubKeyCredParams"`
	Timeout                int              `json:"timeout"`
	Attestation            string           `json:"attestation"`
	AuthenticatorSelection AuthSelection    `json:"authenticatorSelection"`
	ExcludeCredentials     []CredDescriptor `json:"excludeCredentials"`
}

// RequestOptions are the options for navigator.credentials.get().
type RequestOptions struct {
	Challenge        string           `json:"challenge"`
	RPID             string           `json:"rpId"`
	Timeout          int              `json:"timeout"`
	UserVerification string           `json:"userVerification"`
	AllowCredentials []CredDescriptor `json:"allowCredentials"`
}

// RegistrationResponse is what the browser sends after create().
type RegistrationResponse struct {
	ClientDataJSON    string   `json:"client_data_json"`   // base64url
	AttestationObject string   `json:"attestation_object"` // base64url
	Transports        []string `json:"transports,omitempty"`
	Name              string   `json:"name,omitempty"`
}

// AssertionResponse is what the browser sends after get().
type AssertionResponse struct {
	ID                string `json:"id"` // credential ID, base64url
	ClientDataJSON    string `json:"client_data_json"`
	AuthenticatorData string `json:"authenticator_data"`
	Signature         string `json:"signature"`
	UserHandle        string `json:"user_handle,omitempty"`
}

var allowedTransports = []string{"usb", "nfc", "ble", "internal", "hybrid", "smart-card"}

func cleanTransports(in []string) []string {
	var out []string
	for _, t := range in {
		if slices.Contains(allowedTransports, t) && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

// ---------------- challenges ----------------

func (s *Service) begin(kind, user, handle string) (string, error) {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, c := range s.pending {
		if now.Sub(c.created) >= s.Cfg.TTL {
			delete(s.pending, k)
		}
	}
	if len(s.pending) >= maxCeremonies {
		return "", model.Errorf(model.KindBusy, "too many passkey requests – try again in a few minutes")
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	ch := b64(b)
	s.pending[ch] = &ceremony{kind: kind, user: user, handle: handle, created: now}
	return ch, nil
}

// take consumes the ceremony of a challenge: whatever happens next, the
// challenge cannot be used again (replay).
func (s *Service) take(challenge, kind string) (*ceremony, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.pending[challenge]
	if !ok {
		return nil, false
	}
	delete(s.pending, challenge)
	if s.now().Sub(c.created) >= s.Cfg.TTL || c.kind != kind {
		return nil, false
	}
	return c, true
}

var errRejected = func(why string) error { return model.Errorf(model.KindDenied, "passkey rejected: %s", why) }

// ---------------- registration ----------------

// BeginRegistration starts adding a passkey for user.
func (s *Service) BeginRegistration(user, display string) (CreationOptions, error) {
	creds, err := s.Store.List(user)
	if err != nil {
		return CreationOptions{}, err
	}
	if len(creds) >= MaxPasskeys {
		return CreationOptions{}, model.Errorf(model.KindConflict, "at most %d passkeys per user", MaxPasskeys)
	}
	handle := s.Store.Handle(user)
	if handle == "" {
		handle = newHandle()
	}
	ch, err := s.begin("create", user, handle)
	if err != nil {
		return CreationOptions{}, err
	}
	if display == "" {
		display = user
	}
	opt := CreationOptions{Challenge: ch, RP: RPEntity{ID: s.Cfg.RPID, Name: s.Cfg.RPName},
		User:             UserEntity{ID: handle, Name: user, DisplayName: display},
		PubKeyCredParams: []CredParam{{"public-key", AlgES256}, {"public-key", AlgEdDSA}, {"public-key", AlgRS256}},
		Timeout:          int(s.Cfg.TTL/time.Millisecond) - 30000, Attestation: "none",
		AuthenticatorSelection: AuthSelection{ResidentKey: "preferred", UserVerification: s.Cfg.UV},
		ExcludeCredentials:     []CredDescriptor{}}
	for _, c := range creds {
		opt.ExcludeCredentials = append(opt.ExcludeCredentials, CredDescriptor{Type: "public-key", ID: c.ID})
	}
	return opt, nil
}

type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin *bool  `json:"crossOrigin"`
}

// checkClientData parses clientDataJSON and checks type, origin and
// crossOrigin; the challenge is returned for the ceremony lookup.
func (s *Service) parseClientData(raw []byte, typ string) (clientData, error) {
	var cd clientData
	if len(raw) == 0 || len(raw) > maxClientData || json.Unmarshal(raw, &cd) != nil {
		return cd, errRejected("client data")
	}
	if cd.Type != typ {
		return cd, errRejected("wrong ceremony type")
	}
	return cd, nil
}

func (s *Service) checkClientData(cd clientData) error {
	if !s.Cfg.originOK(cd.Origin) {
		return errRejected("origin " + strconv.Quote(clip(cd.Origin)) + " is not allowed")
	}
	if cd.CrossOrigin != nil && *cd.CrossOrigin {
		return errRejected("cross-origin request")
	}
	return nil
}

func clip(s string) string {
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}

const (
	flagUP = 0x01
	flagUV = 0x04
	flagBE = 0x08
	flagBS = 0x10
	flagAT = 0x40
	flagED = 0x80
)

// parseAuthData checks the fixed part: RP ID hash and flags.
func (s *Service) parseAuthData(ad []byte) (flags byte, count uint32, err error) {
	if len(ad) < 37 || len(ad) > maxAuthData {
		return 0, 0, errRejected("authenticator data")
	}
	h := sha256.Sum256([]byte(s.Cfg.RPID))
	if subtle.ConstantTimeCompare(ad[:32], h[:]) != 1 {
		return 0, 0, errRejected("RP ID hash does not match")
	}
	flags = ad[32]
	if flags&flagUP == 0 {
		return 0, 0, errRejected("user presence missing")
	}
	if s.Cfg.uvRequired() && flags&flagUV == 0 {
		return 0, 0, errRejected("user verification required")
	}
	if flags&flagBS != 0 && flags&flagBE == 0 {
		return 0, 0, errRejected("invalid backup flags")
	}
	return flags, binary.BigEndian.Uint32(ad[33:37]), nil
}

// FinishRegistration verifies the new credential and stores it.
func (s *Service) FinishRegistration(user string, r RegistrationResponse) (Credential, error) {
	var zero Credential
	cdRaw, e1 := unb64(r.ClientDataJSON)
	att, e2 := unb64(r.AttestationObject)
	if e1 != nil || e2 != nil || len(att) == 0 || len(att) > maxAttObject {
		return zero, model.Errorf(model.KindInvalid, "malformed passkey response")
	}
	cd, err := s.parseClientData(cdRaw, "webauthn.create")
	if err != nil {
		return zero, err
	}
	cer, ok := s.take(cd.Challenge, "create")
	if !ok || cer.user != user {
		return zero, errRejected("unknown or expired challenge")
	}
	if err := s.checkClientData(cd); err != nil {
		return zero, err
	}
	v, n, err := cborDecode(att)
	m, isMap := v.(map[any]any)
	if err != nil || n != len(att) || !isMap {
		return zero, errRejected("attestation object")
	}
	if f, _ := m["fmt"].(string); f != "none" {
		return zero, errRejected("only attestation \"none\" is accepted")
	}
	if st, ok := m["attStmt"].(map[any]any); !ok || len(st) != 0 {
		return zero, errRejected("attestation statement")
	}
	ad, _ := m["authData"].([]byte)
	flags, count, err := s.parseAuthData(ad)
	if err != nil {
		return zero, err
	}
	if flags&flagAT == 0 || len(ad) < 55 {
		return zero, errRejected("no credential data")
	}
	idLen := int(binary.BigEndian.Uint16(ad[53:55]))
	if idLen < 16 || idLen > 1023 || len(ad) < 55+idLen {
		return zero, errRejected("credential ID length")
	}
	id := ad[55 : 55+idLen]
	keyBytes := ad[55+idLen:]
	key, kn, err := parseCOSEKeyPrefix(keyBytes)
	if err != nil {
		return zero, errRejected("public key")
	}
	if rest := keyBytes[kn:]; flags&flagED == 0 && len(rest) != 0 {
		return zero, errRejected("trailing data")
	}
	name := r.Name
	if name == "" {
		l, _ := s.Store.List(user)
		name = "Passkey " + itoa(len(l)+1)
	}
	if name, err = CleanName(name); err != nil {
		return zero, err
	}
	c := Credential{ID: b64(id), PublicKey: b64(keyBytes[:kn]), Alg: key.alg, SignCount: count, Name: name,
		Created: s.now().Unix(), Transports: cleanTransports(r.Transports), AAGUID: b64(ad[37:53]),
		BackupEligible: flags&flagBE != 0, BackupState: flags&flagBS != 0, UV: flags&flagUV != 0}
	if err := s.Store.add(user, cer.handle, c); err != nil {
		return zero, err
	}
	return c, nil
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// ---------------- login ----------------

// BeginLogin starts an assertion. user "" = discoverable credentials (the
// browser offers the passkeys it holds for this site). For a user name the
// credentials of that user are listed; an unknown name (or one without
// passkeys) gets an invented credential, so the answer does not tell which
// names exist.
func (s *Service) BeginLogin(user string) (RequestOptions, error) {
	var allow []CredDescriptor
	if user != "" {
		if err := checkUser(user); err != nil {
			return RequestOptions{}, err
		}
		creds, err := s.Store.List(user)
		if err != nil {
			return RequestOptions{}, err
		}
		for _, c := range creds {
			allow = append(allow, CredDescriptor{Type: "public-key", ID: c.ID, Transports: c.Transports})
		}
		if len(allow) == 0 {
			mac := hmac.New(sha256.New, s.fakeKey)
			mac.Write([]byte(user))
			allow = append(allow, CredDescriptor{Type: "public-key", ID: b64(mac.Sum(nil))})
		}
	}
	ch, err := s.begin("get", user, "")
	if err != nil {
		return RequestOptions{}, err
	}
	if allow == nil {
		allow = []CredDescriptor{}
	}
	return RequestOptions{Challenge: ch, RPID: s.Cfg.RPID, Timeout: int(s.Cfg.TTL/time.Millisecond) - 30000,
		UserVerification: s.Cfg.UV, AllowCredentials: allow}, nil
}

// FinishLogin verifies an assertion. expectUser, if set, must be the user the
// ceremony was started for (second factor after the password).
func (s *Service) FinishLogin(expectUser string, r AssertionResponse) (model.PasskeyLogin, error) {
	var zero model.PasskeyLogin
	cdRaw, e1 := unb64(r.ClientDataJSON)
	ad, e2 := unb64(r.AuthenticatorData)
	sig, e3 := unb64(r.Signature)
	if e1 != nil || e2 != nil || e3 != nil || len(sig) == 0 || len(sig) > maxSignature || len(r.ID) > 1400 {
		return zero, model.Errorf(model.KindInvalid, "malformed passkey response")
	}
	cd, err := s.parseClientData(cdRaw, "webauthn.get")
	if err != nil {
		return zero, err
	}
	cer, ok := s.take(cd.Challenge, "get")
	if !ok {
		return zero, errRejected("unknown or expired challenge")
	}
	if expectUser != "" && cer.user != expectUser {
		return zero, errRejected("challenge was issued for another user")
	}
	if err := s.checkClientData(cd); err != nil {
		return zero, err
	}
	user, cred, rec, found := s.Store.Find(r.ID)
	if !found {
		return zero, errRejected("unknown passkey")
	}
	if cer.user != "" && cer.user != user {
		return zero, errRejected("passkey belongs to another user")
	}
	if r.UserHandle != "" && subtle.ConstantTimeCompare([]byte(r.UserHandle), []byte(rec.Handle)) != 1 {
		return zero, errRejected("user handle does not match")
	}
	flags, count, err := s.parseAuthData(ad)
	if err != nil {
		return zero, err
	}
	key, err := parseCOSEKey(mustB64(cred.PublicKey))
	if err != nil {
		return zero, errRejected("stored key unusable")
	}
	chash := sha256.Sum256(cdRaw)
	if !key.verify(append(append([]byte(nil), ad...), chash[:]...), sig) {
		return zero, errRejected("bad signature")
	}
	// The signature counter must grow; authenticators without a counter send 0 every
	// time. Checked again under the store's lock, so two parallel answers cannot both pass.
	err = s.Store.update(user, cred.ID, func(c *Credential) error {
		if (c.SignCount != 0 || count != 0) && count <= c.SignCount {
			return errRejected("signature counter went back (cloned authenticator?)")
		}
		c.SignCount = count
		c.LastUsed = s.now().Unix()
		c.BackupState = flags&flagBS != 0
		return nil
	})
	if err != nil {
		return zero, err
	}
	return model.PasskeyLogin{User: user, UV: flags&flagUV != 0, Name: cred.Name, CredID: cred.ID,
		Synced: cred.BackupEligible}, nil
}

func mustB64(s string) []byte {
	b, _ := unb64(s)
	return b
}
