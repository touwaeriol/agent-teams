package browsers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Functions that take a userID only see that user's rows. The others are for the platform's own
// work (the CDP relay, the cleanup job), which starts from an id it already checked.

const cols = `id, user_id, project_id, thread_id, conversation_id, kind, name, phase, error, setup, proxy_sealed,
	external, last_used_at, created_at, closed_at`

func scan(r store.Scanner) (Browser, error) {
	var b Browser
	err := r.Scan(&b.ID, &b.UserID, &b.ProjectID, &b.ThreadID, &b.ConversationID, &b.Kind, &b.Name, &b.Phase, &b.Error,
		&b.Setup, &b.proxySealed, &b.External, &b.LastUsedAt, &b.CreatedAt, &b.ClosedAt)
	return b, store.MapErr(err)
}

func list(ctx context.Context, db store.DB, where string, args ...any) ([]Browser, error) {
	rows, err := store.Query(ctx, db, `SELECT `+cols+` FROM at_browsers WHERE closed_at IS NULL AND `+where+` ORDER BY created_at, id`, args...)
	return store.Collect(rows, err, scan)
}

// Create stores a new browser (ID set here, phase starting). A proxy password goes sealed into its
// own column, so a setup with one needs a ready vault. A second project or session browser is
// ErrExists.
func Create(ctx context.Context, db store.DB, v *credvault.Vault, b Browser) (Browser, error) {
	b.ID = store.NewID("br")
	shown, sealed, err := sealProxy(v, b.UserID, b.ID, b.Setup.Proxy)
	if err != nil {
		return Browser{}, err
	}
	b.Setup.Proxy = shown
	setup, err := json.Marshal(b.Setup)
	if err != nil {
		return Browser{}, err
	}
	return scan(store.QueryRow(ctx, db, `INSERT INTO at_browsers (id, user_id, project_id, thread_id, conversation_id, kind, name, setup, proxy_sealed, external)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING `+cols,
		b.ID, b.UserID, b.ProjectID, b.ThreadID, b.ConversationID, string(b.Kind), b.Name, setup, sealed, b.External))
}

// Get loads one of the user's open browsers.
func Get(ctx context.Context, db store.DB, userID, id string) (Browser, error) {
	return scan(store.QueryRow(ctx, db, `SELECT `+cols+` FROM at_browsers WHERE user_id = $1 AND id = $2 AND closed_at IS NULL`, userID, id))
}

// OfProject is the project's shared browser (ErrNotFound: none yet).
func OfProject(ctx context.Context, db store.DB, userID, projectID string) (Browser, error) {
	return scan(store.QueryRow(ctx, db, `SELECT `+cols+` FROM at_browsers
		WHERE user_id = $1 AND project_id = $2 AND kind = 'project' AND closed_at IS NULL`, userID, projectID))
}

// OfConversation lists the browsers a conversation can use: its project's and its own, oldest first.
func OfConversation(ctx context.Context, db store.DB, userID, conversationID string) ([]Browser, error) {
	return list(ctx, db, `user_id = $1 AND (conversation_id = $2 OR (kind = 'project' AND project_id =
		(SELECT c.project_id FROM at_conversations c WHERE c.id = $2 AND c.user_id = $1)))`, userID, conversationID)
}

// Open lists every user's open browsers, oldest first (the queue and the cleanup job).
func Open(ctx context.Context, db store.DB) ([]Browser, error) { return list(ctx, db, `true`) }

// SetPhase moves an open browser on; reason is why it failed or waits (” = nothing to say).
func SetPhase(ctx context.Context, db store.DB, id string, p Phase, reason string) error {
	return store.Affected(store.Exec(ctx, db, `UPDATE at_browsers SET phase = $2, error = $3 WHERE id = $1 AND closed_at IS NULL`, id, string(p), reason))
}

// Touch marks an open browser as just used.
func Touch(ctx context.Context, db store.DB, id string) error {
	return store.Affected(store.Exec(ctx, db, `UPDATE at_browsers SET last_used_at = now() WHERE id = $1 AND closed_at IS NULL`, id))
}

// Close ends one of the user's browsers for good and forgets its tabs.
func Close(ctx context.Context, db store.DB, userID, id string) error {
	return store.InTx(ctx, db, func(tx store.DB) error {
		err := store.Affected(store.Exec(ctx, tx, `UPDATE at_browsers SET closed_at = now() WHERE user_id = $1 AND id = $2 AND closed_at IS NULL`, userID, id))
		if err != nil {
			return err
		}
		return DropTabs(ctx, tx, id)
	})
}

const tabCols = `t.browser_id, t.target_id, t.session_id, t.conversation_id, t.owner_label, t.created_at`

func tabs(ctx context.Context, db store.DB, where string, args ...any) ([]Tab, error) {
	rows, err := store.Query(ctx, db, `SELECT `+tabCols+` FROM at_browser_tabs t WHERE `+where+` ORDER BY t.created_at, t.target_id`, args...)
	return store.Collect(rows, err, func(r store.Scanner) (Tab, error) {
		var t Tab
		return t, r.Scan(&t.BrowserID, &t.TargetID, &t.SessionID, &t.ConversationID, &t.OwnerLabel, &t.CreatedAt)
	})
}

