package processes

import (
	"regexp"
	"strings"
)

// Text is a string in both languages.
type Text struct{ DE, EN string }

func (t Text) choice(lang string) string {
	if lang == "en" && t.EN != "" {
		return t.EN
	}
	return t.DE
}

// Bekannt describes a program of this NAS: a friendly name and one sentence.
// Keys: "u:<unit>" (systemd unit) or "c:<comm>" (process name).
type KnownEntry struct {
	Keys []string
	Name Text
	Desc Text
	Cat  string // optional: "s" forces system service grouping (unused)
}

func b(keys string, nd, ne, bd, be string) KnownEntry {
	return KnownEntry{Keys: strings.Fields(keys), Name: Text{nd, ne}, Desc: Text{bd, be}}
}

// bekannteProgramme: the curated table. Looked up by unit first, then by
// process name.
var knownProgramme = []KnownEntry{
	b("u:smbd.service c:smbd c:smbd-notifyd c:smbd-cleanupd", "Samba-Dateiserver", "Samba file server",
		"Stellt die Freigaben für Windows, macOS und Linux im Netzwerk bereit (SMB).", "Serves the shared folders to Windows, macOS and Linux over the network (SMB)."),
	b("u:nmbd.service c:nmbd", "Samba-Namensdienst", "Samba name service",
		"Macht die NAS im Netzwerk unter ihrem Namen auffindbar (NetBIOS).", "Makes the NAS findable by name on the network (NetBIOS)."),
	b("c:winbindd u:winbind.service", "Samba-Anmeldevermittler", "Samba winbind",
		"Verbindet Samba mit Benutzerkonten und Gruppen.", "Connects Samba with user accounts and groups."),
	b("c:rpcd_classic c:rpcd_lsad c:rpcd_winreg c:rpcd_spoolss c:rpcd_epmapper c:rpcd_fsrvp c:samba-dcerpcd", "Samba-Hilfsdienst", "Samba helper",
		"Hilfsprozess von Samba für Windows-Fernaufrufe.", "Helper process of Samba for Windows remote calls."),
	b("u:nginx.service c:nginx", "Webserver (nginx)", "Web server (nginx)",
		"Nimmt Verbindungen im Browser entgegen, sichert sie mit HTTPS und leitet sie an das Portal und die Apps weiter.", "Accepts browser connections, secures them with HTTPS and passes them on to the portal and the apps."),
	b("u:ssh.service u:sshd.service c:sshd", "SSH-Server", "SSH server",
		"Erlaubt die Anmeldung auf der Kommandozeile aus der Ferne und das Kopieren von Dateien per SSH.", "Allows remote command-line sign-in and file copying over SSH."),
	b("u:docker.service c:dockerd", "Docker-Dienst", "Docker engine",
		"Startet und verwaltet alle Container (Paperless, Immich, teddycloud …).", "Starts and manages all containers (Paperless, Immich, teddycloud …)."),
	b("u:containerd.service c:containerd", "Container-Laufzeit (containerd)", "Container runtime (containerd)",
		"Führt im Auftrag von Docker die Container aus.", "Runs the containers on behalf of Docker."),
	b("c:containerd-shim containerd-shim-runc-v2 c:containerd-shim-runc-v2", "Container-Wächter", "Container shim",
		"Hält einen einzelnen Container am Laufen und leitet seine Ausgabe weiter.", "Keeps a single container running and forwards its output."),
	b("c:docker-proxy", "Docker-Portweiterleitung", "Docker port forwarder",
		"Leitet einen Netzwerkport der NAS in einen Container weiter.", "Forwards a network port of the NAS into a container."),
	b("u:libvirtd.service u:virtqemud.service c:libvirtd c:virtqemud", "VM-Verwaltung (libvirt)", "VM manager (libvirt)",
		"Startet, überwacht und beendet die virtuellen Maschinen, zum Beispiel die von Home Assistant.", "Starts, monitors and stops the virtual machines, for example the Home Assistant one."),
	b("c:virtlogd c:virtlockd u:virtlogd.service u:virtlockd.service", "VM-Hilfsdienst (libvirt)", "VM helper (libvirt)",
		"Schreibt die Konsolenausgabe der virtuellen Maschinen mit und verhindert Doppelstarts.", "Records the console output of the virtual machines and prevents double starts."),
	b("c:dnsmasq", "Netzwerkhelfer für VMs (dnsmasq)", "Network helper for VMs (dnsmasq)",
		"Vergibt Adressen und beantwortet Namensanfragen für das virtuelle Netz.", "Hands out addresses and answers name lookups for the virtual network."),
	b("c:swtpm", "Virtuelles TPM", "Virtual TPM",
		"Stellt einer virtuellen Maschine einen eigenen Sicherheitschip nach.", "Emulates a security chip for a virtual machine."),
	b("c:kopia u:kopia.service", "Kopia-Sicherung", "Kopia backup",
		"Sichert Daten verschlüsselt und dedupliziert, auch auf die zweite NAS.", "Backs up data encrypted and deduplicated, including to the second NAS."),
	b("c:wg c:wg-quick u:wg-quick@wg0.service u:wireguard.service", "WireGuard-Tunnel", "WireGuard tunnel",
		"Verschlüsselter Tunnel zwischen den beiden NAS-Standorten für die Sicherung.", "Encrypted tunnel between the two NAS sites for the backup."),
	b("u:chrony.service u:chronyd.service c:chronyd", "Uhrzeit-Abgleich (chrony)", "Time sync (chrony)",
		"Hält die Uhr der NAS über das Internet auf die Sekunde genau.", "Keeps the clock of the NAS accurate over the internet."),
	b("u:systemd-timesyncd.service c:systemd-timesyn", "Uhrzeit-Abgleich", "Time sync",
		"Hält die Uhr der NAS über das Internet auf die Sekunde genau.", "Keeps the clock of the NAS accurate over the internet."),
	b("u:nasportal.service c:nasportal", "NAS-Portal", "NAS portal",
		"Diese Weboberfläche: Übersicht, Freigaben, Container, Task-Manager und mehr.", "This web interface: overview, shares, containers, task manager and more."),
	b("u:nasportal-helper.service", "NAS-Portal Helfer (root)", "NAS portal helper (root)",
		"Führt die Änderungen des Portals mit Administratorrechten aus und schreibt das Änderungsprotokoll.", "Carries out the portal's changes with administrator rights and writes the audit log."),
	b("u:nasmelder.service c:nasmelder", "NAS-Melder", "NAS notifier",
		"Schickt Meldungen der NAS per Mail oder Push, zum Beispiel bei Plattenproblemen.", "Sends the NAS's notices by mail or push, for example on disk problems."),
	b("u:ananas-chronik.service c:ananas-chronik", "Verlaufsaufzeichnung (Chronik)", "History recorder (Chronik)",
		"Zeichnet Auslastung, Temperaturen und Füllstände für die Verlaufsdiagramme auf.", "Records load, temperatures and fill levels for the history charts."),
	b("u:ananas-appupdate.service c:ananas-appupdate", "App-Aktualisierung", "App updater",
		"Prüft, ob für die installierten Apps neue Versionen vorliegen, und spielt sie ein.", "Checks whether new versions exist for the installed apps and applies them."),
	b("c:cockpit-ws c:cockpit-bridge c:cockpit-tls u:cockpit.service", "Cockpit-Verwaltung", "Cockpit administration",
		"Webkonsole für Server und virtuelle Maschinen, Port 9090.", "Web console for the server and virtual machines, port 9090."),
	b("u:cron.service c:cron", "Zeitplaner (cron)", "Scheduler (cron)",
		"Startet regelmäßige Aufgaben zu festen Zeiten.", "Starts recurring jobs at fixed times."),
	b("u:systemd-journald.service c:systemd-journal", "Systemprotokoll (journald)", "System log (journald)",
		"Sammelt die Meldungen aller Dienste und des Kernels.", "Collects the messages of all services and the kernel."),
	b("u:systemd-udevd.service c:systemd-udevd", "Geräteverwaltung (udev)", "Device manager (udev)",
		"Erkennt neue Platten und Geräte und richtet sie ein.", "Detects new disks and devices and sets them up."),
	b("u:systemd-logind.service c:systemd-logind", "Sitzungsverwaltung", "Session manager",
		"Verwaltet Anmeldungen und Tasten wie den Ausschalter.", "Manages sign-ins and keys such as the power button."),
	b("u:systemd-resolved.service c:systemd-resolve", "Namensauflösung", "Name resolver",
		"Übersetzt Rechnernamen in Netzwerkadressen (DNS).", "Translates host names to network addresses (DNS)."),
	b("u:systemd-networkd.service c:systemd-network", "Netzwerkeinrichtung", "Network setup",
		"Richtet Netzwerkkarten, Adressen und Brücken ein.", "Sets up network cards, addresses and bridges."),
	b("u:NetworkManager.service c:NetworkManager", "Netzwerkeinrichtung", "Network setup",
		"Richtet Netzwerkkarten und Adressen ein.", "Sets up network cards and addresses."),
	b("c:systemd", "Systemverwalter (systemd)", "System manager (systemd)",
		"Startet alle Dienste und überwacht sie. Prozess 1 – ohne ihn läuft nichts.", "Starts and watches all services. Process 1 – nothing runs without it."),
	b("c:dbus-daemon c:dbus-broker", "Systembus (D-Bus)", "System bus (D-Bus)",
		"Lässt Programme und Dienste untereinander Nachrichten austauschen.", "Lets programs and services exchange messages."),
	b("u:polkit.service c:polkitd", "Rechteprüfung (polkit)", "Permission checks (polkit)",
		"Entscheidet, welche Programme Systemaufgaben ausführen dürfen.", "Decides which programs may perform system tasks."),
	b("u:avahi-daemon.service c:avahi-daemon", "Namensdienst im LAN (Avahi)", "LAN name service (Avahi)",
		"Macht die NAS als „nas1.local“ im Heimnetz auffindbar (mDNS).", "Makes the NAS findable as “nas1.local” on the home network (mDNS)."),
	b("u:rsyslog.service c:rsyslogd", "Protokolldienst (rsyslog)", "Log service (rsyslog)",
		"Schreibt Systemmeldungen in Textdateien.", "Writes system messages to text files."),
	b("u:smartmontools.service u:smartd.service c:smartd", "Plattenüberwachung (SMART)", "Disk monitoring (SMART)",
		"Prüft regelmäßig die Gesundheit der Platten und warnt vor Ausfällen.", "Regularly checks the health of the disks and warns before failures."),
	b("u:udisks2.service c:udisksd", "Laufwerksdienst (udisks)", "Drive service (udisks)",
		"Hängt Laufwerke und USB-Platten ein und aus.", "Mounts and unmounts drives and USB disks."),
	b("c:agetty c:getty u:getty@tty1.service u:serial-getty@ttyS0.service", "Anmeldung an der Konsole", "Console sign-in",
		"Wartet am Bildschirm oder an der seriellen Schnittstelle auf eine Anmeldung.", "Waits for a sign-in on the screen or the serial port."),
	b("c:login", "Anmeldung", "Sign-in", "Meldet einen Benutzer an der Konsole an.", "Signs a user in on the console."),
	b("c:bash c:sh c:dash c:zsh c:fish", "Kommandozeile (Shell)", "Command line (shell)",
		"Das Programm, in das du Befehle eintippst.", "The program you type commands into."),
	b("c:sudo", "Befehl mit Administratorrechten", "Command with administrator rights",
		"Führt einen Befehl als Administrator aus.", "Runs a command as administrator."),
	b("c:tmux c:screen", "Terminal-Sitzung (tmux)", "Terminal session (tmux)",
		"Hält Konsolensitzungen am Leben, auch wenn die Verbindung abbricht.", "Keeps console sessions alive even if the connection drops."),
	b("c:sftp-server", "SFTP-Dateiübertragung", "SFTP file transfer", "Überträgt Dateien über eine SSH-Verbindung.", "Transfers files over an SSH connection."),
	b("c:(sd-pam) c:systemd-user-ru", "Benutzersitzung (systemd)", "User session (systemd)",
		"Hilfsprozess der Anmeldung eines Benutzers.", "Helper process of a user's sign-in."),
	b("c:btrfs c:btrfs-scrub u:btrfs-scrub@-.service", "Btrfs-Prüflauf (scrub)", "Btrfs scrub",
		"Liest alle Daten und prüft die Prüfsummen, um stille Fehler zu finden.", "Reads all data and verifies the checksums to find silent errors."),
	b("c:btrbk", "Snapshots (btrbk)", "Snapshots (btrbk)",
		"Legt Btrfs-Schnappschüsse an und räumt alte weg.", "Creates Btrfs snapshots and removes old ones."),
	b("c:apt c:apt-get c:dpkg c:unattended-upgr", "Paketverwaltung (apt)", "Package manager (apt)",
		"Installiert oder aktualisiert Programme des Systems.", "Installs or updates system programs."),
	b("c:fwupd", "Firmware-Aktualisierung", "Firmware updates", "Sucht Firmware-Updates für Geräte.", "Looks for firmware updates for devices."),
	b("c:tailscaled", "Tailscale-VPN", "Tailscale VPN", "Privates Netz zu den eigenen Geräten.", "Private network to your own devices."),
	b("c:postgres c:postmaster", "Datenbank (PostgreSQL)", "Database (PostgreSQL)",
		"Speichert die Daten einer App, zum Beispiel Dokumente und Fotos mit ihren Angaben.", "Stores an app's data, for example documents and photos with their details."),
	b("c:redis-server c:valkey-server c:redis", "Zwischenspeicher (Redis)", "Cache (Redis)",
		"Schneller Speicher für Aufgabenlisten und Zwischenwerte einer App.", "Fast memory for task queues and intermediate values of an app."),
	b("c:mariadbd c:mysqld", "Datenbank (MariaDB)", "Database (MariaDB)", "Speichert die Daten einer App.", "Stores an app's data."),
	b("c:mosquitto", "MQTT-Vermittler (Mosquitto)", "MQTT broker (Mosquitto)",
		"Verteilt Nachrichten zwischen Sensoren, Schaltern und Home Assistant.", "Distributes messages between sensors, switches and Home Assistant."),
	b("c:teddycloud", "teddyCloud", "teddyCloud",
		"Eigene Cloud für die Toniebox: liefert Hörspiele aus dem eigenen Netz.", "Own cloud for the Toniebox: serves audio stories from the home network."),
	b("c:immich c:immich-api c:immich-server", "Immich Server", "Immich server",
		"Die Foto-Verwaltung: Hochladen, Alben, Gesichter und die Webseite.", "The photo manager: uploads, albums, faces and the website."),
	b("c:immich_ml c:immich-ml", "Immich Bilderkennung", "Immich machine learning",
		"Erkennt Gesichter und Motive in Fotos und rechnet viel.", "Recognises faces and subjects in photos and is compute-heavy."),
	b("c:paperless c:granian c:gunicorn", "Paperless Webserver", "Paperless web server",
		"Liefert die Paperless-Webseite aus und nimmt Dokumente an.", "Serves the Paperless website and receives documents."),
	b("c:celery", "Paperless Hintergrundaufgaben", "Paperless background tasks",
		"Liest eingehende Dokumente ein, erkennt Text und ordnet sie zu.", "Imports incoming documents, recognises text and files them."),
	b("c:tika-server c:tika", "Paperless Textextraktion (Tika)", "Paperless text extraction (Tika)", "Liest Text aus Office-Dokumenten.", "Reads text from office documents."),
	b("c:gotenberg", "Paperless Dokumentwandler", "Paperless document converter", "Wandelt Office-Dateien in PDF um.", "Converts office files to PDF."),
	b("c:tesseract c:ocrmypdf", "Texterkennung (OCR)", "Text recognition (OCR)", "Liest Text aus Scans und Fotos.", "Reads text from scans and photos."),
	b("c:hass c:homeassistant", "Home Assistant", "Home Assistant", "Die Hausautomation: Geräte, Szenen und Abläufe.", "The home automation: devices, scenes and routines."),
	b("c:s6-svscan c:s6-supervise", "Dienstüberwachung (s6)", "Service supervision (s6)", "Startet die Prozesse eines Containers neu, wenn sie enden.", "Restarts a container's processes when they end."),
	b("c:tini c:dumb-init", "Container-Init", "Container init", "Erster Prozess im Container; räumt beendete Prozesse auf.", "First process in a container; cleans up finished processes."),
	b("c:node c:nodejs", "Node.js-Programm", "Node.js program", "Ein in JavaScript geschriebenes Programm.", "A program written in JavaScript."),
	b("c:python3 c:python", "Python-Programm", "Python program", "Ein in Python geschriebenes Programm oder Skript.", "A program or script written in Python."),
	b("c:java", "Java-Programm", "Java program", "Ein in Java geschriebenes Programm.", "A program written in Java."),
	b("c:rclone", "rclone-Kopie", "rclone copy", "Kopiert Daten zu oder von einem Cloud-Speicher.", "Copies data to or from a cloud storage."),
	b("c:rsync", "rsync-Kopie", "rsync copy", "Gleicht Ordner effizient ab.", "Synchronises folders efficiently."),
	b("c:ntfs-3g c:fusermount3", "Dateisystem-Treiber (FUSE)", "Filesystem driver (FUSE)", "Bindet ein fremdes Dateisystem ein.", "Mounts a foreign filesystem."),
	b("c:mdadm c:mdadm-monitor", "RAID-Überwachung", "RAID monitoring", "Überwacht RAID-Verbünde auf Ausfälle.", "Monitors RAID arrays for failures."),
	b("c:upsd c:upsmon", "USV-Überwachung", "UPS monitoring", "Überwacht die unterbrechungsfreie Stromversorgung.", "Monitors the uninterruptible power supply."),
	b("c:ps c:top c:htop", "Prozessanzeige", "Process viewer", "Zeigt laufende Prozesse an.", "Shows running processes."),
}

