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

// The user's two answers to a request for help in the browser, as the card shows them.
const (
	helpDone    = "完成了"
	helpSkipped = "跳过"
)

// helpAnswers are the answers a client may send.
var helpAnswers = map[string]string{helpDone: helpDone, helpSkipped: helpSkipped,
	string(protocol.RequestBrowserHelpResultOutcomeDone): helpDone, string(protocol.RequestBrowserHelpResultOutcomeSkipped): helpSkipped}

func helpAnswer(answer string) (string, error) {
	if text, ok := helpAnswers[strings.TrimSpace(answer)]; ok {
		return text, nil
	}
	return "", ErrBadAnswer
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
	help, err := s.helpRequest(ctx, c.sc.Session.ID) // before ask locks the project: the hub may write too
	if err != nil {
		return failure(err), nil
	}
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

// helpResult is what the asking call gets. close_question may bring other words than the two
// answers: they count as done and are passed on.
func helpResult(q core.Question, answer string) Result {
	out := protocol.RequestBrowserHelpResult{QuestionID: q.ID, Outcome: protocol.RequestBrowserHelpResultOutcomeDone}
	switch answer {
	case helpDone:
		return okJSON("The user says it is done. The page has changed: take a new snapshot before you go on.", out)
	case helpSkipped:
		out.Outcome = protocol.RequestBrowserHelpResultOutcomeSkipped
		return okJSON("The user skipped this step. Go on without it, or say what cannot be done.", out)
	}
	return okJSON("Answered: "+answer+"\nTake a new snapshot before you go on.", out)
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
