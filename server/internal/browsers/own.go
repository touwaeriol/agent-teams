package browsers

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

var (
	// ErrBadURL: a page address the browser may not open.
	ErrBadURL = msg.Err("只能打开 http 或 https 开头的网址")
	// ErrBadExternal: an address that is no browser's; it never repeats the address.
	ErrBadExternal = msg.Err("浏览器地址不对：要写成 ws、wss、http 或 https 开头的完整地址")
)

// ProjectBrowser is the project's shared browser, its row made (idle, nothing started) on first use.
func ProjectBrowser(ctx context.Context, db store.DB, userID, projectID string) (Browser, error) {
	find := func(db store.DB) (Browser, error) { return OfProject(ctx, db, userID, projectID) }
	return findOrMake(ctx, db, find, func(db store.DB) (Browser, error) {
		s, err := SettingsOf(ctx, db, userID, projectID)
		if err != nil {
			return Browser{}, err
		}
		return createIdle(ctx, db, Browser{UserID: userID, ProjectID: projectID, Kind: KindProject, External: s.ExternalAt != nil})
	}, projectID)
}

// OwnBrowser is the oldest browser of b's kind (task or session) in b's conversation; without one
// b's row is made (idle).
func OwnBrowser(ctx context.Context, db store.DB, b Browser) (Browser, error) {
	find := func(db store.DB) (Browser, error) {
		all, err := OfConversation(ctx, db, b.UserID, *b.ConversationID)
		if err != nil {
			return Browser{}, err
		}
		if i := slices.IndexFunc(all, func(x Browser) bool { return x.Kind == b.Kind }); i >= 0 {
			return all[i], nil
		}
		return Browser{}, ErrNotFound
	}
	return findOrMake(ctx, db, find, func(db store.DB) (Browser, error) { return createIdle(ctx, db, b) }, *b.ConversationID)
}

// findOrMake finds, or makes the row under a lock on owner: employees who come at once share one.
func findOrMake(ctx context.Context, db store.DB, find, create func(store.DB) (Browser, error), owner string) (Browser, error) {
	b, err := find(db)
	if !errors.Is(err, ErrNotFound) {
		return b, err
	}
	err = store.InTx(ctx, db, func(tx store.DB) error {
		if _, err := store.Exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtext('browser:' || $1))`, owner); err != nil {
			return err
		}
		if b, err = find(tx); errors.Is(err, ErrNotFound) {
			b, err = create(tx)
		}
		return err
	})
	if errors.Is(err, ErrExists) { // the user made it meanwhile
		return find(db)
	}
	return b, err
}

func createIdle(ctx context.Context, db store.DB, b Browser) (Browser, error) {
	b, err := Create(ctx, db, nil, b)
	if err != nil {
		return b, err
	}
	b.Phase = PhaseIdle
	return b, SetPhase(ctx, db, b.ID, PhaseIdle, "")
}

// SaveExternal is SetExternal for the user's input: it checks the address and moves the project's
// browser over unless its container is up (that one keeps running until it closes).
func SaveExternal(ctx context.Context, db store.DB, v *credvault.Vault, userID, projectID, address string) error {
	if address != "" && !ValidExternal(address) {
		return ErrBadExternal
	}
	return store.InTx(ctx, db, func(tx store.DB) error {
		if err := SetExternal(ctx, tx, v, userID, projectID, address); err != nil {
			return err
		}
		_, err := store.Exec(ctx, tx, `UPDATE at_browsers SET external = $3 WHERE user_id = $1 AND project_id = $2
			AND kind = 'project' AND closed_at IS NULL AND phase IN ('idle', 'queued', 'failed')`, userID, projectID, address != "")
		return err
	})
}

// ValidExternal reports whether address can be a browser's CDP address.
func ValidExternal(address string) bool {
	return hasScheme(address, "ws", "wss", "http", "https")
}

// CheckPageURL refuses what a page may not be sent to: anything but http, https and about:blank.
func CheckPageURL(address string) error {
	if address == "about:blank" || hasScheme(address, "http", "https") {
		return nil
	}
	return ErrBadURL
}

func hasScheme(address string, schemes ...string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Host != "" && slices.Contains(schemes, u.Scheme)
}

// nodeHost is a node's localhost in the browser, <host_label>.localhost (docs/v2/browser.md §5).
var nodeHost = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}\.localhost$`)

// ShownURL is a page's address as its employee wrote it: localhost without the node's label.
func ShownURL(address string) string {
	u, err := url.Parse(address)
	if err != nil || !nodeHost.MatchString(u.Hostname()) {
		return address
	}
	u.Host = "localhost" + strings.TrimPrefix(u.Host, u.Hostname())
	return u.String()
}

// NodeURL is the address to open when the user types a localhost address in a tab that shows
// current: the same node's.
func NodeURL(address, current string) string {
	u, err := url.Parse(address)
	c, cerr := url.Parse(current)
	if err != nil || cerr != nil || u.Hostname() != "localhost" || !nodeHost.MatchString(c.Hostname()) {
		return address
	}
	u.Host = c.Hostname() + strings.TrimPrefix(u.Host, u.Hostname())
	return u.String()
}

// Place is a conversation as a browser's owner.
type Place struct {
	UserID, ProjectID, ConversationID string
	ThreadID                          *string
	Session                           bool // a plain session: its own browser is KindSession
}

// New is a browser of kind for the place: its row before Create.
func (p Place) New(kind Kind) Browser {
	if kind == KindTask && p.Session {
		kind = KindSession
	}
	return Browser{UserID: p.UserID, ProjectID: p.ProjectID, ThreadID: p.ThreadID, ConversationID: &p.ConversationID, Kind: kind}
}

// May reports whether the place's people may use b: its own browser, or its project's.
func (p Place) May(b Browser) bool {
	if b.UserID != p.UserID {
		return false
	}
	if b.Kind == KindProject {
		return b.ProjectID == p.ProjectID && !p.Session
	}
	return *b.ConversationID == p.ConversationID
}