// qemuText: description of a VM process.
var qemuDesc = Text{
	"Die virtuelle Maschine selbst: Der Rechner im Rechner läuft als dieser eine Prozess. Sein Speicher und seine Rechenzeit gehören der VM.",
	"The virtual machine itself: the computer inside the computer runs as this one process. Its memory and CPU time belong to the VM.",
}

// bekannteVMs: friendly descriptions of libvirt domains by name.
var knownVMs = map[string]Text{
	"homeassistant": {"Home Assistant OS: die Hausautomation läuft als eigene virtuelle Maschine.", "Home Assistant OS: the home automation runs as its own virtual machine."},
}

// bekannteProjekte: Compose projects (Docker labels) and their friendly names.
var knownProjects = map[string]KnownEntry{
	"paperless":     b("", "Paperless-ngx", "Paperless-ngx", "Dokumentenarchiv: scannt, erkennt Text und ordnet Papiere ein.", "Document archive: scans, recognises text and files papers."),
	"immich":        b("", "Immich", "Immich", "Foto- und Videoarchiv mit Gesichtserkennung und App fürs Handy.", "Photo and video archive with face recognition and a phone app."),
	"teddycloud":    b("", "teddyCloud", "teddyCloud", "Eigene Cloud für die Toniebox.", "Own cloud for the Toniebox."),
	"homeassistant": b("", "Home Assistant", "Home Assistant", "Hausautomation.", "Home automation."),
}

