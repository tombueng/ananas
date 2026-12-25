package tunnelaccess

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
)

// PatchFirewall adds to the text of an older tunnel firewall exactly two
// things, if they are missing: an empty chain `zugang { }` in front of the
// target chain and `jump zugang` directly before the first `counter drop` of
// the target chain. Everything else stays byte for byte. changed is false
// when both are already there.
func PatchFirewall(text, target, access string) (fresh string, changed bool, err error) {
	if !nameRe.MatchString(target) || !nameRe.MatchString(access) {
		return text, false, errors.New("invalid chain name")
	}
	lines := strings.SplitAfter(text, "\n")
	chainRe := regexp.MustCompile(`^(\s*)chain\s+(\w+)\s*\{`)
	accessDa := false
	start := -1
	indent := ""
	for i, l := range lines {
		m := chainRe.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		if m[2] == access {
			accessDa = true
		}
		if m[2] == target && start < 0 {
			start, indent = i, m[1]
		}
	}
	if start < 0 {
		return text, false, fmt.Errorf("chain %q not found in the firewall file", target)
	}
	// end of the target chain: brace matching
	depth, end := 0, -1
	for i := start; i < len(lines) && end < 0; i++ {
		code := lines[i]
		if k := strings.Index(code, "#"); k >= 0 {
			code = code[:k]
		}
		depth += strings.Count(code, "{") - strings.Count(code, "}")
		if depth <= 0 {
			end = i
		}
	}
	if end < 0 {
		return text, false, errors.New("the target chain is not closed")
	}
	jumpRe := regexp.MustCompile(`^\s*jump\s+` + regexp.QuoteMeta(access) + `\s*(#.*)?$`)
	drop, jumpDa := -1, false
	for i := start + 1; i < end; i++ {
		t := strings.TrimRight(lines[i], "\r\n")
		if jumpRe.MatchString(t) {
			jumpDa = true
		}
		if drop < 0 && strings.HasPrefix(strings.TrimSpace(t), "counter drop") {
			drop = i
		}
	}
	if accessDa && jumpDa {
		return text, false, nil
	}
	if !jumpDa && drop < 0 {
		return text, false, fmt.Errorf("no `counter drop` in chain %q – not the expected firewall file", target)
	}
	var b strings.Builder
	for i, l := range lines {
		if i == start && !accessDa {
			b.WriteString(indent + "# Kette \"" + access + "\": leer, solange der Zugriff aus dem Tunnelnetz auf \"nur_sicherung\" steht;\n")
			b.WriteString(indent + "# the portal fills it (setting \"Access from the tunnel network\") without touching the fixed rules\n")
			b.WriteString(indent + "chain " + access + " {\n" + indent + "}\n")
		}
		if i == drop && !jumpDa {
			ind := l[:len(l)-len(strings.TrimLeft(l, " \t"))]
			b.WriteString(ind + "jump " + access + "\n")
		}
		b.WriteString(l)
	}
	return b.String(), true, nil
}

func (m *Manager) chainLive(ctx context.Context) bool {
	p := m.Params()
	_, err := m.Run(ctx, "", "nft", "list", "chain", p.Table, p.Chain)
	return err == nil
}

// Vorbereiten makes an older tunnel firewall ready: adds the empty chain and the jump to the
// firewall file (backup <datei>.vor-zugang, `nft -c -f`, atomic replace), then loads it and the
// rules file again. Any failure restores the old file. The level stays as it was.
func (m *Manager) Prepare(ctx context.Context) (model.TunnelPrepared, error) {
	var res model.TunnelPrepared
	if err := m.enabled(); err != nil {
		return res, err
	}
	file, target := m.Cfg.PreparationFile, m.Cfg.PreparationChain
	if file == "" || target == "" {
		return res, model.Errorf(model.KindUnavailable, "tunnelzugang.vorbereitung_datei is empty – nothing to prepare")
	}
	if _, err := os.Stat(m.StateFile); err == nil {
		return res, model.Errorf(model.KindConflict, "a change is waiting for confirmation")
	}
	st, err := os.Lstat(file)
	if err != nil || !st.Mode().IsRegular() {
		return res, model.Errorf(model.KindUnavailable, "%s is not a regular file", file)
	}
	alt, err := os.ReadFile(file)
	if err != nil {
		return res, err
	}
	fresh, changed, err := PatchFirewall(string(alt), target, m.Cfg.Chain)
	if err != nil {
		return res, model.Errorf(model.KindConflict, "%v", err)
	}
	if !changed && m.chainLive(ctx) {
		return res, nil // nothing to do
	}
	restore := func(cause error) (model.TunnelPrepared, error) {
		var errs []string
		if changed {
			if werr := fsx.WriteFileAtomic(file, alt, 0o644); werr != nil {
				errs = append(errs, werr.Error())
			}
		}
		if out, lerr := m.Run(ctx, "", "nft", "-f", file); lerr != nil {
			errs = append(errs, "reload: "+out)
		}
		if len(errs) > 0 {
			return model.TunnelPrepared{}, fmt.Errorf("%v; restoring: %s", cause, strings.Join(errs, "; "))
		}
		return model.TunnelPrepared{}, fmt.Errorf("%v (old firewall restored)", cause)
	}
	if changed {
		res.Backup = file + ".vor-zugang"
		if err := fsx.WriteFileAtomic(res.Backup, alt, 0o600); err != nil {
			return model.TunnelPrepared{}, err
		}
		tmp := file + ".zugang-neu"
		if err := fsx.WriteFileAtomic(tmp, []byte(fresh), 0o600); err != nil {
			return model.TunnelPrepared{}, err
		}
		out, cerr := m.Run(ctx, "", "nft", "-c", "-f", tmp)
		os.Remove(tmp)
		if cerr != nil {
			return model.TunnelPrepared{}, model.Errorf(model.KindInvalid, "nft refused the new firewall file, nothing changed: %s", out)
		}
		if err := fsx.WriteFileAtomic(file, []byte(fresh), 0o644); err != nil {
			return model.TunnelPrepared{}, err
		}
		res.Changed = true
	}
	if out, err := m.Run(ctx, "", "nft", "-f", file); err != nil {
		return restore(fmt.Errorf("loading the firewall failed: %s", out))
	}
	res.Loaded = true
	// the rules of the confirmed level are gone with the reload: load them again
	if _, err := os.Stat(m.Cfg.File); err == nil {
		if out, err := m.Run(ctx, "", "nft", "-f", m.Cfg.File); err != nil {
			return restore(fmt.Errorf("loading %s failed: %s", m.Cfg.File, out))
		}
	}
	return res, nil
}
