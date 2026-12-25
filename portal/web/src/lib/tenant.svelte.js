// Multi-tenancy in the interface: what the signed-in account is (device
// administrator, tenant admin or user, or a sysadmin acting in a tenant) and
// which pages it may see. The server decides everything; this only hides what
// would answer "denied". /api/session carries `scope` when tenants are on.
import { api } from './api.js';
import { app } from './state.svelte.js';

// route keys / desktop app ids a tenant scope may open (see tenantRoutes in internal/server/tenants.go)
const BASE_PAGES = ['myusers', 'appearance', 'help'];

// websites: switched on (capability) and, inside a tenant, the permission "hosting"
export const hostingOn = () => {
  if (!app.meta?.capabilities?.hosting) return false;
  const sc = app.session?.scope;
  if (!sc || sc.kind !== 'tenant') return true;
  return sc.role === 'admin' || (sc.permissions || []).includes('hosting');
};
// files: the explorer shows the own tenant folder only. Needs the permission "files"; a device administrator who
// entered the tenant does not get it (the server answers 403: the files are reached with the tenant's own accounts)
export const filesOn = () => {
  const sc = app.session?.scope;
  if (!sc || sc.kind !== 'tenant' || sc.acting) return false;
  return sc.role === 'admin' || (sc.permissions || []).includes('files');
};
// route keys / desktop app ids a tenant scope may open
export const tenantPages = () => [...BASE_PAGES, ...(hostingOn() ? ['hosting', 'logs'] : []), ...(filesOn() ? ['files'] : [])]; // logs: the own websites' logs

export const scope = () => app.session?.scope || null;
export const tenantsOn = () => !!app.meta?.capabilities?.tenants;
export const inTenant = () => scope()?.kind === 'tenant';
export const isActing = () => !!scope()?.acting;
// the device administrator outside of any tenant
export const canManageTenants = () => tenantsOn() && scope()?.kind === 'system' && !!scope()?.sysadmin;

// A change of scope reloads the portal: windows, polling and caches start clean.
export async function enterTenant(id) {
  await api('/api/tenants/' + encodeURIComponent(id) + '/enter', { method: 'POST', body: {} });
  location.assign('/my-users');
}
export async function leaveTenant() {
  await api('/api/tenant/leave', { method: 'POST', body: {} });
  location.assign('/tenants');
}
