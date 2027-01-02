package toolsvc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// The two answers to a request for help in the browser, as clients send them and the card keeps
// them; the pages have the words for them.
const (
	helpDone    = string(protocol.RequestBrowserHelpResultOutcomeDone)
	helpSkipped = string(protocol.RequestBrowserHelpResultOutcomeSkipped)
	helpWords   = "answer_words" // question detail: what the user wrote in the chat instead
)

func helpAnswer(answer string) (string, error) {
	if answer != helpDone && answer != helpSkipped {
		return "", ErrBadAnswer
	}
	return answer, nil
}

// helpFromChat is the answer of a card closed because of what the user wrote in the chat: words
// count as done and go to the asker, none as skipped.
func helpFromChat(words string) (answer string, detail map[string]any) {
	switch words {
	case "", helpSkipped:
		return helpSkipped, nil
	case helpDone:
		return helpDone, nil
	}
	return helpDone, map[string]any{helpWords: words}
}

// switchTimeout bounds starting the browser use_browser switches to.
const switchTimeout = 2 * time.Minute

// requestBrowserHelp asks the user to do one step in the tab the session is on: a question card
// that names the browser and the tab, blocking for every tier.
func (s *Service) requestBrowserHelp(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.RequestBrowserHelpInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		return Result{}, refuse("say in reason what the user should do")
	}
	if c.ahead.err != nil {
		return failure(c.ahead.err), nil
	}
	help := c.ahead.help
	if in.What != nil {
		help["what"] = string(*in.What)
	}
	q, err := s.ask(ctx, tx, c, "user", askSpec{text: reason, options: []string{helpDone, helpSkipped},
		detail: map[string]any{core.BrowserHelpKey: help}, blocking: true})
	if err != nil {
		return Result{}, err
	}
	return Result{Wait: true}, s.orch.RefreshThread(ctx, tx, q.ThreadID)
}

// ahead is what a call needs from outside the database, asked before its transaction: the browsers
// (the hub has connections and writes of its own), the start branches upstream.
type ahead struct {
	help map[string]any
	err  error
}

func (s *Service) lookAhead(ctx context.Context, m *protocol.ToolCall) (a ahead) {
	if m.Tool == protocol.ToolRequestBrowserHelp && s.Browsers != nil {
		a.help, a.err = s.helpRequest(ctx, string(m.SessionID))
	}
	if m.Tool == protocol.ToolOpenThread || m.Tool == protocol.ToolOpenSubthread {
		a.err = s.checkBases(ctx, m)
	}
	return a
}

// helpRequest is the browsers.HelpRequest of the session's tab; without one, of its browser.
func (s *Service) helpRequest(ctx context.Context, sessionID string) (map[string]any, error) {
	h := map[string]any{"target_id": "", "what": browsers.HelpOther}
	tab, err := s.Browsers.SessionTab(ctx, sessionID)
	if err == nil {
		h["browser_id"], h["target_id"] = tab.BrowserID, tab.TargetID
		return h, nil
	}
	if !errors.Is(err, browsers.ErrNotFound) {
		return nil, err
	}
	b, err := s.Browsers.SessionBrowser(ctx, sessionID)
	h["browser_id"] = b.ID
	return h, err
}

// helpResult is what the asking call gets for an answered card.
func helpResult(q core.Question) Result {
	out := protocol.RequestBrowserHelpResult{QuestionID: q.ID, Outcome: protocol.RequestBrowserHelpResultOutcome(deref(q.Answer))}
	if deref(q.Answer) == helpSkipped {
		return okJSON("The user skipped this step. Go on without it, or say what cannot be done.", out)
	}
	text := "The user says it is done."
	if words, ok := q.Detail[helpWords].(string); ok {
		text = "The user answered: " + words
	}
	return okJSON(text+"\nThe page may have changed: take a new snapshot before you go on.", out)
}

// signInTimeout bounds recording a sign-in.
const signInTimeout = 30 * time.Second