// bekannteImages: stand-alone containers by image name part.
var knownImages = []KnownEntry{
	b("immich-server", "Immich Server", "Immich server", "Foto-Verwaltung.", "Photo manager."),
	b("immich-machine-learning", "Immich Bilderkennung", "Immich machine learning", "Erkennt Gesichter und Motive.", "Recognises faces and subjects."),
	b("paperless-ngx", "Paperless-ngx", "Paperless-ngx", "Dokumentenarchiv.", "Document archive."),
	b("postgres", "Datenbank (PostgreSQL)", "Database (PostgreSQL)", "Datenbank einer App.", "An app's database."),
	b("pgvecto", "Datenbank (PostgreSQL)", "Database (PostgreSQL)", "Datenbank einer App.", "An app's database."),
	b("redis", "Zwischenspeicher (Redis)", "Cache (Redis)", "Schneller Speicher einer App.", "An app's fast memory."),
	b("valkey", "Zwischenspeicher (Valkey)", "Cache (Valkey)", "Schneller Speicher einer App.", "An app's fast memory."),
	b("teddycloud", "teddyCloud", "teddyCloud", "Eigene Cloud für die Toniebox.", "Own cloud for the Toniebox."),
	b("mosquitto", "MQTT-Vermittler (Mosquitto)", "MQTT broker (Mosquitto)", "Nachrichtenverteiler für Sensoren und Schalter.", "Message hub for sensors and switches."),
}

