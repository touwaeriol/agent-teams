---
name: browser
description: Operate web pages in a real browser - click, fill forms, take screenshots, test or debug a web app, localhost included. Also use it whenever a page asks for a login, CAPTCHA or confirmation, even if curl got you there - the user can do that step in this browser for you. Only for reading a public page, use a fetch tool or curl instead.
---
`agent-browser` is already connected to a running browser and gets its own tab. Do not install or start a browser, and do not pass --cdp or --session.
- `agent-browser open <url>`: also your own `http://localhost:<port>` (not https). `agent-browser read` prints the page as text; on large pages pipe it through `grep -i -m8 word`.
- `agent-browser snapshot -i` lists interactive elements with refs (@e12). Large page: `snapshot -i -s "#main"`. Refs expire when the page reloads or changes.
- Act: `click|check|hover <target>`, `fill <target> "text"`, `press Enter`, `select <target> <value>`. A target is a @ref or a CSS selector (use selectors in loops and scripts).
- Check: `get text <target>`, `eval "(()=>{...})()"`, `wait <target>`. Chain known steps with &&.
- `screenshot x.png`: view the image only when the layout matters.
- Download: `click <target>`, then `wait --download` without a path; it prints the path of the file (in `.browser-downloads/` of your session directory). If it says canceled, `agent-browser console` shows why.
- Debugging: `errors` (uncaught exceptions), `console`, `network requests`; look after loading and again after each action you test.
- Login, CAPTCHA or a confirmation only the user can give: call the platform tool `request_browser_help(reason, what)`. When it returns, snapshot or read the page again first, then go on in the same tab. Never guess or ask for passwords.
- Platform tool `use_browser`: `incognito` for a clean start without sign-ins, `task` for a browser of this task alone, `project` for the shared one that stays signed in. Not needed otherwise.
- When done: `agent-browser close` (ends only your session, other tabs stay). If the page is suddenly `about:blank`, your tab or browser was closed: open your page again. If a command says the browser is starting or queued, run the same command again.
Other commands: `agent-browser --help`.