// helpClosed records the sign-in of a login card answered done, once the answer is committed and
// beside it: the answer does not wait for the browser.
func (s *Service) helpClosed(tx *core.Tx, q core.Question) {
	h := core.BrowserHelp(q)
	if h == nil || h.What != browsers.HelpLogin || h.TargetID == "" || deref(q.Answer) != helpDone || s.Browsers == nil {
		return
	}
	tx.AfterCommit(func(ctx context.Context) {
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), signInTimeout)
			defer cancel()
			if err := s.Browsers.SignedIn(ctx, h.BrowserID, h.TargetID); err != nil {
				s.log.Warn("record a browser sign-in", "browser_id", h.BrowserID, "question_id", q.ID, "err", err)
			}
		}()
	})
}

// useBrowser switches the browser of the session's next commands; starting one is network work, so
// it runs after the call is recorded.
func (s *Service) useBrowser(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.UseBrowserInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	conv, err := s.orch.ConversationOf(ctx, tx, c.emp())
	if err != nil {
		return Result{}, err
	}
	place := browsers.Place{UserID: c.sc.OwnerID, ProjectID: c.emp().ProjectID, ConversationID: conv, ThreadID: c.emp().WorkThreadID(), Session: c.emp().Spec.Solo}
	sessionID := c.sc.Session.ID
	return Result{Later: func(ctx context.Context) Result {
		ctx, cancel := context.WithTimeout(ctx, switchTimeout)
		defer cancel()
		b, err := s.switchBrowser(ctx, sessionID, place, in.Browser)
		if err != nil {
			return failure(err)
		}
		return okJSON(switched(b), protocol.UseBrowserResult{BrowserID: b.ID, Kind: protocol.UseBrowserResultKind(b.Kind), Name: b.Name,
			Phase: protocol.UseBrowserResultPhase(b.Phase)})
	}}, nil
}

func switched(b browsers.Browser) string {
	text := fmt.Sprintf("Your next browser commands run in %s (%s).", b.ID, b.Kind)
	if b.Phase == browsers.PhaseQueued && b.Error == browsers.ErrShare.Error() {
		return text + " The user already runs as many browsers as one user may: it starts when another of theirs is closed or idles."
	}
	if b.Phase == browsers.PhaseQueued {
		return text + " Every browser is in use now: it starts when one is free."
	}
	return text
}

func (s *Service) switchBrowser(ctx context.Context, sessionID string, place browsers.Place, which string) (browsers.Browser, error) {
	b, err := s.pickBrowser(ctx, place, which)
	if err != nil {
		return b, err
	}
	if b, err = s.Browsers.Ensure(ctx, b); err != nil {
		return b, err
	}
	if err := s.Browsers.UseBrowser(ctx, sessionID, b); err != nil {
		return b, err
	}
	return b, s.core.InTx(ctx, func(tx *core.Tx) error { return tx.EmitBrowser(ctx, b.ProjectID, b.ID, place.ConversationID) })
}

// pickBrowser finds or makes the browser use_browser names.
func (s *Service) pickBrowser(ctx context.Context, place browsers.Place, which string) (browsers.Browser, error) {
	db := s.core.Pool
	switch kind := browsers.Kind(which); kind {
	case browsers.KindProject:
		if place.Session {
			return browsers.Browser{}, refuse("a session has no project browser; use task or incognito")
		}
		return browsers.ProjectBrowser(ctx, db, place.UserID, place.ProjectID)
	case browsers.KindTask:
		return browsers.OwnBrowser(ctx, db, place.New(kind))
	case browsers.KindIncognito:
		return browsers.Create(ctx, db, nil, place.New(kind))
	}
	b, err := browsers.Get(ctx, db, place.UserID, which)
	if errors.Is(err, browsers.ErrNotFound) || (err == nil && !place.May(b)) {
		return b, refuse("this task has no browser %s", which)
	}
	return b, err
}
