package engine

import (
	"context"
	"fmt"
	"strings"
)

// migrateServerKeys is the ssh-key-migration job (#163): private keys older servers keep inline
// move into the users' SSH key lists (store.MigrateServerKeys). Removed with the inline columns.
func (e *Engine) migrateServerKeys(ctx context.Context) (string, error) {
	moved, skipped, err := e.Store.MigrateServerKeys(ctx, e.Orch.Vault)
	out := []string{}
	if moved > 0 {
		out = append(out, fmt.Sprintf("迁移了 %d 台服务器的私钥", moved))
	}
	if len(skipped) > 0 {
		out = append(out, fmt.Sprintf("跳过 %d 台：%s", len(skipped), strings.Join(skipped, "、")))
	}
	return strings.Join(out, "；"), err
}
