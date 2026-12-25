package model

// ---- single sign-on ----

// OIDCEvent is an audit entry of the single sign-on (OpenID Connect).
type OIDCEvent struct {
	// Action: "login" (authorization at /oidc/authorize), "token" (code
	// redemption at /oidc/token) or "logout".
	Action string `json:"action"`
	Client string `json:"client"`
	User   string `json:"user,omitempty"`
	// Error is the reason of a denial; "" = success.
	Error string `json:"error,omitempty"`
}

// ---- trusted devices ----

// DeviceEvent is an audit entry about a trusted device ("Trust this device").
// The acting user comes with the request (actor); for
// automatic removals it is "system".
type DeviceEvent struct {
	// Action: "vertraut" (trust created), "genutzt" (TOTP skipped) or
	// "entfernt" (revoked by a user or invalidated automatically).
	Action string `json:"action"`
	User   string `json:"user"`  // owner of the device
	ID     string `json:"id"`    // public ID of the entry
	Label  string `json:"label"` // browser and operating system
	Reason string `json:"reason,omitempty"`
}
