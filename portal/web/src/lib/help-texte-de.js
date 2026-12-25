// German manual pages in one chunk (compresses better than one per page).
export default import.meta.glob(['../../../docs/benutzerhandbuch/*.md', '!../../../docs/benutzerhandbuch/*.en.md'], { query: '?raw', import: 'default', eager: true });