var (
	indexKey     = map[string]*KnownEntry{}
	indexOnce    = false
	kernelMuster = []struct {
		re   *regexp.Regexp
		name Text
		desc Text
	}{
		{regexp.MustCompile(`^kworker/(.+)$`), Text{"Kernel-Arbeiter $1", "Kernel worker $1"}, Text{"Führt aufgeschobene Arbeit des Kernels aus, für Treiber, Dateisysteme und Zeitgeber. Taucht überall auf und ist normal.", "Runs deferred kernel work for drivers, file systems and timers. Appears everywhere and is normal."}},
		{regexp.MustCompile(`^ksoftirqd/(\d+)$`), Text{"Kernel-Unterbrechungen, Kern $1", "Kernel soft interrupts, core $1"}, Text{"Verarbeitet Netzwerk- und Zeitgeberereignisse, wenn viele auf einmal anfallen.", "Handles network and timer events when many arrive at once."}},
		{regexp.MustCompile(`^migration/(\d+)$`), Text{"Kernel-Lastverteiler, Kern $1", "Kernel load balancer, core $1"}, Text{"Schiebt Prozesse zwischen den Prozessorkernen.", "Moves processes between processor cores."}},
		{regexp.MustCompile(`^cpuhp/(\d+)$`), Text{"Kernel-Kernverwaltung, Kern $1", "Kernel core hotplug, core $1"}, Text{"Schaltet Prozessorkerne zu und ab.", "Switches processor cores on and off."}},
		{regexp.MustCompile(`^rcu_`), Text{"Kernel-Aufräumer (RCU)", "Kernel cleanup (RCU)"}, Text{"Gibt Kernel-Datenstrukturen frei, wenn sie niemand mehr liest.", "Frees kernel data structures once nobody reads them any more."}},
		{regexp.MustCompile(`^watchdog/(\d+)$`), Text{"Kernel-Wächter, Kern $1", "Kernel watchdog, core $1"}, Text{"Erkennt, wenn ein Prozessorkern hängt.", "Detects when a processor core hangs."}},
		{regexp.MustCompile(`^kswapd(\d+)$`), Text{"Speicher-Aufräumer", "Memory reclaim"}, Text{"Gibt Arbeitsspeicher frei, wenn er knapp wird, und lagert notfalls aus.", "Frees memory when it gets short and swaps out if needed."}},
		{regexp.MustCompile(`^khugepaged$`), Text{"Speicherseiten-Bündler", "Huge page merger"}, Text{"Fasst kleine Speicherseiten zu großen zusammen, das beschleunigt manche Programme.", "Merges small memory pages into large ones, which speeds up some programs."}},
		{regexp.MustCompile(`^kcompactd(\d+)$`), Text{"Speicher-Defragmentierer", "Memory compaction"}, Text{"Ordnet den Arbeitsspeicher, damit große zusammenhängende Blöcke frei bleiben.", "Tidies up memory so large contiguous blocks stay free."}},
		{regexp.MustCompile(`^jbd2/(.+)$`), Text{"Dateisystem-Journal ($1)", "File system journal ($1)"}, Text{"Schreibt das Journal von ext4, damit nach einem Absturz nichts kaputt ist.", "Writes the ext4 journal so nothing is corrupt after a crash."}},
		{regexp.MustCompile(`^btrfs-(.+)$`), Text{"Btrfs $1", "Btrfs $1"}, Text{"Arbeitsfaden des Btrfs-Dateisystems (Aufräumen, Schreiben, Prüfsummen, Transaktionen).", "Worker of the Btrfs file system (cleanup, writing, checksums, transactions)."}},
		{regexp.MustCompile(`^(ext4|xfs|f2fs)[-_](.+)$`), Text{"Dateisystem-Arbeiter ($1)", "File system worker ($1)"}, Text{"Hilfsfaden des Dateisystems.", "Helper thread of the file system."}},
		{regexp.MustCompile(`^kdevtmpfs$`), Text{"Geräteverzeichnis (devtmpfs)", "Device directory (devtmpfs)"}, Text{"Legt die Einträge unter /dev an.", "Creates the entries under /dev."}},
		{regexp.MustCompile(`^kthreadd$`), Text{"Kernel-Threadstarter", "Kernel thread spawner"}, Text{"Mutter aller Kernel-Threads (Prozess 2).", "Parent of all kernel threads (process 2)."}},
		{regexp.MustCompile(`^(oom_reaper|kblockd|kintegrityd|writeback|netns|inet_frag_wq|kaudit|khungtaskd|ksmd|kauditd|crypto|md|edac-poller|devfreq_wq|tpm_dev_wq|ipv6_addrconf|mm_percpu_wq|slub_flushwq|rcu_gp|rcu_par_gp|ata_sff|acpi_thermal_pm|charger_manager|kstrp|zswap-shrink|kmpath_rdacd|kthrotld|vfio-irqfd-cleanup|mld|ecryptfs-kthread|cfg80211|ttm|khvcd|blkcg_punt_bio)`), Text{"Kernel-Hilfsdienst ($1)", "Kernel service ($1)"}, Text{"Interner Dienst des Kernels (Aufräumen, Zwischenspeicher zurückschreiben, Überwachung).", "Internal kernel service (cleanup, writing caches back, monitoring)."}},
		{regexp.MustCompile(`^irq/(\d+)-(.+)$`), Text{"Geräte-Interrupt $2", "Device interrupt $2"}, Text{"Bearbeitet Unterbrechungen des Geräts „$2“ (Interrupt $1).", "Handles interrupts of the device “$2” (IRQ $1)."}},
		{regexp.MustCompile(`^scsi_eh_(\d+)$`), Text{"Platten-Fehlerbehandlung $1", "Disk error handling $1"}, Text{"Kümmert sich um Fehler und Zeitüberschreitungen an einem SATA-/SCSI-Anschluss.", "Handles errors and time-outs on a SATA/SCSI port."}},
		{regexp.MustCompile(`^scsi_tmf_(\d+)$`), Text{"Platten-Steuerbefehle $1", "Disk task management $1"}, Text{"Hilfsfaden für SCSI-Steuerbefehle.", "Helper for SCSI task management."}},
		{regexp.MustCompile(`^usb-storage$|^usbhid|^usb_`), Text{"USB-Treiber", "USB driver"}, Text{"Treiberfaden für USB-Geräte.", "Driver thread for USB devices."}},
		{regexp.MustCompile(`^nvme-(.+)$`), Text{"NVMe-Treiber ($1)", "NVMe driver ($1)"}, Text{"Treiberfaden für NVMe-SSDs.", "Driver thread for NVMe SSDs."}},
		{regexp.MustCompile(`^(md\d*_raid\d+|md\d*_resync|mdX_.+|md_.+)$`), Text{"RAID-Verwaltung ($1)", "RAID management ($1)"}, Text{"Hält ein Software-RAID (md) in Ordnung.", "Keeps a software RAID (md) in order."}},
		{regexp.MustCompile(`^loop(\d+)$`), Text{"Loop-Gerät $1", "Loop device $1"}, Text{"Stellt eine Datei als Laufwerk bereit.", "Presents a file as a drive."}},
		{regexp.MustCompile(`^(kcryptd|kcryptd_io|dm_bufio_cache|dmcrypt_write).*$`), Text{"Verschlüsselung ($1)", "Encryption ($1)"}, Text{"Ver- und entschlüsselt Daten der LUKS-Platte.", "Encrypts and decrypts data of the LUKS disk."}},
		{regexp.MustCompile(`^vhost-(\d+)(-\d+)?$`), Text{"VM-Netzwerkbeschleuniger", "VM network accelerator"}, Text{"Beschleunigt das Netzwerk einer virtuellen Maschine (vhost-net) im Kernel.", "Speeds up the network of a virtual machine (vhost-net) in the kernel."}},
		{regexp.MustCompile(`^(kvm-.+|kvm|kvm-nx-lpage-recovery-.+)$`), Text{"Virtualisierung (KVM)", "Virtualisation (KVM)"}, Text{"Hilfsfaden der Hardware-Virtualisierung für die VMs.", "Helper thread of hardware virtualisation for the VMs."}},
		{regexp.MustCompile(`^card(\d+)-crtc(\d+)$|^i915.*|^(gfx|drm).*|^ttm.*`), Text{"Grafiktreiber ($0)", "Graphics driver ($0)"}, Text{"Treiberfaden der Grafik.", "Driver thread of the graphics."}},
		{regexp.MustCompile(`^(kstrp|bioset|ipv6_addrconf|tls-strp|nfsd.*|lockd|rpciod|xprtiod|nfsiod|cifsd|cifsiod)$`), Text{"Netzwerk-Dateisystem ($1)", "Network file system ($1)"}, Text{"Hilfsfaden für Netzwerkdienste im Kernel.", "Helper thread for network services in the kernel."}},
		{regexp.MustCompile(`^idle_inject/(\d+)$`), Text{"Kern-Pausen, Kern $1", "Core idle injection, core $1"}, Text{"Erzwingt Ruhepausen, damit der Prozessor kühl bleibt.", "Forces idle breaks so the processor stays cool."}},
		{regexp.MustCompile(`^wg-crypt-(.+)$|^wg-.*`), Text{"WireGuard ($0)", "WireGuard ($0)"}, Text{"Ver- und entschlüsselt die Pakete des WireGuard-Tunnels.", "Encrypts and decrypts packets of the WireGuard tunnel."}},
	}
)

