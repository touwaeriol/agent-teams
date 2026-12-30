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
	b, err := OfProject(ctx, db, userID, projectID)
	if !errors.Is(err, ErrNotFound) {
		return b, err
	}
	s, err := SettingsOf(ctx, db, userID, projectID)
	if err != nil {
		return Browser{}, err
	}
	return orExisting(createIdle(ctx, db, Browser{UserID: userID, ProjectID: projectID, Kind: KindProject, External: s.ExternalAt != nil}))(
		func() (Browser, error) { return OfProject(ctx, db, userID, projectID) })
}

// OwnBrowser is the oldest browser of kind (task or session) of b's conversation, or b's row made
// (idle) when it has none.
func OwnBrowser(ctx context.Context, db store.DB, b Browser) (Browser, error) {
	find := func() (Browser, error) {
		all, err := OfConversation(ctx, db, b.UserID, *b.ConversationID)
		if err != nil {
			return Browser{}, err
		}
		if i := slices.IndexFunc(all, func(x Browser) bool { return x.Kind == b.Kind }); i >= 0 {
			return all[i], nil
		}
		return Browser{}, ErrNotFound
	}
	if own, err := find(); !errors.Is(err, ErrNotFound) {
		return own, err
	}
	return orExisting(createIdle(ctx, db, b))(find)
}

// orExisting falls back to the row another request made first.
func orExisting(b Browser, err error) func(find func() (Browser, error)) (Browser, error) {
	return func(find func() (Browser, error)) (Browser, error) {
		if errors.Is(err, ErrExists) {
			return find()
		}
		return b, err
	}
}

func createIdle(ctx context.Context, db store.DB, b Browser) (Browser, error) {
	err := store.InTx(ctx, db, func(tx store.DB) error {
		var err error
		if b, err = Create(ctx, tx, nil, b); err != nil {
			return err
		}
		b.Phase = PhaseIdle
		return SetPhase(ctx, tx, b.ID, PhaseIdle, "")
	})
	return b, err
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
