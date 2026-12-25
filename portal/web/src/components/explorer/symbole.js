// Icons of the file explorer (Lucide, ISC licence), imported one by one.
import Folder from '@lucide/svelte/icons/folder';
import FolderSymlink from '@lucide/svelte/icons/folder-symlink';
import FolderLock from '@lucide/svelte/icons/folder-lock';
import File from '@lucide/svelte/icons/file';
import FileText from '@lucide/svelte/icons/file-text';
import FileImage from '@lucide/svelte/icons/file-image';
import FilePlay from '@lucide/svelte/icons/file-play';
import FileMusic from '@lucide/svelte/icons/file-music';
import FileArchive from '@lucide/svelte/icons/file-archive';
import FileSpreadsheet from '@lucide/svelte/icons/file-spreadsheet';
import FileSymlink from '@lucide/svelte/icons/file-symlink';
import FileQuestion from '@lucide/svelte/icons/file-question-mark';
import FileBox from '@lucide/svelte/icons/file-box';
import Recycle from '@lucide/svelte/icons/recycle';
import Upload from '@lucide/svelte/icons/upload';
import Download from '@lucide/svelte/icons/download';
import FolderPlus from '@lucide/svelte/icons/folder-plus';
import Pencil from '@lucide/svelte/icons/pencil';
import Scissors from '@lucide/svelte/icons/scissors';
import ClipboardPaste from '@lucide/svelte/icons/clipboard-paste';
import Copy from '@lucide/svelte/icons/copy';
import List from '@lucide/svelte/icons/list';
import LayoutGrid from '@lucide/svelte/icons/layout-grid';
import ArrowUp from '@lucide/svelte/icons/arrow-up';
import ArrowLeft from '@lucide/svelte/icons/arrow-left';
import ArrowRight from '@lucide/svelte/icons/arrow-right';
import ChevronLeft from '@lucide/svelte/icons/chevron-left';
import ChevronRight from '@lucide/svelte/icons/chevron-right';
import FolderInput from '@lucide/svelte/icons/folder-input';
import Trash from '@lucide/svelte/icons/trash';
import Eye from '@lucide/svelte/icons/eye';
import EyeOff from '@lucide/svelte/icons/eye-off';
import RotateCcwClock from '@lucide/svelte/icons/rotate-ccw-clock';
import Search from '@lucide/svelte/icons/search';
import X from '@lucide/svelte/icons/x';
import RefreshCw from '@lucide/svelte/icons/refresh-cw';
import Ellipsis from '@lucide/svelte/icons/ellipsis-vertical';
import ExternalLink from '@lucide/svelte/icons/external-link';
import HardDrive from '@lucide/svelte/icons/hard-drive';
import Lock from '@lucide/svelte/icons/lock';
import Check from '@lucide/svelte/icons/check';
import CircleX from '@lucide/svelte/icons/circle-x';
import Funnel from '@lucide/svelte/icons/funnel';

export const sym = {
  ordner: Folder,
  ordnerLink: FolderSymlink,
  ordnerZu: FolderLock,
  datei: File,
  text: FileText,
  bild: FileImage,
  video: FilePlay,
  audio: FileMusic,
  pdf: FileText,
  archiv: FileArchive,
  tabelle: FileSpreadsheet,
  dokument: FileText,
  dateiLink: FileSymlink,
  aussen: FileQuestion,
  sonst: FileBox,
  papierkorb: Recycle,
  hochladen: Upload,
  herunterladen: Download,
  neuerOrdner: FolderPlus,
  umbenennen: Pencil,
  ausschneiden: Scissors,
  einfuegen: ClipboardPaste,
  kopieren: Copy,
  liste: List,
  kacheln: LayoutGrid,
  hoch: ArrowUp,
  zurueck: ArrowLeft,
  vor: ArrowRight,
  links: ChevronLeft,
  rechts: ChevronRight,
  verschieben: FolderInput,
  loeschen: Trash,
  auge: Eye,
  augeZu: EyeOff,
  zeitreise: RotateCcwClock,
  suche: Search,
  zu: X,
  neu: RefreshCw,
  mehr: Ellipsis,
  extern: ExternalLink,
  freigabe: HardDrive,
  schloss: Lock,
  ok: Check,
  fehler: CircleX,
  filter: Funnel,
};

// icon of an entry (kind from art() in lib/explorer.svelte.js)
export function symbolFuer(e, a, papierkorb) {
  if (a === 'ordner') {
    if (papierkorb) return sym.papierkorb;
    if (e.typ === 'l') return sym.ordnerLink;
    if (!e.readable) return sym.ordnerZu;
    return sym.ordner;
  }
  if (e.typ === 'l') return a === 'aussen' ? sym.aussen : sym.dateiLink;
  return sym[a] || sym.datei;
}
