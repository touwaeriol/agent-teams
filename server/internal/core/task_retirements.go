package core

import (
	"context"

	"gorm.io/gorm"
)

// TaskRetirement is a thread whose open tasks migration 00830 cancelled when the task mechanism
// was retired (#119), kept until its lead is told (NotifiedAt).
type TaskRetirement struct {
	ThreadID string
	TaskIDs  []string `gorm:"serializer:jsonb"`
	Members  []string `gorm:"serializer:jsonb"` // who had claimed them: their branches may hold pushed commits
}

// PendingTaskRetirementForUpdate locks one thread whose lead was not told yet (ErrNotFound: none
// left); concurrent callers skip each other's rows.
func PendingTaskRetirementForUpdate(ctx context.Context, tx *Tx) (TaskRetirement, error) {
	var r TaskRetirement
	err := tx.Gorm(ctx).Raw(`SELECT thread_id, task_ids, members FROM at_task_retirements
		WHERE notified_at IS NULL ORDER BY created_at, thread_id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&r).Error
	if err == nil && r.ThreadID == "" {
		return r, ErrNotFound
	}
	return r, err
}

// TaskRetirementNotified records that the thread's lead was told (or no longer needs to be).
func TaskRetirementNotified(ctx context.Context, tx *Tx, threadID string) error {
	return tx.Gorm(ctx).Table("at_task_retirements").Where("thread_id = ?", threadID).
		Update("notified_at", gorm.Expr("now()")).Error
}
