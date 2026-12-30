package browserhub

import (
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The clients employees use, each with all it commonly does: what they send has to stay allowed.

const workshopPage = `<!doctype html><title>shop</title><style>#big{height:3000px}</style>
<h1>Shop</h1><label for=name>Name</label><input id=name placeholder=Name data-testid=name title=nm>
<input type=checkbox id=c><select id=s><option value=a>A<option value=b>B</select><img alt=pic src=/x.png>
<button id=b onclick="document.title='clicked';console.log('hi')">Go</button><button id=dlg onclick="alert('hey')">Dlg</button>
<div id=src draggable=true>drag</div><div id=dst>drop</div><input type=file id=f><a id=dl href=/file download>file</a>
<iframe name=fr srcdoc="<p id=in>inside</p>"></iframe><div id=big></div><script>setTimeout(()=>{throw new Error('boom')})</script>`

func workshop(t *testing.T) string {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, workshopPage)
	})
	mux.HandleFunc("/api", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "api") })
	mux.HandleFunc("/file", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", "attachment; filename=report.txt")
		_, _ = io.WriteString(w, "report")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	return strings.TrimPrefix(srv.URL, "http://")
}

func workshopWorld(t *testing.T) (*world, string) {
	w, id := realWorld(t)
	at := workshop(t)
	w.mu.Lock()
	w.ports["n1"] = map[int]string{3000: at}
	w.mu.Unlock()
	return w, id
}

func (w *world) sentMethods() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Join(slices.Sorted(maps.Keys(w.methods)), "\n")
}

