package core

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/blobgc"
	"github.com/touwaeriol/agent-teams/server/internal/blobstore"
)

// Where a run's conversation comes from (AgentRunDetail.entries_source).
const (
	RunEntriesArchive = "archive" // the archive its node uploaded at its end (protocol.md §4.13)
	RunEntriesLegacy  = "legacy"  // pieced together (LegacyRunEntries)
)

// maxRunEntryLine caps one JSONL line of an archive (an entry's fields are truncated to 8 KB at most).
const maxRunEntryLine = 1 << 20

// StoreRunTranscript writes a run's archive (gzip JSONL its node uploaded) over its object, keeps
// it for RunTranscriptTTL from now and tells the pages (agent_run: the archive usually lands after
// the run ended, its open detail switches to it). The key is reserved first: an object no run row
// ends up pointing at (the run was deleted meanwhile) is removed by blobgc.
func (s *Store) StoreRunTranscript(ctx context.Context, bs blobstore.Store, run AgentRun, data []byte, now time.Time) error {
	key := blobstore.RunTranscriptKey(run.ProjectID, run.ID)
	if err := blobgc.Reserve(ctx, s.Pool, key); err != nil {
		return err
	}
	if err := bs.Put(ctx, key, bytes.NewReader(data), int64(len(data)), "application/gzip"); err != nil {
		return err
	}
	return s.InTx(ctx, func(tx *Tx) error {
		err := agentRuns(ctx, tx).Where("id = ?", run.ID).
			Updates(map[string]any{"transcript_key": key, "transcript_expires_at": now.Add(RunTranscriptTTL)}).Error
		if err != nil {
			return err
		}
		return tx.EmitAgentRun(ctx, run)
	})
}

// QueueThreadRunTranscripts queues the archives of a thread's runs for deletion (the thread is
// being deleted; its runs go with it).
func QueueThreadRunTranscripts(ctx context.Context, tx *Tx, threadID string) error {
	var keys []string
	if err := agentRuns(ctx, tx).Where("thread_id = ? AND transcript_key IS NOT NULL", threadID).
		Pluck("transcript_key", &keys).Error; err != nil {
		return err
	}
	return blobgc.Enqueue(ctx, tx, keys...)
}

// RunConversation is a run's conversation, oldest first (the latest RunEntryLimit): the archive
// its node uploaded (Archive, entries as the daemon wrote them) or, without one, the
// pieced-together Legacy.
type RunConversation struct {
	Source  string // RunEntriesArchive | RunEntriesLegacy
	Archive []protocol.RunEntry
	Legacy  []RunEntry
}

// LoadRunConversation reads the archive while it is kept and readable, else pieces the
// conversation together (a failed read only costs the detail, so it falls back quietly).
func LoadRunConversation(ctx context.Context, q DB, bs blobstore.Store, r AgentRun, outputTail string, now time.Time) (RunConversation, error) {
	if r.TranscriptKey != nil && r.TranscriptExpiresAt != nil && now.Before(*r.TranscriptExpiresAt) {
		if out, err := archivedRunEntries(ctx, bs, *r.TranscriptKey); err == nil {
			return RunConversation{Source: RunEntriesArchive, Archive: out}, nil
		}
	}
	out, err := LegacyRunEntries(ctx, q, r, outputTail)
	return RunConversation{Source: RunEntriesLegacy, Legacy: out}, err
}

// archivedRunEntries reads the latest RunEntryLimit entries of an archive (gzip JSONL of protocol.RunEntry).
func archivedRunEntries(ctx context.Context, bs blobstore.Store, key string) ([]protocol.RunEntry, error) {
	body, err := bs.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	zr, err := gzip.NewReader(body)
	if err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 0, 64<<10), maxRunEntryLine)
	out := []protocol.RunEntry{}
	for sc.Scan() {
		if len(sc.Bytes()) == 0 {
			continue
		}
		var e protocol.RunEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, err
		}
		if len(out) == RunEntryLimit {
			out = append(out[:0], out[1:]...)
		}
		out = append(out, e)
	}
	return out, sc.Err()
}
