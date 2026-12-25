// Promise-based confirmation dialog: if (await confirm({...})) doIt();
// option: label of an extra checkbox; its value is in confirmState.optionValue after the dialog
export const confirmState = $state({ open: false, title: '', detail: '', confirmLabel: '', danger: false, typeName: '', items: [], option: '', optionValue: false });
let resolver = null;

export function confirm(opts) {
  Object.assign(confirmState, { detail: '', danger: false, typeName: '', items: [], option: '', optionValue: false, ...opts, open: true });
  return new Promise((res) => {
    resolver = res;
  });
}

export function settle(ok) {
  confirmState.open = false;
  if (resolver) resolver(ok);
  resolver = null;
}
