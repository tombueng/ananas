package logs

import (
	"sort"
	"strings"
)

// Normalize checks a query and fills in the defaults. The returned query is safe to use.
func (q Query) Normalize() (Query, error) {
	if len(q.Sources) == 0 {
		return q, invalid("no source selected")
	}
	if len(q.Sources) > maxSources {
		return q, invalid("too many sources")
	}
	seen := map[string]bool{}
	var src []string
	for _, s := range q.Sources {
		if len(s) == 0 || len(s) > 200 {
			return q, invalid("bad source")
		}
		if !seen[s] {
			seen[s] = true
			src = append(src, s)
		}
	}
	q.Sources = src
	if _, ok := levelMax[q.Level]; !ok {
		return q, invalid("unknown level")
	}
	if !bootValues[q.Boot] {
		return q, invalid("unknown boot")
	}
	q.Text = strings.TrimSpace(q.Text)
	if len(q.Text) > maxText {
		return q, invalid("search text too long")
	}
	if q.Limit <= 0 {
		q.Limit = DefaultLimit
	}
	if q.Limit > MaxLimit {
		q.Limit = MaxLimit
	}
	if q.Since < 0 || q.Until < 0 || (q.Until != 0 && q.Since > q.Until) {
		return q, invalid("bad time window")
	}
	if q.Before != "" && q.After != "" {
		return q, invalid("before and after together")
	}
	if _, _, err := parseCursor(q.Before); err != nil {
		return q, invalid("bad cursor")
	}
	if _, _, err := parseCursor(q.After); err != nil {
		return q, invalid("bad cursor")
	}
	return q, nil
}

// Match reports whether an entry passes the time, level and text filters. The entry's message
// must already be masked.
func (q Query) Match(e Entry) bool {
	if q.Since != 0 && e.T < q.Since {
		return false
	}
	if q.Until != 0 && e.T > q.Until {
		return false
	}
	if max, ok := levelMax[q.Level]; ok && e.P > max {
		return false
	}
	if q.Text != "" {
		t := strings.ToLower(q.Text)
		if !strings.Contains(strings.ToLower(e.Msg), t) && !strings.Contains(strings.ToLower(e.Ident), t) {
			return false
		}
	}
	return true
}

// Select filters, orders and pages entries of several sources. cands holds the entries per
// source in the order of q.Sources (each source oldest first). The result is oldest first:
// the newest Limit matches (or, with After, the first Limit matches after the cursor).
func Select(cands [][]Entry, q Query) Result {
	var all []Entry
	for _, c := range cands {
		for _, e := range c {
			if q.Match(e) {
				all = append(all, e)
			}
		}
	}
	// sources are concatenated in order, so a stable sort by time keeps the order inside a source
	sort.SliceStable(all, func(i, j int) bool { return all[i].T < all[j].T })
	keys := make([]cursor, len(all))
	for i := range all {
		k := 0
		if i > 0 && all[i-1].T == all[i].T {
			k = keys[i-1].k + 1
		}
		keys[i] = cursor{all[i].T, k}
	}
	lo, hi := 0, len(all)
	if c, ok, _ := parseCursor(q.Before); ok {
		hi = sort.Search(len(all), func(i int) bool { return !keys[i].less(c) })
	}
	if c, ok, _ := parseCursor(q.After); ok {
		lo = sort.Search(len(all), func(i int) bool { return c.less(keys[i]) })
	}
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	start, end := lo, hi
	if q.After != "" {
		if end-start > limit {
			end = start + limit
		}
	} else if end-start > limit {
		start = end - limit
	}
	res := Result{Entries: append([]Entry{}, all[start:end]...), Warnings: []Warn{}}
	if len(res.Entries) > 0 {
		if start > 0 {
			res.Older = keys[start].String()
		}
		res.Last = keys[end-1].String()
	}
	return res
}
