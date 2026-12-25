package gateway

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"time"
)

// httpGet fetches a URL without following redirects; the certificate is not
// verified (127.0.0.1) but the server name is sent.
func httpGet(ctx context.Context, url, serverName string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	cl := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{ServerName: serverName, InsecureSkipVerify: true}}} //nolint:gosec // local test
	resp, err := cl.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, nil
}

const errorTemplate = `<!doctype html>
<html lang="de"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex"><title>{{CODE}} – {{NAME}}</title>
<style>
:root{--bg:#f4f5f7;--fg:#1c2330;--mut:#5b6678;--card:#fff;--acc:#2f6fed;--line:#d9dde5}
@media(prefers-color-scheme:dark){:root{--bg:#10141c;--fg:#e6e9ef;--mut:#9aa4b5;--card:#181e29;--acc:#6b9bff;--line:#2a3345}}
html.dark{--bg:#10141c;--fg:#e6e9ef;--mut:#9aa4b5;--card:#181e29;--acc:#6b9bff;--line:#2a3345}
html.light{--bg:#f4f5f7;--fg:#1c2330;--mut:#5b6678;--card:#fff;--acc:#2f6fed;--line:#d9dde5}
body{margin:0;min-height:100vh;display:grid;place-items:center;background:var(--bg);color:var(--fg);font:16px/1.5 system-ui,sans-serif}
main{max-width:34rem;margin:1rem;padding:2rem;background:var(--card);border:1px solid var(--line);border-radius:14px}
.code{color:var(--mut);font-size:.85rem;letter-spacing:.08em}h1{margin:.2rem 0 .8rem;font-size:1.4rem}
p{color:var(--mut);margin:.4rem 0}a{color:var(--acc)}.bar{height:3px;background:var(--line);border-radius:2px;margin-top:1.2rem;overflow:hidden}
.bar i{display:block;height:100%;width:0;background:var(--acc)}
</style></head><body><main>
<div class="code">{{CODE}}</div>
<h1 data-de="{{TDE}}" data-en="{{TEN}}">{{TDE}}</h1>
<p data-de="{{XDE}}" data-en="{{XEN}}">{{XDE}}</p>
<p>{{EXTRA}}</p>
<p id="hint" hidden></p>
<p><a id="portal" href="#" data-de="Zum Portal" data-en="Open the portal">Zum Portal</a></p>
<div class="bar" id="bar" hidden><i></i></div>
</main>
<script>
(function(){
var m=document.cookie.match(/(?:^|; )ananas_theme=(light|dark)/);if(m)document.documentElement.className=m[1];
var en=!/^de/i.test(navigator.language||'de');document.documentElement.lang=en?'en':'de';
document.querySelectorAll('[data-de]').forEach(function(e){e.textContent=en?e.dataset.en:e.dataset.de});
var pl=location.protocol+'//'+location.hostname+':{{PORTAL}}{{PORTALPATH}}';
document.getElementById('portal').href=pl;
var ST={{STATES}},ti=document.querySelector('h1'),tx=document.querySelectorAll('main p')[0],hi=document.getElementById('hint');
function show(s){var d=ST[s];if(!d)return;ti.textContent=en?d.te:d.td;tx.textContent=en?d.xe:d.xd;
 if(d.hint){hi.hidden=false;hi.textContent=en?d.he:d.hd}else hi.hidden=true}
if({{RETRY}}){var b=document.getElementById('bar');b.hidden=false;var i=b.firstChild,t=0;
setInterval(function(){t+=100;i.style.width=Math.min(100,t/50)+'%';if(t>=5000)location.reload()},100);
// state written by the portal helper next to the pages; nginx serves it without the portal
fetch('/_gw_state.json',{cache:'no-store'}).then(function(r){return r.ok?r.json():null}).then(function(j){
 if(!j)return;if(j.state==='running'){location.reload();return}show(j.state)}).catch(function(){})}
})();
</script></body></html>
`
