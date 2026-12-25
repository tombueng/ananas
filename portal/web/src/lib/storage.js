// Read a storage key, falling back to a legacy key (migrated once, old one removed).
export function getMigrated(store, key, oldKey) {
  let v = store.getItem(key);
  if (v === null && oldKey) {
    v = store.getItem(oldKey);
    if (v !== null) {
      store.setItem(key, v);
      store.removeItem(oldKey);
    }
  }
  return v;
}
