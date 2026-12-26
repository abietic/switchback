package acpclient

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/abietic/switchback/internal/workerruntime/application"
	sdk "github.com/coder/acp-go-sdk"
)

const (
	maxTextBatchBytes = 8 << 10
	maxTextBatchDelay = 150 * time.Millisecond
)

type textBatch struct {
	kind      string
	messageID *string
	text      strings.Builder
	timer     *time.Timer
}

// Only concatenate plain text with an identical message identity. Blocks with
// annotations or extension metadata carry their own semantic boundaries.
func (a *Adapter) bufferTextLocked(kind string, update sdk.SessionUpdate) bool {
	var content sdk.ContentBlock
	var id *string
	switch {
	case update.AgentMessageChunk != nil && len(update.AgentMessageChunk.Meta) == 0:
		content, id = update.AgentMessageChunk.Content, update.AgentMessageChunk.MessageId
	case update.AgentThoughtChunk != nil && len(update.AgentThoughtChunk.Meta) == 0:
		content, id = update.AgentThoughtChunk.Content, update.AgentThoughtChunk.MessageId
	default:
		return false
	}
	if content.Text == nil || content.Text.Annotations != nil || len(content.Text.Meta) > 0 ||
		len(content.Text.Text) > maxTextBatchBytes {
		return false
	}
	b := a.textBatch
	if b != nil && (b.kind != kind || !sameMessageID(b.messageID, id) ||
		b.text.Len()+len(content.Text.Text) > maxTextBatchBytes) {
		a.flushTextLocked()
		b = nil
	}
	if b == nil {
		b = &textBatch{kind: kind, messageID: id}
		a.textBatch = b
		b.timer = time.AfterFunc(maxTextBatchDelay, func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.textBatch == b {
				a.flushTextLocked()
			}
		})
	}
	b.text.WriteString(content.Text.Text)
	return true
}

func sameMessageID(a, b *string) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}

func (a *Adapter) flushTextLocked() {
	b := a.textBatch
	if b == nil {
		return
	}
	a.textBatch = nil
	b.timer.Stop()
	payload, err := json.Marshal(struct {
		Kind      string           `json:"sessionUpdate"`
		MessageID *string          `json:"messageId,omitempty"`
		Content   sdk.ContentBlock `json:"content"`
	}{b.kind, b.messageID, sdk.TextBlock(b.text.String())})
	// A previously absent credential can appear when adjacent fragments are joined.
	if err != nil || a.recorder.containsProxyToken(string(payload)) {
		a.systemError = true
		return
	}
	a.enqueueUpdateLocked(application.AgentUpdate{Kind: b.kind, Payload: payload})
}