// AddTab records whose a tab is. The first owner stays: a target already recorded is left alone.
func AddTab(ctx context.Context, db store.DB, t Tab) error {
	_, err := store.Exec(ctx, db, `INSERT INTO at_browser_tabs (browser_id, target_id, session_id, conversation_id, owner_label)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`, t.BrowserID, t.TargetID, t.SessionID, t.ConversationID, t.OwnerLabel)
	return err
}

// Tabs lists every tab of a browser (the relay's ownership table).
func Tabs(ctx context.Context, db store.DB, browserID string) ([]Tab, error) {
	return tabs(ctx, db, `t.browser_id = $1`, browserID)
}

// TabsOfConversation lists the conversation's tabs in the user's browsers; other tasks' tabs in the
// project's browser are not among them.
func TabsOfConversation(ctx context.Context, db store.DB, userID, conversationID string) ([]Tab, error) {
	return tabs(ctx, db, `t.conversation_id = $2 AND EXISTS (SELECT 1 FROM at_browsers b WHERE b.id = t.browser_id AND b.user_id = $1)`,
		userID, conversationID)
}

// TabsOfSession lists the tabs an employee's session opened (closed with it).
func TabsOfSession(ctx context.Context, db store.DB, sessionID string) ([]Tab, error) {
	return tabs(ctx, db, `t.session_id = $1`, sessionID)
}

// GetTab loads a tab of one of the user's browsers.
func GetTab(ctx context.Context, db store.DB, userID, browserID, targetID string) (Tab, error) {
	ts, err := tabs(ctx, db, `t.browser_id = $2 AND t.target_id = $3 AND EXISTS (SELECT 1 FROM at_browsers b WHERE b.id = t.browser_id AND b.user_id = $1)`,
		userID, browserID, targetID)
	if err != nil {
		return Tab{}, err
	}
	if len(ts) == 0 {
		return Tab{}, ErrNotFound
	}
	return ts[0], nil
}

// DropTab forgets a tab that is gone.
func DropTab(ctx context.Context, db store.DB, browserID, targetID string) error {
	_, err := store.Exec(ctx, db, `DELETE FROM at_browser_tabs WHERE browser_id = $1 AND target_id = $2`, browserID, targetID)
	return err
}

// DropTabs forgets every tab of a browser whose container stopped: target ids do not survive it.
func DropTabs(ctx context.Context, db store.DB, browserID string) error {
	_, err := store.Exec(ctx, db, `DELETE FROM at_browser_tabs WHERE browser_id = $1`, browserID)
	return err
}

// Sites lists the hosts the project's browser is signed in to, by name.
func Sites(ctx context.Context, db store.DB, userID, projectID string) ([]BrowserSite, error) {
	rows, err := store.Query(ctx, db, `SELECT s.site, s.signed_in_at FROM at_browser_sites s JOIN at_projects p ON p.id = s.project_id
		WHERE p.user_id = $1 AND p.id = $2 ORDER BY s.site`, userID, projectID)
	return store.Collect(rows, err, func(r store.Scanner) (BrowserSite, error) {
		var s BrowserSite
		return s, r.Scan(&s.Site, &s.SignedInAt)
	})
}

// SignedIn records a sign-in to a host in the project's browser (again: its time).
func SignedIn(ctx context.Context, db store.DB, projectID, site string) error {
	_, err := store.Exec(ctx, db, `INSERT INTO at_browser_sites (project_id, site) VALUES ($1, $2)
		ON CONFLICT (project_id, site) DO UPDATE SET signed_in_at = now()`, projectID, site)
	return err
}

// ForgetSite removes one host of the project's list; ErrNotFound when it is not on it.
func ForgetSite(ctx context.Context, db store.DB, userID, projectID, site string) error {
	return store.Affected(store.Exec(ctx, db, `DELETE FROM at_browser_sites s USING at_projects p
		WHERE p.id = s.project_id AND p.user_id = $1 AND p.id = $2 AND s.site = $3`, userID, projectID, site))
}

// ForgetSites empties the project's list.
func ForgetSites(ctx context.Context, db store.DB, userID, projectID string) error {
	_, err := store.Exec(ctx, db, `DELETE FROM at_browser_sites s USING at_projects p
		WHERE p.id = s.project_id AND p.user_id = $1 AND p.id = $2`, userID, projectID)
	return err
}

// SettingsOf loads a project's browser settings.
func SettingsOf(ctx context.Context, db store.DB, userID, projectID string) (Settings, error) {
	var s Settings
	err := store.QueryRow(ctx, db, `SELECT browser_default, browser_external_at FROM at_projects WHERE user_id = $1 AND id = $2`,
		userID, projectID).Scan(&s.Default, &s.ExternalAt)
	return s, store.MapErr(err)
}

