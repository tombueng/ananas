package cloudsync

import (
	"strings"
	"testing"
)

// Messages as rclone 1.60 prints them (shortened), with secrets that must go and words that must stay.
func TestMask(t *testing.T) {
	tests := []struct {
		name, in string
		known    []string
		gone     []string
		keep     []string
	}{
		{"s3 signature", `Failed to create file system for "wasabi:": SignatureDoesNotMatch: The request signature we calculated does not match the signature you provided. Check your key and signing method.` + "\n\tstatus code: 403, request id: 1234",
			nil, nil, []string{"SignatureDoesNotMatch", "Check your key and signing method", "status code: 403"}},
		{"no credential providers", `NoCredentialProviders: no valid providers in chain. Deprecated.`, nil, nil, []string{"NoCredentialProviders: no valid providers in chain"}},
		{"access key id in text", `InvalidAccessKeyId: The AWS Access Key Id you provided does not exist in our records. AKIAIOSFODNN7EXAMPLE`, nil, []string{"AKIAIOSFODNN7EXAMPLE"}, []string{"InvalidAccessKeyId"}},
		{"oauth refresh error", `Failed to create file system for "gd:": couldn't find root directory ID: Get "https://www.googleapis.com/drive/v3/files/root?alt=json": oauth2: cannot fetch token: 400 Bad Request` + "\nResponse: {\n  \"error\": \"invalid_grant\",\n  \"error_description\": \"Token has been expired or revoked.\"\n}",
			nil, nil, []string{"invalid_grant", "Token has been expired or revoked", "cannot fetch token"}},
		{"debug header", "Authorization: Bearer ya29.a0AfH6SMBsecret0123456789\nContent-Type: application/json", nil, []string{"ya29.a0AfH6SMBsecret0123456789", "Bearer"}, []string{"Content-Type: application/json"}},
		{"authorization basic", "authorization: Basic dGhvbWFzOnNlY3JldA==", nil, []string{"dGhvbWFzOnNlY3JldA=="}, nil},
		{"token json", `{"access_token":"ya29.abcdefgh12345678","token_type":"Bearer","refresh_token":"1//0gabcdefgh12345678","expiry":"2026-12-03T12:00:00Z"}`,
			nil, []string{"ya29.abcdefgh12345678", "1//0gabcdefgh12345678"}, []string{`"expiry":"2026-12-03T12:00:00Z"`}},
		{"escaped token json", `config: token = "{\"access_token\":\"ya29.abcdefgh12345678\",\"refresh_token\":\"1//0gabcdefgh12345678\"}"`, nil,
			[]string{"ya29.abcdefgh12345678", "1//0gabcdefgh12345678"}, nil},
		{"key value", `Failed: secret_access_key=wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY region=eu-central-1`, nil, []string{"wJalrXUtnFEMI"}, []string{"region=eu-central-1"}},
		{"colon form", `password: hunter2hunter2 user: alice`, nil, []string{"hunter2hunter2"}, []string{"user: alice"}},
		{"command line flag", `rclone sync a b --s3-secret-access-key wJalrXUtnFEMI123456 --transfers 2`, nil, []string{"wJalrXUtnFEMI123456"}, []string{"--transfers 2"}},
		{"url with password", `Get "https://alice:s3cr3tP4ss@cloud.example.org/remote.php/dav/": dial tcp: lookup failed`, nil, []string{"s3cr3tP4ss"}, []string{"cloud.example.org", "alice"}},
		{"sftp auth", `Failed to create file system for "vps:": couldn't connect SSH: ssh: handshake failed: ssh: unable to authenticate, attempted methods [none password], no supported methods remain`, nil, nil, []string{"attempted methods [none password], no supported methods remain"}},
		{"sftp host key", `ssh: handshake failed: knownhosts: key mismatch`, nil, nil, []string{"knownhosts: key mismatch"}},
		{"private key", "key_pem = -----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAA\nAAAAAAsecretsecret\n-----END OPENSSH PRIVATE KEY-----\nafter", nil, []string{"b3BlbnNzaC1rZXk", "secretsecret"}, []string{"after"}},
		{"known value anywhere", `connection to cloud failed for correct horse battery staple at 14:00`, []string{"correct horse battery staple"}, []string{"correct horse"}, []string{"at 14:00"}},
		{"known value escaped", `body: {"p":"a\"b-secret-value"}`, []string{`a"b-secret-value`}, []string{"b-secret-value"}, nil},
		{"b2", `Failed to create file system for "b2:": failed to authorize account: failed to authenticate: 401 unauthorized: bad_auth_token (401 bad_auth_token)`, nil, nil, []string{"failed to authorize account"}},
		{"webdav 401", `Failed to ls: couldn't list files: 401 Unauthorized: Unauthorised`, nil, nil, []string{"401 Unauthorized"}},
		{"jwt", `got eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijklmnop done`, nil, []string{"eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9"}, []string{"done"}},
		{"plain text", `Transferred: 12.3 MiB / 45 MiB, 27%, 1.2 MiB/s, ETA 30s`, nil, nil, []string{"Transferred: 12.3 MiB / 45 MiB, 27%, 1.2 MiB/s, ETA 30s"}},
	}
	for _, tt := range tests {
		got := Mask(tt.in, tt.known...)
		for _, g := range tt.gone {
			if strings.Contains(got, g) {
				t.Errorf("%s: %q is still in %q", tt.name, g, got)
			}
		}
		for _, k := range tt.keep {
			if !strings.Contains(got, k) {
				t.Errorf("%s: %q is gone from %q", tt.name, k, got)
			}
		}
	}
}

func TestShort(t *testing.T) {
	if got := Short("  abc  ", 10); got != "abc" {
		t.Error(got)
	}
	if got := Short(strings.Repeat("ä", 20), 5); got != "ääääää"[:10]+"…" && !strings.HasSuffix(got, "…") {
		t.Error(got)
	}
}
