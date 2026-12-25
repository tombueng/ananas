// English manual pages in one chunk.
export default import.meta.glob('../../../docs/benutzerhandbuch/*.en.md', { query: '?raw', import: 'default', eager: true });