// SetDefault chooses what a new task's employees use: KindProject or KindTask.
func SetDefault(ctx context.Context, db store.DB, userID, projectID string, k Kind) error {
	return store.Affected(store.Exec(ctx, db, `UPDATE at_projects SET browser_default = $3 WHERE user_id = $1 AND id = $2`, userID, projectID, string(k)))
}

// SetExternal saves the address of the project's own browser, sealed; ” removes it.
func SetExternal(ctx context.Context, db store.DB, v *credvault.Vault, userID, projectID, address string) error {
	sealed, err := seal(v, credvault.BrowserAAD(userID, projectID), address)
	if err != nil {
		return err
	}
	return store.Affected(store.Exec(ctx, db, `UPDATE at_projects SET browser_external_sealed = $3::jsonb,
		browser_external_at = CASE WHEN $3::jsonb IS NULL THEN NULL ELSE now() END WHERE user_id = $1 AND id = $2`, userID, projectID, sealed))
}

// External opens the address of the project's own browser (” = none). It may carry a secret: never
// log or return it.
func External(ctx context.Context, db store.DB, v *credvault.Vault, userID, projectID string) (string, error) {
	var sealed []byte
	err := store.QueryRow(ctx, db, `SELECT browser_external_sealed FROM at_projects WHERE user_id = $1 AND id = $2`, userID, projectID).Scan(&sealed)
	if err != nil {
		return "", store.MapErr(err)
	}
	return unseal(v, credvault.BrowserAAD(userID, projectID), sealed)
}

// ProxyURL is the browser's proxy with its password (” = none), for Spec only: never log it.
func (b Browser) ProxyURL(v *credvault.Vault) (string, error) {
	if len(b.proxySealed) == 0 {
		return b.Setup.Proxy, nil
	}
	return unseal(v, credvault.BrowserAAD(b.UserID, b.ID), b.proxySealed)
}

// proxySchemes are the proxies Chrome speaks to; the address is used as written, never rewritten.
var proxySchemes = []string{"http", "https", "socks5", "socks5h"}

// sealProxy splits a proxy address into what may be shown and, when it carries a password, the
// whole address sealed.
func sealProxy(v *credvault.Vault, userID, id, proxy string) (shown string, sealed []byte, err error) {
	if proxy == "" {
		return "", nil, nil
	}
	u, err := url.Parse(proxy)
	if err != nil || u.Host == "" || !slices.Contains(proxySchemes, u.Scheme) {
		return "", nil, ErrBadProxy // without the parse error: it quotes the address
	}
	if _, has := u.User.Password(); !has {
		return proxy, nil, nil
	}
	u.User = url.User(u.User.Username())
	sealed, err = seal(v, credvault.BrowserAAD(userID, id), proxy)
	return u.String(), sealed, err
}

// seal is the column for a secret (nil for ”).
func seal(v *credvault.Vault, aad []byte, secret string) ([]byte, error) {
	if secret == "" {
		return nil, nil
	}
	s, err := v.Seal(aad, []byte(secret))
	if err != nil {
		return nil, err
	}
	return json.Marshal(s)
}

func unseal(v *credvault.Vault, aad, column []byte) (string, error) {
	if len(column) == 0 {
		return "", nil
	}
	var s credvault.Sealed
	if err := json.Unmarshal(column, &s); err != nil {
		return "", err
	}
	plain, err := v.Open(aad, s)
	return string(plain), err
}

// sealedColumns are the secrets of this package: where they are and the ids their AAD names.
var sealedColumns = []struct{ query, update string }{
	{`SELECT user_id, id, proxy_sealed FROM at_browsers WHERE proxy_sealed IS NOT NULL`, `UPDATE at_browsers SET proxy_sealed = $2 WHERE id = $1`},
	{`SELECT user_id, id, browser_external_sealed FROM at_projects WHERE browser_external_sealed IS NOT NULL`,
		`UPDATE at_projects SET browser_external_sealed = $2 WHERE id = $1`},
}

type sealedRow struct {
	userID, id string
	sealed     credvault.Sealed
}

// Reseal re-wraps the stored addresses with the vault's first key (atctl admin reseal).
func Reseal(ctx context.Context, db store.DB, v *credvault.Vault) (int, error) {
	n := 0
	for _, c := range sealedColumns {
		q, err := store.Query(ctx, db, c.query)
		rows, err := store.Collect(q, err, func(r store.Scanner) (sealedRow, error) {
			var s sealedRow
			return s, r.Scan(&s.userID, &s.id, &s.sealed)
		})
		if err != nil {
			return n, err
		}
		for _, r := range rows {
			fresh, changed, err := v.Rewrap(credvault.BrowserAAD(r.userID, r.id), r.sealed)
			if err != nil {
				return n, fmt.Errorf("browser address %s: %w", r.id, err)
			}
			if !changed {
				continue
			}
			raw, err := json.Marshal(fresh)
			if err != nil {
				return n, err
			}
			if err := store.Affected(store.Exec(ctx, db, c.update, r.id, raw)); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}
