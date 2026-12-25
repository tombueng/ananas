import { i18n, ensureSeiten } from '../lib/i18n.svelte.js';

// Page components per route key; loaded on first use (same chunks as the
// classic view).
const roh = {
  dashboard: () => import('../pages/Dashboard.svelte'),
  apps: () => import('../pages/Apps.svelte'),
  hardware: () => import('../pages/Hardware.svelte'),
  energy: () => import('../pages/Energy.svelte'),
  memory: () => import('../pages/Memory.svelte'),
  cloudsync: () => import('../pages/CloudSync.svelte'),
  containers: () => import('../pages/Containers.svelte'),
  vms: () => import('../pages/VMs.svelte'),
  storage: () => import('../pages/Storage.svelte'),
  shares: () => import('../pages/Shares.svelte'),
  snapshots: () => import('../pages/Snapshots.svelte'),
  network: () => import('../pages/Network.svelte'),
  logs: () => import('../pages/Logs.svelte'),
  users: () => import('../pages/Users.svelte'),
  tenants: () => import('../pages/Tenants.svelte'),
  myusers: () => import('../pages/MyUsers.svelte'),
  tasks: () => import('../pages/Tasks.svelte'),
  system: () => import('../pages/System.svelte'),
  help: () => import('../pages/Help.svelte'),
  files: () => import('../pages/Explorer.svelte'),
  backup: () => import('../pages/Backup.svelte'),
  resources: () => import('../pages/Resources.svelte'),
  updatehistory: () => import('../pages/UpdateHistory.svelte'),
  chronik: () => import('../pages/HistoryStorage.svelte'),
  catalog: () => import('../pages/Catalog.svelte'),
  notifications: () => import('../pages/Notifications.svelte'),
  account: () => import('../pages/Account.svelte'),
  appearance: () => import('./Erscheinung.svelte'),
  processes: () => import('../pages/Prozesse.svelte'),
  anmeldedienst: () => import('../pages/SignInService.svelte'),
  assistants: () => import('../pages/Assistants.svelte'),
  setup: () => import('../pages/InitialSetup.svelte'),
  certificates: () => import('../pages/Certificates.svelte'),
  ports: () => import('../pages/PortForwards.svelte'),
  gateway: () => import('../pages/Gateway.svelte'),
  hosting: () => import('../pages/Hosting.svelte'),
  firewall: () => import('../pages/Firewall.svelte'),
  clientbackup: () => import('../pages/ClientBackup.svelte'),
  protection: () => import('../pages/Protection.svelte'),
  backuppartner: () => import('../pages/BackupPartner.svelte'),
  phonevpn: () => import('../pages/PhoneVpn.svelte'),
};

// The German page texts come along with the first page after the overview.
export const seiten = Object.fromEntries(
  Object.entries(roh).map(([k, f]) => [k, () => Promise.all([f(), i18n.lang === 'de' ? ensureSeiten() : 0]).then(([m]) => m)]),
);