func TestAgentBrowserCommands(t *testing.T) {
	w, _ := workshopWorld(t)
	home := toolHome(t)
	x := w.tool(home, "s1")
	at := func(name string) string { return filepath.Join(home, name) }
	ok(t, os.WriteFile(at("note.txt"), []byte("n"), 0o600))
	ok(t, os.WriteFile(at("init.js"), []byte("window.q=1"), 0o600))
	const page = "http://localhost:3000/"
	for _, c := range []string{
		"open " + page, "snapshot", "snapshot -i -c -s body", "read",
		"click #b", "dblclick #b", "type #name ab", "fill #name cd", "press Enter", "keydown Shift", "keyup Shift",
		"keyboard type x", "keyboard inserttext y", "hover #b", "focus #name", "check #c", "uncheck #c", "select #s b", "tap #b",
		"drag #src #dst", "upload #f " + at("note.txt"), "scroll down 200", "scrollintoview #big", "wait #b", "wait 10", "wait --load networkidle",
		"wait --text Shop", "wait --fn 1", "screenshot " + at("a.png"), "screenshot --full --annotate " + at("b.png"), "screenshot #b " + at("c.png"),
		"pdf " + at("a.pdf"), "eval 1+1", "back", "open " + page + "two", "back", "forward", "reload", "pushstate /three",
		"get text h1", "get html h1", "get value #name", "get attr #b id", "get title", "get url", "get count button", "get box #b", "get styles #b",
		"is visible #b", "is enabled #b", "is checked #c",
		"find role button click --name Go", "find text Go click", "find label Name fill z", "find placeholder Name fill z", "find alt pic hover",
		"find title nm click", "find testid name click", "find first button click", "find nth 0 button click",
		"mouse move 5 5", "mouse down", "mouse up", "mouse wheel 10",
		"set viewport 900 700", "set device iPhone_15", "set geo 1 2", "set offline on", "set offline off", `set headers {"X-A":"b"}`,
		"set credentials u p", "set media dark reduced-motion",
		"network route **/api --body {}", "network unroute", "network requests", "network har start", "network har stop " + at("a.har"),
		"cookies", "cookies set a b", "storage local set k v", "storage local", "storage local clear", "storage session",
		"tab new " + page, "tab list", "tab keep live", "tab t1", "tab close", "frame iframe", "frame main", "dialog status",
		"diff screenshot --baseline " + at("a.png"), "console", "errors", "highlight #b", "vitals", "a11y", "webmcp list", "state save " + at("s.json"), "state load " + at("s.json"),
		"?record start " + at("v.webm"), "?record stop", "highlight h1", "removeinitscript 1", "stream status", "--ignore-https-errors open " + page, "--color-scheme dark open " + page,
		"--init-script " + at("init.js") + " open " + page, "click #dlg", "?dialog accept", "click #dl", "?wait --download " + at("d.txt"), "cookies clear", "close",
	} {
		c, mayFail := strings.CutPrefix(c, "?") // for want of ffmpeg, a dialog, the daemon that fetches downloads
		words := strings.Fields(c)
		for i := range words {
			words[i] = strings.ReplaceAll(words[i], "iPhone_15", "iPhone 15")
		}
		out, err := x.try(words...)
		if err != nil && !mayFail {
			t.Errorf("%s: %v %s", c, err, firstLine(out))
		}
	}
	t.Logf("sent:\n%s", w.sentMethods())
	noRefusals(w)
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

// playwrightScript is a Playwright script as an employee would write it, over connectOverCDP.
const playwrightScript = `
const { chromium } = require(process.argv[2]);
const step = async (name, fn) => { try { await fn() } catch (e) { console.log('FAILED ' + name + ': ' + String(e.message).split('\n')[0]) } };
(async () => {
  const b = await chromium.connectOverCDP(process.argv[3], { timeout: 20000 });
  const c = b.contexts()[0];
  const p = await c.newPage();
  p.setDefaultTimeout(8000);
  const url = 'http://localhost:3000/', dir = process.argv[4];
  await step('init script', () => p.addInitScript('window.q=1'));
  await step('binding', () => p.exposeFunction('add', (x, y) => x + y));
  await step('goto', () => p.goto(url));
  await step('title', async () => { if (await p.title() !== 'shop') throw new Error(await p.title()) });
  await step('call', async () => { if (await p.evaluate('add(1,2)') !== 3) throw new Error('add') });
  await step('click', () => p.getByRole('button', { name: 'Go' }).click());
  await step('fill', () => p.getByLabel('Name').fill('x'));
  await step('type', () => p.getByLabel('Name').pressSequentially('yz'));
  await step('check', () => p.check('#c'));
  await step('select', () => p.selectOption('#s', 'b'));
  await step('drag', () => p.dragAndDrop('#src', '#dst'));
  await step('hover', () => p.hover('#b'));
  await step('wheel', () => p.mouse.wheel(0, 100));
  await step('upload', () => p.setInputFiles('#f', dir + '/note.txt'));
  await step('dialog', async () => { p.once('dialog', d => d.accept()); await p.click('#dlg') });
  await step('frame', async () => { if (await p.frameLocator('iframe').locator('#in').textContent() !== 'inside') throw new Error('frame') });
  await step('screenshot', () => p.screenshot({ path: dir + '/p.png', fullPage: true }));
  await step('element screenshot', () => p.locator('#b').screenshot());
  await step('pdf', () => p.pdf());
  await step('aria', () => p.locator('body').ariaSnapshot());
  await step('viewport', () => p.setViewportSize({ width: 800, height: 600 }));
  await step('media', () => p.emulateMedia({ colorScheme: 'dark' }));
  await step('headers', () => p.setExtraHTTPHeaders({ 'x-a': 'b' }));
  await step('route', async () => { await p.route('**/api', r => r.fulfill({ body: 'mock' })); if (await p.evaluate("fetch('/api').then(r=>r.text())") !== 'mock') throw new Error('route'); await p.unroute('**/api') });
  await step('response body', async () => { const r = p.waitForResponse('**/api'); await p.evaluate("fetch('/api').then(r=>r.text())"); if (await (await r).text() !== 'api') throw new Error('body') });
  await step('cookies', async () => { await c.addCookies([{ name: 'a', value: 'b', url }]); await c.cookies(); });
  await step('storage state', () => c.storageState());
  await step('geolocation', async () => { await c.grantPermissions(['geolocation']); await c.setGeolocation({ latitude: 1, longitude: 2 }) });
  await step('offline', async () => { await c.setOffline(true); await c.setOffline(false) });
  await step('coverage', async () => { await p.coverage.startJSCoverage(); await p.coverage.startCSSCoverage(); await p.reload(); await p.coverage.stopJSCoverage(); await p.coverage.stopCSSCoverage() });
  await step('history', async () => { await p.goto(url + 'two'); await p.goBack(); await p.goForward() });
  await step('content', async () => { await p.setContent('<b>hey</b>'); await p.content() });
  await step('popup', async () => { const w = p.waitForEvent('popup'); await p.evaluate(u => void window.open(u), url); await (await w).title() });
  await step('download', async () => { await p.goto(url); const d = p.waitForEvent('download'); await p.click('#dl'); await (await d).suggestedFilename() });
  await step('gc', () => p.requestGC());
  await step('bring to front', () => p.bringToFront());
  await step('close', () => p.close());
  await b.close();
  console.log('DONE');
  process.exit(0);
})().catch(e => { console.log('FAILED connect: ' + e.message); process.exit(1) });
`

func TestPlaywright(t *testing.T) {
	core := os.Getenv("PLAYWRIGHT_CORE")
	if core == "" {
		t.Skip("PLAYWRIGHT_CORE not set")
	}
	w, _ := workshopWorld(t)
	dir := toolHome(t)
	ok(t, os.WriteFile(filepath.Join(dir, "note.txt"), []byte("n"), 0o600))
	script := filepath.Join(dir, "try.js")
	ok(t, os.WriteFile(script, []byte(playwrightScript), 0o600))
	cmd := exec.CommandContext(w.ctx, "node", script, core, w.daemon("s1"), dir)
	cmd.Env = append(os.Environ(), "NO_PROXY=127.0.0.1,localhost")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "DONE") || strings.Contains(string(out), "FAILED") {
		t.Errorf("%v\n%s", err, out)
	}
	t.Logf("sent:\n%s", w.sentMethods())
	noRefusals(w)
}