func index() {
	if indexOnce {
		return
	}
	for i := range knownProgramme {
		for _, k := range knownProgramme[i].Keys {
			indexKey[k] = &knownProgramme[i]
		}
	}
	indexOnce = true
}

func init() { index() }

// kernelBeschreibung explains a kernel thread by pattern.
func kernelDescription(comm string) (name, desc Text, ok bool) {
	for _, m := range kernelMuster {
		sm := m.re.FindStringSubmatch(comm)
		if sm == nil {
			continue
		}
		ers := func(s string) string {
			for i := len(sm) - 1; i >= 0; i-- {
				s = strings.ReplaceAll(s, "$"+string(rune('0'+i)), sm[i])
			}
			return s
		}
		return Text{ers(m.name.DE), ers(m.name.EN)}, Text{ers(m.desc.DE), ers(m.desc.EN)}, true
	}
	return Text{}, Text{}, false
}

// verschoenere turns a technical name into a readable one:
// "paperless-ngx" → "Paperless ngx".
func beautify(s string) string {
	s = strings.TrimSuffix(s, ".service")
	s = strings.NewReplacer("-", " ", "_", " ").Replace(s)
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// LookupKnown looks a program up in the curated table (unit first, then name).
func LookupKnown(unit, comm string) (name, desc Text, ok bool) {
	if k := find(unit, comm); k != nil {
		return k.Name, k.Desc, true
	}
	return Text{}, Text{}, false
}

// KernelText explains a kernel thread by its name pattern.
func KernelText(comm string) (name, desc Text, ok bool) { return kernelDescription(comm) }

// Auswahl returns the text in the given language ("en" or German).
func (t Text) Selection(lang string) string { return t.choice(lang) }
