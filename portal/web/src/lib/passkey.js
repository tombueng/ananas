// WebAuthn glue: the server sends binary values as base64url strings, the
// browser API wants ArrayBuffers. Nothing else lives here.

const toBuf = (s) => {
  const b = atob(s.replace(/-/g, '+').replace(/_/g, '/'));
  return Uint8Array.from(b, (c) => c.charCodeAt(0)).buffer;
};
const toB64 = (buf) => btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');

export const passkeysSupported = () => typeof window !== 'undefined' && !!window.PublicKeyCredential && !!navigator.credentials;

// navigator.credentials.create() with the options of /register/start
export async function createPasskey(o, name) {
  const cred = await navigator.credentials.create({
    publicKey: {
      ...o,
      challenge: toBuf(o.challenge),
      user: { ...o.user, id: toBuf(o.user.id) },
      excludeCredentials: (o.excludeCredentials || []).map((c) => ({ ...c, id: toBuf(c.id) })),
    },
  });
  const r = cred.response;
  return {
    client_data_json: toB64(r.clientDataJSON),
    attestation_object: toB64(r.attestationObject),
    transports: r.getTransports ? r.getTransports() : [],
    name,
  };
}

// navigator.credentials.get() with the options of /login/passkey/start
export async function getPasskey(o) {
  const cred = await navigator.credentials.get({
    publicKey: {
      challenge: toBuf(o.challenge),
      rpId: o.rpId,
      timeout: o.timeout,
      userVerification: o.userVerification,
      allowCredentials: (o.allowCredentials || []).map((c) => ({ ...c, id: toBuf(c.id) })),
    },
  });
  const r = cred.response;
  return {
    id: toB64(cred.rawId),
    client_data_json: toB64(r.clientDataJSON),
    authenticator_data: toB64(r.authenticatorData),
    signature: toB64(r.signature),
    user_handle: r.userHandle?.byteLength ? toB64(r.userHandle) : undefined,
  };
}

// true when the user closed or refused the browser's passkey dialog
export const cancelled = (e) => e?.name === 'NotAllowedError' || e?.name === 'AbortError';
