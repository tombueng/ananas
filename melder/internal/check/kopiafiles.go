package check

import "strings"

// Files of the Kopia job wrapper and ananas-backup. The file
// names changed to English; the old names stay readable (the wrapper keeps them as symlinks, but a
// reader may meet a state written by an older wrapper). New name first.

const kopiaRunDir = "/run/kopia/"
const kopiaLibDir = "/var/lib/kopia/"

func kopiaJob(unit string) string { return strings.TrimSuffix(unit, ".service") }

// existing returns the first path that exists, or the first one if none does.
func existing(env *Env, paths ...string) string {
	for _, p := range paths {
		if _, err := env.Sys.Stat(p); err == nil {
			return p
		}
	}
	return paths[0]
}

// progressPath: /run/kopia/kopia-<job>.progress (old: .fortschritt)
func progressPath(env *Env, unit string) string {
	base := kopiaRunDir + kopiaJob(unit)
	return existing(env, base+".progress", base+".fortschritt")
}

// sourcePath: /run/kopia/kopia-<job>.source (old: .quelle)
func sourcePath(env *Env, unit string) string {
	base := kopiaRunDir + kopiaJob(unit)
	return existing(env, base+".source", base+".quelle")
}

// historyPath: /var/lib/kopia/<job>.history (old: .verlauf)
func historyPath(env *Env, job string) string {
	return existing(env, kopiaLibDir+job+".history", kopiaLibDir+job+".verlauf")
}

// pausedPath: /var/lib/kopia/<job>.paused (old: .pausiert)
func pausedPath(env *Env, job string) string {
	return existing(env, kopiaLibDir+job+".paused", kopiaLibDir+job+".pausiert")
}
